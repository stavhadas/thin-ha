# 0009 — M3 device verification: fixtures now, the rig when a device is added

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [roadmap.md](../roadmap.md) M3 exit, [testing.md §6.2](../testing.md#62-reference-devices-one-per-fr-03-class) |
| Related | [0006](0006-m1-scope-adjustments.md) · [0008](0008-ui-before-automations.md) · FR-03 |

## Context
M3's exit said "every reference device class works on the rig" (testing.md §6.2). The owner has Tuya wall switches, a Tuya TS0044 button, Zigbee sensors and smart plugs. They don't have bulbs, covers, thermostats, locks, leak or smoke sensors, and prefer to verify each class when they add such a device rather than buy a full set for M3.

## Decision
1. **Every FR-03 class is mapped and tested in M3** with a simulator fixture (testing.md §5.4): table tests in `internal/adapter/z2m` and e2e controls against the simulator. A fixture made by hand is marked `"synthetic": true`.
2. **M3's rig exit covers the classes the owner has:** switches, the button, the owner's sensors and plugs. Each one paired during M3 also gets its fixture captured (`sim/capture`), replacing the synthetic one.
3. **Every other class is checked on the rig when the owner adds a device of that class.** Its synthetic fixture is then replaced by a capture. All "Yes" rows of testing.md §6.2 must be checked on the rig before `1.0.0-rc.1` (M7), as before.

## Alternatives considered
| Option | Why not |
|---|---|
| Buy a full reference set for M3 | The owner prefers adding devices as they're needed; the simulator covers the logic in the meantime. |
| Map only the classes the owner has | FR-03 and FR-22 need every class; leaving the mapping for later would mean reopening the adapter for each device. |

## Consequences
- A synthetic fixture can differ from what a real model sends. The risk is limited to the adapter mapping, and each capture that replaces a fixture shows any difference as a failing test.
