# A/B boot

State: **working on a Raspberry Pi 1 Model B**, in both directions. Layout in the images since v0.1.13, slot update since
v0.1.14. The first slot switch (slot 1 to 2) ran on hardware on 2026-12-14, the way back (slot 2 to 1, v0.1.18 to v0.1.20) on
2026-12-15; both committed after about 80 s. Three more updates ran the same way (the update to v0.1.26 on 2026-12-16, v0.1.26 to v0.1.27 and
v0.1.27 to v0.1.28 on 2026-12-17, each committed after about 80 s). This page records what the Raspberry Pi firmware offers, the layout, the update
flow, what was tested on hardware and what is still open. The Diagnostics page reports the relevant facts of a device (section
"A/B boot").

## Why

Before v0.1.14 the software update replaced only the overlay (`minenewpeon.apkovl.tar.gz`) on the boot partition. Everything
below it (kernel, firmware, Alpine base, `musl`) changed only with a new image, which meant writing the SD card again and
starting from scratch. A/B boot makes a full system update possible on the device: the new system is written into the
inactive slot and tried once. If it does not come up, the next power cycle returns to the old slot, as with `pfSense`. It also
carries the miner: there is no separate miner installer, the current BFGMiner always arrives with the system.

## What the firmware offers

From the Raspberry Pi documentation (`autoboot.txt`, EEPROM boot flow):

- `autoboot.txt` lives in the first boot partition and selects the boot partition:

  ```
  [all]
  tryboot_a_b=1
  boot_partition=2
  [tryboot]
  boot_partition=3
  ```

- `reboot '0 tryboot'` sets a one-shot flag. The bootloader clears it before starting the firmware and boots the partition of
  the `[tryboot]` section. If that system crashes or is reset, the next boot uses `boot_partition` of `[all]` again.
- To commit an update after a successful trial boot, the system rewrites `autoboot.txt` and swaps the two partition numbers.
- The running system reads `/proc/device-tree/chosen/bootloader/tryboot` and `.../partition` (32-bit big-endian integers) to
  see whether this is a trial boot and which partition it came from.
- The documentation states that all Raspberry Pi models support `tryboot`. On a Pi 4 model B revision 1.0 and 1.1 the EEPROM
  must not be write-protected.
- A bootable partition is a FAT partition with `start.elf` (on the Pi 5 `config.txt`). The kernel command line comes from
  each slot's own `cmdline.txt`.

## Layout of the images (since v0.1.13)

MBR with three primary partitions (the diskless system needs no root partition):

| Partition | Content | Size |
|---|---|---|
| 1 | FAT32 `ALPINE`: **slot A**, the running system (Alpine boot files, `minenewpeon.apkovl.tar.gz`, `cmdline.txt`) plus `autoboot.txt` | 256 MiB |
| 2 | FAT32 `MNPSLOTB`: **slot B**, empty in a new image. The update writes the new system into whichever slot is not running | 256 MiB |
| 3 | ext4 `MNPDATA` (configuration, history, certificates), shared by both slots | 128 MiB |

`autoboot.txt` in partition 1:

```
[all]
tryboot_a_b=1
boot_partition=1
[tryboot]
boot_partition=2
```

Slot A is partition 1 on purpose (and not a small separate partition for `autoboot.txt`, as first planned): `bootcode.bin`
(Pi 1 to 3) and `autoboot.txt` live in the first partition anyway, and if a firmware ignores `autoboot.txt`, the Pi still
boots slot A like a single-partition image. With the current layout a normal boot works exactly as before; slot B is only
used after `reboot '0 tryboot'`.

The image build checks the result (partition table, labels, `autoboot.txt`, boot files), because QEMU cannot boot the Pi
firmware.

Sizes, calculated from the Alpine archives (3.24.4: about 75 MiB extracted for armhf) and the release assets:

- Alpine base per slot: about 75 MiB (armv6, armv7) and 95 MiB (aarch64) extracted, plus the overlay of about 10 MiB; a Pi 1
  slot uses 84 MiB (measured). The build refuses a boot set that leaves less than 64 MiB free in the slot.
