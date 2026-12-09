#!/usr/bin/env bash
# Development installer for the rig (package.md §7.1, the M1 subset): no
# package verification, update units or polkit rule yet (M6), no TLS (M4).
# Run from the extracted package: sudo ./install/install.sh
# Running it again installs this package and restarts the service.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo "run as root: sudo $0" >&2; exit 1; }
src=$(cd "$(dirname "$0")/.." && pwd)
version=$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$src/manifest.json" | head -1)
[[ -n $version ]] || { echo "no version in $src/manifest.json" >&2; exit 1; }
[[ -x $src/node/bin/node && -f $src/z2m/index.js ]] ||
  echo "warning: this package has no Node.js/Zigbee2MQTT; Zigbee will stay down" >&2

# 1. The service user.
id thinha >/dev/null 2>&1 || useradd --system --user-group --no-create-home --home-dir /var/lib/thin-ha \
  --shell /usr/sbin/nologin --groups dialout thinha

# 2. The release, and current pointing at it.
systemctl stop thin-ha.service 2>/dev/null || true
dest=/opt/thin-ha/releases/$version
rm -rf "$dest"
mkdir -p "$dest"
cp -a "$src/." "$dest/"
chown -R root:root "$dest"
ln -sfn "releases/$version" /opt/thin-ha/current.new
mv -T /opt/thin-ha/current.new /opt/thin-ha/current

# 3. State directories.
install -d -o thinha -g thinha -m 0750 /var/lib/thin-ha /var/lib/thin-ha/{db,z2m,backups,update}

# 4. systemd unit and journald drop-in.
install -m 0644 "$dest/systemd/thin-ha.service" /etc/systemd/system/thin-ha.service
install -d /etc/systemd/journald.conf.d
install -m 0644 "$dest/install/journald-thin-ha.conf" /etc/systemd/journald.conf.d/thin-ha.conf
systemctl restart systemd-journald

# GPU memory reserve (decision 0004): 128 MB CMA instead of the default 512 MB.
cfg=/boot/firmware/config.txt
reboot_needed=
if [[ -f $cfg ]] && grep -q '^dtoverlay=vc4-kms-v3d$' "$cfg"; then
  cp -n "$cfg" "$cfg.thin-ha.bak"
  sed -i 's/^dtoverlay=vc4-kms-v3d$/dtoverlay=vc4-kms-v3d,cma-128/' "$cfg"
  reboot_needed=1
fi

# 6. Start.
systemctl daemon-reload
systemctl enable --now thin-ha.service
echo "thin-HA $version installed. Open http://$(hostname -I | awk '{print $1}'):8080"
[[ -z $reboot_needed ]] || echo "The GPU memory reserve changed: reboot once to apply it."
