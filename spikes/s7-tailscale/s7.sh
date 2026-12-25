#!/usr/bin/env bash
# Spike S-7 on the Pi (docs/spikes/S-7.md). Throwaway tooling, not product code.
#   sudo bash s7.sh start <dir with the tailscale tarball and s7web>
#   sudo bash s7.sh report
#   sudo bash s7.sh cleanup
# Everything lives in /opt/thin-ha-s7 and /var/lib/thin-ha-s7; the hub and its
# data are not touched. The page goes offline by itself after 4 hours.
set -Eeuo pipefail

VERSION=1.106.6
SHA256=${S7_SHA256:-76acc25127c51ea02241030e996e986144d8b9e1097140bba84bd37853ed0c28}
TARBALL=${S7_TARBALL:-tailscale_${VERSION}_arm64.tgz}
SVC_USER=${S7_USER:-thinha}
CURL=${S7_CURL:-curl}      # reaches the public address; replaced in the dry run
CUT_S=${S7_CUT_S:-120}     # length of the simulated internet cut
BIN=/opt/thin-ha-s7
DIR=/var/lib/thin-ha-s7
RES=$DIR/results.txt
SOCKS=127.0.0.1:18055
WEB=http://127.0.0.1:8443

[[ $EUID -eq 0 ]] || { echo "run as root"; exit 1; }
say() { printf '\n== %s\n' "$*"; }
rec() { printf '%-34s %s\n' "$1" "$2" | tee -a "$RES"; }
ts()  { runuser -u "$SVC_USER" -- "$BIN/tailscale" --socket=/run/thin-ha-s7-node/s.sock "$@"; }
tsp() { runuser -u "$SVC_USER" -- "$BIN/tailscale" --socket=/run/thin-ha-s7-probe/s.sock "$@"; }

