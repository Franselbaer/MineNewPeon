#!/bin/bash
# Boot test: boots the overlay with the Alpine netboot kernel (QEMU virt) and checks service, data partition and web interface.
# The armv6 and armv7 overlays boot with the ARMv7 kernel (QEMU has no ARMv6 machine with a useful kernel), aarch64 with the AArch64 kernel.
# This does not test the Raspberry Pi boot itself, but everything above it: OpenRC, configuration on the data partition, daemon, BFGMiner.
# Usage: image/alpine/boot-test.sh <armv6|armv7|aarch64> <minenewpeon.apkovl.tar.gz>
set -euo pipefail
ARCH=$1
OVL=$(readlink -f "$2")
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/versions.env"
W=$(mktemp -d); QPID=""; HPID=""; MPID=""
cleanup() { [ -z "$QPID" ] || kill "$QPID" 2>/dev/null || true; [ -z "$HPID" ] || kill "$HPID" 2>/dev/null || true; [ -z "$MPID" ] || kill "$MPID" 2>/dev/null || true; }
trap cleanup EXIT
fail() { echo "ERROR: $*" >&2; echo "--- serial (end)"; tail -n 80 "$W/serial.log" || true; sed -n '/--- MNP-DEBUG/,/--- END MNP-DEBUG/p' "$W/serial.log"; exit 1; }

case "$ARCH" in
  armv6|armv7) NB=armv7;   PFX=NETBOOT;         QEMU="qemu-system-arm -M virt -cpu cortex-a15 -m 512";;
  aarch64)     NB=aarch64; PFX=NETBOOT_AARCH64; QEMU="qemu-system-aarch64 -M virt -cpu cortex-a72 -m 1024";;
  *) echo "unknown architecture '$ARCH'" >&2; exit 2;;
esac
base=https://dl-cdn.alpinelinux.org/alpine/v${ALPINE_VER%.*}/releases/$NB/netboot-$ALPINE_VER
# Mock pool on the host (reachable from the guest as 10.0.2.2); BFGMiner exits without a reachable pool
[ -x "${MOCKPOOL:-}" ] || { echo "MOCKPOOL (built tools/mockpool) is missing" >&2; exit 2; }
"$MOCKPOOL" -listen 127.0.0.1:3339 >"$W/pool.log" 2>&1 & MPID=$!
mkdir "$W/srv"
for f in vmlinuz-lts:${PFX}_VMLINUZ_SHA256 initramfs-lts:${PFX}_INITRAMFS_SHA256 modloop-lts:${PFX}_MODLOOP_SHA256; do
  n=${f%%:*}; var=${f#*:}; want=${!var}
  [ -f "${CACHE_DIR:-/nonexistent}/netboot-$ALPINE_VER-$NB-$n" ] && cp "$CACHE_DIR/netboot-$ALPINE_VER-$NB-$n" "$W/srv/$n" || curl -fsSL -o "$W/srv/$n" "$base/$n"
  echo "$want  $W/srv/$n" | sha256sum -c -
  [ -z "${CACHE_DIR:-}" ] || cp "$W/srv/$n" "$CACHE_DIR/netboot-$ALPINE_VER-$NB-$n"
done
cp "$OVL" "$W/srv/minenewpeon.apkovl.tar.gz"
# Data partition with a preset configuration: the emulator has no USB miners, hence "-S noauto" (as in the e2e test); the miner does not start without a pool
mkdir "$W/seed"
python3 - "$HERE/overlay/etc/minenewpeon/config.json" "$W/seed/config.json" <<'PY'
import json,sys
c=json.load(open(sys.argv[1])); c["miner"]["args"]=["-S","noauto"]; c["pools"]=[{"url":"stratum+tcp://10.0.2.2:3339","user":"test","pass":"x","enabled":True}]
json.dump(c,open(sys.argv[2],"w"))
PY
truncate -s 64M "$W/data.img"; mkfs.ext4 -q -L MNPDATA -d "$W/seed" "$W/data.img"
(cd "$W/srv" && python3 -m http.server 8000 --bind 127.0.0.1 >"$W/http.log" 2>&1) & HPID=$!

$QEMU -nographic -no-reboot \
  -kernel "$W/srv/vmlinuz-lts" -initrd "$W/srv/initramfs-lts" \
  -append "console=ttyAMA0 mnp.debug=1 ip=dhcp alpine_repo=http://dl-cdn.alpinelinux.org/alpine/v${ALPINE_VER%.*}/main modloop=http://10.0.2.2:8000/modloop-lts apkovl=http://10.0.2.2:8000/minenewpeon.apkovl.tar.gz" \
  -drive file="$W/data.img",if=none,format=raw,id=d0 -device virtio-blk-device,drive=d0 \
  -netdev user,id=n0,hostfwd=tcp::18080-:80,hostfwd=tcp::18443-:443 -device virtio-net-device,netdev=n0 \
  >"$W/serial.log" 2>&1 & QPID=$!

code() { curl -sk --max-time 10 -o /dev/null -w '%{http_code}' "$@" || true; }
for i in $(seq 90); do [ "$(code -u admin:minenewpeon https://127.0.0.1:18443/settings.html)" = 200 ] && break; sleep 5; done
[ "$(code -u admin:minenewpeon https://127.0.0.1:18443/settings.html)" = 200 ] || fail "web interface does not come up"
echo "ok: web interface (HTTPS) reachable with the default password"
[ "$(code http://127.0.0.1:18080/)" = 308 ] || fail "HTTP must redirect to HTTPS"
echo "ok: HTTP redirects to HTTPS"
[ "$(code -u admin:minenewpeon https://127.0.0.1:18443/api/status)" = 403 ] || fail "API must be blocked with the default password"
echo "ok: API blocked until the password change"
curl -fsSk --max-time 10 -u admin:minenewpeon -X POST -d '{"password":"a-new-password","repeat":"a-new-password"}' https://127.0.0.1:18443/api/password >/dev/null || fail "change password"
for i in $(seq 30); do curl -sk --max-time 10 -u admin:a-new-password https://127.0.0.1:18443/api/status | grep -q '"miner_version":"bfgminer ' && break; sleep 3; done
curl -sk --max-time 10 -u admin:a-new-password https://127.0.0.1:18443/api/status | grep -q '"miner_version":"bfgminer ' || { echo "--- Status"; curl -sk --max-time 10 -u admin:a-new-password https://127.0.0.1:18443/api/status | head -c 1500; echo; fail "BFGMiner does not answer ($ARCH binary)"; }
echo "ok: BFGMiner runs and answers"
grep -q 'MNPDATA not' "$W/serial.log" && fail "data partition not mounted"
grep -aE 'Starting udev.*\[ ok \]' "$W/serial.log" >/dev/null || fail "udev is not started"
# The start output must be clean: any fault reported with [ !! ] or "not found" fails the test
if grep -aE '\[ !! \]|not found' "$W/serial.log" | grep -avE '^\[ *[0-9]+\.[0-9]+\]|fsck' >"$W/errors.txt" && [ -s "$W/errors.txt" ]; then
  echo "--- error messages at start:"; cat "$W/errors.txt"; fail "start output contains errors"
fi
echo "ok: start output without error messages"
echo "ok: udev started"
echo "ALPINE BOOT TEST PASSED"
