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
