# 0011 — Automations next: M2 moves ahead of M4 and M5

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-10 |
| Changes | [roadmap.md](../roadmap.md) §1, §2, §4; partly supersedes [0008](0008-ui-before-automations.md) |
| Related | [0006](0006-m1-scope-adjustments.md) · [0009](0009-m3-device-verification.md) · [rule-format.md](../rule-format.md) |

## Context
M3 (devices and data) is done in code and running on the rig. The owner uses the hub every day now, and the next thing they need is automations they can build and remove in the UI. M1's hand-edited `automations.json` can't be seen or changed from the app (a leftover rig-test rule had to be removed over SSH). Login (M4) and backups (M5) matter less to the owner while the hub stays on a trusted home LAN.

## Decision
1. **New order:** M1 → M3 → **M2** → M4 → M5 → M6 → M7. Releases follow the order:

   | Milestone | Release |
   |---|---|
   | M3 Devices & data | 0.2.0 |
   | M2 Automations | 0.3.0 |
   | M4 Users & security | 0.4.0 |
   | M5 Operations | 0.5.0 |

2. **Scope moves:**
   - **Backup goes back to M5.** Automations, scenes, helpers, pending timers and traces live in SQLite tables, so M5's `VACUUM INTO` backup carries them with no extra format work. Decision 0008 had given M2 a backup extension because M5 came first.
   - **A minimal notifications inbox moves into M2.** The `notify` action and loop protection (rule-format §5, §6.3) need a target. M2 builds the store, the `listNotifications` and read operations, the `notification` WebSocket topic, and the inbox screen. M5 still completes FR-26 with system notifications (updates, backups, health).
   - **Location and time zone settings in the UI move into M2.** Sun triggers need them. The settings API already stores both (M3). M4's onboarding asks for them later.
   - **CT-3 "equal" moves to M5.** M2's exit checks that every automation, scene, helper and notification operation is routed (CT-3 subset plus that list). The full router ↔ OpenAPI match needs M4's and M5's routes too.
3. **Security until M4:** there is still no login, so every API caller acts as admin, as today. The hub stays on a trusted LAN until M4 (roadmap §1).
4. **M1 rules:** at the first start of the M2 core, an `automations.json` in the data directory is imported into the database once, and renamed `automations.json.imported`. After that, automations are edited only in the UI or the API.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep 0008's order (M4, M5, then M2) | The owner would wait two milestones for automations they need now. |
| Do M4 first, then M2 | Login protects a LAN-only hub that one person uses; it doesn't change what the owner can do. |
| Keep reading `automations.json` next to the database | Two sources of truth, and the file isn't in backups or the UI. |

## Consequences
- The riskiest logic (scheduler, `for` timers, DST, restart persistence) is built next. It is tested on the fake clock and the simulator, as planned.
- Automations run without authentication until M4. Anyone on the LAN can create one; this is the same exposure as device control today.
- M4 and M5 slip by M2's estimate.
