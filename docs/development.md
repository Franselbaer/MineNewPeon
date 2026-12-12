# Development notes

## Pre-commit hook

A versioned hook checks every commit for the basics before it leaves your machine:

- no private keys or access tokens in the added lines
- no private network addresses (10.x, 172.16-31.x, 192.168.x), except the documented test ranges `10.0.2.` (QEMU) and `192.168.1.` (test data) or a line marked `allow-ip`
- no merge conflict markers, no file larger than 5 MB
- shell scripts must parse (`bash -n`), JSON files must be valid
- fixes what is safe: trailing whitespace (not in Markdown) and `gofmt` for Go files, if `gofmt` is installed; the fixed files are staged again

Enable it once per clone (worktrees share the setting):

    git config core.hooksPath .githooks

Names that must never appear in this public repository (internal host names and the like) go into the local, unversioned file `.git/info/precommit-deny`, one extended regular expression per line.

CI runs `tools/precommit.sh --all` on every pull request, so the checks cannot be skipped with `--no-verify`. The hook never talks to the network.
