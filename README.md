# MineNewPeon

<p align="center"><a href="docs/snap.png"><img src="docs/snap.png" width="560" alt="The status page of the web interface: hashrate, temperature, best share and the charts of the last hour, day, week, month and year"></a></p>

A rebuild of [MinePeon](https://mineforeman.com/minepeon/) (Neil Fincham, GPLv3, discontinued in 2014): a small Linux image
for the Raspberry Pi that starts a miner automatically and has a simple web interface to control and monitor it. It is
meant for hobby hardware (USB ASIC and FPGA sticks), not as a profit project.

Status: pre-release (v0.1.x). The Raspberry Pi 1 image (Alpine Linux) runs on real hardware with nine USB sticks. It updates
itself from the web interface as a whole system (A/B boot: the new system is written into a second slot, started once and
kept only if it comes up; otherwise the device returns to the previous one) and keeps its settings across updates. The
daemon is tested against a real BFGMiner in the pipeline, and the image is boot-tested in an emulator. How to install it: see
the [installation guide](docs/install.md).

## Quick start

Note: the Raspberry Pi 1 is supported but slow. Booting takes several minutes and the web interface needs patience
(details in the installation guide).

1. Download the image for your model from the [releases](https://github.com/Franselbaer/MineNewPeon/releases):
   `alpine-armv6` for the Raspberry Pi 1, `alpine-armv7` for the Pi 2 and 3 (32-bit), `alpine-aarch64` for the Pi 3, 4 and 5 (64-bit).
   The installation guide has the full table.
2. Write it to an SD card or USB stick with the [Raspberry Pi Imager](https://www.raspberrypi.com/software/) ("Use custom").
3. Optional but recommended: on the drive `ALPINE` (boot partition) create the file `minenewpeon-password` with the password
   you want (see the guide). Without the file the default password `minenewpeon` applies and the interface asks for a new one at once.
4. Start the Pi with a network cable (the router has to give it an address by DHCP) and the miner sticks, then open
   `https://<IP address>` in a browser (look it up in the router) or the name the router assigned. `minenewpeon.local`
   does not work in the Alpine image yet. Accept the certificate warning (see the guide), set a password and a pool. Done.

## What it can do (and what is missing)

| Area | State |
|---|---|
| Daemon with web interface: status, graphs (hour to year), pools, settings, password | built |
| First setup on one page (password and time zone, default time zone Europe/Berlin) | built |
| BFGMiner as the default miner, supervised and restarted, scans all serial ports so USB sticks are found | built |
| Pools: priority by order, switch on and off, suggestions for slow miners (solo and shared) | built |
| Diagnostics page: kernel messages, USB devices, drivers, memory, storage and RAM file systems, largest processes, the last 100 lines of every log, pool connection test | built |
| Logs of the daemon, miner, proxy, system and kernel in `/var/log` (RAM), rotated and compressed, size-limited, with a marker at every start and exit ([docs/logs.md](docs/logs.md)) | built |
| Remote syslog host (UDP or TCP, RFC 5424) set in the web interface, every device identified by its IP address or a name ([docs/logs.md](docs/logs.md)) | built, not encrypted |
| Backup and restore of the settings (download, restore on the first setup page or from a file on the boot partition) | built |
| System update from the web interface with A/B boot: new system into the second slot, one trial boot, automatic return to the previous system, progress and reboot display; settings stay | built, runs on a Pi 1 in both directions |
| Functional test in the pipeline: real BFGMiner 5.5.7 from the fork, mock pool, CPU mining with a time limit | built |
| BFGMiner fork with packages for amd64, arm64, armhf and Alpine (armv6, armv7, aarch64) | built |
| Miner comes with the system image; a system update (A/B boot) brings the current version | built |
| HTTPS with a self-signed certificate that follows the DHCP name and IP | built |
| Signed releases (Ed25519 over SHA256SUMS) | prepared, no key yet |
| Weekly security checks in the pipeline (`govulncheck`, `cargo audit`, Trivy, CodeQL, workflow lint), Dependabot for the actions ([docs/security-checks.md](docs/security-checks.md), [SECURITY.md](SECURITY.md)) | built |
| Automatic release for a new patch version of Alpine, a new Alpine branch only as a pull request ([docs/alpine-updates.md](docs/alpine-updates.md)) | built |
| Alpine image for the Pi 1 (ARMv6, about 70 MB, system in RAM, data partition), boot test in an emulator | built, runs on hardware |
| Alpine images for the Pi 2 and 3 (ARMv7) and the Pi 3, 4 and 5 (AArch64), same layout, boot test in an emulator | built, not yet tried on hardware |
| Monitoring: versioned REST API (status, devices, pools, system, whole diagnostics page) with token, cache and rate limit, and `/metrics` for Prometheus ([docs/api.md](docs/api.md)) | built |
| Counter of blocks found by the miner (status page, API, `/metrics`) | built |
| Monitoring: SNMP, MQTT, ntfy | planned |
| Translated web interface (German, English, Spanish, French) | planned |
| Stratum V2 pools through the translator proxy of the reference implementation ([docs/stratum-v2.md](docs/stratum-v2.md)) | built, runs on a Pi 1 with nine sticks against a public V2 pool (hours, thousands of accepted shares) |
| Raspberry Pi Zero (no Ethernet) | later |
| XMRig as an optional second miner | planned |

The design is in [docs/design.md](docs/design.md), the installation in [docs/install.md](docs/install.md), the A/B boot
and system update in [docs/ab-boot.md](docs/ab-boot.md), the monitoring interface in [docs/api.md](docs/api.md), the clean-up
list for BFGMiner in [docs/bfgminer-entstauben.md](docs/bfgminer-entstauben.md), maintenance of the pool list in
[docs/pool-liste.md](docs/pool-liste.md), signing in [docs/signing.md](docs/signing.md) Stratum V2 in
[docs/stratum-v2.md](docs/stratum-v2.md), the automatic Alpine updates in [docs/alpine-updates.md](docs/alpine-updates.md), the logs and the remote syslog in [docs/logs.md](docs/logs.md), the security checks of the pipeline in [docs/security-checks.md](docs/security-checks.md) and development notes in [docs/development.md](docs/development.md).

## Services and data flow

Normal case with a Stratum V1 pool:

```mermaid
flowchart LR
    B["Browser"] -->|"HTTPS, password"| D["minenewpeon<br/>web interface, supervisor, statistics"]
    D -->|"starts and supervises"| M["BFGMiner"]
    D -.->|"JSON API, 127.0.0.1:4028 only"| M
    M -->|"USB"| U["ASIC and FPGA sticks"]
    M -->|"Stratum V1"| P["Pool"]
```

With a Stratum V2 pool (`stratum2+tcp://host:port/KEY`) the daemon starts a translator in front of the miner. BFGMiner and cgminer only speak V1:

```mermaid
flowchart LR
    D["minenewpeon"] -->|"starts"| M["BFGMiner"]
    D -->|"starts"| X["Stratum V2<br/>translator proxy"]
    M -->|"Stratum V1, local only"| X
    X -->|"Stratum V2, encrypted"| P2["Pool with V2"]
    M -->|"Stratum V1, direct"| P1["Pool with V1"]
```

Exchangeable miners: the daemon talks to the miner through a backend interface. BFGMiner is the default,
other miners come as adapters.

```mermaid
flowchart TB
    W["Web interface"] --> L["Daemon logic"]
    L --> I{{"Backend interface"}}
    I --> A1["cgminer API adapter<br/>BFGMiner, cgminer, sgminer"]
    I -.->|"optional, planned"| A2["XMRig adapter"]
    I -.->|"later"| A3["other miners"]
    L --> S["Statistics<br/>ring buffers and SVG graphs"]
    L --> Y["System<br/>temperature, load, reboot"]
```

## Where the miners come from

The image contains one BFGMiner version, built in the pipeline from the project's own fork. A newer miner arrives with the
next system update (A/B boot, see [docs/ab-boot.md](docs/ab-boot.md)); if the new system does not come up, the device returns to
the previous one.

```mermaid
flowchart LR
    U["luke-jr/bfgminer<br/>upstream, state of 2018"] -->|"fork"| F["Franselbaer/bfgminer"]
    F -->|"pipeline: build for amd64, arm64, armhf, Alpine"| R["Release with<br/>packages and SHA256SUMS"]
    R -->|"when the image is built"| I["Raspberry Pi image<br/>with the miner"]
    R -->|"system update"| G["Device: new system<br/>in the second slot"]
    G -->|"does not come up"| Z["automatically back<br/>to the previous system"]
```

## Image layout

Writes are the risk on SD cards, so the system lives in RAM and only a small data partition is written.

```mermaid
flowchart TB
    subgraph Card["SD card"]
        A["Partition 1, slot A (FAT32)<br/>kernel, firmware, overlay: daemon, BFGMiner, system settings; autoboot.txt"]
        B["Partition 2, slot B (FAT32)<br/>the same, for the other system"]
        DATA["Partition 3, data (ext4, commit=600)<br/>configuration, statistics, certificates"]
    end
    RAM["RAM: root file system, logs"] -.-> A
    RAM -.-> B
```

A system update writes a complete boot set into the slot that is not running, starts it once and makes it the normal boot
partition after a health check. The data partition is never touched. If the new system does not come up, the next restart
returns to the previous slot. Only devices with an older single-partition layout still replace the overlay in place (the
previous file stays as `minenewpeon.apkovl.tar.gz.bak`). Details: [docs/ab-boot.md](docs/ab-boot.md).

## Pipeline and releases

Nothing is built locally. CI runs on pull requests (into `dev`: Go checks; into `main`: also the functional test with the real
BFGMiner). Pull requests that touch `image/alpine` also build and boot-test the image. A release tag builds the binaries
and the image and attaches them, including the update package, to the release.

```mermaid
flowchart LR
    F["feature/* or bug/*"] -->|"pull request"| DEV["dev<br/>Go checks"]
    DEV -->|"pull request"| MAIN["main<br/>Go checks and functional test"]
    MAIN -->|"tag vX.Y.Z, SemVer"| REL["Release:<br/>binaries, checksums, Pi image, update package"]
```

`main` and `dev` are protected: changes only by pull request, no force push.

## Development

Nothing is installed or built locally. Everything runs in GitHub Actions (Go checks, functional test in a container with
BFGMiner 5.5.7 from source, mock pool in `tools/mockpool`). A versioned pre-commit hook checks for secrets, private
addresses and syntax (see [docs/development.md](docs/development.md)). The test limits itself to 280 seconds and one CPU core.

## License

GPL-3.0, see [LICENSE](LICENSE). Code and design are a new development after the functional picture of MinePeon;
no MinePeon code is used.
