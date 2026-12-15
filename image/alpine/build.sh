#!/bin/bash
# Builds a Raspberry Pi image on Alpine Linux (diskless mode): boot partition with Alpine and overlay, data partition.
# Usage: image/alpine/build.sh <armv6|armv7|aarch64> <output.img> <daemon binary> <BFGMiner package.tar.gz> <BFGMiner version> [<directory of the Stratum V2 proxy>]
# The proxy directory holds translator_sv2 and its licence files (see the job sv2-proxy in .github/workflows/image-alpine.yml).
# Needs root (sudo), losetup, mkfs.vfat, mkfs.ext4, docker (with QEMU when the runner cannot run the architecture natively).
set -euo pipefail
ARCH=$1; OUT=$2; DAEMON=$3; BFGPKG=$4; BFGVER=$5; SV2DIR=${6:-}
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/versions.env"
# Alpine names the Pi 1 archive "armhf"; the container platform and the checksum differ per architecture
case "$ARCH" in
  armv6)   ALPINE_ARCH=armhf;   PLATFORM=linux/arm/v6; RPI_SHA256=$ALPINE_RPI_SHA256_ARMV6;;
  armv7)   ALPINE_ARCH=armv7;   PLATFORM=linux/arm/v7; RPI_SHA256=$ALPINE_RPI_SHA256_ARMV7;;
  aarch64) ALPINE_ARCH=aarch64; PLATFORM=linux/arm64;  RPI_SHA256=$ALPINE_RPI_SHA256_AARCH64;;
  *) echo "ERROR: unknown architecture '$ARCH' (armv6, armv7 or aarch64)" >&2; exit 2;;
esac
ALPINE_BRANCH=v${ALPINE_VER%.*}
# Optional cache (Actions cache): Alpine archive and runtime libraries
CACHE=${CACHE_DIR:-}; [ -z "$CACHE" ] || mkdir -p "$CACHE"
W=$(mktemp -d); trap 'sudo umount "$W/p1" 2>/dev/null || true; sudo umount "$W/p2" 2>/dev/null || true; [ -n "${LOOP:-}" ] && sudo losetup -d "$LOOP" || true' EXIT

# 1. Download the Alpine Rpi archive (or take it from the cache) and check it against the checksum fixed in the repository
base=https://dl-cdn.alpinelinux.org/alpine/$ALPINE_BRANCH/releases/$ALPINE_ARCH
if [ -n "$CACHE" ] && [ -f "$CACHE/alpine-rpi-$ALPINE_VER-$ARCH.tar.gz" ]; then
  cp "$CACHE/alpine-rpi-$ALPINE_VER-$ARCH.tar.gz" "$W/alpine.tar.gz"
else
  curl -fsSL -o "$W/alpine.tar.gz" "$base/alpine-rpi-$ALPINE_VER-$ALPINE_ARCH.tar.gz"
fi
echo "$RPI_SHA256  $W/alpine.tar.gz" | sha256sum -c -
[ -z "$CACHE" ] || cp "$W/alpine.tar.gz" "$CACHE/alpine-rpi-$ALPINE_VER-$ARCH.tar.gz"
mkdir "$W/boot" && tar -xzf "$W/alpine.tar.gz" -C "$W/boot"

# 2. Fetch the runtime libraries of BFGMiner from Alpine ($ARCH), without musl and busybox
deps=$(tr ' ' '\n' < <(tar -xzOf "$BFGPKG" opt/bfgminer/RUNTIME-DEPS.apk) | grep . | tr '\n' ' ')
# Device manager: BFGMiner finds serial USB miners through libudev (property ID_SERIAL), which needs the udev service
deps="$deps eudev udev-init-scripts udev-init-scripts-openrc"
mkdir "$W/ov"
if [ -n "$CACHE" ] && [ -f "$CACHE/deps-$(echo "r3 $ARCH $deps" | sha256sum | cut -c1-12).tar" ]; then
  # Device nodes in the cached archive cannot be created without root and are not needed (devtmpfs provides them).
  tar -xf "$CACHE/deps-$(echo "r3 $ARCH $deps" | sha256sum | cut -c1-12).tar" -C "$W/ov" --exclude=./dev