# field <expr>: evaluates a Python expression on `status --json` (stdin) as d.
field() { python3 -c 'import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1" 2>/dev/null || true; }

# facts <label>: records what the status says, without names, addresses or links.
facts() {
  ts status --json 2>/dev/null | python3 -c '
import json, sys
d = json.load(sys.stdin); s = d.get("Self") or {}
caps = sorted((s.get("CapMap") or {}).keys())
print(json.dumps({"state": d.get("BackendState"), "auth_url": bool(d.get("AuthURL")), "online": s.get("Online"),
  "key_expiry": bool(s.get("KeyExpiry")), "cert_domains": len(d.get("CertDomains") or []), "health": d.get("Health"),
  "funnel_https_caps": [c for c in caps if "funnel" in c or c.endswith("https")]}))' >"$DIR/facts.tmp" || true
  rec "status: $1" "$(cat "$DIR/facts.tmp")"
}

daemon() { # daemon <node|probe> [extra tailscaled flags]: the hub's sandbox (thin-ha.service)
  local n=$1; shift
  install -d -o "$SVC_USER" -g "$SVC_USER" -m 0700 "$DIR/$n"
  systemd-run --quiet --unit="thin-ha-s7-$n" -p User="$SVC_USER" -p Group="$SVC_USER" \
    -p NoNewPrivileges=yes -p AmbientCapabilities=CAP_NET_BIND_SERVICE -p CapabilityBoundingSet=CAP_NET_BIND_SERVICE \
    -p ProtectSystem=strict -p ProtectHome=yes -p PrivateTmp=yes -p DevicePolicy=closed \
    -p ReadWritePaths="$DIR/$n" -p RuntimeDirectory="thin-ha-s7-$n" -p RuntimeDirectoryMode=0700 \
    -p RuntimeMaxSec=4h -p LogRateLimitIntervalSec=0 \
    "$BIN/tailscaled" --tun=userspace-networking --no-logs-no-support --statedir="$DIR/$n" \
    --socket="/run/thin-ha-s7-$n/s.sock" --port=0 "$@"
  for _ in $(seq 20); do [[ -S /run/thin-ha-s7-$n/s.sock ]] && return 0; sleep 0.5; done
  echo "tailscaled ($n) did not start:"; journalctl -u "thin-ha-s7-$n" -n 20 --no-pager; exit 1
}

signin() { # signin <ts|tsp> <hostname> <what to tell the user>
  local cli=$1 url="" state=""
  "$cli" up --hostname="$2" --accept-dns=false >/dev/null 2>&1 &
  for _ in $(seq 60); do
    url=$("$cli" status --json 2>/dev/null | field 'd.get("AuthURL") or ""') || true
    [[ -n $url ]] && break
    sleep 1
  done
  [[ -n $url ]] || { echo "no sign-in link after 60 s; is the Pi online?"; exit 1; }
  [[ $cli != ts ]] || facts "before sign-in"
  printf '\n>>> %s\n    %s\n' "$3" "$url"
  for _ in $(seq 300); do
    state=$("$cli" status --json 2>/dev/null | field 'd["BackendState"]') || true
    [[ $state == Running ]] && { echo "    signed in"; return 0; }
    [[ $state != NeedsMachineAuth ]] || echo "    waiting: approve the device in Tailscale's admin console"
    sleep 2
  done
  echo "not signed in after 10 minutes"; exit 1
}

public() { $CURL -fsS -m 10 "$@"; }
via_tailnet() { curl -fsS -m 10 --socks5-hostname "$SOCKS" "$@"; } # as another device in the tailnet

wait_public() { # wait_public <seconds>: prints how long the public address took, or "no"
  local t0=$SECONDS
  while ((SECONDS - t0 < $1)); do
    if public "https://$NAME/headers" >/dev/null 2>&1; then echo $((SECONDS - t0)); return 0; fi
    sleep 2
  done
  echo no
}

ports() { # ports <label>: can a tailnet device reach the Pi's own ports?
  local p out r
  for p in 80 22; do
    out=$(timeout 6 bash -c "(printf 'GET /health HTTP/1.0\r\n\r\n'; sleep 3) | runuser -u $SVC_USER -- $BIN/tailscale --socket=/run/thin-ha-s7-probe/s.sock nc $IP $p" 2>/dev/null | head -c 60 | tr -d '\r\0' | head -1) || true
    r="blocked"; [[ -z $out ]] || r="REACHED ($out)"
    rec "tailnet to port $p, $1" "$r"
  done
}

yes_no() { if "$@" >/dev/null 2>&1; then echo yes; else echo no; fi; }

sampler() { # every 15 s: time, tailscaled RSS KB, CPU ticks, bytes written, core+Z2M RSS KB, connections to the log service
  local pid logs hub hits
  pid=$(systemctl show -p MainPID --value thin-ha-s7-node)
  while [[ -r /proc/$pid/io ]]; do
    logs=$(getent ahosts log.tailscale.com log.tailscale.io | awk '{print $1}' | sort -u | paste -sd'|')
    hits=0
    [[ -z $logs ]] || hits=$(ss -Htnp 2>/dev/null | grep -F "pid=$pid," | awk '{print $5}' | sed -E 's/:[0-9]+$//; s/[][]//g' | grep -cxE "${logs//./\\.}" || true)
    hub=$(ps -o rss=,args= -u "$SVC_USER" | awk '/thin-ha serve|node index\.js/ {s+=$1} END {print s+0}')
    echo "$(date +%s) $(awk '/^VmRSS/{print $2}' "/proc/$pid/status") $(awk '{print $14+$15}' "/proc/$pid/stat") $(awk '/^write_bytes/{print $2}' "/proc/$pid/io") $hub $hits" >>"$DIR/samples"
    sleep 15
  done
}

start() {
  local src=$1 t v
  systemctl list-units --all --plain --no-legend 'thin-ha-s7-*' | grep -q . && { echo "the trial is already set up; run cleanup first"; exit 1; }
  [[ ! -e $DIR && ! -e $BIN ]] || { echo "files of an earlier trial exist; run cleanup first"; exit 1; }
  ! ss -Hltn '( sport = :8443 or sport = :18055 )' | grep -q . || { echo "port 8443 or 18055 is in use"; exit 1; }
  echo "$SHA256  $src/$TARBALL" | sha256sum -c --quiet - || { echo "wrong checksum; nothing started"; exit 1; }
  trap '((BASH_SUBSHELL)) || echo; ((BASH_SUBSHELL)) || echo "STOPPED at line $LINENO. Run the cleanup command, then send me this output."' ERR
  install -d -m 0755 "$BIN" "$DIR"
  tar -xzf "$src/$TARBALL" -C "$BIN" --strip-components=1 --no-same-owner
  install -m 0755 "$src/s7web" "$src/s7.sh" "$BIN/"
  rec "tailscale" "$VERSION, installed $(du -k "$BIN/tailscaled" "$BIN/tailscale" | awk '{s+=$1} END{print s}') KB"

  systemd-run --quiet --unit=thin-ha-s7-web -p User="$SVC_USER" -p ProtectSystem=strict -p ProtectHome=yes \
    -p NoNewPrivileges=yes -p RuntimeMaxSec=4h "$BIN/s7web"
  daemon node
  daemon probe --socks5-server="$SOCKS"
  systemd-run --quiet --unit=thin-ha-s7-sampler -p RuntimeMaxSec=4h \
    -E S7_USER="$SVC_USER" /bin/bash "$BIN/s7.sh" sampler

  say "Step 1 of 3: sign in twice (the second one is a temporary test device)"
  signin ts home "Open this link and sign in to Tailscale:"
  signin tsp s7probe "Open this link too, with the same account:"
  rec "settings change without root" yes
  facts "signed in, before Funnel"
  IP=$(ts ip -4)
  NAME=$(ts status --json | field 'd["Self"]["DNSName"].rstrip(".")')

  say "Step 2 of 3: the public link. If a link appears below, open it and approve"
  ts funnel --bg --yes --https=443 "$WEB" </dev/null
  facts "Funnel on"
  echo "waiting for the public address (certificate and DNS; up to 10 minutes)"
  t=$(wait_public 600); rec "public address answers after (s)" "$t"
  [[ $t != no ]] || { echo "the public address never answered"; false; }

  say "Step 3 of 3: automatic checks, about 5 minutes. Nothing to do"
  rec "proxy, forged headers" "$(public -H 'X-Forwarded-For: 192.0.2.77' -H 'Tailscale-User-Login: forged@example.com' "https://$NAME/headers" || echo failed)"
  # TLS ends on the Pi if the key the public address uses is the one stored here.
  v=$(openssl s_client -connect "$NAME:443" -servername "$NAME" </dev/null 2>/dev/null | openssl x509 -noout -pubkey 2>/dev/null | sha256sum) || true
  t=$(find "$DIR/node" -name "$NAME.key" -exec openssl pkey -in {} -pubout \; 2>/dev/null | sha256sum) || true
  if [[ $v == "$t" && $v != "$(sha256sum </dev/null)" ]]; then rec "TLS key is the Pi's own" yes; else rec "TLS key is the Pi's own" "NOT SHOWN"; fi

  ports "default"
  if ts set --shields-up; then
    sleep 5
    ports "shields up"
    rec "Funnel works, shields up" "$(yes_no public "https://$NAME/headers")"
    rec "tailnet page works, shields up" "$(yes_no via_tailnet "https://$NAME/headers")"
    ts set --shields-up=false
  fi

  ts funnel reset
  ts serve --bg --yes --https=443 "$WEB" </dev/null >/dev/null
  sleep 5
  rec "private mode: tailnet device" "$( (via_tailnet "https://$NAME/headers" || echo '{}') 2>/dev/null | field '{"works": bool(d), "user_header": d.get("user_header"), "funnel": d.get("funnel")}')"
  rec "private mode: public address" "$(if public "https://$NAME/headers" >/dev/null 2>&1; then echo "STILL ANSWERS"; else echo "stopped"; fi)"
  ts serve reset
  ts funnel --bg --yes --https=443 "$WEB" </dev/null >/dev/null
  rec "back to public after (s)" "$(wait_public 120)"

  # The cut applies to the trial's tailscaled only, not to the hub.
  systemctl set-property --runtime thin-ha-s7-node IPAddressDeny=any
  sleep "$CUT_S"
  facts "internet cut for $CUT_S s"
  rec "public address during the cut" "$(if public "https://$NAME/headers" >/dev/null 2>&1; then echo "STILL ANSWERS (cut had no effect)"; else echo "down"; fi)"
  systemctl set-property --runtime thin-ha-s7-node IPAddressDeny=
  rec "public again after the cut (s)" "$(wait_public 300)"
  trap - ERR

  say "Ready for the phone"
  cat <<EOF
Turn Wi-Fi OFF on the phone (mobile data only, no VPN app) and open:

    https://$NAME

Follow the three steps on that page. When you are done, run the report command.
The page goes offline by itself after 4 hours.
EOF
}

report() {
  [[ -f $RES ]] || { echo "no trial found"; exit 1; }
  say "Automatic checks"; cat "$RES"
  say "Phone"
  journalctl -u thin-ha-s7-web --no-pager -o cat | grep -E ' ws_' | grep -v 'client=curl' || echo "no phone has connected"
  say "Resources (every 15 s)"
  python3 - "$DIR/samples" <<'PY'
import os, sys
rows = [list(map(int, l.split())) for l in open(sys.argv[1]) if len(l.split()) == 6]
if len(rows) < 2:
    sys.exit("not enough samples")
a, z = rows[0], rows[-1]
sec = z[0] - a[0]
rss = sorted(r[1] for r in rows)
print("measured for        %.0f min, %d samples" % (sec / 60, len(rows)))
print("tailscaled RSS      last %.1f, median %.1f, max %.1f MB" % (z[1] / 1024, rss[len(rss) // 2] / 1024, rss[-1] / 1024))
print("core + Z2M RSS      last %.1f MB" % (z[4] / 1024))
print("tailscaled CPU      %.2f %% of one core" % (100 * (z[2] - a[2]) / os.sysconf("SC_CLK_TCK") / sec))
print("tailscaled writes   %.2f MB, or %.1f MB/day at this rate" % ((z[3] - a[3]) / 1e6, (z[3] - a[3]) / 1e6 * 86400 / sec))
print("log service         seen in %d samples" % sum(1 for r in rows if r[5]))
tail = [r for r in rows if r[0] >= z[0] - 600]
s = tail[-1][0] - tail[0][0]
if s:
    print("last 10 min         CPU %.2f %%, writes %.3f MB" % (100 * (tail[-1][2] - tail[0][2]) / os.sysconf("SC_CLK_TCK") / s, (tail[-1][3] - tail[0][3]) / 1e6))
PY
  say "Hub"; systemctl is-active thin-ha.service || true
}

cleanup() {
  local n u ok=1
  if [[ -S /run/thin-ha-s7-node/s.sock ]]; then ts funnel reset || true; fi
  for n in ts tsp; do timeout 20 "$BIN/tailscale" --socket="/run/thin-ha-s7-$([[ $n == ts ]] && echo node || echo probe)/s.sock" logout 2>/dev/null || { echo "note: one test device was not signed out; delete it in the admin console"; }; done
  for u in sampler node probe web; do systemctl stop "thin-ha-s7-$u" 2>/dev/null || true; systemctl reset-failed "thin-ha-s7-$u" 2>/dev/null || true; done
  rm -rf "$BIN" "$DIR" /tmp/thin-ha-s7
  [[ ! -e $BIN && ! -e $DIR ]] || ok=
  systemctl list-units --all --plain --no-legend 'thin-ha-s7-*' | grep -q . && ok=
  [[ -n $ok ]] && echo "CLEANUP OK: the page is offline and the trial's files are gone" || { echo "CLEANUP INCOMPLETE"; exit 1; }
}

case ${1:-} in
  start) start "$2" ;;
  report) report ;;
  cleanup) cleanup ;;
  sampler) sampler ;;
  *) sed -n '2,8p' "$0"; exit 2 ;;
esac