- A slot of 256 MiB leaves about twice that for the growth of kernel and firmware over several Alpine releases.
- The data partition holds the configuration, history, certificates and uses under 1 MiB today, so
  128 MiB are plenty.
- The image is about 645 MiB (256 + 256 + 128 + 1 + 4). A card of **4 GB** is therefore enough; 8 GB are not needed. The rest
  of the card stays unused, which also helps the wear levelling of the card.

## Update flow (since v0.1.14)

The release carries, next to the overlay, a boot set per architecture: `minenewpeon-<tag>-alpine-<arch>.slot.tar.gz`
(all files of a boot partition without `autoboot.txt` and the base marker). It is listed in the same checksum file
(`SHA256SUMS-alpine-<arch>`) that is signed. A device with a working A/B layout does this when you install a version:

1. Read the booted partition and the trial flag from the firmware (`/proc/device-tree/chosen/bootloader`). Refuse while a
   trial boot is running.
2. Stream the boot set from the release into the slot that is not running. Nothing is kept in memory or on the data
   partition. The slot is cleared first; on partition 1 `autoboot.txt` and `bootcode.bin` always stay in place. Every file is
   written under a temporary name, synced and renamed. Only regular files below the slot directory are accepted.
3. The overlay is stored as `minenewpeon.ovl.tar.gz` (not `*.apkovl.tar.gz`), and the slot's `cmdline.txt` gets
   `apkovl=/dev/<disk><n>:vfat:minenewpeon.ovl.tar.gz` and `alpine_repo=/media/<disk><n>/apks`. So each slot loads its own
   overlay and packages, and the first slot (written with the image, without these options) never finds the overlay of the
   other one. The base marker is copied from the running slot.
4. Check the SHA-256 of the whole stream against the signed checksum list. Only then continue; a boot set with a wrong
   checksum never becomes bootable because `autoboot.txt` is still unchanged.
5. Write `autoboot.txt` (slot 1) with the running slot as `[all]` and the new slot as `[tryboot]`, write the state file
   `ab-state.json` on the data partition, `sync`, and restart with the reboot argument `0 tryboot` (the `reboot` system call
   with `LINUX_REBOOT_CMD_RESTART2`; BusyBox `reboot` cannot pass it). The firmware clears the flag and boots the new slot once.
6. The new system finds `tryboot` set and the state file in phase `trial`. After 60 s it checks every 10 s whether the miner
   answers (or no pool is configured); after three good checks in a row it swaps the slots in `autoboot.txt` (commit) and
   records `committed`.
7. If it does not become healthy within 5 minutes, it restarts normally (the old slot). If it hangs or crashes, a power cycle
   returns to the old slot, because the trial flag is gone. The old system then records `failed` in the state file; the
   Settings page shows the last switch.

Releases without a boot set, and devices without a working A/B layout, keep using the in-place overlay replacement. That is
also how a device on v0.1.13 gets the first release with this flow (v0.1.13 does not know boot sets).

## Tested on hardware

- Pi 1 Model B Rev 1 (bootcode.bin): boots normally with `autoboot.txt`; `reboot '0 tryboot'` from the daemon boots partition 2 once
  (firmware properties `partition=2`, `tryboot=1`); slot 2 loads its own overlay through `apkovl=/dev/mmcblk0p2:vfat:...`; the
  daemon commits after the health check and `autoboot.txt` then has `[all] boot_partition=2`.
- Slot 2 to slot 1 (v0.1.18 to v0.1.20, 2026-12-15): booted from partition 1, only `/media/mmcblk0p1` mounted (`mnp-bootmedia`),
  the commit followed after 80 s (`slot: slot 1 is now the normal boot partition`), `autoboot.txt` then had `[all] boot_partition=1`.
  The firmware files in partition 1 (`autoboot.txt`, `bootcode.bin`) stayed in place while the slot was rewritten.
- The firmware keeps reporting `tryboot=1` until the next restart, also after the commit. Until v0.1.19 the daemon took that as a
  running trial and refused the next update ("a trial boot is running or A/B boot is not ready: restart the device first").
  Since v0.1.20 a trial counts as over when `autoboot.txt` names the running slot as the normal boot partition.
