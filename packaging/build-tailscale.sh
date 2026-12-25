#!/usr/bin/env bash
# Fetches the bundled Tailscale (package.md §9 step 6a) into build/tailscale:
# tailscaled, tailscale and LICENSE, checked against versions.env. Nothing is
# built, so it runs on any machine. Does nothing if that version is there.
set -euo pipefail
cd "$(dirname "$0")/.."
source packaging/versions.env

out=build/tailscale
[[ $(cat "$out.version" 2>/dev/null) != "$TAILSCALE_VERSION" ]] || exit 0
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
name="tailscale_${TAILSCALE_VERSION}_arm64"
curl -fsSL -o "$work/$name.tgz" "https://pkgs.tailscale.com/stable/$name.tgz"
curl -fsSL -o "$work/LICENSE" "https://raw.githubusercontent.com/tailscale/tailscale/v$TAILSCALE_VERSION/LICENSE"
sha256sum -c - <<EOF
$TAILSCALE_ARM64_SHA256  $work/$name.tgz
$TAILSCALE_LICENSE_SHA256  $work/LICENSE
EOF
tar -xzf "$work/$name.tgz" -C "$work"
mkdir -p "$out"
install -m 0755 "$work/$name/tailscaled" "$work/$name/tailscale" "$out/"
install -m 0644 "$work/LICENSE" "$out/LICENSE"
echo "$TAILSCALE_VERSION" >"$out.version" # last: marks a complete download