else
docker run --rm --platform $PLATFORM -v "$W/ov:/out" "$ALPINE_IMAGE" sh -c "
  apk add --no-cache --root /r --initdb --no-scripts --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories $deps >/dev/null &&
  tar -C /r --exclude=./etc --exclude=./var --exclude=./lib/apk --exclude='./lib/ld-musl*' --exclude='./lib/libc.musl*' \
      --exclude=./bin --exclude=./sbin --exclude=./usr/bin --exclude=./usr/sbin --exclude=./usr/share -cf - . | tar -C /out -xf - &&
  cd /r && tar -cf - sbin/udevd sbin/udevadm bin/udevadm etc/udev etc/conf.d/udev* etc/init.d/udev* lib/udev | tar -C /out -xf -"
sudo chown -R "$(id -u):$(id -g)" "$W/ov"
[ -z "$CACHE" ] || tar -C "$W/ov" -cf "$CACHE/deps-$(echo "r3 $ARCH $deps" | sha256sum | cut -c1-12).tar" .
fi

[ -x "$W/ov/sbin/udevd" ] && [ -x "$W/ov/bin/udevadm" ] && [ -e "$W/ov/sbin/udevadm" ] && [ -e "$W/ov/etc/init.d/udev-trigger" ] || { echo "ERROR: udev missing in the overlay"; exit 1; }
# Kernel modules for USB serial miners must exist in the kernel of the image (modloop)
cfg=$(ls "$W"/boot/boot/config-*-rpi) || { echo "ERROR: no kernel configuration in the archive"; exit 1; }
for o in USB_SERIAL_CP210X USB_SERIAL_FTDI_SIO USB_SERIAL_CH341 USB_ACM; do
  grep -Eq "^CONFIG_$o=[ym]" "$cfg" || { echo "ERROR: kernel without CONFIG_$o"; exit 1; }
done

# 3. Assemble the overlay
cp -a "$HERE/overlay/." "$W/ov/"
date +%s > "$W/ov/etc/minenewpeon/build-epoch"   # init script: a clock before this is not set yet (see start_pre)
install -D -m 755 "$DAEMON" "$W/ov/usr/local/bin/minenewpeon"
d="$W/ov/opt/minenewpeon/miners/bfgminer/$BFGVER"; mkdir -p "$d"
tar -xzf "$BFGPKG" -C "$d" --strip-components=2 opt/bfgminer/bin opt/bfgminer/lib
ln -sfn "$BFGVER" "$W/ov/opt/minenewpeon/miners/bfgminer/current"
if [ -n "$SV2DIR" ]; then
  # Stratum V2 translator proxy (MIT OR Apache-2.0): the daemon starts it only while a Stratum V2 pool is active
  [ -x "$SV2DIR/translator_sv2" ] || { echo "ERROR: no executable translator_sv2 in $SV2DIR"; exit 1; }
  install -D -m 755 "$SV2DIR/translator_sv2" "$W/ov/opt/minenewpeon/sv2/translator_sv2"
  for f in LICENSE-MIT LICENSE-APACHE THIRD-PARTY-LICENSES.txt; do
    [ -f "$SV2DIR/$f" ] || { echo "ERROR: $f missing in $SV2DIR"; exit 1; }
    install -D -m 644 "$SV2DIR/$f" "$W/ov/opt/minenewpeon/sv2/$f"
  done
fi
rl() { mkdir -p "$W/ov/etc/runlevels/$1"; shift_=$1; shift; for s in "$@"; do ln -sfn /etc/init.d/$s "$W/ov/etc/runlevels/$shift_/$s"; done; }
rl sysinit devfs dmesg udev udev-trigger udev-settle cgroups mnp-bootmedia modloop
rl boot modules sysctl hostname bootmisc swclock syslog localmount
rl default networking ntpd udev-postmount minenewpeon
rl shutdown mount-ro killprocs savecache
[ -x "$W/ov/etc/init.d/mnp-bootmedia" ] && [ -L "$W/ov/etc/runlevels/sysinit/mnp-bootmedia" ] || { echo "ERROR: boot media service missing in the overlay"; exit 1; }
(cd "$W/ov" && sudo tar --owner=0 --group=0 -czf "$W/boot/minenewpeon.apkovl.tar.gz" .)

# Base marker: generation of the system underneath the daemon. Updates never replace this file; the
# daemon refuses update packages that need a higher generation (see docs/design.md).
base=$(sed -n 's/.*"base": *\([0-9][0-9]*\).*/\1/p' "$(dirname "$0")/release-info.json" | head -1)
[ -n "$base" ] || { echo "ERROR: no base generation in release-info.json"; exit 1; }
echo "$base" > "$W/boot/minenewpeon-base"

[ -z "${APKOVL_OUT:-}" ] || cp "$W/boot/minenewpeon.apkovl.tar.gz" "$APKOVL_OUT"

