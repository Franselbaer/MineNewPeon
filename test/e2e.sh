#!/bin/bash
# Functional test: real BFGMiner, mock pool and the daemon. Runs in the container (see Dockerfile).
set -euo pipefail
T=$(mktemp -d)
cleanup() { kill $(jobs -p) 2>/dev/null || true; }
trap cleanup EXIT
fail() { echo "ERROR: $*" >&2; echo "--- daemon.log"; cat "$T/daemon.log" || true; echo "--- pool.log"; cat "$T/pool.log" || true; exit 1; }
wait_for() { # description, command, attempts
  local what=$1 cmd=$2 n=${3:-60}
  for _ in $(seq "$n"); do eval "$cmd" >"$T/last.out" 2>&1 && { echo "ok: $what"; return 0; }; sleep 1; done
  echo "--- last output of: $cmd"; head -c 1500 "$T/last.out"; echo
  fail "timeout: $what"
}

timeout 20 bfgminer --version | head -1 | tee "$T/ver"
WANT=${EXPECT_BFG_VERSION#v}
grep -q "bfgminer $WANT" "$T/ver" || fail "BFGMiner is not $WANT"

mockpool -listen 127.0.0.1:3333 >"$T/pool.log" 2>&1 &
mockpool -listen 127.0.0.1:3334 >"$T/pool2.log" 2>&1 &
cat >"$T/config.json" <<JSON
{"listen":"127.0.0.1:8080","tls_enabled":false,"default_password":false,"state_dir":"$T/state",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4028","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3333","user":"test","pass":"x","enabled":true}],
 "power_actions":false}
JSON
minenewpeon -config "$T/config.json" >"$T/daemon.log" 2>&1 &
wait_for "initial password created" "test -s $T/state/initial-password" 15
PW=$(cat "$T/state/initial-password")
api() { curl -sS --max-time 10 --fail-with-body -u "admin:$PW" "$@"; }

wait_for "web interface answers" "api http://127.0.0.1:8080/" 20
wait_for "miner API reachable (version)" "api http://127.0.0.1:8080/api/status | grep -q '\"miner_version\":\"bfgminer $WANT'" 60
wait_for "pool 1 is Alive" "api http://127.0.0.1:8080/api/status | grep -q '\"Status\":\"Alive\"'" 60
grep -q mining.authorize "$T/pool.log" || fail "mock pool saw no authorize"
curl -s --max-time 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/status | grep -q 401 && echo "ok: 401 without login"
api http://127.0.0.1:8080/graph/hour.svg | grep -q '<svg' && echo "ok: graph returns SVG"

# change the pool -> miner restarts and connects to pool 2
api -X POST -d '[{"url":"stratum+tcp://127.0.0.1:3334","user":"test2","pass":"x","enabled":true}]' http://127.0.0.1:8080/api/pools >/dev/null
wait_for "pool 2 sees authorize" "grep -q mining.authorize $T/pool2.log" 60
wait_for "status shows pool 2" "api http://127.0.0.1:8080/api/status | grep -q 127.0.0.1:3334" 30

# miner restart through the interface
api -X POST http://127.0.0.1:8080/api/action/restart-miner >/dev/null
wait_for "miner reachable again after the restart" "api http://127.0.0.1:8080/api/status | grep -q '\"miner_version\":\"bfgminer $WANT'" 60
# --- CPU mining: real hashrate and accepted shares, at most 90 s and one thread ---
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
wait_for "CPU initial password" "test -s $T/state-cpu/initial-password" 15
PW=$(cat "$T/state-cpu/initial-password")
wait_for "CPU device appears" "api http://127.0.0.1:8081/api/status | grep -q '\"Name\":\"CPU'" 60
wait_for "CPU miner delivers several accepted shares" "api http://127.0.0.1:8081/api/status | grep -Eq '\"Accepted\":([3-9]|[1-9][0-9])'" 90
wait_for "rejected share is counted" "api http://127.0.0.1:8081/api/status | grep -Eq '\"Rejected\":[1-9]'" 60
# The mock pool must really have received the submissions
test "$(grep -c 'method mining.submit' "$T/pool3.log")" -ge 4 || fail "mock pool received too few shares"

# --- HTTPS: self-signed certificate, redirect from HTTP ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
cat >"$T/config-tls.json" <<JSON
{"listen":"127.0.0.1:8082","listen_tls":"127.0.0.1:8443","default_password":false,"state_dir":"$T/state-tls",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4030","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"tls","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-tls.json" >"$T/daemon-tls.log" 2>&1 &
wait_for "TLS initial password" "test -s $T/state-tls/initial-password" 15
PW=$(cat "$T/state-tls/initial-password")
wait_for "HTTPS answers" "curl -sS --max-time 10 --fail-with-body -k -u admin:$PW https://localhost:8443/" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' http://127.0.0.1:8082/)" = 308 || fail "HTTP does not redirect with 308"
curl -sSk --max-time 10 -u "admin:$PW" https://localhost:8443/api/tls/info | grep -q fingerprint || fail "api/tls/info without fingerprint"
test -s "$T/state-tls/tls/server.fingerprint" || fail "server.fingerprint missing"
echo "ok: HTTPS and redirect"

# --- Password file: the preset initial password is taken over and deleted ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
printf 'preset-password\n' >"$T/start-password"
cat >"$T/config-pwfile.json" <<JSON
{"listen":"127.0.0.1:8083","tls_enabled":false,"state_dir":"$T/state-pw","password_file":"$T/start-password",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4031","args":["-S","noauto"]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"pw","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-pwfile.json" >"$T/daemon-pw.log" 2>&1 &
wait_for "sign-in with the preset password" "curl -sS --max-time 10 --fail-with-body -u admin:preset-password http://127.0.0.1:8083/api/status" 20
test ! -e "$T/start-password" || fail "password file was not deleted"
test ! -e "$T/state-pw/initial-password" || fail "initial-password must not be created with a preset password"
grep -q 'preset-password' "$T/daemon-pw.log" && fail "password is in the log"
echo "ok: password file"

# --- Default password: without a file it applies, the interface is locked until the change ---
pkill -x minenewpeon || true; pkill -x bfgminer || true; sleep 2
cat >"$T/config-def.json" <<JSON
{"listen":"127.0.0.1:8084","tls_enabled":false,"state_dir":"$T/state-def","password_file":"$T/does-not-exist",
 "miner":{"backend":"bfgminer","binary":"bfgminer","api_addr":"127.0.0.1:4032","args":[]},
 "pools":[{"url":"stratum+tcp://127.0.0.1:3335","user":"def","pass":"x","enabled":true}]}
JSON
minenewpeon -config "$T/config-def.json" >"$T/daemon-def.log" 2>&1 &
wait_for "default password signs in" "curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/settings.html | grep -q 200" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/api/status)" = 403 || fail "API must be blocked with the default password"
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/)" = 303 || fail "home page must redirect to Settings"
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon -X POST -d '{"password":"minenewpeon","repeat":"minenewpeon"}' http://127.0.0.1:8084/api/password)" = 400 || fail "the default password must not be set again"
curl -sS --max-time 10 -u admin:minenewpeon http://127.0.0.1:8084/api/config | grep -q state_dir && fail "api/config hands out configuration with the default password"
curl -sS --max-time 10 -u admin:minenewpeon http://127.0.0.1:8084/api/config | grep -q '"timezone":"Europe/Berlin"' || fail "first setup must suggest Europe/Berlin"
curl -sS --max-time 10 --fail-with-body -u admin:minenewpeon -X POST -d '{"password":"a-new-password","repeat":"a-new-password","timezone":"Europe/Berlin"}' http://127.0.0.1:8084/api/password >/dev/null || fail "change password"
wait_for "interface free after the password change" "curl -sS --max-time 10 --fail-with-body -u admin:a-new-password http://127.0.0.1:8084/api/status" 20
test "$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -u admin:minenewpeon http://127.0.0.1:8084/api/status)" = 401 || fail "the old password must be rejected"
wait_for "miner runs with the default scan" "curl -sS --max-time 10 -u admin:a-new-password http://127.0.0.1:8084/api/status | grep -q '\"miner_version\":\"bfgminer'" 60
sleep 8
curl -sS --max-time 10 -u admin:a-new-password http://127.0.0.1:8084/api/status | grep -q '"Name":"CPU' && fail "CPU mining became active without being asked (default scan)"
curl -sS --max-time 10 -u admin:a-new-password http://127.0.0.1:8084/api/diag | grep -q 'Kernel messages' || fail "diagnostics page returns nothing"
curl -sS --max-time 10 -u admin:a-new-password http://127.0.0.1:8084/api/status | grep -q '"miner_state"' && fail "miner_state must not be set with a pool"
echo "ok: default password, no CPU mining with the default scan, diagnostics"
echo "ALL FUNCTIONAL TESTS PASSED"
