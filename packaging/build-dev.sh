#!/usr/bin/env bash
# Builds an unsigned -dev package from the current commit (package.md §9,
# steps 2, 3, 7–10): dist/thin-ha_<version>_linux-arm64.tar.gz.
# Contents: the core (UI embedded), systemd/thin-ha.service, install/ (the
# dev installer), manifest.json, RELEASE_NOTES.md, THIRD_PARTY.md, LICENSES/,
# and node/ + z2m/ from build/runtime when packaging/build-runtime.sh has
# run (arm64 only; without it the package lacks them), and tailscale/
# (packaging/build-tailscale.sh, downloaded on first use).
# Needs: make web-deps ci-deps tools (CI runs them first).
set -euo pipefail
cd "$(dirname "$0")/.."
PATH="$PWD/.tools/bin:$PATH"

DOWNLOAD_LIMIT=$((100 * 1024 * 1024))
INSTALLED_LIMIT=$((300 * 1024 * 1024)) # G-03
BINARY_LIMIT=$((40 * 1024 * 1024))

commit=$(git rev-parse --short=7 HEAD)
base=$(make -s --no-print-directory print-version)
[[ $base == *-dev* ]] || base="$base-dev"
version="$base+$commit"
export SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
name="thin-ha_${version}_linux-arm64"

make --no-print-directory web build-arm64

# Staged on a native Linux filesystem, so file modes are exact.
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/bin" "$stage/LICENSES" dist
install -m 0755 bin/linux-arm64/thin-ha "$stage/bin/thin-ha"
cp -r packaging/systemd packaging/install "$stage/"
runtime=build/runtime
if [[ -x $runtime/node/bin/node && -f $runtime/z2m/index.js ]]; then
  source "$runtime/VERSIONS"
  export NODE_VERSION Z2M_VERSION
  cp -r "$runtime/node" "$runtime/z2m" "$stage/"
  cp "$runtime/node/LICENSE" "$stage/LICENSES/node.txt"
  cp "$runtime/z2m/LICENSE" "$stage/LICENSES/zigbee2mqtt.txt"
else
  echo "note: no build/runtime (packaging/build-runtime.sh, arm64); the package has no Node.js/Zigbee2MQTT" >&2
fi
packaging/build-tailscale.sh
TAILSCALE_VERSION=$(sed -n 's/^TAILSCALE_VERSION=//p' packaging/versions.env)
export TAILSCALE_VERSION
cp -r build/tailscale "$stage/tailscale"
cp build/tailscale/LICENSE "$stage/LICENSES/tailscale.txt"

# RELEASE_NOTES.md: the Unreleased changelog entry.
{
  echo "# thin-HA $version"
  echo
  awk '/^## \[Unreleased\]/ { on = 1; next } /^## / && on { exit } on' CHANGELOG.md
} >"$stage/RELEASE_NOTES.md"

# LICENSES/ and THIRD_PARTY.md: thin-HA itself, linked Go modules, UI runtime packages.
cp LICENSE "$stage/LICENSES/thin-ha.txt"
go-licenses save ./cmd/thin-ha --save_path "$stage/LICENSES/go" --force 2>/dev/null
rm -rf "$stage/LICENSES/go/github.com/stavhadas"
{
  echo "# Third-party components"
  echo
  echo "| Component | Version | Licence | Source |"
  echo "|---|---|---|---|"
  go-licenses report ./cmd/thin-ha 2>/dev/null | sort | while IFS=, read -r mod url lic; do
    [[ $mod == github.com/stavhadas/thin-ha* ]] && continue
    ver=$(go list -m -f '{{.Version}}' "$mod" 2>/dev/null || echo "-")
    echo "| \`$mod\` | $ver | $lic | $url |"
  done
  [[ -z ${Z2M_VERSION:-} ]] || {
    echo "| Zigbee2MQTT | $Z2M_VERSION | GPL-3.0 (separate process) | https://github.com/Koenkk/zigbee2mqtt/tree/$Z2M_VERSION |"
    echo "| Node.js | $NODE_VERSION | MIT | https://nodejs.org/dist/v$NODE_VERSION/ |"
  }
  echo "| Tailscale | $TAILSCALE_VERSION | BSD-3-Clause (separate process) | https://github.com/tailscale/tailscale/tree/v$TAILSCALE_VERSION |"
  node -e '
    const web = require("./web/package.json");
    for (const d of Object.keys(web.dependencies).sort()) {
      const p = require(`./web/node_modules/${d}/package.json`);
      console.log(`| \`${d}\` (UI) | ${p.version} | ${p.license} | https://www.npmjs.com/package/${d} |`);
    }'
} >"$stage/THIRD_PARTY.md"
for d in $(node -p 'Object.keys(require("./web/package.json").dependencies).join(" ")'); do
  mkdir -p "$stage/LICENSES/ui/$d"
  cp web/node_modules/"$d"/LICENSE* "$stage/LICENSES/ui/$d/"
done

# Normalised modes: directories 0755, files 0644, the binary 0755.
find "$stage" -type d -exec chmod 0755 {} +
find "$stage" -type f -exec chmod 0644 {} +
chmod 0755 "$stage/bin/thin-ha" "$stage/install/install.sh"
chmod 0755 "$stage/tailscale/tailscaled" "$stage/tailscale/tailscale"
[[ ! -f $stage/node/bin/node ]] || chmod 0755 "$stage/node/bin/node"

node tools/ci/manifest.mjs "$stage" "$version" "$(git rev-parse HEAD)" "$SOURCE_DATE_EPOCH" \
  "${GITHUB_SERVER_URL:-}${GITHUB_RUN_ID:+/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID}"

# Reproducible tarball (step 9).
out="dist/$name.tar.gz"
tar --sort=name --format=pax --pax-option=exthdr.name=%d/PaxHeaders/%f,delete=atime,delete=ctime \
  --mtime="@$SOURCE_DATE_EPOCH" --owner=0 --group=0 --numeric-owner \
  -C "$stage" -cf - . | gzip -n -9 >"$out"

# Size gates (§10).
download=$(stat -c %s "$out")
installed=$(node -p "require('$stage/manifest.json').installed_size")
binary=$(stat -c %s "$stage/bin/thin-ha")
echo "package $out"
echo "  download  $((download / 1024)) KiB (limit $((DOWNLOAD_LIMIT / 1024 / 1024)) MiB)"
echo "  installed $((installed / 1024)) KiB (limit $((INSTALLED_LIMIT / 1024 / 1024)) MiB, G-03)"
echo "  binary    $((binary / 1024)) KiB (limit $((BINARY_LIMIT / 1024 / 1024)) MiB)"
echo "  sha256    $(sha256sum "$out" | cut -d' ' -f1)"
((download <= DOWNLOAD_LIMIT && installed <= INSTALLED_LIMIT && binary <= BINARY_LIMIT)) ||
  { echo "FAIL size budget" >&2; exit 1; }
