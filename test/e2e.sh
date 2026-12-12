#!/bin/bash
# Funktionstest: echter BFGMiner, Mock-Pool und der Daemon. Läuft im Container (siehe Dockerfile).
set -euo pipefail
T=$(mktemp -d)
cleanup() { kill $(jobs -p) 2>/dev/null || true; }
trap cleanup EXIT
fail() { echo "FEHLER: $*" >&2; echo "--- daemon.log"; cat "$T/daemon.log" || true; echo "--- pool.log"; cat "$T/pool.log" || true; exit 1; }
wait_for() { # Beschreibung, Befehl, Versuche
  local what=$1 cmd=$2 n=${3:-60}
  for _ in $(seq "$n"); do eval "$cmd" >"$T/last.out" 2>&1 && { echo "ok: $what"; return 0; }; sleep 1; done
  echo "--- letzte Ausgabe von: $cmd"; head -c 1500 "$T/last.out"; echo
  fail "Zeitüberschreitung: $what"
}

timeout 20 bfgminer --version | head -1 | tee "$T/ver"
WANT=${EXPECT_BFG_VERSION#v}
grep -q "bfgminer $WANT" "$T/ver" || fail "BFGMiner nicht $WANT"

mockpool -listen 127.0.0.1:3333 >"$T/pool.log" 2>&1 &
mockpool -listen 127.0.0.1:3334 >"$T/pool2.log" 2>&1 &
cat >"$T/config.json" <<JSON
{"listen":"127.0.0.1:8080","tls_enabled":false,"default_password":false,"state_dir":"$T/state",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4028","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3333","user":"test","pass":"x","enabled":true}],
 "power_actions":false}
JSON
minenewpeon -config "$T/config.json" >"$T/daemon.log" 2>&1 &
wait_for "Anfangspasswort angelegt" "test -s $T/state/initial-password" 15
PW=$(cat "$T/state/initial-password")
api() { curl -sS --max-time 10 --fail-with-body -u "admin:$PW" "$@"; }

wait_for "Weboberfläche antwortet" "api http://127.0.0.1:8080/" 20
wait_for "Miner-API erreichbar (Version)" "api http://127.0.0.1:8080/api/status | grep -q '\"miner_version\":\"bfgminer $WANT'" 60
wait_for "Pool 1 ist Alive" "api http://127.0.0.1:8080/api/status | grep -q '\"Status\":\"Alive\"'" 60
grep -q mining.authorize "$T/pool.log" || fail "Mock-Pool sah kein authorize"
curl -s --max-time 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/status | grep -q 401 && echo "ok: ohne Login 401"
api http://127.0.0.1:8080/graph/hour.svg | grep -q '<svg' && echo "ok: Graph liefert SVG"

# Pool wechseln -> Miner startet neu und verbindet sich mit Pool 2
api -X POST -d '[{"url":"stratum+tcp://127.0.0.1:3334","user":"test2","pass":"x","enabled":true}]' http://127.0.0.1:8080/api/pools >/dev/null
wait_for "Pool 2 sieht authorize" "grep -q mining.authorize $T/pool2.log" 60
wait_for "Status zeigt Pool 2" "api http://127.0.0.1:8080/api/status | grep -q 127.0.0.1:3334" 30

# Miner-Neustart per Oberfläche
api -X POST http://127.0.0.1:8080/api/action/restart-miner >/dev/null
wait_for "Miner nach Neustart wieder erreichbar" "api http://127.0.0.1:8080/api/status | grep -q '\"miner_version\":\"bfgminer $WANT'" 60
# --- CPU-Mining: echte Hashrate und angenommene Shares, höchstens 90 s und ein Thread ---
kill %1 %2 2>/dev/null || true
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
mockpool -listen 127.0.0.1:3335 -diff 0.002 -reject-every 4 >"$T/pool3.log" 2>&1 &
cat >"$T/config-cpu.json" <<JSON
{"listen":"127.0.0.1:8081","tls_enabled":false,"default_password":false,"state_dir":"$T/state-cpu",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4029",
          "args":["-S","cpu:auto","--cpu-threads","1","--algo","c"],"allow_cpu_mining":true},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"cpu","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-cpu.json" >"$T/daemon-cpu.log" 2>&1 &
wait_for "CPU-Initialpasswort" "test -s $T/state-cpu/initial-password" 15
PW=$(cat "$T/state-cpu/initial-password")
wait_for "CPU-Gerät erscheint" "api http://127.0.0.1:8081/api/status | grep -q '\"Name\":\"CPU'" 60
wait_for "CPU-Miner liefert mehrere angenommene Shares" "api http://127.0.0.1:8081/api/status | grep -Eq '\"Accepted\":([3-9]|[1-9][0-9])'" 90
wait_for "abgelehnter Share wird gezählt" "api http://127.0.0.1:8081/api/status | grep -Eq '\"Rejected\":[1-9]'" 60
# Der Mockpool muss die Einreichungen tatsächlich bekommen haben
test "$(grep -c 'Methode mining.submit' "$T/pool3.log")" -ge 4 || fail "Mockpool hat zu wenige Shares empfangen"

# --- HTTPS: selbstsigniertes Zertifikat, Redirect von HTTP ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
cat >"$T/config-tls.json" <<JSON
{"listen":"127.0.0.1:8082","listen_tls":"127.0.0.1:8443","default_password":false,"state_dir":"$T/state-tls",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4030","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"tls","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-tls.json" >"$T/daemon-tls.log" 2>&1 &
wait_for "TLS-Initialpasswort" "test -s $T/state-tls/initial-password" 15
PW=$(cat "$T/state-tls/initial-password")
wait_for "HTTPS antwortet" "curl -sS --max-time 10 --fail-with-body -k -u admin:$PW https://localhost:8443/" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:8082/)" = 308 || fail "HTTP leitet nicht per 308 um"
curl -sSk --max-time 10 -u "admin:$PW" https://localhost:8443/api/tls/info | grep -q fingerprint || fail "api/tls/info ohne Fingerabdruck"
test -s "$T/state-tls/tls/server.fingerprint" || fail "server.fingerprint fehlt"
echo "ok: HTTPS und Redirect"

# --- Passwortdatei: vorgegebenes Anfangspasswort wird übernommen und gelöscht ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
printf 'vorgegebenes-passwort\n' >"$T/start-password"
cat >"$T/config-pwfile.json" <<JSON
{"listen":"127.0.0.1:8083","tls_enabled":false,"state_dir":"$T/state-pw","password_file":"$T/start-password",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4031","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"pw","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-pwfile.json" >"$T/daemon-pw.log" 2>&1 &
wait_for "Anmeldung mit vorgegebenem Passwort" "curl -sS --max-time 10 --fail-with-body -u admin:vorgegebenes-passwort http://127.0.0.1:8083/api/status" 20
test ! -e "$T/start-password" || fail "Passwortdatei wurde nicht gelöscht"
test ! -e "$T/state-pw/initial-password" || fail "initial-password darf bei vorgegebenem Passwort nicht entstehen"
grep -q 'vorgegebenes-passwort' "$T/daemon-pw.log" && fail "Passwort steht im Log"
echo "ok: Passwortdatei"

# --- Standardpasswort: ohne Datei gilt es, die Oberfläche ist gesperrt bis zur Änderung ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
cat >"$T/config-def.json" <<JSON
{"listen":"127.0.0.1:8084","tls_enabled":false,"state_dir":"$T/state-def","password_file":"$T/gibt-es-nicht",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4032","args":[]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"def","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-def.json" >"$T/daemon-def.log" 2>&1 &
wait_for "Standardpasswort meldet sich an" "curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/settings.html | grep -q 200" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/api/status)" = 403 || fail "API muss bei Standardpasswort gesperrt sein"
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/)" = 303 || fail "Startseite muss auf Settings umleiten"
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon -X POST -d '{"password":"minenewpeon","repeat":"minenewpeon"}' http://127.0.0.1:8084/api/password)" = 400 || fail "Standardpasswort darf nicht erneut gesetzt werden"
curl -sS --max-time 10 -u admin:minenewpeon http://127.0.0.1:8084/api/config | grep -q state_dir && fail "api/config gibt bei Standardpasswort Konfiguration heraus"
curl -sS --max-time 10 -u admin:minenewpeon http://127.0.0.1:8084/api/config | grep -q '"timezone":"Europe/Berlin"' || fail "Ersteinrichtung muss Europe/Berlin vorschlagen"
curl -sS --max-time 10 --fail-with-body -u admin:minenewpeon -X POST -d '{"password":"ein-neues-passwort","repeat":"ein-neues-passwort","timezone":"Europe/Berlin"}' http://127.0.0.1:8084/api/password >/dev/null || fail "Passwort ändern"
wait_for "Oberfläche nach Passwortwechsel frei" "curl -sS --max-time 10 --fail-with-body -u admin:ein-neues-passwort http://127.0.0.1:8084/api/status" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/api/status)" = 401 || fail "altes Passwort muss abgelehnt werden"
wait_for "Miner läuft mit Standardsuche" "curl -sS --max-time 10 -u admin:ein-neues-passwort http://127.0.0.1:8084/api/status | grep -q '\"miner_version\":\"bfgminer'" 60
sleep 8
curl -sS --max-time 10 -u admin:ein-neues-passwort http://127.0.0.1:8084/api/status | grep -q '"Name":"CPU' && fail "CPU-Mining wurde ohne Auftrag aktiv (Standardsuche)"
curl -sS --max-time 10 -u admin:ein-neues-passwort http://127.0.0.1:8084/api/diag | grep -q 'Kernel messages' || fail "Diagnoseseite liefert nichts"
curl -sS --max-time 10 -u admin:ein-neues-passwort http://127.0.0.1:8084/api/status | grep -q '"miner_state"' && fail "miner_state darf mit Pool nicht gesetzt sein"
echo "ok: Standardpasswort, kein CPU-Mining bei Standardsuche, Diagnose"
echo "ALLE FUNKTIONSTESTS BESTANDEN"