- Download and writing of the boot set (about 81 MB) takes several minutes on the Pi 1 (the Settings page shows the progress since
  v0.1.16); the restart after the write takes another four to five minutes.
- The initramfs does not leave partition 2 mounted when slot 2 runs; since v0.1.16 the daemon mounts the running slot read-only
  itself (`slot.BootDir`). The Diagnostics page reads `autoboot.txt` from partition 1 through a short read-only mount when slot 2
  runs (since v0.1.19), so it no longer reports it as missing.
- Updates since then (Pi 1 with nine sticks): the update to v0.1.26 (2026-12-16), v0.1.26 to v0.1.27 (slot 1) and v0.1.27 to v0.1.28
  (slot 2) on 2026-12-17. In all of them the trial boot was committed after about 80 s (`slot: slot N is now the normal boot partition`).
- Not yet tried: a trial boot that does not become healthy (the rollback). That test needs a deliberately broken release.

## Open points (to be tested on hardware)

- Models Pi 1 to 3 start from `bootcode.bin` in the first partition. That is where it is (slot A is partition 1), and the
  Pi 1 switches slots with `reboot '0 tryboot'`. Pi 2 and 3 have not been tried yet; on the Pi 4 and 5 the EEPROM bootloader
  reads `autoboot.txt` itself.
- Alpine 3.24's initramfs (checked in the 3.24.4 `init`): `apkovl=<device>:<fstype>:<path>` mounts the device under
  `/media/<name>` and takes the overlay from there. The device has to be given as `/dev/<name>` (the `init` mounts it as
  written). `alpine_repo=` replaces the search for `.boot_repository` and sets the package repository explicitly. Works on the
  Pi 1 in both slots.
- The slot that was written by an update boots with explicit options; the first slot (from the image) does not. If both slots
  hold packages of different Alpine versions, the first slot may see the packages of the other one when it searches for
  repositories. It does not matter while both run the same Alpine version; to be watched at the first base change. Alpine 3.25.1 is that change; the QEMU boot test passes on it (pull request "Alpine Linux 3.25.1"),
  the `init` of its initramfs has not been compared and the real hardware has not been tried.
- **Module image (modloop) of the running slot.** Found on hardware (v0.1.16 update from slot B to slot A failed with
  "Resource busy"): the initramfs leaves the first partition mounted whichever slot was started, and Alpine's `modloop` service
  takes the module image from the first mounted partition that has one. Slot B therefore ran with the modules of slot A, the
  file was open as a loop device, and clearing slot A left an open deleted file that made the read-only remount fail. Worse,
  a rollback into slot B after an update of slot A would have loaded the modules of the new system. The overlay now has the
  service `mnp-bootmedia` (sysinit, before `modloop`): it reads the slot from `apkovl=` on the command line, unmounts the other
  slot's partition and mounts its own at `/media/<disk><n>`. Then each slot uses its own module image and packages, and the
  other slot is never mounted when the daemon writes it. Since v0.1.17; verified on hardware in slot 2 (v0.1.18) and slot 1
  (v0.1.20). A device that runs an older overlay needs a new image once.
- The daemon finds the running slot from the firmware property `partition` and the mount point of that partition
  (`/media/mmcblk0p<n>`). The slot mounted by the initramfs for the second slot is read-write; the daemon remounts it
  read-only at start.
- No hardware watchdog is used yet: a system that hangs without crashing needs a power cycle to return to the old slot.
- The Pi 4 rev 1.0/1.1 EEPROM write-protection hint applies.

## What exists today

- Diagnostics, section "A/B boot (tryboot, partition layout)": model, the bootloader properties `partition` and `tryboot`,
  the partitions of the boot medium with size and file system, the content of `autoboot.txt` and a verdict. On an older
  single-partition image the verdict says that there is no A/B boot. The same text is part of `GET /api/v1/diag`.
- Settings, section Software update: the running slot, whether this is a trial boot, the result of the last switch, the progress
  of the write and the reboot display.
