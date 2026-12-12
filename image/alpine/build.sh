#!/bin/bash
# Baut ein Raspberry-Pi-Image auf Alpine Linux (Diskless-Modus): Boot-Partition mit Alpine und Overlay, Datenpartition.
# Aufruf: image/alpine/build.sh <Ausgabe.img> <Daemon-Binary> <BFGMiner-Paket.tar.gz> <BFGMiner-Version>
# Braucht root (sudo), losetup, mkfs.vfat, mkfs.ext4, docker mit QEMU für linux/arm/v6.
set -euo pipefail
OUT=$1; DAEMON=$2; BFGPKG=$3; BFGVER=$4
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/versions.env"
ALPINE_BRANCH=v${ALPINE_VER%.*}
# Optionaler Zwischenspeicher (Actions-Cache): Alpine-Archiv und Laufzeitbibliotheken
CACHE=${CACHE_DIR:-}; [ -z "$CACHE" ] || mkdir -p "$CACHE"
W=$(mktemp -d); trap 'sudo umount "$W/p1" 2>/dev/null || true; sudo umount "$W/p2" 2>/dev/null || true; [ -n "${LOOP:-}" ] && sudo losetup -d "$LOOP" || true' EXIT

# 1. Alpine-Rpi-Archiv laden (oder aus dem Zwischenspeicher) und gegen die im Repository festgelegte Prüfsumme prüfen
base=https://dl-cdn.alpinelinux.org/alpine/$ALPINE_BRANCH/releases/armhf
if [ -n "$CACHE" ] && [ -f "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz" ]; then
  cp "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz" "$W/alpine.tar.gz"
else
  curl -fsSL -o "$W/alpine.tar.gz" "$base/alpine-rpi-$ALPINE_VER-armhf.tar.gz"
fi
echo "$ALPINE_RPI_SHA256  $W/alpine.tar.gz" | sha256sum -c -
[ -z "$CACHE" ] || cp "$W/alpine.tar.gz" "$CACHE/alpine-rpi-$ALPINE_VER.tar.gz"
mkdir "$W/boot" && tar -xzf "$W/alpine.tar.gz" -C "$W/boot"

# 2. Laufzeitbibliotheken von BFGMiner aus Alpine (ARMv6) holen, ohne musl und busybox
deps=$(tr ' ' '\n' < <(tar -xzOf "$BFGPKG" opt/bfgminer/RUNTIME-DEPS.apk) | grep . | tr '\n' ' ')
# Gerätemanager: BFGMiner findet serielle USB-Miner über libudev (Eigenschaft ID_SERIAL), das braucht den udev-Dienst
deps="$deps eudev udev-init-scripts udev-init-scripts-openrc"
mkdir "$W/ov"
if [ -n "$CACHE" ] && [ -f "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" ]; then
  tar -xf "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" -C "$W/ov"
else
docker run --rm --platform linux/arm/v6 -v "$W/ov:/out" "$ALPINE_IMAGE" sh -c "
  apk add --no-cache --root /r --initdb --no-scripts --keys-dir /etc/apk/keys --repositories-file /etc/apk/repositories $deps >/dev/null &&
  tar -C /r --exclude=./etc --exclude=./var --exclude=./lib/apk --exclude='./lib/ld-musl*' --exclude='./lib/libc.musl*' \
      --exclude=./bin --exclude=./sbin --exclude=./usr/bin --exclude=./usr/sbin --exclude=./usr/share -cf - . | tar -C /out -xf - &&
  cd /r && tar -cf - sbin/udevd sbin/udevadm bin/udevadm etc/udev etc/conf.d/udev* etc/init.d/udev* lib/udev | tar -C /out -xf -"
sudo chown -R "$(id -u):$(id -g)" "$W/ov"
[ -z "$CACHE" ] || tar -C "$W/ov" -cf "$CACHE/deps-$(echo "r2 $deps" | sha256sum | cut -c1-12).tar" .
fi

[ -x "$W/ov/sbin/udevd" ] && [ -x "$W/ov/bin/udevadm" ] && [ -e "$W/ov/sbin/udevadm" ] && [ -e "$W/ov/etc/init.d/udev-trigger" ] || { echo "FEHLER: udev fehlt im Overlay"; exit 1; }
# Kernelmodule für USB-Seriell-Miner müssen im Kernel des Images (modloop) vorhanden sein
cfg=$(ls "$W"/boot/boot/config-*-rpi) || { echo "FEHLER: keine Kernelkonfiguration im Archiv"; exit 1; }
for o in USB_SERIAL_CP210X USB_SERIAL_FTDI_SIO USB_SERIAL_CH341 USB_ACM; do
  grep -Eq "^CONFIG_$o=[ym]" "$cfg" || { echo "FEHLER: Kernel ohne CONFIG_$o"; exit 1; }
done

# 3. Overlay zusammenstellen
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

# 4. Image mit zwei Partitionen: Boot (FAT32) und Daten (ext4)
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
