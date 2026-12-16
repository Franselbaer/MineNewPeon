# Helpers for .github/workflows/alpine-update.yml (source this file; needs the gh CLI and GH_TOKEN).
#   id=$(start_run ci.yml release/v0.1.25)   starts a run by hand on a branch or tag and prints its id
#   wait_run "$id"                           waits for it, prints the result, returns non-zero when it did not succeed

start_run() { # <workflow file> <ref>
  local before id i
  before=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  gh workflow run "$1" --ref "$2" >&2
  for i in $(seq 30); do
    sleep 10
    id=$(gh run list --workflow "$1" --branch "$2" --event workflow_dispatch --json databaseId,createdAt \
      --jq "[.[] | select(.createdAt >= \"$before\")] | sort_by(.createdAt) | first | .databaseId // empty")
    [ -n "$id" ] && { echo "$id"; return 0; }
  done
  echo "::error::run of $1 on $2 did not appear" >&2
  return 1
}

wait_run() { # <run id>
  local rc=0
  gh run watch "$1" --interval 60 --exit-status >/dev/null || rc=$?
  gh run view "$1" --json workflowName,conclusion,url --jq '"\(.workflowName): \(.conclusion) \(.url)"'
  return $rc
}
