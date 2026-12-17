# MineNewPeon design

## Scope (modelled on MinePeon 0.2.4.6)

Menu: Status, Pools, Settings, Api, Https, Diagnostics.

- **Status**: four tiles (hashrate and device count; temperature and CPU load; best share; uptime and miner uptime), graphs
  hour / day / week / month / year (hashrate), the versions of the daemon and the miner, the number of blocks found (with a note
  when the miner found one); buttons to restart the miner, reboot, shut down; tables of pools (URL, user, status, priority,
  getworks, accepted, rejected, discarded, best share) and devices (name, ID, temperature, hashrate, accepted, rejected,
  errors, utility, last share). Best share is shown as a whole number from 100 up and with at most two decimals below.
- **Pools**: up to four pools (URL, user, password). The order of the rows is the priority, every pool can be switched on or
  off. Saving restarts the miner with the new configuration. A pool URL is `stratum+tcp://`, `stratum+tls://` or, for Stratum V2,
  `stratum2+tcp://host:port/KEY` (see [stratum-v2.md](stratum-v2.md)).
- **Settings**: first setup (password and time zone on one page), time zone, expected device count and hashrate (warning
  when below), change password, remote syslog host (see [logs.md](logs.md)), backup and restore of the settings (package `internal/backup`: pools, time zone, expected values,
  miner arguments and password hash as a versioned JSON file; restore through the interface, also while the default password
  applies, or from `minenewpeon-backup.json` on the boot partition on the first start), software update (progress, then a
  reboot display that measures the restart). A `language` field exists in the configuration; the translated interface
  (German, English, Spanish, French, English default) is planned.
- **Api**: settings and tokens of the monitoring interface (see [api.md](api.md)).
- **Https**: certificate fingerprint, expiry and names.
- **Diagnostics**: kernel messages, USB devices, serial ports, drivers, udev state, uptime/load/CPU temperature, memory (with tmpfs
  and swap), the largest processes, storage usage per file system (size, used, free, inodes, mode), mounts, the logs of the daemon, miner,
  proxy, system and kernel (last 100 lines each, lines with a secret word removed; the system log only here, not for API tokens) and a test of the connection to every configured pool.
- The original's donation feature is not included.

Built: versioned read-only REST API (`/api/v1`: status, devices, pools, system and the whole diagnostics page; token, cache,
rate limit) and `/metrics` in the Prometheus format, each with its own switch. Planned: SNMP v2c read-only, MQTT with Home
Assistant discovery, ntfy. All monitoring interfaces share one server-side state cached for about five minutes by default, so
many queries cannot overload a Pi.

## Architecture

One Go daemon `minenewpeon` (static binary, embedded web interface, tzdata embedded, standard library only, no runtime
dependencies, precompiled in the pipeline; the device has no Go toolchain):

```
Browser -> web (HTTPS, login) -> service logic
                                  |-- miner.Backend  (exchangeable)
                                  |-- stats   (ring buffers per period, own SVG graphs, JSON file)
                                  |-- system  (temperature, load, uptime, reboot, shutdown, time zone, diagnostics)
                                  |-- update  (software update: release check, download, checksum)
                                  |-- slot    (A/B boot: second slot, trial boot, commit, rollback)
                                  |-- web/api (read-only REST API and /metrics: tokens, cache, rate limit)
                                  |-- found   (counter of blocks found, survives restarts)
                                  |-- sv2     (Stratum V2 pools: address check, plan, translator proxy file)
                                  `-- tlsca   (self-signed certificate that follows names and IPs)
