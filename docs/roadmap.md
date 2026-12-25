# thin-home-assistant — Roadmap to 1.0

| | |
|---|---|
| Status | Draft v0.1 (re-estimated at the end of every milestone) |
| Date | 2026-11-29 |
| Capacity | **1 developer, part-time, ~8–10 h/week** |
| Related | [requirements.md](requirements.md) · [dev-flow.md](dev-flow.md) · [testing.md](testing.md) · [cicd.md](cicd.md) |

The order in which v1 gets built. Each milestone ends with a usable `0.x` release on the reference rig, with its guidelines measured. A milestone has **no calendar date**: it has an estimate in working weeks, and the actual dates are recorded when it finishes (§4).

---

## 1. Shape of the plan

```
 Spikes S-1..S-4 ─┐
                  ├─► M0 Bootstrap ─► M1 Thin slice ─► M3 Devices & data ─► M2 Automations ─► MY Yeelight ─► MS Sensibo ─► M4 Users & security
 Decisions (D-*) ─┘                     (0.1.0)          (0.2.0)               (0.3.0)          (0.4.0)        (0.5.0)        (0.6.0)
                                                                                                                              │
   1.0.0 ◄─ RC + soak ◄─ M7 Hardening ◄─ M6 Packaging & updates ◄─ M5 Operations ◄─ MR Remote access ◄─────────────────────────┘
                        (1.0.0-rc.1)        (0.9.0)                  (0.8.0)          (0.7.0)
```

**Why this order:**
- **M1 is a thin slice through every layer:** radio → adapter → state → API → UI → automation. It proves the architecture end to end and gives the first real G-01/G-05 numbers before most of the code exists.
- **The device screens (M3) and then automations (M2) come before users (M4) and operations (M5)**, so the owner can use the hub day to day as early as possible ([decision 0008](decisions/0008-ui-before-automations.md), [decision 0011](decisions/0011-automations-next.md)). Milestones keep their IDs; releases follow the order.
- **Security (M4) comes before anything that adds remote or destructive operations (MR, M5, M6).** Until M4, the rig runs on a trusted LAN only. Remote access (MR) comes right after M4, so family members can use the hub away from home as early as possible ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)).
- **Packaging and updates (M6) come late** because they need a stable product to package, but they must be done before the soak, since the soak runs the real installed package.

---

## 2. Milestones

Every v1 MUST requirement is listed in **exactly one** milestone: the one where it is **completed** (earlier milestones may do part of it). Estimates are in **working weeks of ~8–10 h**.

