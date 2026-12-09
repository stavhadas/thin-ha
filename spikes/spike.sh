#!/usr/bin/env bash
# thin-HA Phase B spikes S-1..S-4 (docs/stack.md §8). Throwaway tooling, not product code.
#
#   sudo bash /boot/firmware/spike.sh help
#
# Results go to /opt/spike/results/<test>-<time>/ and `report` collects them into
# /opt/spike/results/report.txt (also copied to /boot/firmware/spike-report.txt).
set -euo pipefail

SPIKE=/opt/spike
DATA=$SPIKE/data
RES=$SPIKE/results
NODE=$SPIKE/node/bin/node
TOPIC=zigbee2mqtt
SELF=$(readlink -f "$0")
BOOT=/boot/firmware

TARGET_DEVICES=${TARGET_DEVICES:-50}   # S-1/S-2 fleet size (real + cloned)
S1_MINUTES=${S1_MINUTES:-60}           # idle time per S-1 variant
S1_VARIANTS=${S1_VARIANTS:-"default heap96"}   # see s1_env for the list
S2_HOURS=${S2_HOURS:-24}               # duration per S-2 variant
S2_VARIANTS=${S2_VARIANTS:-"baseline nocache"}
S4_RUNS=${S4_RUNS:-10}                 # cold runs (plus 3 warm)
S3_WAIT=${S3_WAIT:-300}                # seconds to wait for devices after restore
export PATH=$SPIKE/node/bin:$PATH

