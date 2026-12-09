#!/usr/bin/env bash
# Builds the bundled runtime (package.md §9 steps 4–6) into build/runtime:
#   node/bin/node, node/LICENSE   Node.js arm64, checked against versions.env
#   z2m/                          Zigbee2MQTT at the pinned tag, unmodified:
#                                 pnpm install --frozen-lockfile, build, prune --prod
# Runs on arm64 (CI ubuntu-24.04-arm, or a Pi), so native addons are built
# for the target. Needs: curl, git, tar, xz, a C/C++ toolchain, python3.
set -euo pipefail
cd "$(dirname "$0")/.."
source packaging/versions.env

[[ $(uname -m) == aarch64 ]] || { echo "build-runtime.sh must run on arm64 (native addons)" >&2; exit 1; }

out=build/runtime
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
rm -rf "$out"
mkdir -p "$out/node/bin"

# Step 4: Node.js, binary only (no npm/npx/corepack in the package).
tarball="node-v$NODE_VERSION-linux-arm64.tar.xz"
curl -fsSL -o "$work/$tarball" "https://nodejs.org/dist/v$NODE_VERSION/$tarball"
echo "$NODE_ARM64_SHA256  $work/$tarball" | sha256sum -c -
mkdir "$work/node"
tar -xJf "$work/$tarball" -C "$work/node" --strip-components=1
install -m 0755 "$work/node/bin/node" "$out/node/bin/node"
install -m 0644 "$work/node/LICENSE" "$out/node/LICENSE"
export PATH="$work/node/bin:$work/pnpm/bin:$PATH"

# Step 5: Z2M at the pinned tag, lockfile checked, built with its own pnpm.
git clone -q --depth 1 --branch "$Z2M_VERSION" https://github.com/Koenkk/zigbee2mqtt.git "$work/z2m"
echo "$Z2M_LOCK_SHA256  $work/z2m/pnpm-lock.yaml" | sha256sum -c -
grep -q "\"packageManager\": \"pnpm@$PNPM_VERSION" "$work/z2m/package.json" ||
  { echo "Z2M $Z2M_VERSION wants a different pnpm than $PNPM_VERSION" >&2; exit 1; }
npm install -g --silent --prefix "$work/pnpm" "pnpm@$PNPM_VERSION"
(
  cd "$work/z2m"
  export CI=true
  # The hoisted layout has no symlinked store, so the package needs no
  # symlinks (package.md §3). The code is unchanged (decision 0003).
  pnpm install --frozen-lockfile --config.node-linker=hoisted
  pnpm run build # tsc, then writes dist/.hash
  pnpm prune --prod --config.node-linker=hoisted --config.confirmModulesPurge=false
)
# Z2M rebuilds itself only when `git rev-parse` gives a hash other than
# dist/.hash; without .git it reads "unknown" and keeps the shipped dist/.
[[ -s $work/z2m/dist/.hash ]] || { echo "dist/.hash missing" >&2; exit 1; }
mkdir "$out/z2m"
cp -a "$work/z2m/package.json" "$work/z2m/index.js" "$work/z2m/LICENSE" "$work/z2m/dist" "$work/z2m/node_modules" "$out/z2m/"

# Step 6: prune what never runs.
nm="$out/z2m/node_modules"
find "$nm" -depth -type d \( -name .bin -o -name obj.target -o -name __tests__ -o -name .github \) -exec rm -rf {} +
find "$out/z2m" -type f \( -name '*.map' -o -name '*.d.ts' -o -name '*.d.mts' -o -name '*.d.cts' -o -name '*.o' \) -delete
find "$out/z2m" -type l -delete
echo "Z2M_VERSION=$Z2M_VERSION" >"$out/VERSIONS"
echo "NODE_VERSION=$NODE_VERSION" >>"$out/VERSIONS"
echo "runtime $out: $(du -sh "$out" | cut -f1) (node $NODE_VERSION, z2m $Z2M_VERSION)"