### Pre-work: spikes & decisions (dev-flow steps 6–7)
| | |
|---|---|
| **Scope** | S-1 footprint, S-2 Z2M writes, S-3 backup/restore round-trip, S-4 Z2M start time ([stack.md §8](stack.md#8-spikes-before-implementation)); decision records for the results, license (Q-4), hosting, SD image for 1.0 (Q-5) |
| **Exit** | Each spike has a result file and a recorded decision. Any guideline change is recorded. |
| **Estimate** | 2 wk (can overlap with M0) |

### M0: Bootstrap (dev-flow step 14)
| | |
|---|---|
| **Scope** | Repo layout (arch §15), `go.mod`, `.golangci.yml`, `web/` scaffold (Svelte + Vite + generated API types), `sim/` skeleton that publishes `bridge/state` and one device, `internal/testkit`, `pr.yml` + `main.yml` with every gate wired (empty checks pass), PR template, CHANGELOG, `docs/dependencies.md`. The controller host and `rig` runner moved to M6 ([decision 0002](decisions/0002-m0-scope-rig-runner-deferred.md)). |
| **Exit** | An empty PR passes every `pr.yml` gate. `main.yml` builds a `-dev` package; copied to the Pi by hand, it answers `/health`. |
| **Estimate** | 2 wk |

### M1: Thin slice → `0.1.0`
| | |
|---|---|
| **Scope** | `store` + first migrations, `registry`, `state` + bus, `broker`, `supervisor` (start Z2M), `adapter/z2m` for `light`, `switch`, `binary_sensor`, WS protocol (hello, `subscribe_states`, `command`), minimal Home screen (one area, tiles, tap to toggle), pairing (permit-join only, no naming UI), **one hard-coded automation path** (`state` trigger → `command` action) to prove the engine wiring |
| **Completes** | FR-01, FR-02, FR-10, FR-23, FR-101 (FR-20's install check moves to M4, [decision 0006](decisions/0006-m1-scope-adjustments.md)) |
| **Exit** | A real wall switch is paired on the rig and toggled from a phone. Switch A turning on turns switch B on through an automation ([decision 0006](decisions/0006-m1-scope-adjustments.md)). **First rig numbers recorded** for G-01, G-04, G-05 (they don't have to pass yet; the trend is tracked from here on). CI proxies for G-05/G-06 pass. |
| **Estimate** | 6 wk |

### M2: Automations → `0.3.0`
| | |
|---|---|
| **Scope** | Full rule format (all trigger, condition and action types), `scheduler` (time, sun, DST), `for` timers, persistence across restarts, run modes, loop protection, traces, `validateAutomation`, the **visual editor**, the automations list, scenes (capture, apply, edit), helpers (toggle, timer); a minimal notifications inbox (the `notify` target); location and time zone settings for sun triggers ([decision 0011](decisions/0011-automations-next.md)) |
| **Completes** | FR-30, FR-31, FR-32, FR-33, FR-34, FR-35, FR-36, FR-40, FR-41, FR-42 |
| **Exit** | Every example in rule-format.md is an automated test. G-17 e2e (every type built through the editor) passes. G-06 p95 ≤ 100 ms on the rig. Restart and DST tests pass with the fake clock. Every automation, scene, helper and notification operation in OpenAPI is routed (CT-3 subset; the full match moves to M5, decision 0011). |
| **Estimate** | 7 wk |

### MY: Yeelight → `0.4.0`
| | |
|---|---|
| **Scope** | The core runs several adapters; `adapter/yeelight` over the local LAN protocol (discovery, control, state pushes, availability) for the owner's ceiling lights and bulb; direct pairing from the hub (the Pi joins a reset device's hotspot, turns LAN control on and hands over the home Wi-Fi), with no Yeelight app and no cloud ([decision 0013](decisions/0013-yeelight-local-adapter.md), [S-5](spikes/S-5.md)) |
| **Completes** | No v1 MUST FR (a named exception to requirements §3.1) |
| **Exit** | On the Pi: both `ceilb` ceiling lights (main and ambient light) and the `color4` bulb added from the UI and controlled (on/off, brightness, colour temperature, colour); one is reset and paired from the UI with the hub back on its Wi-Fi; an automation drives a Yeelight; unplugging one shows it unavailable and it recovers. |
| **Estimate** | 2 wk |

### MS: Sensibo → `0.5.0`
| | |
|---|---|
| **Scope** | `adapter/sensibo` over Sensibo's cloud API v2 for the owner's three Sky pods: polling, merged commands, rate-limit handling, availability; the API key stored by the core and set in Settings › Sensibo; the `climate` domain gains dry and fan-only modes, fan speed and swing ([decision 0014](decisions/0014-sensibo-cloud-adapter.md), [S-6](spikes/S-6.md)) |
| **Completes** | No v1 MUST FR (a named exception to requirements §3.1) |
| **Exit** | On the Pi: the key set from the UI; the three ACs added from Add device and controlled (mode, target temperature, fan speed, swing, display light); an automation drives an AC; a pod unplugged shows unavailable and recovers; with the internet cut, only the ACs go unavailable and they recover when it returns. |
| **Estimate** | 1 wk |

### M3: Devices & data → `0.2.0`
| | |
|---|---|
| **Scope** | Remaining domains (`sensor`, `event`, `cover`, `climate`, `lock`) and all FR-03 classes, availability tracking, the add-device flow with naming and areas, area management, entity pages, favorites/hidden, themes, the history recorder (deadband, batching, retention), the history graph and logbook |
| **Completes** | FR-03, FR-04, FR-05, FR-11, FR-12, FR-21, FR-22, FR-24, FR-25, FR-50, FR-51, FR-52 |
| **Exit** | Every FR-03 class passes its fixture tests; the owner's switches and button work on the rig, with their fixtures captured. Sensors, plugs and the other classes are checked on the rig when the owner adds such a device, all before M7 ([decision 0009](decisions/0009-m3-device-verification.md)). G-07 (1 h extrapolation) ≤ 50 MB/day with `home-50`. G-22 load runs without errors (targets checked, not yet gating). |
| **Estimate** | 5 wk |

### M4: Users & security → `0.6.0`
| | |
|---|---|
| **Scope** | Onboarding wizard, users and roles, login, sessions, API tokens, rate limiting, CSRF, TLS (the hub's own CA + upload), mDNS name, auth on every route, `reset-password` ([decision 0016](decisions/0016-m4-auth-details.md)) |
| **Completes** | FR-20 (PWA install check, needs HTTPS), FR-60, FR-61, FR-62, FR-63, FR-64, FR-65, FR-70, FR-71, FR-102 |
| **Exit** | G-19 authscan passes (0 open routes outside the public list). Security checklist review done (with a 24 h wait, dev-guidelines §9.3). Onboarding e2e passes. |
| **Estimate** | 4 wk |

### MR: Remote access → `0.7.0`
| | |
|---|---|
| **Scope** | Spike [S-7](spikes/S-7.md) first (tailscaled footprint, Funnel, client address); `internal/remote` running a bundled `tailscaled` in userspace mode as a child process while remote access is on; modes `off`, `public` (Tailscale Funnel, no VPN app on the phone) and `tailnet` (the VPN fallback); the remote listener on `127.0.0.1:8443` with the remote policy; session origin, remote-allowed tokens, remote login notifications; Settings › Remote access (sign in, mode, URL and QR code, status); the tailscale binaries in `make package-dev` ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) |
| **Completes** | FR-67, FR-73 |
| **Exit** | S-7 passes its points 1 and 2. From a phone on mobile data with no VPN app: open the remote URL, log in, toggle a light. Mode `tailnet` works from a phone with the Tailscale app, and the public URL stops answering. With the internet cut, only remote access stops, and it recovers by itself. The G-19 scan of both listeners finds 0 open routes; the brute-force test on the remote listener doesn't lock LAN logins. G-01, G-02 and G-07 re-measured on the rig with remote access on. Security checklist review done (with a 24 h wait, dev-guidelines §9.3). |
| **Estimate** | 3 wk (with S-7) |

### M5: Operations → `0.8.0`
| | |
|---|---|
| **Scope** | Backup (manual + scheduled) and restore, including Z2M network state and core-owned keys, settings, system notifications in the inbox, the logs viewer, system health, the complete OpenAPI surface |
| **Completes** | FR-06, FR-26, FR-53, FR-72, FR-80, FR-81, FR-82, FR-100 |
| **Exit** | G-20: restore onto a second SD card in ≤ 5 min with no re-pairing. G-09 fault subset passes (coordinator unplug, kill core, kill Z2M). CT-3 shows the router and OpenAPI match completely (decision 0011). |
| **Estimate** | 4 wk |

### M6: Packaging & updates → `0.9.0`
| | |
|---|---|
| **Scope** | `release.yml`, reproducible package, manifest, signing (key ceremony, cicd.md §9.1), `install.sh`, systemd units, the updater (index check, verify, install, health gate, rollback), offline upload, the update UI, controller host + `rig` runner + `rig-quick` and the nightly rig jobs (moved from M0, [decision 0002](decisions/0002-m0-scope-rig-runner-deferred.md); about +1 wk, re-estimated at the end of M5) |
| **Completes** | FR-90, FR-91, FR-92, FR-93 |
| **Exit** | G-03 ≤ 300 MB installed. G-21: a broken test package rolls back in ≤ 2 min. A fresh install from the package on a clean SD card works. The first signed beta is published to the beta channel. |
| **Estimate** | 4 wk |

### M7: Hardening → `1.0.0-rc.1` → `1.0.0`
| | |
|---|---|
| **Scope** | Fix everything the full G-xx suite finds; the full fault matrix (testing.md §9); the power-cut cycles; the **G-16 usability test** with 5 people; the install guide, user guide and remote-access page (NFR-12); performance tuning against G-01, without memory caps or speed-for-memory trades ([decision 0005](decisions/0005-stability-over-thinness.md)) |
| **Completes** | NFR-01…NFR-12 confirmed; all G-01…G-22 green |
| **Exit** | `1.0.0-rc.1` passes the RC gate and then the 30-day soak (cicd.md §8). Tag `1.0.0`. |
| **Estimate** | 4 wk of work + ~5 wk elapsed for RC and soak (developer time can go to v1.x prep meanwhile) |

---

## 3. Totals

| | Weeks |
|---|---|
| Pre-work + M0 (overlapping) | 3 |
| M1 – M7 work | 34 |
| MY, MS, MR (added later: decisions 0013–0015) | 6 |
| RC + soak (elapsed, little work) | 5 |
| **Raw total** | **~48 weeks** |
| **With 20 % buffer** | **~58 weeks ≈ 13 months** at 8–10 h/week |

These are first estimates by the plan author, not measurements. The first real data point is M1's actual duration. After M1, every remaining estimate is scaled by `actual(M1) / estimate(M1)`.

---

## 4. Tracking

Fill in as milestones finish. Keep the original estimates; don't overwrite them.

| Milestone | Est. (wk) | Started | Finished | Actual (wk) | Release | Notes |
|---|---|---|---|---|---|---|
| Spikes & decisions | 2 | 2026-12-03 | 2026-12-09 | 1 | — | S-1, S-2, S-4 done; S-3 deferred to M5 at the latest (decisions 0003–0007) |
| M0 Bootstrap | 2 | 2026-12-02 | 2026-12-09 | 1 | — | Rig runner moved to M6 (decision 0002). Exit: `-dev` package `0.0.0-dev+aaeb1b6` answered `/health` on the Pi over the LAN; core RSS 9 MB |
| M1 Thin slice | 6 | 2026-12-09 | 2026-12-09 | <1 | 0.1.0 | Exit on the Pi: 3 Tuya switches (TS0011 ×2, TS0012) re-paired from the UI and toggled from a phone; A→B automation 4/4. Rig: G-04 median 5.4 s (10 runs), G-01 142.8 MB core + Z2M (3 devices, minutes idle), G-05 upper bound p95 283 ms (100 WS commands → device-confirmed state; includes the device round trip). Estimates kept (decision 0008) |
| M3 Devices & data | 5 | 2026-12-09 | 2026-12-12 | <1 | 0.2.0 | Exit on the Pi (`0.0.0-dev+0cb7b6d`): the owner's switches and the TS0044 button paired and fixtures captured; G-07 over 47.3 h with no restart: core 0.86 MB/day + Z2M 2.31 MB/day ≈ 3.2 MB/day written (target ≤ 50), measured from `/proc/<pid>/io`. Other classes get checked when the owner adds such devices (decision 0009). Estimates kept |
| M2 Automations | 7 | | | | 0.3.0 | Moved after M3 (decision 0011) |
| MY Yeelight | 2 | 2026-12-15 | | | 0.4.0 | Pulled forward from Later ([decision 0013](decisions/0013-yeelight-local-adapter.md)); S-5 passed 2026-12-15 |
| MS Sensibo | 1 | 2026-12-16 | | | 0.5.0 | Pulled forward from Later ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)); S-6 2026-12-16: no local route on the Sky, cloud API passes |
| M4 Users & security | 4 | 2026-12-18 | | | 0.6.0 | Code and UI done ([decision 0016](decisions/0016-m4-auth-details.md)). Second security review against dev-guidelines §7 done 2026-12-25 on `bacf37f`, by Claude Code: nothing that blocks the release. Three minor points, open: the UI sends no Content-Security-Policy; until the first admin exists, anyone on the LAN can create it, so onboard right after installing; a damaged CA file is replaced by a new CA with only a log line, and phones must then trust the new one. Authscan (G-19) on a fresh x86 core, 2026-12-25: 0 findings, 210 requests, 77 routes. Deployed to the Pi 2026-12-25 (`0.0.0-dev+bacf37f`): the existing database upgraded from schema 3 to 4 with every row count unchanged and the integrity check ok; core 25 MB + Z2M 124 MB RSS about 20 s after the start (not a G-01 measurement); the first admin was created. Left, on the Pi: authscan, onboarding confirmed from a phone, CA and PWA install on Android and iOS |
| MR Remote access | 3 | 2026-12-25 | | | 0.7.0 | Added after M4 ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). [S-7](spikes/S-7.md) passed 2026-12-25; details in [decision 0017](decisions/0017-remote-access-details.md). Code and UI done 2026-12-25. Authscan of both listeners on a fresh x86 core with a simulated Tailscale: 0 findings, 523 requests, 80 routes. With the real `tailscaled` 1.106.6 on x86, checked up to the sign-in link and signing out. Left: the exit checks on the Pi with a phone, G-01, G-02 and G-07 with remote access on, and the second security review (24 h wait). `v0.7.0` isn't tagged before `v0.6.0` |
| M5 Operations | 4 | | | | 0.8.0 | |
| M6 Packaging & updates | 4 | | | | 0.9.0 | |
| M7 Hardening | 4 + soak | | | | 1.0.0 | |