```

### Exchangeable miners (`internal/miner`)

```go
type Backend interface {
    Name() string
    Version(ctx) (string, error)
    Summary(ctx) (Summary, error)    // hashrate, accepted, rejected, best share, uptime
    Devices(ctx) ([]Device, error)
    Pools(ctx) ([]PoolStatus, error)
    Command() ([]string, error)       // command line with the current configuration
    WriteConfig(Config) error         // pools and options into the miner's configuration file
}
```

- The daemon starts and supervises the miner as a child process (restart after a crash, restart on request). The last 300
  lines of its output are kept in a ring buffer for the Diagnostics page.
- `bfgminer` (default, built from source) and `cgminer`/`sgminer` speak the same JSON API dialect on port 4028 (local only):
  one adapter `cgminerapi` covers them.
- BFGMiner is started with `-S all` unless the configuration sets its own scan option. Without it the Icarus driver (Block
  Erupter, AntMiner U1 to U3, CP210x bridges) is not probed and such sticks are not found. CPU mining is compiled in but the
  daemon refuses CPU arguments unless `allow_cpu_mining` is set.
- Other miners (e.g. cpuminer-opt, xmrig) get their own adapter behind the same interface.
- The backend is chosen in the configuration (`"miner": "bfgminer"`).

### The miner comes with the system image

The image ships one BFGMiner version (`/opt/minenewpeon/miners/bfgminer/current`). There is no page to install other versions:
the A/B system update always brings the current build, and a failed update returns to the previous system by itself. The
pipeline builds the miner from the fork and publishes it with checksums (see [signing.md](signing.md)). Before v0.1.21 a
page "Miner" could download further versions to the data partition; the daemon no longer looks there, and leftover files in
`/var/lib/minenewpeon/miners/` can be deleted.

### Protocols: Stratum V1 and V2

BFGMiner and cgminer only speak Stratum V1. For pools with Stratum V2 (`stratum2+tcp://host:port/KEY`) the daemon puts the
translator proxy of the Stratum reference implementation in front of the miner:
miner -> `127.0.0.1:34255` (V1) -> proxy -> pool (V2). The proxy ships with the system image, like the miner (built in the image
workflow, static, for armv6, armv7 and aarch64). The package `internal/sv2` checks the V2 address, plans the pool list (all V2 pools
become one local pool for the miner, the proxy does the failover between them) and writes the proxy file; the runtime in
`cmd/minenewpeon` starts and stops the proxy with its own supervisor when a V2 pool is active. Details and limits:
[stratum-v2.md](stratum-v2.md). New protocols come in as an adapter without changing the rest.

### Staying current (Bitcoin protocol changes, post-quantum and more)

Bitcoin will change several times in the coming years, so:

- Every miner is built from source in the pipeline, never taken as a foreign binary package. BFGMiner comes from the fork
  `Franselbaer/bfgminer` (pinned by `BFGMINER_REPO` and `BFGMINER_TAG` in the build); needed changes (protocol, compiler,
  libraries) come as a commit in the fork and go through the same tests.
- Built: a daily pipeline run that releases new Alpine patch versions ([alpine-updates.md](alpine-updates.md)) and a weekly
  run of security checks ([security-checks.md](security-checks.md)). Planned: a scheduled pipeline (weekly) that checks upstream
  for new tags and commits of the miners and the Stratum V2 components and opens a pull request with the raised state.
  Test green, merge, release.
- Every release publishes the system images and packages per architecture with checksums. The miner comes with the system
  image; the system update (A/B boot) installs it and falls back to the previous system if the new one does not come up.
- The functional test runs against a mock pool. New protocol features get a test case there before the miner is changed.

## Image

Base: Alpine Linux, diskless (the system lives in RAM), first for the Raspberry Pi 1 (ARMv6). Built in the pipeline
(`image/alpine/build.sh`, no local build). Three partitions since v0.1.13 (A/B layout, see [ab-boot.md](ab-boot.md)):

- **Boot, slot A** (FAT32, label `ALPINE`, partition 1, mounted read-only at `/media/mmcblk0p1`): kernel, firmware, modloop,
  `autoboot.txt` and `minenewpeon.apkovl.tar.gz`, the overlay with the daemon, BFGMiner and the system settings.
- **Slot B** (FAT32, label `MNPSLOTB`, partition 2): the same set of files for the other system. The system update writes
  the new system into whichever slot is not running (the overlay there is `minenewpeon.ovl.tar.gz`).
- **Data** (ext4, label `MNPDATA`, `noatime,commit=600`, mounted at `/var/lib/minenewpeon`): configuration, password hash,
  statistics, certificates. It survives updates. Rewriting the whole image erases it.

