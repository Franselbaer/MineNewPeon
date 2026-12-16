# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use the private report of GitHub instead:
**Security > Report a vulnerability** in this repository. Say what you found, how to reproduce it, which version
(release tag or image) is affected and what an attacker could do with it.

You get an answer as soon as possible; this is a small project and there is no fixed response time. A fix goes into the
next release, and the report is made public together with it unless you ask for something else.

## Supported versions

Only the newest release receives fixes. Devices update through the A/B system update (see [docs/ab-boot.md](docs/ab-boot.md)).

## Scope

In scope: the daemon (`minenewpeon`) and its web interface, the monitoring API, the update and backup functions, the
image and its configuration, and the pipeline of this repository.

Out of scope: BFGMiner itself, the Stratum V2 proxy and Alpine Linux (report those to their own projects; we update the
versions we ship), and attacks that need physical access to a device that is already unlocked.

## What the pipeline checks

See [docs/security-checks.md](docs/security-checks.md).
