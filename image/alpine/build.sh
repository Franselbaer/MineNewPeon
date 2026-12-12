#!/bin/bash
# Builds a Raspberry Pi image on Alpine Linux (diskless mode): boot partition with Alpine and overlay, data partition.
# Usage: image/alpine/build.sh <output.img> <daemon binary> <BFGMiner package.tar.gz> <BFGMiner version>
# Needs root (sudo), losetup, mkfs.vfat, mkfs.ext4, docker with QEMU for linux/arm/v6.
set -euo pipefail
OUT=$1; DAEMON=$2; BFGPKG=$3; BFGVER=$4
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/versions.env"
ALPINE_BRANCH=v${ALPINE_VER%.*}
# Optional cache (Actions cache): Alpine archive and runtime libraries
CACHE=${CACHE_DIR:-}; [ -z "$CACHE" ] || mkdir -p "$CACHE"
W=$(mktemp -d); trap 'sudo umount "$W/p1" 2>/dev/null || true; sudo umount "$W/p2" 2>/dev/null || true; [ -n "${LOOP:-}" ] && sudo losetup -d "$LOOP" || true' EXIT

# 1. Download the Alpine Rpi archive (or take it from the cache) and check it against the checksum fixed in the repository
base=https://dl-cdn.alpinelinux.org/alpine/$ALPINE_BRANCH/releases/armhf
if [ -n "$CACHE" ] && [ -f "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz" ]; then
  cp "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz" "$W/alpine.tar.gz"
else
  curl -fsSL -o "$W/alpine.tar.gz" "$base/alpine-rpi-$ALPINE_VER-armhf.tar.gz"
fi
echo "$ALPINE_RPI_SHA256  $W/alpine.tar.gz" | sha256sum -c -
[ -z "$CACHE" ] || cp "$W/alpine.tar.gz" "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz"
mkdir "$W/boot" && tar -xzf "$W/alpine.tar.gz" -C "$W/boot"

# 2. Fetch the runtime libraries of BFGMiner from Alpine (ARMv6), without musl and busybox
deps=$(tr ' ' '\n' < <(tar -xzOf "$BFGPKG" opt/bfgminer/RUNTIME-DEPS.apk) | grep . | tr '\n' ' ')
# Device manager: BFGMiner finds serial USB miners through libudev (property ID_SERIAL), which needs the udev service
deps="$deps eudev udev-init-scripts udev-init-scripts-openrc"
mkdir "$W/ov"
if [ -n "$CACHE" ] && [ -f "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" ]; then
  # Device nodes in the cached archive cannot be created without root and are not needed (devtmpfs provides them).
  tar -xf "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" -C "$W/ov" --exclude=./dev
else
docker run --rm --platform linux/arm/v6 -v "$W/ov:/out" "$ALPINE_IMAGE" sh -c "
  apk add --no-cache --root /r --initdb --no-scripts --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories $deps >/dev/null &&
  tar -C /r --exclude=./etc --exclude=./var --exclude=./lib/apk --exclude='./lib/ld-musl*' --exclude='./lib/libc.musl*' \
      --exclude=./bin --exclude=./sbin --exclude=./usr/bin --exclude=./usr/sbin --exclude=./usr/share -cf - . | tar -C /out -xf - &&
  cd /r && tar -cf - sbin/udevd sbin/udevadm bin/udevadm etc/udev etc/conf.d/udev* etc/init.d/udev* lib/udev | tar -C /out -xf -"
sudo chown -R "$(id -u):$(id -g)" "$W/ov"
[ -z "$CACHE" ] || tar -C "$W/ov" -cf "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" .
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
rl() { mkdir -p "$W/ov/etc/runlevels/$1"; shift_=$1; shift; for s in "$@"; do ln -sfn /etc/init.d/$s "$W/ov/etc/runlevels/$shift_/$s"; done; }
rl sysinit devfs dmesg udev udev-trigger udev-settle cgroups modloop
rl boot modules sysctl hostname bootmisc swclock syslog localmount
rl default networking ntpd udev-postmount minenewpeon
rl shutdown mount-ro killprocs savecache
(cd "$W/ov" && sudo tar --owner=0 --group=0 -czf "$W/boot/minenewpeon.apkovl.tar.gz" .)

[ -z "${APKOVL_OUT:-}" ] || cp "$W/boot/minenewpeon.apkovl.tar.gz" "$APKOVL_OUT"

# 4. Image with two partitions: boot (FAT32) and data (ext4)
boot_mb=$(( $(du -sm "$W/boot" | cut -f1) + 64 )); data_mb=128
truncate -s $(( (boot_mb + data_mb + 4) * 1024 * 1024 )) "$OUT"
printf 'label: dos\n1M,%sM,c\n,,L\n' "$boot_mb" | sfdisk "$OUT" >/dev/null
LOOP=$(sudo losetup --find --show --partscan "$OUT")
sudo mkfs.vfat -F 32 -n ALPINE "${LOOP}p1" >/dev/null
sudo mkfs.ext4 -q -L MNPDATA "${LOOP}p2"
mkdir "$W/p1" "$W/p2"; sudo mount "${LOOP}p1" "$W/p1"
sudo cp -r "$W/boot/." "$W/p1/"
sync; sudo umount "$W/p1"; sudo losetup -d "$LOOP"; LOOP=
xz -T0 -6 -f "$OUT"
ls -l "$OUT.xz"