Services (OpenRC): `sysinit` loads devfs, udev, cgroups, `mnp-bootmedia` (mounts only the boot partition of the running slot,
so that each slot uses its own module image) and the modloop; `boot` loads kernel modules (cp210x, ftdi_sio,
ch341, pl2303, cdc_acm for USB serial adapters), sets the clock and mounts; `default` starts networking, ntpd and
`minenewpeon`. The Pi has no battery-backed clock, so the service waits up to 45 seconds for the time (compared with the
image build time) before it starts. The init script refuses to start without the mounted data partition, so a missing partition
never leads to a silent first setup.

First setup runs only when the configuration has no password hash. An optional file `minenewpeon-password` on the boot
partition sets the initial password.

### Software update

The page Settings checks GitHub for newer releases when it is opened (one API call, no background polling), lists the last
three installable releases and installs the chosen one (going back is allowed). The release must carry the files named in the
checksum list `SHA256SUMS-alpine-<arch>`. What happens depends on the device:

- **A/B device** (all images since v0.1.13): the boot set `minenewpeon-<tag>-alpine-<arch>.slot.tar.gz` is streamed into the
  slot that is not running, checked against the checksum (and the signature as soon as keys are set), started once with
  `tryboot` and committed after a health check; if it does not come up, the next restart returns to the previous slot. This
  replaces everything in the slot: kernel, firmware, Alpine base, miner and daemon. The data partition is not touched. See
  [ab-boot.md](ab-boot.md).
- **Older single-partition device**: the package `minenewpeon-<tag>-alpine-<arch>.apkovl.tar.gz` replaces only the overlay:
  download, verify, check the content (daemon, init script and fstab present, no path traversal, size limit), remount the boot
  partition read-write, write `.new`, fsync, verify, keep the old file as `.bak`, rename, remount read-only, reboot.

There is no upload of a package from the browser (removed in v0.1.16). While the update runs, the page shows a progress bar for
the writing. At 100 % the bar goes away and the page shows "Rebooting" and measures the restart: it starts a clock when the
device stops answering, and it counts the restart as done only when the device answers again with a smaller uptime than before.
A Pi 1 needs about four to five minutes for this.

#### Base generation and release info file

An update cannot change the partition layout, and the overlay-only update of an older device cannot change the Alpine release or
the kernel either; both need a new image. To keep devices from installing a package that does not fit, two small files carry a
*base generation*:

- **Base marker** `minenewpeon-base` on the boot partition, written by the image build from `image/alpine/release-info.json`.
  Updates never replace it. A missing or unreadable marker means generation 1 (all images before the marker existed).
- **Release info file** `minenewpeon-<tag>-info.json` attached to each release: `{"base": N, "breaking": ["..."]}`. A release
  without it counts as base 1 without notes.

Rules in `internal/update`:

- A release with `base` higher than the device marker is never installed as an update, also not when the version is named explicitly (the
  install call refuses it). The page shows "a new version needs a new image", with the notes, a backup download and the link to
  the guide.
- A release with `base` above 1 is published as image only (no `...apkovl.tar.gz`, no checksum list under the update
  names). Devices from before the marker never list such a release at all; devices with the marker list it through its info
  file and show the notice.
- `breaking` entries are shown before the update; the page needs a tick, and the install call needs `"ack": true`.
- The info file is read with a size limit and validated (base 1 to 1000, at most 20 notes of at most 400 characters). An
  unreadable info file is treated as base 1 without notes for releases that have a package, and hides image-only releases.

To bump the generation for a release, edit `image/alpine/release-info.json` in the release PR.

## Pipeline (GitHub Actions)

CI runs on pull requests only, so a change is not tested twice:

| Occasion | Runs |
|---|---|
| Pull request into `dev` | Go checks (vet, tests with race detector, pre-commit checks) |
| Pull request into `main` | the same plus the functional test with the real BFGMiner |
| Pull request touching `image/alpine` | build the image and boot-test it in QEMU |
| Tag `vX.Y.Z` | binaries and release, Alpine image and update package |

