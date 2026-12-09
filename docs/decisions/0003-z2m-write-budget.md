# 0003 — Z2M write budget: 18 MB/day, state cache off, upstream code unchanged

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [requirements.md](../requirements.md) G-07 note, [stack.md §2.2](../stack.md#22-zigbee-zigbee2mqtt-as-a-sidecar) (Z2M config) |
| Related | [S-2](../spikes/S-2.md) · [0005](0005-stability-over-thinness.md) · requirements G-07, G-22, NFR-03 |

## Context
G-07 limits all of thin-HA to ≤ 50 MB/day of disk writes with 50 devices. Spike S-2 gave Z2M a 15 MB/day share and left 35 MB/day for the core.

[S-2](../spikes/S-2.md) measured **16.9 MB/day** (15.8 with `cache_state_persistent: false`) at 48 devices, so about 17.6 MB/day at 50. Almost all of it comes from **zigbee-herdsman rewriting the whole `database.db` every 5 minutes on a hard-coded timer, even when nothing changed.** It grows linearly with the number of devices, about 0.35 MB/day per device.

17–18 MB/day is about 6.5 GB a year, which is harmless for SD wear.

## Decision
1. **Z2M's share of G-07 becomes ≤ 18 MB/day at 50 devices.** The core's share becomes ≤ 32 MB/day. The G-07 total (≤ 50 MB/day) is unchanged.
2. **The core sets `advanced.cache_state_persistent: false`** in the Z2M configuration it generates. The core already stores the last known state of every entity, so after a Z2M restart nothing the user sees is lost; Z2M's own copy on disk is redundant. In a real home that file is bigger than the spike measured.
3. **thin-HA does not change other projects' code.** No patch to zigbee-herdsman or Z2M in the bundle, and no PRs to their repositories. The 5-minute rewrite is accepted as a known property of Z2M. Changes are made only in this repository, for example in the configuration the core generates.
4. **The OS is left as it is.** `install.sh` does not turn off Raspberry Pi OS services such as `man-db`'s daily re-index. G-07 counts thin-HA's own processes (`/proc/<pid>/io`), and trimming the OS isn't thin-HA's job ([0005](0005-stability-over-thinness.md)).

## Alternatives considered
| Option | Why not |
|---|---|
| Patch zigbee-herdsman in the bundle (`pnpm patch`) to skip unchanged writes | Changes another project's code (rule 3). It would also need re-checking at every Z2M upgrade. |
| Propose the same change upstream | Work in another project's repository (rule 3). If upstream changes it on its own, the next Z2M upgrade picks it up. |
| Put Z2M's data directory on tmpfs and sync it to the SD card periodically | Saves the writes, but a power cut loses recently paired devices. The `.tmp` + `fsync` + `rename` write exists to survive that. |
| Keep the 15 MB/day share and fail S-2 | The overrun is 1–2 MB/day, against a total budget that still fits. |

## Consequences
- The core's write budget is 32 MB/day instead of 35 MB/day. That still covers 7 days of history for 50 devices (FR-50) if NFR-03's batching and throttling are followed. The G-07 rig measurement in M3 checks it.
- **Known limit for large homes:** Z2M's writes grow with the device count. At G-22's 150 devices Z2M alone writes about 50 MB/day, so G-07's total can't hold at that size. G-07 is defined at 50 devices, and G-22 doesn't include it, so no guideline fails, but the docs for large homes should say so.
- Each Z2M upgrade re-runs S-2's measurement as part of the G-07 suite; if upstream changes the timer, the share can be lowered then.
