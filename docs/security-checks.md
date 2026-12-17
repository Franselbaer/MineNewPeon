# Security checks of the pipeline

The checks run without a human step. Findings show up as a failed run and, for the weekly run, as an issue
"Security checks failed (weekly run)". The code-scanning results are under Security > Code scanning.

| Check | Where | What it finds |
|---|---|---|
| `govulncheck` | `security.yml` | Known vulnerabilities in the Go toolchain and the standard library that the daemon uses (the daemon has no other dependencies). A finding often means: update the Go version. |
| `cargo audit` | `security.yml` | Known vulnerabilities (RustSec) in the Rust crates of the Stratum V2 proxy, taken from the same tag and commit as the image build. |
| Trivy, libraries | `security.yml` | Fixed HIGH and CRITICAL vulnerabilities in the Alpine packages that `build.sh` installs for BFGMiner and udev. The Alpine base itself is brought up to date by [alpine-update.yml](alpine-updates.md). |
| Trivy, secrets | `security.yml` | Keys and tokens in the repository (in addition to `tools/precommit.sh` and GitHub secret scanning). |
| `actionlint`, `zizmor` | `security.yml` | Errors in our own workflows: syntax, script injection through `${{ }}`, too wide permissions, actions that are not pinned by commit hash. Policy and exceptions: `.github/zizmor.yml`. |
| CodeQL | `codeql.yml` | Static analysis of the Go code, the JavaScript of the web interface and the workflows. |
| Dependabot | `.github/dependabot.yml` | Weekly pull requests into `dev` that update the pinned GitHub Actions. |

All of them run once a week (Monday morning, UTC), on pull requests that touch what is checked, and by hand
(Actions > run workflow). The tools are pinned by version or digest; Dependabot updates the actions, the other pins are
changed by hand in `security.yml`.

## Accepted findings

`ci/audit-accepted.txt` lists findings of `cargo audit` that we accept for now, with reason and date. They are still printed
but do not fail the check; a new finding does. Today: three advisories for `serde_json` in `translator_sv2` v0.9.2 (the proxy
parses only messages of the local miner); we wait for a new upstream release.

## Not covered (needs a human or a running device)

- The web interface as a running application: authentication, session handling, token scope, input that is passed on
  (miner arguments, pool URLs, backup import, update source). That is the security round before 0.5.0 (OWASP ZAP baseline
  against the QEMU boot test, `testssl.sh`, `nmap` against a test device, manual review).
- Vulnerabilities in the BFGMiner code itself (the upstream is unmaintained, the fork is the only line).
- The signature of releases: it stays optional until a signing key is set (see [signing.md](signing.md)).

## Repository settings (not in a file)

These are switched on in the repository settings (not in a file; check them again after changes to the repository):
Dependabot alerts and security updates, secret scanning and push protection, private vulnerability reporting (the form behind
[SECURITY.md](../SECURITY.md)), "Automatically delete head branches" and "Allow GitHub Actions to create and approve pull requests"
(needed by [alpine-updates.md](alpine-updates.md)).