---

## 5. Rules for changing the plan

1. **Re-estimate at the end of every milestone,** using the scale factor above, and update §3.
2. **If a milestone overruns by more than 50 %,** cut scope before moving the next milestone: move SHOULD-level work, and parts of MUST requirements that have a v1.x fallback, out of v1. Record the cut in `docs/decisions/`.
3. **New ideas don't go into the current milestone.** They go to the v1.x list (§7) through the feature admission rule (requirements §2.3).
4. **A failed guideline gets a fix or a recorded decision** in the milestone where it first fails. It is never deferred quietly to M7.

---

## 6. Risks

| Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|
| Z2M + Node too heavy for 1 GB (G-01) | Medium | High | Done: S-1 measured about 133 MB for Z2M; G-01 raised to 175 MB with Node's default settings ([decision 0005](decisions/0005-stability-over-thinness.md)) |
| Solo bus factor (illness, time) | High | High | Small milestones, each releasable; docs kept current (DC-1); no knowledge only in your head |
| Scope creep ("just one more integration") | High | Medium | Feature admission rule; §5.3; Never/Later lists in requirements §3 |
| A Z2M breaking change mid-project | Medium | Medium | Pinned version; adapter contract tests + fixtures (testing.md §5.4); upgrade only between milestones |
| Hardware not available (coordinators, devices, hub) | Medium | Low | The simulator covers logic; buy hardware by the milestone that needs it (testing.md §6) |
| Usability test fails G-16 | Medium | Medium | Mockups tested on paper with 1–2 people before M3; SD image decision in the pre-work |
| 30-day soak finds a leak late | Medium | Medium | A 72 h mini-soak at the end of M5 and M6 |
| Burn-out at 8–10 h/week for a year | Medium | High | Each milestone is a usable release you can run at home. Celebrate them. The buffer is real. |

---

## 7. After 1.0 (v1.x candidates)

SHOULD items from requirements §4. Each is scheduled into a minor release (at most one per quarter, G-11) after 1.0:
- FR-27 Web Push · FR-07 network map · FR-08 OTA updates · FR-09 groups and bindings
- FR-103 MQTT adapter + HA-compatible discovery export
- FR-37 automation templates · FR-38 scripts
- FR-66 TOTP · FR-83 encrypted backups
- `fan` domain · schedule helper · a ready-made SD image (if not in 1.0)

Later (a future major version), as named exceptions ([decision 0007](decisions/0007-future-device-support.md)):
- none left: Yeelight moved to MY ([0013](decisions/0013-yeelight-local-adapter.md)) and Sensibo to MS ([0014](decisions/0014-sensibo-cloud-adapter.md))