1. `go vet`, `go test` with the race detector, `tools/precommit.sh --all`.
2. Cross build `linux/arm`, `linux/arm64`, `linux/amd64`.
3. Build BFGMiner from source (Docker, cached, base images pinned by digest) and check `bfgminer --version`.
4. **Functional test**: container with a real BFGMiner and a mock Stratum pool; the daemon is started against it. It checks that
   the miner runs, the API answers, the pool is "Alive", the web interface delivers status, changing the pool restarts the miner
   with the new pool, login, graph endpoints.
5. Adapter tests against a fake API server (covers other miners).
6. Boot test of the Alpine image in QEMU: boots, services start without errors (no `[ !! ]`, no `not found`), web interface answers.
7. On tags `v*`: publish binaries, image, `SHA256SUMS`, `SHA256SUMS-alpine-<arch>` and signatures (once keys exist).

Open: finding sticks and devices without hardware can only be tested with a mock; real USB devices are not part of CI.

## Versioning and releases

SemVer. A tag `vX.Y.Z` triggers `release.yml` and the image workflow. Tags with a suffix (`v0.1.0-rc1`) become pre-releases.
While the project is before 1.0, 0.y.z applies: new features raise y, fixes raise z. Branch flow: `feature/*` and `bug/*` ->
pull request into `dev` -> pull request into `main` -> tag. `main` and `dev` are protected (pull request required, no force
push). Language: documents, code comments, commit messages, release texts and daemon messages are in English; the web
interface will be translated.

## BFGMiner fork

The Docker build reads `BFGMINER_REPO` and `BFGMINER_TAG`. The fork `Franselbaer/bfgminer` is the source; changes to the
miner happen there on branches with their own tags and go through the same functional test. See
[bfgminer-entstauben.md](bfgminer-entstauben.md).

## HTTPS for the local web interface

Decision: a self-signed server certificate is enough for now. The browser shows a warning that you confirm once. A CA of
its own or Let's Encrypt stays open as a later option.

- On first start the daemon creates a self-signed certificate (ECDSA P-256, valid for one year, standard library) in
  `<state_dir>/tls/`: `server.key` (0600), `server.pem`, `server.fingerprint`. HTTP redirects to HTTPS.
- The SHA-256 fingerprint is in the log, in `server.fingerprint` and on the page `https.html` (after login, through
  `GET /api/tls/info` with expiry date and names), so it can be compared with the browser warning.
- Name list (SAN), determined before issuing:
  - the system host name, `minenewpeon.local` and `localhost`
  - the name the Pi got from DHCP (from the lease of the network service), also with the domain from the lease
  - the local IPv4 addresses (without loopback and link-local). IPv6 addresses stay out: they change (privacy addresses),
    and every change would mean a new certificate and a new browser warning; IPv6 users reach the device by its name
- The daemon checks the list at every service start (so after every reboot) and then once a day. A connection with a name or IP
  that is not in the certificate triggers a re-check at once (at most every 5 minutes). So the check costs nothing while idle, and
  a DHCP change of the IP is fixed at the next request. If a wanted name or address is missing in the certificate or the certificate expires in less
  than 30 days, it issues a new one. Names that disappear (for example the IP right after boot, before the network is up) do
  not replace the certificate; stale entries go away at the next renewal. The new certificate (same key) is loaded without a restart
  (`tls.Config.GetCertificate`). The fingerprint changes then and the browser warning can appear again.
- Configuration: `listen_tls` (default `:443`), `http_redirect` (default `true`, HTTP on `listen` answers with 308 to
  `https://<host>/`) and `tls_enabled` (default `true`).
- HTTP only stays as a deliberate switch for test environments (`tls_enabled: false`).
- The interface password (basic auth) needs HTTPS, otherwise it crosses the network in clear text.

## Sparing the SD card

Goal: no card may be broken by our system after a year. How long a given card lasts does not need to be known. Delayed writes
in the range of minutes are fine.

- **System in RAM**: Alpine runs diskless, the root file system is a tmpfs; the boot partition is mounted read-only and only
  remounted writable for a moment during an update. A power failure cannot damage the system.
