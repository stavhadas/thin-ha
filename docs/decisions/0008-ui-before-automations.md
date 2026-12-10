# 0008 — UI milestones before automations: M3, M4 and M5 move ahead of M2

| | |
|---|---|
| Status | Accepted; the order is partly superseded by [0011](0011-automations-next.md) |
| Date | 2026-12-09 |
| Changes | [roadmap.md](../roadmap.md) §1, §2, §4 |
| Related | [0006](0006-m1-scope-adjustments.md) · roadmap §5 |

## Context
M1 (0.1.0) proved the whole slice on the rig: paired Tuya switches, toggles from a phone, and an A→B automation. The owner wants to start **using** the system day to day. That needs the screens for naming devices, rooms, entity pages, favorites, more device types, history, login and settings. Those are in M3, M4 and M5, all scheduled after M2 (automations).

The original order put M2 first because the automation engine is the riskiest logic and can be built against the simulator. That reason still holds, but it doesn't help the owner use the hub now. M1's minimal engine (state trigger → command, `automations.json`) already covers simple rules in the meantime.

## Decision
1. The milestone order becomes **M1 → M3 → M4 → M5 → M2 → M6 → M7**. Milestones keep their IDs and scope; releases follow the new order:

   | Milestone | Release |
   |---|---|
   | M3 Devices & data | 0.2.0 |
   | M4 Users & security | 0.3.0 |
   | M5 Operations | 0.4.0 |
   | M2 Automations | 0.5.0 |

2. **Two scope moves follow from the order:**
   - M5's exit check "CT-3 shows the router and OpenAPI match completely" excludes the automation, scene and helper routes, which don't exist until M2. M2's exit gets that check instead.
   - M5's backup covers what exists at M5. M2 extends backup and restore to automations, scenes and helpers.
3. M1's minimal automation engine stays as it is until M2. Its rules are edited by hand in `automations.json`.
4. **Re-estimation (roadmap §5.1):** M1 took under a week of AI-assisted work against a 6-week estimate for one part-time developer. The `actual/estimate` factor is not meaningful for that way of working, so the estimates are kept as they are and only actuals are recorded.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep M2 next | The owner can't use the system without the device screens. |
| Move only M3 ahead of M2 | The owner asked for every UI milestone first; login, settings and logs are part of daily use too. |
| Build all screens first, without their backends | The screens would have nothing to show or save. Each milestone delivers its screens together with the backend they need. |

## Consequences
- The riskiest logic (timing, `for` timers, the scheduler, DST) is built later. Its tests run against the simulator and the fake clock, so nothing else depends on it.
- Rules written by hand in M1 format keep working; M2's format is a superset of it ([rule-format.md](../rule-format.md)).
