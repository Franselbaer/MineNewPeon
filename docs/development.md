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

**Documentation only:** a pull request that changes only Markdown files and images (README, `docs/`) may carry `[skip ci]` in the message of its last commit. No workflow starts, and the pull request can be merged at once (no check is required). The local hook still checks every commit for secrets and private addresses, which is then the only check of the text. If a pull request changes anything else, do not use `[skip ci]`. GitHub reads the keyword from the last commit of the pull request branch: for a pull request from `dev` to `main` that is the merge commit of the last pull request, which has no keyword, so the workflows start anyway; cancel them in the Actions tab if the change is Markdown only.

## Pipeline notes

- CI runs on pull requests only (into `dev`: Go checks; into `main`: also the functional test with the real BFGMiner; pull requests that touch `image/alpine` also build and boot-test the image). A tag `vX.Y.Z` builds the release and the images. A tag `vX.Y.Z-beta.N` or `vX.Y.Z-rc.N` (set on `dev`) does the same, but the release is marked as a pre-release: the web interface offers it only when "Beta" is switched on in the software update settings, and the order is beta, then rc, then the final version. Use it for changes that need a test on real devices first, such as a new Alpine branch. Details are in [design.md](design.md).
- Nothing is built or run locally: there is no Go toolchain, Docker or npm on the development machines. `gofmt` differences show up in the CI step "Formatting"; fix them by hand or with the diff the step prints.
- The workflow `spiegel.yml` copies the base images pinned in `ci/base-images.txt` to `ghcr.io` (same digest), so that the builds do not hit the rate limits of Docker Hub and ECR. It runs only when the list changes or by hand. The Alpine container of the image build is in this list too (same digest as in `image/alpine/versions.env`); the copy retries when Docker Hub answers with a rate limit.
- The workflow `alpine-update.yml` releases new Alpine patch versions by itself, once a day, and proposes new Alpine branches as a pull request (see [alpine-updates.md](alpine-updates.md)).
- The workflows `security.yml` and `codeql.yml` and Dependabot check the pipeline once a week (see [security-checks.md](security-checks.md)). Actions are pinned by commit hash with the tag as comment.
- The workflow `pool-review.yml` opens a yearly issue for the review of the pool list (see [pool-liste.md](pool-liste.md)).

## Language

Documents, code comments, commit messages, release texts, daemon messages and scripts are in English. The web interface will be translated later.