# ---------------------------------------------------------------- helpers
log()  { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*" >&2; }
die()  { log "ERROR: $*"; exit 1; }
now()  { date +%s.%N; }
diff_s() { awk -v a="$1" -v b="$2" 'BEGIN{printf "%.2f", b-a}'; }
newdir() { local d; d=$RES/$1-$(date +%Y%m%d-%H%M%S); mkdir -p "$d"; echo "$d"; }
logto()  { exec > >(tee -a "$1/log.txt") 2>&1; }
median() { sort -n | awk '{a[NR]=$1} END{if(!NR)print "n/a"; else if(NR%2)print a[(NR+1)/2]; else printf "%.2f\n",(a[NR/2]+a[NR/2+1])/2}'; }

msub() { mosquitto_sub -h 127.0.0.1 "$@"; }
mpub() { mosquitto_pub -h 127.0.0.1 "$@"; }

z2m_pid()     { systemctl show -p MainPID --value z2m 2>/dev/null || echo 0; }
z2m_online()  { msub -t "$TOPIC/bridge/state" -C 1 -W 3 2>/dev/null | grep -q online; }
wait_online() { local t=${1:-180} s=$SECONDS; until z2m_online; do (( SECONDS - s > t )) && return 1; sleep 1; done; }
z2m_restart() { systemctl restart z2m; wait_online 180 || die "Z2M not online after 180 s — see: journalctl -u z2m -n 80"; }
devices_json(){ msub -t "$TOPIC/bridge/devices" -C 1 -W 10 2>/dev/null || echo '[]'; }
device_count(){ devices_json | jq '[.[]|select(.type!="Coordinator")]|length'; }

rss_kb() { awk '/^VmRSS/{print $2}' "/proc/$1/status" 2>/dev/null || echo 0; }
pss_kb() { awk '/^Pss:/{print $2}' "/proc/$1/smaps_rollup" 2>/dev/null || echo 0; }
wbytes() { awk '/^write_bytes/{print $2}' "/proc/$1/io" 2>/dev/null || echo 0; }
sd_sectors_written() { awk '{print $7}' /sys/block/mmcblk0/stat; }

swap_off() { swapoff -a; log "swap off (swapped pages would hide RSS and add SD writes)"; }
swap_on()  { swapon -a 2>/dev/null || true; swapon /dev/zram0 2>/dev/null || true; }

# Edit configuration.yaml with Z2M's own js-yaml. Arg: JS that modifies `c`.
zcfg() {
  "$NODE" -e '
    const fs=require("fs"), y=require(process.argv[1]+"/node_modules/js-yaml");
    const f=process.argv[2], c=y.load(fs.readFileSync(f,"utf8"))||{};
    c.advanced=c.advanced||{};
    '"$1"';
    fs.writeFileSync(f,y.dump(c));' "$SPIKE/z2m" "$DATA/configuration.yaml"
}

save_devices() {
  devices_json | jq -r '.[]|select(.type!="Coordinator")|[.ieee_address,.type,(.model_id//"-"),(.power_source//"-")]|@tsv' > "$SPIKE/devices.tsv"
}

# Restore the real network from data.paired and add clones until TARGET_DEVICES.
make_fleet() {
  [ -d "$SPIKE/data.paired" ] || die "no paired network yet — run 'pair' first"
  systemctl stop z2m
  rm -rf "$DATA"; cp -a "$SPIKE/data.paired" "$DATA"
  local db=$DATA/database.db real need
  real=$(jq -s '[.[]|select(.type=="Router" or .type=="EndDevice")]|length' "$db")
  (( real > 0 )) || die "database.db has no devices"
  need=$(( TARGET_DEVICES - real ))
  if (( need > 0 )); then
    jq -s -c --argjson n "$need" '
      (map(.id)|max) as $max
      | [.[]|select(.type=="Router" or .type=="EndDevice")] as $t
      | range(0;$n) as $i
      | $t[$i % ($t|length)]
      | .id = $max + 1 + $i
      | .ieeeAddr = ("0x00fa" + ("000000000000" + ($i|tostring))[-12:])
      | .nwkAddr = 4096 + $i' "$db" > "$db.fakes"
    # herdsman writes database.db without a trailing newline; without one, the first
    # clone lands on the last device's line and Z2M drops both.
    [ -z "$(tail -c1 "$db")" ] || echo >> "$db"
    cat "$db.fakes" >> "$db"; rm "$db.fakes"
    log "fleet: $real real + $need cloned devices (clones never send traffic)"
  fi
  z2m_restart
  sleep 5
  log "Z2M reports $(device_count) devices"
}

# ---------------------------------------------------------------- commands
cmd_help() { cat <<'EOF'
thin-HA spikes — run in this order (each as: sudo bash /boot/firmware/spike.sh <cmd>)

  cma [128]      Limit RAM to 1 GB, shrink the GPU memory reserve (512 MB -> 128) and reboot. Run once, first.
  setup          Install tools, Mosquitto, Node + Z2M (pinned), write config, start Z2M. 20–40 min.
  pair           Open pairing; pair 2–3 real devices; press Enter when done.
  check          Show system / stick / Z2M status.
  bg all         Run S-4, S-1, S-2 unattended in the background (~2.5 days with defaults).
                 Watch with: journalctl -u spike-all -f
  report         Collect all results -> paste the output to Claude.

  s4 | s1 | s2   Run one spike (or: bg s2). Durations: S1_MINUTES=60 S2_HOURS=24 S4_RUNS=10
                 e.g.  sudo S2_HOURS=1 bash /boot/firmware/spike.sh s2    (quick trial)

  S-3 (run last; needs a second SD card):
  s3-backup      Stop Z2M, write /boot/firmware/s3-backup.tar.gz. Copy it to your PC.
  s3-restore     On the NEW card: copy spike.sh + s3-backup.tar.gz to its bootfs, then
                 cma -> setup (forms a throwaway network on the stick) -> s3-restore.

  restore        When all spikes are done: save results to /boot/firmware, remove Z2M,
                 Mosquitto and /opt/spike, give the Pi its full RAM back, reboot.
EOF
}

cmd_cma() {
  local size=${1:-128} f=$BOOT/config.txt
  grep -qE '^dtoverlay=vc4-kms-v3d' "$f" || die "no dtoverlay=vc4-kms-v3d line in $f"
  local bak; bak=$f.bak-$(date +%Y%m%d%H%M%S); cp "$f" "$bak"
  sed -i -E "s/^dtoverlay=vc4-kms-v3d(,cma-[0-9]+)?\$/dtoverlay=vc4-kms-v3d,cma-$size/" "$f"
  # The reference rig is a Pi 4 limited to 1 GB (testing.md §6.1); put it before any [section].
  grep -qE '^total_mem=' "$f" || sed -i '0,/^\[/s//total_mem=1024\n[/' "$f"
  grep -E '^(dtoverlay=vc4|total_mem)' "$f"
  sync
  log "Backup: $bak. If the Pi doesn't come back, put the card in a PC and copy config.txt.bak-* over config.txt."
  read -rp "Reboot now? [y/N] " a; [ "$a" = y ] && reboot || true
}

cmd_check() {
  echo "== system"
  uname -r
  grep -E 'MemTotal|MemAvailable|CmaTotal' /proc/meminfo
  echo "swap devices: $(swapon --show --noheadings | wc -l)"
  vcgencmd get_throttled 2>/dev/null || true
  vcgencmd measure_temp 2>/dev/null || true
  grep -E '^(total_mem|dtoverlay=vc4)' "$BOOT/config.txt" || true
  echo "== stick"; ls /dev/serial/by-id/ 2>/dev/null || echo "none found"
  echo "== versions"; cat "$SPIKE/VERSIONS" 2>/dev/null || echo "not installed"
  echo "== z2m: $(systemctl is-active z2m 2>/dev/null || true)"
  if z2m_online; then
    echo "online, devices: $(device_count)"
    cat "$SPIKE/devices.tsv" 2>/dev/null || true
  fi
  journalctl -u z2m -b --no-pager 2>/dev/null | grep -iE 'adapter version|firmware|revision|ezsp' | tail -3 || true
}

cmd_setup() {
  local cma; cma=$(awk '/CmaTotal/{print $2}' /proc/meminfo)
  (( cma <= 262144 )) || log "WARNING: GPU reserve is $((cma/1024)) MB — run 'cma' first, or the install may run out of memory"
  swap_on   # keep swap during installs; tests turn it off before measuring

  log "journald -> RAM only"
  mkdir -p /etc/systemd/journald.conf.d
  printf '[Journal]\nStorage=volatile\nRuntimeMaxUse=32M\n' > /etc/systemd/journald.conf.d/volatile.conf
  systemctl restart systemd-journald; rm -rf /var/log/journal

  log "packages"
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y git jq curl ca-certificates xz-utils build-essential fatrace mosquitto mosquitto-clients iw

  log "mosquitto on 127.0.0.1 (stand-in for the embedded broker)"
  cat > /etc/mosquitto/conf.d/spike.conf <<'EOF'
listener 1883 127.0.0.1
allow_anonymous true
persistence false
EOF
  systemctl restart mosquitto

  mkdir -p "$SPIKE" "$RES"; cd "$SPIKE"
  if [ -f "$SPIKE/VERSIONS" ] && [ -z "${FORCE_INSTALL:-}" ]; then
    log "Node + Z2M already installed ($(cat "$SPIKE/VERSIONS")); FORCE_INSTALL=1 to redo"
  else
    local tag nv majors pm
    tag=${Z2M_TAG:-$(curl -fsSL https://api.github.com/repos/Koenkk/zigbee2mqtt/releases/latest | jq -r .tag_name)}
    log "Z2M $tag"
    rm -rf z2m; git clone -q --depth 1 --branch "$tag" https://github.com/Koenkk/zigbee2mqtt.git z2m
    majors=$(jq -r .engines.node z2m/package.json | grep -oE '(^|\|\|) *[\^>=~]*[0-9]+' | grep -oE '[0-9]+' | sort -un | jq -sc .)
    nv=${NODE_VER:-$(curl -fsSL https://nodejs.org/dist/index.json \
      | jq -r --argjson m "$majors" '[.[]|select(.lts!=false)|select(.version|ltrimstr("v")|split(".")[0]|tonumber|IN($m[]))][0].version' | tr -d v)}
    [ -n "$nv" ] && [ "$nv" != null ] || die "no Node LTS matches Z2M engines $majors"
    log "Node $nv (Z2M supports majors $majors)"
    curl -fsSLO "https://nodejs.org/dist/v$nv/node-v$nv-linux-arm64.tar.xz"
    curl -fsSL "https://nodejs.org/dist/v$nv/SHASUMS256.txt" | grep " node-v$nv-linux-arm64.tar.xz\$" | sha256sum -c -
    rm -rf node; mkdir node
    tar -xJf "node-v$nv-linux-arm64.tar.xz" -C node --strip-components=1
    rm "node-v$nv-linux-arm64.tar.xz"

    cd z2m
    pm=$(jq -r '.packageManager // empty' package.json | cut -d+ -f1)
    export CI=true
    if [[ $pm == pnpm@* ]]; then
      log "install with $pm (this takes a while on a Pi)"
      npm i -g "$pm"
      pnpm i --frozen-lockfile
      pnpm run build
      pnpm prune --prod --config.confirmModulesPurge=false
    else
      npm ci; npm run build; npm prune --omit=dev
    fi
    cd "$SPIKE"
    echo "z2m=$tag node=$nv pm=${pm:-npm}" > "$SPIKE/VERSIONS"
    log "installed: $(cat "$SPIKE/VERSIONS")"
  fi
  cmd_config
}

cmd_config() {
  local port adapter ch freq
  port=${PORT:-$(ls /dev/serial/by-id/* 2>/dev/null | head -1 || true)}
  [ -n "$port" ] || die "no USB Zigbee stick found in /dev/serial/by-id"
  case "$port" in
    *Dongle_Plus_V2*|*ZBDongle-E*|*SkyConnect*|*EFR32*) adapter=ember ;;
    *ConBee*|*conbee*)                                  adapter=deconz ;;
    *Dongle_Plus*|*ZBDongle-P*|*CC26*)                  adapter=zstack ;;
    *)                                                  adapter= ;;
  esac
  adapter=${ADAPTER:-$adapter}
  [ -n "$adapter" ] || die "unknown stick $port — rerun with ADAPTER=ember|zstack|deconz"

  freq=$(iw dev wlan0 info 2>/dev/null | awk '/channel/{gsub(/\(/,"",$3); print $3; exit}' || true)
  ch=25; if [ -n "$freq" ] && (( freq >= 2467 && freq < 2500 )); then ch=15; fi
  ch=${CHANNEL:-$ch}

  if [ ! -f "$SPIKE/network-identity.json" ]; then
    python3 -c 'import json,secrets; print(json.dumps({"network_key":list(secrets.token_bytes(16)),"ext_pan_id":list(secrets.token_bytes(8)),"pan_id":secrets.randbelow(0xFFF0)+1}))' > "$SPIKE/network-identity.json"
    log "new network identity -> $SPIKE/network-identity.json"
  fi
  local id=$SPIKE/network-identity.json
  mkdir -p "$DATA"
  if [ -f "$DATA/configuration.yaml" ] && [ -z "${FORCE_CONFIG:-}" ]; then
    log "configuration.yaml exists; FORCE_CONFIG=1 to rewrite"
  else
    local serial_extra=""
    [ "$adapter" = ember ] && serial_extra=$'\n  baudrate: 115200\n  rtscts: false'
    cat > "$DATA/configuration.yaml" <<EOF
homeassistant:
  enabled: false
frontend:
  enabled: false
mqtt:
  base_topic: $TOPIC
  server: mqtt://127.0.0.1:1883
serial:
  port: $port
  adapter: $adapter$serial_extra
availability:
  enabled: true
advanced:
  log_output: [console]
  log_level: info
  channel: $ch
  pan_id: $(jq .pan_id "$id")
  ext_pan_id: $(jq -c .ext_pan_id "$id")
  network_key: $(jq -c .network_key "$id")
EOF
    log "config: adapter=$adapter channel=$ch (Wi-Fi freq ${freq:-unknown} MHz)"
  fi

  cat > /etc/systemd/system/z2m.service <<EOF
[Unit]
Description=Zigbee2MQTT (thin-HA spike)
After=network.target mosquitto.service
Requires=mosquitto.service
[Service]
WorkingDirectory=$SPIKE/z2m
Environment=ZIGBEE2MQTT_DATA=$DATA
EnvironmentFile=-$SPIKE/z2m.env
ExecStart=$NODE index.js
Restart=no
[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable -q z2m
  log "starting Z2M"
  z2m_restart
  log "Z2M online"
  cmd_check
}

cmd_pair() {
  z2m_online || z2m_restart
  log "Pairing is open for 254 s. Put each device in pairing mode now."
  log "Wait for 'device_interview ... successful' for each one, then press Enter."
  mpub -t "$TOPIC/bridge/request/permit_join" -m '{"time":254}'
  ( msub -t "$TOPIC/bridge/event" -W 600 | jq -r --unbuffered '"\(.type)  \(.data.ieee_address // "")  \(.data.status // "")  \(.data.definition.model // "")"' ) &
  local sp=$!
  read -r _
  pkill -f "$TOPIC/bridge/event" 2>/dev/null || true; wait "$sp" 2>/dev/null || true
  mpub -t "$TOPIC/bridge/request/permit_join" -m '{"time":0}'
  sleep 2; save_devices
  echo "== paired devices ($(wc -l < "$SPIKE/devices.tsv"))"; cat "$SPIKE/devices.tsv"
  systemctl stop z2m
  rm -rf "$SPIKE/data.paired"; cp -a "$DATA" "$SPIKE/data.paired"
  z2m_restart
  log "saved the paired network to $SPIKE/data.paired"
}

# ---- S-4: Z2M start time
cmd_s4() {
  local d; d=$(newdir s4); logto "$d"
  z2m_online || z2m_restart
  echo "run,cache,seconds" > "$d/runs.csv"
  local mode n i t0 t1 sp
  for mode in cold warm; do
    n=$S4_RUNS; [ "$mode" = warm ] && n=3
    for ((i=1; i<=n; i++)); do
      systemctl stop z2m; sleep 2
      mpub -r -n -t "$TOPIC/bridge/state"
      if [ "$mode" = cold ]; then sync; echo 3 > /proc/sys/vm/drop_caches; fi
      msub -t "$TOPIC/bridge/state" -C 1 -W 180 > "$d/.state" 2>/dev/null & sp=$!
      sleep 0.5
      t0=$(now); systemctl start z2m
      wait "$sp" || true; t1=$(now)
      if grep -q online "$d/.state"; then
        echo "$i,$mode,$(diff_s "$t0" "$t1")" | tee -a "$d/runs.csv"
      else
        log "run $i ($mode): not online within 180 s"; echo "$i,$mode,timeout" >> "$d/runs.csv"
      fi
      sleep 10
    done
  done
  rm -f "$d/.state"
  local cold warm
  cold=$(awk -F, '$2=="cold" && $3!="timeout"{print $3}' "$d/runs.csv" | median)
  warm=$(awk -F, '$2=="warm" && $3!="timeout"{print $3}' "$d/runs.csv" | median)
  {
    echo "S-4 Z2M start -> bridge/state online ($(cat "$SPIKE/VERSIONS"), $(device_count) devices)"
    echo "  cold cache median: $cold s over $S4_RUNS runs   (target <= 12 s) $(awk -v v="$cold" 'BEGIN{print (v!="n/a" && v<=12)?"PASS":"FAIL"}')"
    echo "  warm cache median: $warm s over 3 runs"
    echo "  runs:"; sed 's/^/    /' "$d/runs.csv"
  } | tee "$d/summary.txt"
}

# ---- S-1: memory + install size
measure_idle() {
  local tag=$1 d=$2 pid m
  pid=$(z2m_pid)
  log "$tag: idle for $S1_MINUTES min (Z2M pid $pid)"
  echo "minute,z2m_rss_kb,z2m_pss_kb,mosquitto_rss_kb,mem_available_kb" > "$d/$tag.csv"
  for ((m=0; m<=S1_MINUTES; m++)); do
    [ "$(z2m_pid)" = "$pid" ] || { log "$tag: Z2M restarted or died at minute $m"; echo "CRASHED at minute $m" >> "$d/$tag.csv"; return; }
    echo "$m,$(rss_kb "$pid"),$(pss_kb "$pid"),$(rss_kb "$(pidof mosquitto)"),$(awk '/MemAvailable/{print $2}' /proc/meminfo)" >> "$d/$tag.csv"
    if (( m < S1_MINUTES )); then sleep 60; fi
  done
}
s1_line() { # tag file
  awk -F, -v t="$1" 'NR>1 && $1 ~ /^[0-9]+$/ {last=$2; pss=$3; if($2>max)max=$2; mos=$4}
    END{ if(!last){print "  " t ": no data"; exit}
         printf "  %-8s Z2M RSS %.1f MB (max %.1f), PSS %.1f MB, mosquitto %.1f MB  -> Z2M target <= 110 MB: %s\n",
           t, last/1024, max/1024, pss/1024, mos/1024, (last/1024<=110)?"PASS":"FAIL" }' "$2"
  grep -h CRASHED "$2" | sed "s/^/  $1: /" || true
}
# Environment for Z2M per S-1 variant (only flags Node accepts in NODE_OPTIONS).
s1_env() {
  case $1 in
    default) ;;
    heap96)  echo 'NODE_OPTIONS=--max-old-space-size=96' ;;
    semi1)   echo 'NODE_OPTIONS=--max-semi-space-size=1' ;;
    jitless) echo 'NODE_OPTIONS=--jitless' ;;
    arena2)  echo 'MALLOC_ARENA_MAX=2' ;;
    tuned)   printf '%s\n' 'NODE_OPTIONS=--max-semi-space-size=1' 'MALLOC_ARENA_MAX=2' ;;
    lean)    printf '%s\n' 'NODE_OPTIONS=--max-semi-space-size=1 --jitless' 'MALLOC_ARENA_MAX=2' ;;
    *) die "unknown S-1 variant '$1' (default heap96 semi1 jitless arena2 tuned lean)" ;;
  esac
}
cmd_s1() {
  local v; for v in $S1_VARIANTS; do s1_env "$v" >/dev/null; done   # fail early on typos
  local d; d=$(newdir s1); logto "$d"
  make_fleet
  local count; count=$(device_count)
  swap_off
  for v in $S1_VARIANTS; do
    s1_env "$v" > "$SPIKE/z2m.env"; z2m_restart; measure_idle "$v" "$d"
  done
  rm -f "$SPIKE/z2m.env"; z2m_restart

  local nodebin dist nm z2mall est
  nodebin=$(stat -c %s "$NODE")
  dist=$(du -sb "$SPIKE/z2m/dist" | cut -f1)
  nm=$(du -sb "$SPIKE/z2m/node_modules" | cut -f1)
  z2mall=$(du -sb --exclude=.git "$SPIKE/z2m" | cut -f1)
  est=$(( nodebin + dist + nm + 35*1024*1024 ))
  du -sb "$SPIKE/z2m/node_modules/.pnpm/"* 2>/dev/null | sort -n | tail -15 > "$d/biggest-modules.txt" || true
  {
    echo "S-1 footprint ($(cat "$SPIKE/VERSIONS"), $count devices, swap off, ${S1_MINUTES} min idle each)"
    for v in $S1_VARIANTS; do s1_line "$v" "$d/$v.csv"; done
    echo "  (G-01 <= 150 MB is core + Z2M; core budget ~40 MB leaves <= 110 MB for Z2M)"
    awk -v n="$nodebin" -v di="$dist" -v m="$nm" -v a="$z2mall" -v e="$est" 'BEGIN{
      printf "  disk: node binary %.0f MB, z2m dist %.0f MB, z2m node_modules %.0f MB (whole z2m dir %.0f MB)\n", n/1048576, di/1048576, m/1048576, a/1048576
      printf "  estimated package = node binary + dist + node_modules + core 35 MB = %.0f MB (G-03 <= 300 MB) %s\n", e/1048576, (e/1048576<=300)?"PASS":"FAIL" }'
    echo "  biggest node_modules entries:"; awk '{printf "    %6.1f MB  %s\n", $1/1048576, $2}' "$d/biggest-modules.txt" | sed "s|$SPIKE/z2m/node_modules/.pnpm/||"
  } | tee "$d/summary.txt"
}

# ---- S-2: disk writes per day
measure_writes() {
  local v=$1 d=$2 secs pid mpid w0 m0 s0 h fp
  secs=$(( S2_HOURS * 3600 ))
  pid=$(z2m_pid); mpid=$(pidof mosquitto)
  w0=$(wbytes "$pid"); m0=$(wbytes "$mpid"); s0=$(sd_sectors_written)
  ( fatrace -f W -s "$secs" 2>/dev/null \
      | awk '{p=$1; sub(/\([0-9]+\):$/,"",p); c[p" "$NF]++} END{for(k in c) print c[k], k}' \
      | sort -rn > "$d/$v.files.txt" ) &
  fp=$!
  echo "hour,z2m_bytes,mosquitto_bytes,sd_card_bytes" > "$d/$v.csv"
  log "$v: measuring writes for $S2_HOURS h (keep the real devices active)"
  for ((h=1; h<=S2_HOURS; h++)); do
    sleep 3600
    if [ "$(z2m_pid)" != "$pid" ]; then log "$v: Z2M restarted — run invalid"; echo "INVALID: Z2M restarted in hour $h" >> "$d/$v.csv"; break; fi
    echo "$h,$(( $(wbytes "$pid") - w0 )),$(( $(wbytes "$mpid") - m0 )),$(( ($(sd_sectors_written) - s0) * 512 ))" >> "$d/$v.csv"
  done
  wait "$fp" 2>/dev/null || true
}
s2_line() { # variant dir
  awk -F, -v v="$1" 'NR>1 && $1 ~ /^[0-9]+$/ {h=$1; z=$2; m=$3; s=$4}
    END{ if(!h){print "  " v ": no data"; exit}
         f=24/h
         printf "  %-8s Z2M %.1f MB/day (target <= 15) %s | mosquitto %.1f MB/day | whole SD card %.1f MB/day | over %d h\n",
           v, z*f/1048576, (z*f/1048576<=15)?"PASS":"FAIL", m*f/1048576, s*f/1048576, h }' "$2/$1.csv"
  grep -h INVALID "$2/$1.csv" | sed "s/^/  $1: /" || true
  echo "    most-written files (count, process, path):"
  head -8 "$2/$1.files.txt" 2>/dev/null | sed 's/^/      /' || true
}
cmd_s2() {
  local d v; d=$(newdir s2); logto "$d"
  z2m_online || z2m_restart
  (( $(device_count) >= TARGET_DEVICES )) || make_fleet
  swap_off
  for v in $S2_VARIANTS; do
    systemctl stop z2m
    case $v in
      baseline) zcfg 'delete c.advanced.cache_state_persistent' ;;
      nocache)  zcfg 'c.advanced.cache_state_persistent=false' ;;
      *) die "unknown S-2 variant $v" ;;
    esac
    z2m_restart
    log "$v: settling 5 min"; sleep 300
    measure_writes "$v" "$d"
  done
  systemctl stop z2m; zcfg 'delete c.advanced.cache_state_persistent'; z2m_restart
  {
    echo "S-2 disk writes ($(cat "$SPIKE/VERSIONS"), $(device_count) devices, swap off)"
    for v in $S2_VARIANTS; do s2_line "$v" "$d"; done
  } | tee "$d/summary.txt"
}

# ---- S-3: backup and restore
cmd_s3_backup() {
  systemctl stop z2m
  [ -f "$DATA/coordinator_backup.json" ] || log "WARNING: no coordinator_backup.json in $DATA"
  tar czf "$BOOT/s3-backup.tar.gz" -C "$SPIKE" data network-identity.json devices.tsv VERSIONS
  sync
  sha256sum "$BOOT/s3-backup.tar.gz"
  z2m_restart
  log "Done. Copy s3-backup.tar.gz from the 'bootfs' drive to your PC before you flash the second card."
}
cmd_s3_restore() {
  local a=${1:-$BOOT/s3-backup.tar.gz} d; d=$(newdir s3); logto "$d"
  [ -f "$a" ] || die "backup not found: $a"
  [ -x "$NODE" ] || die "run 'setup' on this card first"
  local tmp; tmp=$(mktemp -d); tar xzf "$a" -C "$tmp"
  [ "$(cat "$tmp/VERSIONS")" = "$(cat "$SPIKE/VERSIONS" 2>/dev/null)" ] || log "NOTE: versions differ: backup $(cat "$tmp/VERSIONS") / here $(cat "$SPIKE/VERSIONS" 2>/dev/null)"
  systemctl stop z2m
  rm -rf "$DATA"; cp -a "$tmp/data" "$DATA"
  cp "$tmp/network-identity.json" "$tmp/devices.tsv" "$SPIKE/"; rm -rf "$tmp"

  local t0 t1 tstart; t0=$(now)
  systemctl start z2m
  wait_online 300 || die "Z2M not online 300 s after restore — see: journalctl -u z2m -n 100"
  t1=$(now)
  journalctl -u z2m --since "-6min" --no-pager | grep -iE 'restor|backup|network' > "$d/z2m-restore-log.txt" || true
  sleep 10   # skip the cached states Z2M publishes at start

  log "Checking devices for up to $S3_WAIT s. Routers (mains powered) are polled automatically."
  log "Battery devices: press their button / open the sensor / breathe on the temp sensor NOW."
  tstart=$(now)
  msub -t "$TOPIC/+" -F '%U %t' -W "$S3_WAIT" > "$d/seen.txt" 2>/dev/null &
  local sp=$! ieee type model power left
  while :; do
    left=0
    while IFS=$'\t' read -r ieee type model power; do
      grep -q " $TOPIC/$ieee\$" "$d/seen.txt" && continue
      left=$((left+1))
      [ "$type" = Router ] && mpub -t "$TOPIC/$ieee/get" -m '{"state":""}' || true
    done < "$SPIKE/devices.tsv"
    (( left == 0 )) && break
    kill -0 "$sp" 2>/dev/null || break
    sleep 15
  done
  kill "$sp" 2>/dev/null || true
  {
    echo "S-3 restore ($(cat "$SPIKE/VERSIONS"))"
    echo "  Z2M online $(diff_s "$t0" "$t1") s after start on the restored data"
    local ok=0 all=0
    while IFS=$'\t' read -r ieee type model power; do
      all=$((all+1))
      local first; first=$(awk -v t="$TOPIC/$ieee" '$2==t{print $1; exit}' "$d/seen.txt")
      if [ -n "$first" ]; then ok=$((ok+1)); echo "  OK   $ieee $type $model  responded after $(diff_s "$tstart" "$first") s"
      else echo "  FAIL $ieee $type $model  no message within $S3_WAIT s"; fi
    done < "$SPIKE/devices.tsv"
    echo "  $ok of $all devices responded without re-pairing: $([ "$ok" = "$all" ] && echo PASS || echo FAIL)"
    echo "  Z2M log lines about the restore:"; sed 's/^/    /' "$d/z2m-restore-log.txt" | tail -10
  } | tee "$d/summary.txt"
}

# Undo everything the spikes changed, so the Pi is ready for a thin-HA install.
cmd_restore() {
  local f=$BOOT/config.txt
  echo "This will: save the results to $BOOT, remove Z2M + Mosquitto + $SPIKE,"
  echo "remove total_mem and the cma setting from config.txt (full RAM) and reboot."
  read -rp "Continue? [y/N] " a; [ "$a" = y ] || { echo "aborted"; return; }

  if [ -d "$RES" ]; then
    cmd_report > /dev/null || true
    tar czf "$BOOT/spike-results.tar.gz" -C "$SPIKE" results
    log "results saved: $BOOT/spike-results.tar.gz and $BOOT/spike-report.txt"
  fi
  systemctl disable --now z2m 2>/dev/null || true
  rm -f /etc/systemd/system/z2m.service; systemctl daemon-reload
  DEBIAN_FRONTEND=noninteractive apt-get purge -y mosquitto mosquitto-clients || true
  rm -rf /etc/mosquitto/conf.d/spike.conf "$SPIKE"
  # journald stays RAM-only: thin-HA's installer sets the same thing (package.md §3).

  cp "$f" "$f.bak-$(date +%Y%m%d%H%M%S)"
  sed -i -E '/^total_mem=/d; s/^dtoverlay=vc4-kms-v3d,cma-[0-9]+$/dtoverlay=vc4-kms-v3d/' "$f"
  sync
  grep -E '^(dtoverlay=vc4|total_mem)' "$f" || true
  log "Swap comes back on its own after the reboot."
  read -rp "Reboot now? [y/N] " a; [ "$a" = y ] && reboot || true
}

cmd_all() {
  local c
  for c in s4 s1 s2; do bash "$SELF" "$c" || log "$c failed (exit $?) — continuing"; done
  bash "$SELF" report
}

cmd_bg() {
  [ $# -ge 1 ] || die "usage: bg <command>"
  systemd-run --unit="spike-$1" --collect \
    --setenv=TARGET_DEVICES="$TARGET_DEVICES" --setenv=S1_MINUTES="$S1_MINUTES" --setenv=S1_VARIANTS="$S1_VARIANTS" \
    --setenv=S2_HOURS="$S2_HOURS" --setenv=S2_VARIANTS="$S2_VARIANTS" --setenv=S4_RUNS="$S4_RUNS" \
    /bin/bash "$SELF" "$@"
  echo "Started. Follow:  journalctl -u spike-$1 -f      Results later:  sudo bash $SELF report"
}

cmd_report() {
  mkdir -p "$RES"
  local out=$RES/report.txt dir
  {
    echo "# thin-HA spike report $(date -Is)"
    cmd_check 2>&1
    for dir in $(ls -1d "$RES"/*/ 2>/dev/null | sort); do
      echo; echo "## $(basename "$dir")"
      cat "$dir/summary.txt" 2>/dev/null || { echo "(no summary — run incomplete; last log lines:)"; tail -5 "$dir/log.txt" 2>/dev/null || true; }
    done
  } > "$out"
  cp "$out" "$BOOT/spike-report.txt" 2>/dev/null || true
  cat "$out"
}

# ---------------------------------------------------------------- main
cmd=${1:-help}; shift || true
case $cmd in
  help|-h|--help) cmd_help; exit 0 ;;
esac
[ "$(id -u)" = 0 ] || die "run with sudo: sudo bash $SELF $cmd $*"
case $cmd in
  cma)        cmd_cma "$@" ;;
  setup)      cmd_setup ;;
  config)     cmd_config ;;
  check)      cmd_check ;;
  pair)       cmd_pair ;;
  s1|s2|s4)   "cmd_$cmd" ;;
  s3-backup)  cmd_s3_backup ;;
  s3-restore) cmd_s3_restore "$@" ;;
  restore)    cmd_restore ;;
  all)        cmd_all ;;
  bg)         cmd_bg "$@" ;;
  report)     cmd_report ;;
  *)          cmd_help; exit 1 ;;
esac
