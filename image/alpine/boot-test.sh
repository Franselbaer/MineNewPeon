#!/bin/bash
# Starttest: bootet das Overlay mit dem Alpine-Netboot-Kernel (ARMv7, QEMU virt) und prüft Dienst, Datenpartition und Weboberfläche.
# Das prüft nicht den Raspberry-Pi-Boot selbst, aber alles darüber: OpenRC, Konfiguration auf der Datenpartition, Daemon, BFGMiner.
# Aufruf: image/alpine/boot-test.sh <minenewpeon.apkovl.tar.gz>
set -euo pipefail
OVL=$(readlink -f "$1")
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/versions.env"
W=$(mktemp -d); QPID=""; HPID=""; MPID=""
cleanup() { [ -z "$QPID" ] || kill "$QPID" 2>/dev/null || true; [ -z "$HPID" ] || kill "$HPID" 2>/dev/null || true; [ -z "$MPID" ] || kill "$MPID" 2>/dev/null || true; }
trap cleanup EXIT
fail() { echo "FEHLER: $*" >&2; echo "--- Seriell (Ende)"; tail -n 80 "$W/serial.log" || true; sed -n '/--- MNP-DEBUG/,/--- ENDE MNP-DEBUG/p' "$W/serial.log"; exit 1; }

base=https://dl-cdn.alpinelinux.org/alpine/v${ALPINE_VER%.*}/releases/armv7/netboot-$ALPINE_VER
# Mockpool auf dem Host (aus dem Gast als 10.0.2.2 erreichbar); BFGMiner beendet sich ohne erreichbaren Pool
[ -x "${MOCKPOOL:-}" ] || { echo "MOCKPOOL (gebautes tools/mockpool) fehlt" >&2; exit 2; }
"$MOCKPOOL" -listen 127.0.0.1:3339 >"$W/pool.log" 2>&1 & MPID=$!
mkdir "$W/srv"
for f in vmlinuz-lts:NETBOOT_VMLINUZ_SHA256 initramfs-lts:NETBOOT_INITRAMFS_SHA256 modloop-lts:NETBOOT_MODLOOP_SHA256; do
  n=${f%%:*}; var=${f#*:}; want=${!var}
  [ -f "${CACHE_DIR:-/nonexistent}/netboot-$ALPINE_VER-$n" ] && cp "$CACHE_DIR/netboot-$ALPINE_VER-$n" "$W/srv/$n" || curl -fsSL -o "$W/srv/$n" "$base/$n"
  echo "$want  $W/srv/$n" | sha256sum -c -
  [ -z "${CACHE_DIR:-}" ] || cp "$W/srv/$n" "$CACHE_DIR/netboot-$ALPINE_VER-$n"
done
cp "$OVL" "$W/srv/minenewpeon.apkovl.tar.gz"
# Datenpartition mit vorbelegter Konfiguration: im Emulator gibt es keine USB-Miner, daher "-S noauto" (wie im e2e-Test); ohne Pool startet der Miner nicht
mkdir "$W/seed"
python3 - "$HERE/overlay/etc/minenewpeon/config.json" "$W/seed/config.json" <<'PY'
import json,sys
c=json.load(open(sys.argv[1])); c["miner"]["args"]=["-S","noauto"]; c["pools"]=[{"url":"stratum+tcp://10.0.2.2:3339","user":"test","pass":"x","enabled":True}]
json.dump(c,open(sys.argv[2],"w"))
PY
truncate -s 64M "$W/data.img"; mkfs.ext4 -q -L MNPDATA -d "$W/seed" "$W/data.img"
(cd "$W/srv" && python3 -m http.server 8000 --bind 127.0.0.1 >"$W/http.log" 2>&1) & HPID=$!

qemu-system-arm -M virt -cpu cortex-a15 -m 512 -nographic -no-reboot \
  -kernel "$W/srv/vmlinuz-lts" -initrd "$W/srv/initramfs-lts" \
  -append "console=ttyAMA0 mnp.debug=1 ip=dhcp alpine_repo=http://dl-cdn.alpinelinux.org/alpine/v${ALPINE_VER%.*}/main modloop=http://10.0.2.2:8000/modloop-lts apkovl=http://10.0.2.2:8000/minenewpeon.apkovl.tar.gz" \
  -drive file="$W/data.img",if=none,format=raw,id=d0 -device virtio-blk-device,drive=d0 \
  -netdev user,id=n0,hostfwd=tcp::18080-:80,hostfwd=tcp::18443-:443 -device virtio-net-device,netdev=n0 \
  >"$W/serial.log" 2>&1 & QPID=$!

code() { curl -sk --max-time 10 -o /dev/null -w '%{http_code}' "$@" || true; }
for i in $(seq 90); do [ "$(code -u admin:minenewpeon https://127.0.0.1:18443/settings.html)" = 200 ] && break; sleep 5; done
[ "$(code -u admin:minenewpeon https://127.0.0.1:18443/settings.html)" = 200 ] || fail "Weboberfläche kommt nicht hoch"
echo "ok: Weboberfläche (HTTPS) mit Standardpasswort erreichbar"
[ "$(code http://127.0.0.1:18080/)" = 308 ] || fail "HTTP muss auf HTTPS umleiten"
echo "ok: HTTP leitet auf HTTPS um"
[ "$(code -u admin:minenewpeon https://127.0.0.1:18443/api/status)" = 403 ] || fail "API muss bei Standardpasswort gesperrt sein"
echo "ok: API gesperrt bis zur Passwortänderung"
curl -fsSk --max-time 10 -u admin:minenewpeon -X POST -d '{"password":"ein-neues-passwort","repeat":"ein-neues-passwort"}' https://127.0.0.1:18443/api/password >/dev/null || fail "Passwort ändern"
for i in $(seq 30); do curl -sk --max-time 10 -u admin:ein-neues-passwort https://127.0.0.1:18443/api/status | grep -q '"miner_version":"bfgminer ' && break; sleep 3; done
curl -sk --max-time 10 -u admin:ein-neues-passwort https://127.0.0.1:18443/api/status | grep -q '"miner_version":"bfgminer ' || { echo "--- Status"; curl -sk --max-time 10 -u admin:ein-neues-passwort https://127.0.0.1:18443/api/status | head -c 1500; echo; fail "BFGMiner antwortet nicht (ARMv6-Binary)"; }
echo "ok: BFGMiner läuft und antwortet"
grep -q 'MNPDATA nicht' "$W/serial.log" && fail "Datenpartition nicht eingehängt"
grep -aE 'Starting udev.*\[ ok \]' "$W/serial.log" >/dev/null || fail "udev ist nicht gestartet"
# Die Startausgabe muss sauber sein: jede mit [ !! ] gemeldete Störung oder "not found" lässt den Test fehlschlagen
if grep -aE '\[ !! \]|not found' "$W/serial.log" | grep -avE '^\[ *[0-9]+\.[0-9]+\]|fsck' >"$W/fehler.txt" && [ -s "$W/fehler.txt" ]; then
  echo "--- Fehlermeldungen beim Start:"; cat "$W/fehler.txt"; fail "Startausgabe enthält Fehler"
fi
echo "ok: Startausgabe ohne Fehlermeldungen"
echo "ok: udev gestartet"
echo "ALPINE-STARTTEST BESTANDEN"
