# 0004 — Platform findings from the spikes: coordinator firmware, Z2M build, GPU memory

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [stack.md §2.2](../stack.md#22-zigbee-zigbee2mqtt-as-a-sidecar) (bundling), [package.md](../package.md) build steps, [cicd.md](../cicd.md) `build-arm64`, `install.sh` (M6) |
| Related | [S-1](../spikes/S-1.md) · [S-4](../spikes/S-4.md) · requirements FR-01, NFR-01, G-01 |

## Context
Setting up the spikes on the reference Pi turned up three things that the design docs don't cover. None of them is a guideline result, but each changes what thin-HA has to do.

1. **Coordinator firmware.** The Sonoff ZBDongle-E arrived with its factory firmware, EmberZNet 6.x, which speaks **EZSP protocol 8**. Z2M 2.x refuses to start with it: `Adapter EZSP protocol version (8) is not supported by Host [13-19]`. After flashing EmberZNet 8.0.3 (EZSP 16) it worked at once. Sticks bought today may still carry old firmware, and FR-01 promises a working network "with no manual configuration".
2. **Z2M 2.x is built with pnpm and needs a build step.** The docs say `npm ci --omit=dev`. Z2M 2.14.4 declares `packageManager: pnpm@…`, has a `pnpm-lock.yaml` and no `package-lock.json`, and ships TypeScript that has to be compiled (`pnpm run build`) before `pnpm prune --prod`. It also checks a hash of its `dist/` at start and rebuilds if it doesn't match, so the bundle has to keep what that check needs.
3. **GPU memory reserve.** With the default `dtoverlay=vc4-kms-v3d`, Raspberry Pi OS (Trixie) reserved **512 MB** of the rig's 1 GB as CMA, leaving about 380 MB usable. Under that, the spike setup hit memory pressure and the hardware watchdog reset the board. With `cma-128`, about 730 MB is available. thin-HA is headless and doesn't need a large GPU reserve.

## Decision
1. **Coordinator firmware:**
   - **v1:** the `adapter/z2m` start-up recognizes this failure (Z2M's log line and exit) and shows a clear System Health error: the stick's firmware is too old, which version is needed, and a link to the flashing guide. The docs list the minimum firmware per supported stick (EmberZNet ≥ 7.4 / EZSP ≥ 13 for Silicon Labs sticks).
   - **v1.x candidate:** flash the stick from the UI with `universal-silabs-flasher`. That adds a Python dependency, so it goes through the feature admission checklist.
   - FR-01's acceptance test assumes a stick with supported firmware; the requirement text says so.
2. **Z2M build:** the arm64 CI job builds Z2M with the pnpm version in its `packageManager` field: `pnpm install --frozen-lockfile`, `pnpm run build`, `pnpm prune --prod`. The integrity check compares `pnpm-lock.yaml` (not `package-lock.json`) with a committed hash. pnpm is a build-time tool only and never reaches the Pi (AC-09 unchanged).
3. **GPU memory:** `install.sh` sets `dtoverlay=vc4-kms-v3d,cma-128` in `config.txt` (backing up the original), and the uninstaller restores it. 128 MB is the value tested on the rig. Smaller values were not tested; on the rig, an earlier attempt with 64 MB coincided with a power-supply fault, so it was never measured cleanly.

## Alternatives considered
| Option | Why not |
|---|---|
| Bundle the flasher in v1 | Python runtime and another dependency on the Pi for a one-time step; most sticks sold now ship with EmberZNet 7.x or newer. |
| Pin Z2M 1.x (npm, no build step) | 1.x is no longer maintained, and its `ember` support is older. |
| Leave the GPU reserve alone | Half the RAM of a 1 GB Pi would be unusable, and the [S-1](../spikes/S-1.md) margin depends on it. |

## Consequences
- package.md, cicd.md and stack.md §2.2 need their Z2M build steps updated (`npm ci --omit=dev` → the pnpm steps above).
- The default 512 MB reserve was seen on the rig with `total_mem=1024`; the value on a real 1 GB board should be checked once on such a board.
- Separately, the rig needs a reliable power supply. A weak one caused silent resets and two boot failures during the spikes; testing.md already lists the official PSU.
