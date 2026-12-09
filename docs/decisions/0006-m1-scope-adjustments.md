# 0006 — M1 scope adjustments: no S-3 gate, exit with the rig's switches, pre-M4 user, FR-20 install check in M4

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [roadmap.md](../roadmap.md) M1 and M4, [dev-flow.md](../dev-flow.md) Phase D note, [ws-protocol.md §1.2](../ws-protocol.md) |
| Related | [S-3](../spikes/S-3.md) · [0002](0002-m0-scope-rig-runner-deferred.md) · [0007](0007-future-device-support.md) |

## Context
Planning M1 turned up five places where the plan and the current situation disagree:
1. **S-3 gate.** dev-flow.md says `adapter/z2m` work waits for S-1 and S-3. S-3 (restore without re-pairing) was deferred by the owner.
2. **Exit devices.** M1's exit needs "a real bulb toggled from a phone" and "a contact sensor turns the bulb on through an automation". The rig has four Tuya wall switches (TS0011 ×2, TS0012 ×2, no-neutral end devices) and a Tuya TS0044 remote. There is no bulb and no contact sensor.
3. **WebSocket `hello`.** It carries a `user` object, but users, roles and login arrive in M4.
4. **G-06 CI proxy.** M1's exit says the G-05 and G-06 CI proxies pass. G-06 (report → automation dispatch) needs an automation engine, and M1 has only one hard-coded rule path.
5. **FR-20 "installs as a PWA".** Installing a PWA needs a secure context (HTTPS). M1 serves plain HTTP on the LAN; TLS (FR-64) is M4.

## Decision
1. **The S-3 gate is dropped.** `adapter/z2m` work starts in M1. S-3 runs no later than M5's backup and restore work (FR-80–82), which can't finish without it anyway.
2. **The M1 exit uses the rig's devices:**
   - a wall switch is toggled from a phone, in place of the bulb
   - the automation is "switch A turns on → switch B turns on", in place of the contact sensor
   - the `light` and `binary_sensor` mappings are proven against the simulator with fixtures, and on real hardware in M3 (0007)
3. **Until M4, the WebSocket `hello` reports a fixed local user:** `{"id":"usr_local","role":"admin"}`. There's no authentication before M4, and the rig stays on a trusted LAN (roadmap §1). M4 replaces it with the session's user. The message format doesn't change.
4. **The G-06 CI proxy measures M1's hard-coded path:** state report → trigger match → command dispatch. M2 replaces the path with the full engine and keeps the benchmark. The G-06 rig number stays in M2 (0002).
5. **FR-20 completes in M4.** M1 delivers the responsive layout, the manifest and the service worker. The install check on iOS and Android moves to M4, together with HTTPS.

## Alternatives considered
| Option | Why not |
|---|---|
| Run S-3 before the adapter | The owner chose to defer S-3. The adapter's design doesn't depend on its result; only backup and restore do. |
| Buy a bulb and a contact sensor for M1 | Possible, but the switches prove the same path end to end; real lights and sensors are M3's job (0007). |
| Serve HTTPS in M1 to complete FR-20 | Pulls part of M4's TLS work forward only for an install check. |

## Consequences
- If S-3 fails later, the backup design (arch §8.5) changes, not the adapter.
- M1 now completes FR-01, FR-02, FR-10, FR-23 and FR-101; M4 adds FR-20.
- The first phone test runs over plain HTTP. That works in a phone browser, but not as an installed app.