- **Small data partition** (ext4, `noatime,commit=600`) for `/var/lib/minenewpeon`: configuration, statistics, certificates.
- **Logs in RAM**: `/var/log` and `/tmp` live in RAM, no swap. The logs are size-limited and rotated, see [logs.md](logs.md).
- **Daemon**: statistics in RAM, saved every 10 to 30 minutes (adjustable) and on a clean shutdown. The configuration is written
  only on change, then at once with `fsync`. Certificates only when reissued.
- **System updates** come as a boot set written into the inactive slot (software update) or as a new image, not through `apk` on
  the device. The miner comes with the system image and is replaced by the same update; nothing is installed on the data partition.
- **Guideline**: under 500 MB written per day. Measure with `/proc/diskstats` after an hour of runtime and record the result here.

## Supported Raspberry Pi models

- **Pi 1 (ARMv6)**: Alpine image `alpine-armv6`, built and running, including the A/B system update in both directions (also the Pi Zero hardware class, but the Zero has no Ethernet
  and the first-start flow needs DHCP over Ethernet, so it is not supported yet). Old hardware is explicitly meant to run, so keep
  weak devices in mind with every decision: little RAM, slow CPU, slow cards. The Pi 1 needs patience (see the installation guide).
- **Pi 2 and Pi 3 (ARMv7)**: Alpine image `alpine-armv7` (32-bit), built and boot-tested in an emulator, not yet tried on hardware.
- **Pi 3, 4 and 5 (AArch64)**: Alpine image `alpine-aarch64` (64-bit), same state. The Pi 3 runs either image.
- The Pi Zero models have no Ethernet port and are not supported for now (see above).
- The older Debian-based images (Raspberry Pi OS Lite with pi-gen) are gone: workflow `image.yml` and `image/stage-mnp` were
  removed when the Alpine images for all models were added.

## A/B boot

The image has the A/B layout since v0.1.13 (slot A running, slot B reserved, `autoboot.txt`). Since v0.1.14 an update on such
a device writes a complete boot set (`.slot.tar.gz` of the release, covered by the signed checksum list) into the second slot,
starts it once with `tryboot` and commits it after the health check (package `internal/slot`). The previous slot stays as the
way back. Releases publish both assets: the overlay for devices without this flow, the boot set for A/B devices. A release can be
marked `"image_only": true` in `release-info.json` when neither can carry its change. The flow has run on a Pi 1 in both
directions (slot 1 to 2 and back), including the commit. What is still untested is a trial boot that does not become healthy.
See [ab-boot.md](ab-boot.md). The Diagnostics page shows what a device offers; Settings shows the running slot and the result
of the last switch.

## Image build (`image-alpine.yml`)

One matrix job per architecture (armv6, armv7, aarch64) on an ARM runner. `image/alpine/build.sh <arch> ...` assembles the Alpine root from pinned packages (versions fixed, base images pinned by digest), the daemon
as a static binary, the BFGMiner Alpine package and the overlay `image/alpine/overlay`. It writes the `.img` with the two slots and the data
partition (and checks the layout) and the `minenewpeon.apkovl.tar.gz`. The workflow boot-tests the result in QEMU (`image/alpine/boot-test.sh`) and on tags
attaches image, checksum, update package and checksum list to the release, per architecture (`minenewpeon-<tag>-alpine-<arch>.img.xz`,
`...apkovl.tar.gz`, `SHA256SUMS-alpine-<arch>`). The checksums of the three Alpine archives are pinned in `image/alpine/versions.env`.
The runtime libraries come from the multi-arch Alpine container (pinned by digest), fetched for the target platform. The boot test
uses the ARMv7 netboot kernel for armv6 and armv7 (QEMU has no usable ARMv6 machine) and the AArch64 netboot kernel for aarch64.
Alpine is pinned to a 3.24 version (3.24.4 at the time of writing, `ALPINE_VER` in `image/alpine/versions.env`; since v0.1.13; 3.20 is end of life, 3.25.0 was too fresh). New patch versions come through [alpine-updates.md](alpine-updates.md); the move to 3.25 is a decision of its own. The move changed the base system, so v0.1.13 has base
generation 2 and is published as image only (see "Base generation and release info file").
