# Shared helpers for bench/* scripts. Each script prints one CSV line per
# measurement: id,value,unit,target,pass,env,commit (testing.md §7).
# shellcheck shell=bash

BIN=${BIN:-bin/thin-ha}
BENCH_ENV=${BENCH_ENV:-ci}
SCENARIO=${SCENARIO:-sim/scenarios/one-light.json}
COMMIT=$(git rev-parse --short=7 HEAD 2>/dev/null || echo unknown)

# emit ID VALUE UNIT TARGET PASS
emit() { echo "$1,$2,$3,$4,$5,$BENCH_ENV,$COMMIT"; }

# free_port prints a free TCP port on 127.0.0.1.
free_port() {
  python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])'
}

# start_core PORT: starts the core with the simulator, sets CORE_PID.
start_core() {
  CORE_DATA=$(mktemp -d)
  "$BIN" serve --http "127.0.0.1:$1" --mqtt 127.0.0.1:0 --data "$CORE_DATA" --sim "$SCENARIO" 2>/dev/null &
  CORE_PID=$!
  trap 'kill -TERM "$CORE_PID" 2>/dev/null; wait "$CORE_PID" 2>/dev/null; rm -rf "$CORE_DATA"' EXIT
}

# wait_health PORT TIMEOUT_S: polls /health until it answers 200.
wait_health() {
  local deadline=$((SECONDS + $2))
  until curl -fsS -o /dev/null "http://127.0.0.1:$1/health" 2>/dev/null; do
    ((SECONDS < deadline)) || return 1
    sleep 0.005
  done
}

# admin_token PORT: creates the first admin on a fresh core and prints an
# API token of theirs.
admin_token() {
  local base="http://127.0.0.1:$1" jar
  jar=$(mktemp)
  curl -fsS -o /dev/null -c "$jar" -H "Origin: $base" -H 'Content-Type: application/json' \
    -d '{"username":"bench","display_name":"Bench","password":"bench-password"}' "$base/api/v1/onboarding/admin" &&
    curl -fsS -b "$jar" -H "Origin: $base" -H 'Content-Type: application/json' -d '{"name":"bench"}' "$base/api/v1/tokens" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["secret"])'
  local rc=$?
  rm -f "$jar"
  return $rc
}

# bench_go ID TEST TARGET_MS: runs an in-process latency test from
# internal/testkit with 1000 samples and emits its p95.
bench_go() {
  local out
  out=$(mktemp)
  if ! THIN_HA_BENCH_N=${BENCH_N:-1000} THIN_HA_BENCH_OUT=$out \
    go test -tags integration -count=1 -run "^$2\$" ./internal/testkit/ >&2; then
    rm -f "$out"
    emit "$1" na ms "$3" false
    return 1
  fi
  local p95 pass
  p95=$(awk -v id="$1" '$1 == id { print $2 }' "$out")
  rm -f "$out"
  pass=$(awk -v v="$p95" -v t="$3" 'BEGIN { print (v <= t) ? "true" : "false" }')
  emit "$1" "$p95" ms "$3" "$pass"
  [[ $pass == true ]]
}