# 4. Image for A/B boot (Raspberry Pi tryboot, see docs/ab-boot.md). Three primary partitions:
#    1  FAT32 "ALPINE"    slot A: Alpine boot files, overlay, autoboot.txt (runs the system today)
#    2  FAT32 "MNPSLOTB"  slot B: reserved and empty, a later update writes the new system here
#    3  ext4  "MNPDATA"   data (shared by both slots)
# Slot A is partition 1 on purpose: if a firmware ignores autoboot.txt, it still boots slot A.
slot_mb=256; data_mb=128
need_mb=$(du -sm "$W/boot" | cut -f1)
[ "$need_mb" -le $(( slot_mb - 64 )) ] || { echo "ERROR: boot files need $need_mb MiB, a slot of $slot_mb MiB leaves too little room"; exit 1; }
# Boot set for the A/B update (all files of a boot partition except autoboot.txt and the base marker, which stay
# with the device). The daemon writes it into the second slot and adds the boot options of that slot.
if [ -n "${SLOT_OUT:-}" ]; then
  tar --owner=0 --group=0 -czf "$SLOT_OUT" -C "$W/boot" --exclude=./minenewpeon-base --exclude=./autoboot.txt .
  tar -tzf "$SLOT_OUT" > "$W/slot.list"
  for f in ./cmdline.txt ./config.txt ./minenewpeon.apkovl.tar.gz ./start.elf; do
    grep -qx "$f" "$W/slot.list" || { echo "ERROR: boot set without $f"; exit 1; }
  done
  grep -q '^\./boot/vmlinuz-' "$W/slot.list" && grep -q '^\./boot/initramfs-' "$W/slot.list" || { echo "ERROR: boot set without kernel or initramfs"; exit 1; }
  ! grep -q 'minenewpeon-base\|autoboot.txt' "$W/slot.list" || { echo "ERROR: boot set holds device files"; exit 1; }
  [ "$(stat -c %s "$SLOT_OUT")" -lt $(( 190 * 1024 * 1024 )) ] || { echo "ERROR: boot set larger than the daemon accepts"; exit 1; }
fi
printf '[all]\ntryboot_a_b=1\nboot_partition=1\n[tryboot]\nboot_partition=2\n' > "$W/boot/autoboot.txt"
truncate -s $(( (1 + slot_mb + slot_mb + data_mb + 4) * 1024 * 1024 )) "$OUT"
printf 'label: dos\n1M,%sM,c\n,%sM,c\n,,L\n' "$slot_mb" "$slot_mb" | sfdisk "$OUT" >/dev/null
LOOP=$(sudo losetup --find --show --partscan "$OUT")
sudo mkfs.vfat -F 32 -n ALPINE "${LOOP}p1" >/dev/null
sudo mkfs.vfat -F 32 -n MNPSLOTB "${LOOP}p2" >/dev/null
sudo mkfs.ext4 -q -L MNPDATA "${LOOP}p3"
mkdir "$W/p1" "$W/p2"; sudo mount "${LOOP}p1" "$W/p1"
sudo cp -r "$W/boot/." "$W/p1/"
sync
# Check the result: partition table, labels, boot files and autoboot.txt (QEMU cannot boot the Pi firmware, so this is the test of the layout)
[ "$(sudo sfdisk -d "$OUT" | grep -c 'type=c')" = 2 ] && sudo sfdisk -d "$OUT" | grep -q 'type=83' || { echo "ERROR: unexpected partition table"; sudo sfdisk -d "$OUT"; exit 1; }
for f in autoboot.txt minenewpeon.apkovl.tar.gz minenewpeon-base bootcode.bin start.elf config.txt cmdline.txt; do
  [ -e "$W/p1/$f" ] || { echo "ERROR: $f missing in partition 1"; ls "$W/p1"; exit 1; }
done
grep -q '^tryboot_a_b=1' "$W/p1/autoboot.txt" || { echo "ERROR: autoboot.txt is wrong"; exit 1; }
[ "$(sudo blkid -s LABEL -o value "${LOOP}p1")" = ALPINE ] && [ "$(sudo blkid -s LABEL -o value "${LOOP}p2")" = MNPSLOTB ] && [ "$(sudo blkid -s LABEL -o value "${LOOP}p3")" = MNPDATA ] || { echo "ERROR: unexpected labels"; exit 1; }
sudo umount "$W/p1"; sudo losetup -d "$LOOP"; LOOP=
xz -T0 -6 -f "$OUT"
ls -l "$OUT.xz"
