# A/B boot

State: **layout in the images, switching still to be written and tested**. Since v0.1.13 the images have the A/B layout
(slot A running, slot B reserved, `autoboot.txt` in place). The update flow that writes slot B and boots it once
(`tryboot`) comes in a later release and needs no new image. This page records what the Raspberry Pi firmware offers, the
layout, the planned flow and what has to be tested on hardware. The Diagnostics page reports the relevant facts of a device
(section "A/B boot").

## Why

The software update replaces only the overlay (`minenewpeon.apkovl.tar.gz`) on the boot partition. Everything below it
(kernel, firmware, Alpine base, `musl`) changes only with a new image, which today means writing the SD card again and
starting from scratch. A/B boot makes a full system update possible on the device: the new system is written into the
inactive slot and tried once. If it does not come up, the next power cycle returns to the old slot, as with `pfSense`.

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
| 2 | FAT32 `MNPSLOTB`: **slot B**, reserved and empty. A later update writes the new system here | 256 MiB |
| 3 | ext4 `MNPDATA` (configuration, history, certificates, miner versions), shared by both slots | 128 MiB |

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

- Alpine base per slot: about 75 MiB (armv6, armv7) and 95 MiB (aarch64) extracted; the build refuses a boot set that leaves
  less than 64 MiB free in the slot.
- Update packages (overlay): about 10 MiB each, and the daemon keeps the last three versions, so 30 to 40 MiB.
- Together 115 to 135 MiB per slot today. A slot of 256 MiB leaves about twice that for the growth of kernel and firmware
  over several Alpine releases.
- The data partition holds the configuration, history, certificates and miner versions and uses under 1 MiB today, so
  128 MiB are plenty.
- The image is about 645 MiB (256 + 256 + 128 + 1 + 4). A card of **4 GB** is therefore enough; 8 GB are not needed. The rest
  of the card stays unused, which also helps the wear levelling of the card.

## Update flow (target)

1. Download the slot package (all files of a boot partition, signed once keys exist) and check it.
2. Mount the inactive slot read-write, write the new files, `sync`, mount read-only again.
3. Write `autoboot.txt` with the old slot as `[all]` and the new slot as `[tryboot]`, `reboot '0 tryboot'`.
4. After the boot the daemon checks `tryboot` and `partition`. When the system is healthy (daemon up, miner running, web
   interface reachable), it commits by swapping the partitions in `autoboot.txt`. Otherwise it does nothing and the next
   reboot returns to the old slot.
5. The Settings page shows which slot is active, whether a trial is running and the result of the last switch.

## Open points (to be tested on hardware)

- Models Pi 1 to 3 start from `bootcode.bin` in the first partition. That is where it is now (slot A is partition 1). Whether
  `bootcode.bin` honours `autoboot.txt` there, and whether the Pi 1 starts normally with it, shows at the first boot of
  v0.1.13: the Diagnostics page then lists `autoboot.txt` and the partitions. On the Pi 4 and 5 the EEPROM bootloader reads
  `autoboot.txt` itself.
- How slot B finds its own files. Alpine 3.24's initramfs has no `alpine_dev` option (checked in the 3.24.4 `init`). It looks
  at all block devices for an overlay (`*.apkovl.tar.gz` in the root) and takes the first one. It can be forced with the
  kernel option `apkovl=<device>:<fstype>:<path>` in the slot's own `cmdline.txt` (a `LABEL=` device may work with
  busybox `mount`; to be tried). The modloop (kernel modules) is chosen by the kernel version, so it needs no option.
- The daemon assumes the boot partition at `/media/mmcblk0p1`. With slot B running, the mount point differs (the daemon
  can tell the slot from a marker file or `/proc/cmdline`), and the inactive slot has to be mounted for writing during an
  update.
- The slot package is a full boot set (about 85 MB), not only the overlay.
- The Pi 4 rev 1.0/1.1 EEPROM write-protection hint applies.

## What exists today

- Diagnostics, section "A/B boot (tryboot, partition layout)": model, the bootloader properties `partition` and `tryboot`,
  the partitions of the boot medium with size and file system, the content of `autoboot.txt` and a verdict. On a current
  single-partition image the verdict says that there is no A/B boot.
