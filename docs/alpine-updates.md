# Automatic Alpine updates

The workflow `.github/workflows/alpine-update.yml` keeps the images on the newest **patch release** of their Alpine branch
(for example 3.24.4 to 3.24.5) without a human step. A new Alpine **branch** (for example 3.25) is only proposed in a pull
request and never released automatically.

## Sources

The pins in `image/alpine/versions.env` come from the original sources:

- the Raspberry Pi archives of Alpine (`alpine-rpi-<version>-<arch>.tar.gz`) from `dl-cdn.alpinelinux.org`, with the SHA-256 of `latest-releases.yaml`,
- the netboot files for the QEMU boot test (kernel, initramfs, modloop), hashed when the pins are written,
- the digest of the multi-arch container `docker.io/library/alpine` from the Docker Hub registry.

The archives and netboot files are downloaded on every build, without a cache. The container is the exception: Docker Hub limits
anonymous pulls per IP address, and the runners share addresses. The builds therefore pull our copy
`ghcr.io/franselbaer/mirror/alpine@<digest>`, which has the same digest as the original (`spiegel.yml` copies it from
`ci/base-images.txt` and checks the digest). The update workflow writes the new digest into both files and runs `spiegel.yml` before the tests.
If the repository has the secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` (a read-only token for public repositories), both steps log in, so
the rate limit counts per account and not per runner address; without the secrets they stay anonymous. Requests to Docker Hub (the digest lookup and the copy) are repeated up to five times with growing waits when it answers 429 or 5xx.

`build.sh` and `boot-test.sh` check every download against these pins, so a wrong value fails the build and never ships.
The helper is `ci/alpine_update.py` (Python standard library only, offline tests in `ci/test_alpine_update.py`, run by the CI),
`ci/workflow-run.sh` starts and awaits other workflow runs.

## Patch update (daily)

```mermaid
flowchart TD
    A[Schedule, 04:23 UTC daily] --> B[Highest release tag vX.Y.Z]
    B --> C{Newer patch of the<br/>same Alpine branch?}
    C -- no --> Z[Done]
    C -- yes --> D[Branch release/vX.Y.Z+1 from the tag,<br/>new pins in versions.env]
    D --> D2[Copy the new container to ghcr<br/>spiegel.yml]
    D2 --> E[Run CI and image build with boot test<br/>on the branch]
    E -- fails --> F[Issue 'Alpine update failed',<br/>no release]
    E -- passes --> G[Tag vX.Y.Z+1, start release and image workflows]
    G --> H[Changelog: Alpine line plus generated notes]
    H --> I[Pull request release branch to dev, merged]
```

- The build always starts from the **highest release tag** (SemVer, without pre-releases), not from `dev`. Work that is collected in `dev` and not released yet is not part of an automatic release.
- The release version is the next patch number. The daemon has no change, only the Alpine pins differ.
- A tag pushed with the workflow token does not start other workflows. The workflow therefore starts `release.yml` and `image-alpine.yml` by hand on the tag (`workflow_dispatch`). The highest tag must contain a `release.yml` with that trigger; the first automatic release needs one normal release from `dev` before.
- The change goes back into `dev` through a pull request that the workflow merges itself, so that the next release from `dev` keeps the new Alpine. The branch `release/vX.Y.Z` stays.
- The base generation (`image/alpine/release-info.json`) does not change with a patch release.
- After a failure the workflow opens an issue and makes no new attempt until the issue is closed. Check the branch, the tag and the release named in the issue first.

## New Alpine branch (proposal only)

When the mirror has a newer branch than the one in use, the workflow opens a pull request `alpine/v<branch>` into `dev` that
only changes the pins to the newest patch release of that branch. It starts CI and the image build on it and then leaves it
alone: no merge, no tag, no release. There is one pull request per branch, also after it was closed.

Check before merging: kernel and USB serial modules (`build.sh` checks the kernel configuration), boot layout and base
generation (`release-info.json`, [ab-boot.md](ab-boot.md)), library versions of BFGMiner and the Stratum V2 proxy, and a run on a test device.

State of the proposal for Alpine 3.25 (2026-12-17): the workflow opened the pull request for 3.25.1. CI with the functional test
and the image builds with the boot test (QEMU) for armv6, armv7 and aarch64 pass on it. Open: a run on the real Raspberry Pi
(kernel and firmware of the Pi, the `init` of the new initramfs for the slot logic in [ab-boot.md](ab-boot.md), the options of the BusyBox
`syslogd` that `image/alpine/overlay/etc/conf.d/syslog` uses).

## Requirements

- The workflow file must be on `main` (GitHub runs schedules only from the default branch).
- Repository setting "Allow GitHub Actions to create and approve pull requests". Without it the release still works, but the merge back into `dev` and the proposal for a new branch end in an issue.
- GitHub starts scheduled runs late when it is busy: the first run on 2026-12-17 was due at 04:23 UTC and started at 11:05 UTC. Do not expect the exact time.
- GitHub switches off scheduled workflows after 60 days without repository activity. Releases and merges made by this workflow count as activity.

## By hand

`Actions > Alpine update > Run workflow` runs the same checks. With the default `dry_run` it only shows the change and the planned
version, and pushes nothing.
