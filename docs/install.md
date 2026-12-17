# Installation

State: v0.1.x, pre-release. The image (Alpine Linux) runs on a Raspberry Pi 1 with nine USB miners, updates itself there in
both slots and passes the boot test in the pipeline emulator (QEMU). First target is the Raspberry Pi 1. Please report feedback and bugs as an issue in the repository.

> **The Raspberry Pi 1 is supported but needs patience.** It has a single 700 MHz processor and 256 to 512 MB of RAM.
> Booting takes several minutes (mostly loading the drivers), the first sign-in after boot takes a few seconds, and the web
> interface reacts more slowly than on a PC. That is normal: wait a moment, do not click repeatedly, do not pull the power.
> It is sufficient for mining, because the hashrate comes from the USB miners.

## What you need

- A Raspberry Pi with an Ethernet port: Pi 1 (model B/B+), Pi 2, 3, 4 or 5. The Pi Zero models are not supported for now (no Ethernet port, see below)
- SD card or USB stick with at least 4 GB (the image uses about 0.7 GB, larger cards work and leave the rest unused), power supply, network cable (Wi-Fi is not set up in the image)
- USB miners (ASIC or FPGA sticks), preferably on a hub with its own power supply
- A pool account (Bitcoin address or pool login)

## The right image

The [releases](https://github.com/Franselbaer/MineNewPeon/releases) page has the image:

| Image | Devices | State |
|---|---|---|
| `minenewpeon-<version>-alpine-armv6.img.xz` | Raspberry Pi 1 (ARMv6). About 70 MB. | runs on hardware |
| `minenewpeon-<version>-alpine-armv7.img.xz` | Raspberry Pi 2 and Pi 3 (32-bit). | boot-tested in an emulator, not yet tried on hardware |
| `minenewpeon-<version>-alpine-aarch64.img.xz` | Raspberry Pi 3, 4 and 5 (64-bit). Recommended for the Pi 4 and 5. | boot-tested in an emulator, not yet tried on hardware |

The Pi 3 runs both the armv7 and the aarch64 image. If you are unsure, take the one that matches the model in the table; an
image for another model does not boot. Each image brings its own matching BFGMiner, and the software update in the web
interface picks the files for the architecture it runs on.

The earlier images based on Raspberry Pi OS are no longer built; Alpine is the base of all images.

Every image comes with a file `<image>.sha256`. Compare the checksum of the downloaded file before writing:

```
shasum -a 256 <image>.img.xz     # macOS and Linux, compare the result with the content of the .sha256 file
```

Once signing keys are set up (see [signing.md](signing.md)) a signature is attached as well. Until then the checksum only
protects against transfer errors, not against a manipulated download.

## Write to an SD card or USB stick

Write the image with the [Raspberry Pi Imager](https://www.raspberrypi.com/software/) (free, for macOS, Windows and Linux).
It writes to SD cards and to USB sticks or drives.

1. Install and start the Raspberry Pi Imager.
2. Under device and operating system choose "Use custom" at the very bottom and select the downloaded `.img.xz` file
   (do not unpack it first, the Imager does that).
3. Choose the target drive, write, and wait until the Imager reports that it is finished. All data on the target drive is lost,
   so check that it is the right drive.

Only newer models (Pi 4 and 5) boot from a USB stick without further steps; on older models the SD card is the normal way.
The image is built to spare SD cards (see [design.md](design.md)).

The Imager's customisations (Wi-Fi, user, SSH) are not meant for this image.

## First start

**Requirement: network cable with DHCP.** On first boot the Pi must get an IP address by DHCP through the Ethernet port
(a normal router, no fixed network needed). The HTTPS certificate is made from the device name, the name received by DHCP
and the IP addresses of the device. Without an address these names are missing from the certificate and the interface is
not cleanly reachable. If the Pi later gets a new address or name, it renews the certificate itself.

The order is fixed:

1. Boot with cable and DHCP, the certificate is created.
2. Sign in on the web interface and set the password. As long as the default password applies, everything else is locked.
3. Only after the password change do the other parts open. That includes the interface itself and the miner operation;
   SSH and Wi-Fi are planned to switch on only afterwards (not built yet). No SSH runs before the password change.

Steps:

1. Insert the SD card, connect the network cable and the miner sticks, connect the power.
2. The first start takes several minutes on the Pi 1 (see the note at the top). The service `minenewpeon` starts automatically and then starts the miner.
   The start waits up to 45 seconds for the clock, because the Pi has no battery-backed clock.
3. Look up the IP address of the device in the router (or use the name `minenewpeon` handed out by DHCP if the router
   resolves it) and open `https://<IP address>` in a browser. The name `minenewpeon.local` does not work in the Alpine image yet
   (the mDNS service is missing, it is planned).
4. The browser warns about the certificate. The device creates its own self-signed certificate, so the warning is normal.
   Confirm under "Advanced" ("Proceed anyway"). The page **Https** shows the fingerprint of the certificate; if you want to be
   sure, compare it with the one shown in the browser warning.
5. First setup: one page asks for the password and the time zone (default `Europe/Berlin`). Click "Save and sign in".
   If you set a password file (below) the setup page is skipped.

### Set an initial password

You can set the password on the card before the first start:

1. After writing with the Imager, remove the card (or stick) and insert it again. The computer shows a drive named `ALPINE`.
2. Create a text file `minenewpeon-password` there (without extension). It contains only the password on one line,
   8 to 200 characters, without control characters.
3. Eject the drive, put the card in the Pi and start.

On the first start the daemon takes over the password and deletes the file. The password is never written to the log.
Sign-in only uses the password; any name works as user name, for example `admin`. You can change it later under Settings.

### Without a password file: default password

If the file is missing or the password is unusable (too short, too long, control characters), the default password
**`minenewpeon`** applies (any user name, for example `admin`). Because it is public in this guide, it is only a starting aid:

- As long as it applies, the interface is locked. After signing in you land on the page **Settings** with a red notice,
  all other pages redirect there and the interfaces answer with 403.
- Only after a new password is set (at least 8 characters, not `minenewpeon` again) is the interface released.
  Then sign in again with the new password.
- The configuration (pools, paths) is not delivered until then either.
- Whoever sets a password first on the network takes over the device. So do the first start only in your own, trusted
  network and change the password at once.
- Until then the device should only be on your own network. A Pi with the default password must not be reachable from the internet.

It is better to use the password file, then the default password never applies.

## Set up

1. **Pools:** page "Pools". The order of the rows is the priority: the miner uses the first active pool that works and falls
   back to the next ones. Use the arrows to change the order and the checkbox to switch a pool on or off. Suggestions for
   small miners are marked *solo* (one block wins everything, rare, but all of it) or *shared* (many small shares, regular).
   The explanations are in the tooltips of the (i) symbols. The user name is usually your own Bitcoin address, often with a
   suffix `.name` for the miner; the password is usually `x`. For a Stratum V2 pool use `stratum2+tcp://host:port/KEY` with the
   public key of the pool (see [stratum-v2.md](stratum-v2.md)).
2. **Settings:** time zone, expected devices and hashrate for warnings, **change password**, **Remote syslog** (copy the logs to a
   syslog host in your network, see [logs.md](logs.md)), and **Software update** (see below).
3. **Diagnostics:** kernel messages, detected USB devices and serial ports, drivers, udev, uptime, load and CPU temperature,
   memory (including RAM held by tmpfs), the largest processes, the usage of every file system (size, used, free, inodes,
   read-only or writable; the RAM-backed root file system and the data partition `MNPDATA` are listed separately), the last
   100 lines of every log (daemon, miner, Stratum V2 proxy, system and kernel; lines with a password, secret or token are removed)
   and the state of the remote syslog, with a button to copy everything. A button tests the connection from the device to every configured
   pool (name lookup and TCP connection per address). This helps with problems with USB miners or pools without console access.
4. **Status:** graphs (hour to year), four tiles (hashrate, temperature and load, best share, uptime), detected devices, pools,
   the number of blocks found and buttons to restart the miner or the device.
5. **Api:** optional. Turn the monitoring interface (`/api/v1`) and `/metrics` on, create tokens, download the certificate for
   scripts and monitoring tools. Both are off until you switch them on. See [api.md](api.md).
6. **Https:** the fingerprint, expiry and names of the certificate (to compare with the browser warning).

## Try without the image

The binary `minenewpeon` exists for Linux on amd64, arm64 and arm. It needs an installed BFGMiner:

```
./minenewpeon -config config.json
```

The example configuration is in `image/alpine/overlay/etc/minenewpeon/config.json`. Without USB devices BFGMiner reports no
devices, the interface still runs. On a Mac with Parallels this works in a Debian arm64 VM; the Pi image itself does not
start there because it needs the Pi firmware to boot.

## Known limits

- The system runs in RAM (Alpine, "diskless"); only the data partition `MNPDATA` is written (configuration, password,
  certificate, history). Updates of the whole system (daemon, BFGMiner, kernel, firmware, Alpine base) come through the web
  interface (below), not through `apk upgrade`. There is no separate page to install other miner versions: the miner comes with
  the system image.
- The miner only starts when at least one pool is active. After a crash the daemon waits at least 10 seconds before restarting.
- The interface loads noticeably slower on the Pi 1 than on a PC (700 MHz processor, HTTPS). The password check is cached,
  graphs load once a minute and only while the tab is visible.
- CPU mining is part of BFGMiner but the daemon never switches it on (constant load too high for the devices).
- Stratum V2 pools work through a translator proxy that ships with the image (address form `stratum2+tcp://host:port/KEY`, see [stratum-v2.md](stratum-v2.md)). It runs on a Pi 1 with nine sticks against a public V2 pool.
- No Wi-Fi and no SSH in the image. Planned: SSH switches on after the password change in the web interface and uses that
  password; Wi-Fi setup follows.
- The Pi Zero is missing for now: the first-start flow (Ethernet with DHCP) does not fit it, as it has no Ethernet port.
  This will be looked at separately.
- The remote syslog (Settings) is not encrypted: the lines contain the pool addresses and the pool user name. Use it in a network you trust.
- Releases are not signed yet.

## Update without losing data

The device updates itself from the web interface (**Settings**, section **Software update**). Password, pools and settings are
kept, because the data partition is never touched. The page checks for new versions only when you open it (one request to
GitHub); there is no background polling. It offers the newest version and the last three releases, so you can also go back.
There is no install from a file: a miner without internet is of little use.

How it works on an image since v0.1.13 (A/B boot, details in [ab-boot.md](ab-boot.md)): the new system is written into the
second boot slot while the running one stays untouched, and the device starts it once. About 80 seconds after the start the
new system has checked itself and makes itself the normal boot partition. If it does not come up, restart the device (or pull the
power once): it returns to the previous system by itself.

What you see:

1. A progress bar while the new system is written (several minutes on a Pi 1; do not unplug the device).
2. At 100 % the bar goes away and the page shows "Rebooting". A clock starts when the device stops answering. On a Pi 1 the
   device is back after about four to five minutes. The page continues by itself when the device answers again with a smaller
   uptime than before; that is the proof of the restart. If the device is not back after about six minutes, the page says so;
   pull the power once, then the previous system starts.
3. After the restart the page reloads. The browser may ask again to accept the certificate, because the new system can issue a
   new one. Under Settings the section shows the running slot and "Last switch: ... worked" (or "did not work").

An update is refused while a trial boot is still running (about the first 80 seconds after a start).

Devices with an older single-partition layout (images before v0.1.13) replace only the file `minenewpeon.apkovl.tar.gz` on the boot
partition: download, check SHA-256, check the content, write the new file under a temporary name, save the old one as
`minenewpeon.apkovl.tar.gz.bak`, rename, reboot. If such a device does not boot properly after an update, put the SD card into a
PC and rename the `.bak` file back. Such a device cannot get a new kernel or Alpine base this way; it needs a new image once.

Some releases cannot be installed as an update, because the base system (the partition layout) changed. The page then says "a
new version needs a new image" instead of offering an update, and links to the backup download and to this guide. The running
system keeps working. Releases can also list breaking changes; you have to tick a box that you read them before the update starts.

The checksum list comes from the same release as the files, so it protects against transfer errors, not yet against a
manipulated release. The signature comes later (see [signing.md](signing.md)).

## Keep your settings across a new image (backup)

Writing a new image replaces the whole card, including the data partition with your settings. Back them up first:

1. **Settings**, section **Backup and restore**, **Download backup**. The file `minenewpeon-backup-<date>.json` holds the pools
   with their logins, time zone, expected values, miner arguments and the password (as a hash). **Keep it private.** It does
   not hold the history graphs or the certificate.
2. Write the new image.
3. Restore in one of two ways:
   - Before the first start, copy the file to the boot partition (the drive `ALPINE`) as `minenewpeon-backup.json`, next to
     where `minenewpeon-password` would go. On the first start the settings are taken over and the file is deleted. The
     password of the backup applies; a `minenewpeon-password` file is not needed then.
   - Or open the first setup page and use **Restore from a backup instead**. Then sign in with the password of the old system.

Miner arguments (for example a device selection) are restored only from the file on the boot partition, never from an
upload in the web interface, because they are passed to the miner unchanged. A backup of a newer MineNewPeon version is
refused by an older one; update it first. Because the certificate is not part of
the backup, the browser asks you to accept the new certificate again after a new image.
