#!/bin/bash
# Basic checks before a commit. Usage:
#   tools/precommit.sh            check the staged files and fix what is safe (whitespace, gofmt), then re-stage
#   tools/precommit.sh --all      check all tracked files, change nothing (used by CI)
# Optional local deny list (not versioned, for names that must never appear in the public repository):
#   .git/info/precommit-deny      one extended regular expression per line
set -u
cd "$(git rev-parse --show-toplevel)" || exit 1
mode=staged; [ "${1:-}" = "--all" ] && mode=all
fail=0
bad() { echo "precommit: $*" >&2; fail=1; }

if [ "$mode" = all ]; then
  files=$(git ls-files)
else
  files=$(git diff --cached --name-only --diff-filter=ACM)
fi
[ -n "$files" ] || exit 0

text_files=()
while IFS= read -r f; do
  [ -f "$f" ] || continue
  case "$f" in *.png|*.jpg|*.jpeg|*.gif|*.ico|*.xz|*.gz|*.zip|*.img) continue ;; esac
  grep -Iq . "$f" 2>/dev/null || continue   # skip binary and empty files
  text_files+=("$f")
done <<< "$files"

# content to scan: added lines of the staged diff (staged mode) or the whole file (--all)
scan() { # scan <label> <extended regex> [allow regex]
  local label=$1 re=$2 allow=${3:-} f out
  for f in "${text_files[@]}"; do
    [ "$f" = tools/precommit.sh ] && continue
    if [ "$mode" = all ]; then out=$(grep -nE -- "$re" "$f" 2>/dev/null)
    else out=$(git diff --cached -U0 -- "$f" | grep -E '^\+[^+]' | grep -E -- "$re"); fi
    [ -n "$allow" ] && out=$(printf '%s\n' "$out" | grep -vE -- "$allow")
    if [ -n "$(printf '%s' "$out" | tr -d '[:space:]')" ]; then
      bad "$label in $f:"
      case "$label" in
        "private key"|"access token") echo "    (content not shown)" >&2 ;;
        *) printf '%s\n' "$out" | head -3 | sed 's/^/    /' >&2 ;;
      esac
    fi
  done
}

# 1. secrets
scan "private key" '-----BEGIN [A-Z ]*PRIVATE KEY-----'
scan "access token" '(ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|gho_[A-Za-z0-9]{30,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,})'
# 2. private network addresses and the user's own deny list
scan "private IP address" '(^|[^0-9.])(192\.168\.[0-9]+\.[0-9]+|10\.[0-9]+\.[0-9]+\.[0-9]+|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]+\.[0-9]+)' '(10\.0\.2\.|192\.168\.1\.|allow-ip)'
if [ -f .git/info/precommit-deny ]; then
  while IFS= read -r re; do
    [ -n "$re" ] && scan "denied pattern" "$re"
  done < .git/info/precommit-deny
fi
# 3. leftovers
scan "merge conflict marker" '^(<<<<<<< |>>>>>>> )'
for f in "${text_files[@]}"; do
  if [ "$(wc -c < "$f")" -gt 5242880 ]; then bad "$f is larger than 5 MB"; fi
done

# 4. syntax: shell scripts, JSON
for f in "${text_files[@]}"; do
  case "$f" in
    *.sh|.githooks/*) bash -n "$f" 2>&1 | sed "s|^|precommit: $f: |" >&2; [ "${PIPESTATUS[0]}" -eq 0 ] || fail=1 ;;
    *.json) python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$f" 2>/dev/null || bad "$f is not valid JSON" ;;
  esac
done

# 5. fixes that are safe: trailing whitespace and final newline (not in staged mode for partly staged files), gofmt
if [ "$mode" = staged ]; then
  partial=$(git diff --name-only)   # files with unstaged changes: do not touch, the fix would stage them
  for f in "${text_files[@]}"; do
    echo "$partial" | grep -qxF -- "$f" && continue
    case "$f" in *.md|*.patch|*.diff) continue ;; esac
    if grep -qE '[ 	]+$' "$f"; then sed -i.bak -E 's/[ 	]+$//' "$f" && rm -f "$f.bak" && git add -- "$f" && echo "precommit: removed trailing whitespace in $f"; fi
  done
fi
gofiles=()
for f in "${text_files[@]}"; do case "$f" in *.go) gofiles+=("$f") ;; esac; done
if [ ${#gofiles[@]} -gt 0 ]; then
  if command -v gofmt >/dev/null; then
    if [ "$mode" = staged ]; then
      for f in "${gofiles[@]}"; do
        if [ -n "$(gofmt -l "$f")" ]; then
          if git diff --name-only | grep -qxF -- "$f"; then bad "$f is not gofmt-formatted (partly staged, not changed)"
          else gofmt -w "$f" && git add -- "$f" && echo "precommit: gofmt $f"; fi
        fi
      done
    else
      [ -z "$(gofmt -l "${gofiles[@]}")" ] || { bad "gofmt differences:"; gofmt -l "${gofiles[@]}" >&2; }
    fi
  elif [ "$mode" = staged ]; then
    echo "precommit: gofmt is not installed here, the formatting is checked by CI" >&2
  fi
fi
exit $fail
