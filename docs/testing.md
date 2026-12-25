# thin-home-assistant — Test & Benchmark Strategy

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [requirements.md §2, §7](requirements.md#2-guidelines-measurable) · [contracts.md §6](contracts.md#6-contract-testing) · [cicd.md](cicd.md) · [dev-guidelines.md](dev-guidelines.md) |

How thin-HA is tested and how every guideline (G-01…G-22) is measured. The rule is simple: **if a guideline has no automated or written measurement, it doesn't exist.** [cicd.md](cicd.md) decides *when* each test runs. This document decides *what* runs and *how*.

---

## 1. Principles

1. **The simulator first, radios second.** Most tests run against the Z2M-protocol simulator (§5), which is fast, repeatable and needs no hardware. Real radios confirm the simulator is honest (§6).
2. **Measure on the target.** Footprint, latency and wear numbers count only on the reference rig: a Pi 4B limited to 1 GB. Numbers from CI machines only catch regressions.
3. **Every bug gets a test** that fails before the fix.
4. **Deterministic by default.** Tests control time through an injectable clock (no `time.Sleep` in tests), use fixed random seeds, and don't depend on test order.
5. **Synthetic data only.** No real home data in fixtures or logs.

---

## 2. Test levels

| Level | What | Tools | Runs on | Blocks |
|---|---|---|---|---|
| **Unit** | Single packages: automation evaluator, scheduler, mappers, migrations, auth | `go test` (+ `-race`), Vitest for UI logic | CI (x86) | PR merge |
| **Contract** | CT-1–CT-7 ([contracts.md §6](contracts.md#6-contract-testing)) | JSON Schema validator, OpenAPI validator, `oasdiff`, route↔spec check | CI | PR merge |
| **Integration** | The whole core + embedded broker + simulator, driven through the API | Go test harness (`internal/testkit`) | CI | PR merge |
| **End-to-end** | Real UI in a real browser against core + simulator | Playwright (Chromium + WebKit, phone and desktop viewports), axe accessibility checks | CI | PR merge (smoke); nightly (full) |
| **Real-radio** | Pair, control and read every reference device class with real Z2M and real coordinators | Scripted test on the rig + a short manual checklist for physical steps | Rig | Release candidate |
| **Benchmark** | G-01…G-22 numbers (§7) | `bench/*` scripts | CI (indicative) + rig (authoritative) | Nightly regression gate; RC gate |
| **Fault injection** | Coordinator unplug, process kill, power cut, broken update, full disk (§9) | `uhubctl`, smart-plug relay, `kill`, crafted packages | Rig | RC |
| **Soak** | 30 days of simulated traffic, no crash (G-08) | Simulator scenario + health watcher | Rig | Each feature release |
| **Usability** | G-16 first-run test with people (§8) | Written protocol | In person | Before 1.0 and when the first-run flow changes |

---

## 3. Unit tests: what must be covered

| Package | Must cover |
|---|---|
| `automation` | Every trigger, condition and action type; run modes; `for` timing; numeric crossing and re-arming; `unavailable` handling; loop protection. Each rule-format.md example is a test. |
| `scheduler` | DST spring and autumn transitions, sun events at high latitude, restoring after restart within or beyond 5 min (rule-format §6.2), all with a fake clock |
| `adapter/z2m` | Every expose → entity mapping, every domain command → Z2M payload, reconciliation cases (arch §5.5), all using recorded fixtures |
| `adapter/yeelight` | Against the fake Yeelight (`sim/yeelight`, the methods and properties of the owner's `ceilb` and `color4`): pairing, capabilities per model, every light command → method calls, `props` pushes, offline and back at a new address, heartbeat, rate limit, removal |
| `adapter/sensibo` | Against the fake Sensibo API (`sim/sensibo`, modelled on S-6): the key (none, refused, set, removed), pairing from the account, capabilities and values (°F, modes without a target), every climate and display command → AC state, merging within the coalesce window, offline pods, outage tolerance, HTTP 429 with `Retry-After`, removal, errors never carrying the key |
| `store` | Every migration from every earlier schema version; `VACUUM INTO` snapshot; behaviour when the disk is full |
| `history` | Deadband and throttle, batching (flush at 30 s or 500 rows), retention purge |
| `auth` | Password hashing parameters, session expiry, token hashing, rate limiter, CSRF origin check |
| `update` / `backup` | Package verification order (package.md §5.3) with one crafted bad package per check; backup manifest and compatibility rules (versioning.md §5.3) |

Coverage gate: **≥ 80 % of lines** across the core packages listed in G-15 (`automation`, `scheduler`, `adapter/...`, `store`, `history`, `state`, `registry`, `service`, `auth`, `backup`, `update`). Generated code and `cmd/` are excluded.

---

## 4. Integration & end-to-end

- **Test kit** (`internal/testkit`): starts a full core in-process on random ports with a temporary data dir, the embedded broker and an in-process simulator. It provides helpers: `PairDevice(fixture)`, `WaitState(entity, state)`, `Clock.Advance(d)`.
- **End-to-end** (`web/e2e/`): Playwright starts the real `thin-ha` binary with `--sim scenario.json`. It runs at 390×844 (phone) and 1280×800 (desktop), with light and dark themes, in Chromium and WebKit (Safari is the main iOS engine). The setup creates an admin on each shared core, so specs start logged in; specs about users, login and HTTPS start a fresh core per test (`web/e2e/test.ts`). `E2E_PORT` moves the cores, so several runs can go side by side, e.g. one per `--project` (two at a time on 4 cores; with more, tests time out).
- **Smoke suite** (every PR, ≤ 3 min): onboarding → add device → toggle → create an automation with the editor → it fires.
- **Full suite** (nightly): every screen and every state in the [UX mockups](ux.md#3-screen-inventory), and every rule-format type created **through the editor UI** (G-17).
- Every API response in integration and e2e runs is checked against OpenAPI (CT-4).

---

## 5. Simulator (`sim/`)

A small Go program that **acts like Zigbee2MQTT** on the core's embedded MQTT broker. To the core, it's indistinguishable from real Z2M.

### 5.1 What it does
| Z2M behaviour | Simulated |
|---|---|
| `bridge/state`, `bridge/info` | online/offline, coordinator family and firmware |
| `bridge/devices` | Built from **recorded exposes fixtures** of real devices |
| `bridge/event` | `device_joined`, `device_interview` (successful / failed), `device_leave` |
| `bridge/request/*` | `permit_join`, `device/remove`, `backup`, `health_check`, each with a configurable delay or failure |
| `<ieee>` state reports | At configured rates with realistic value patterns (temperature drift, motion bursts, power noise) |
| `<ieee>/set` | Applies the command to the simulated state and reports back after a configurable delay. Records the receive timestamp (used for G-05). |
| `<ieee>/availability` | online/offline, flapping on demand |

### 5.2 Scenarios
JSON files in `sim/scenarios/`:
| Scenario | Use |
|---|---|
| `home-50.json` | 50 devices across all v1 classes, realistic rates (a scenario device's `report: {every, walk, cycle}`). Reference load for G-01, G-02, G-05, G-06, G-07, and the e2e core for every domain's controls and the Settings pages (port 18082). *(M3)* |
| `load-150.json` | 150 devices (`home-50` three times); `bench/scale` adds 200 automations and 5 WebSocket clients (G-22). *(M3)* |
| `flapping.json` | Devices that go offline and online repeatedly: a scenario device's `flap: {every, down}` (FR-05, U-5). *(M3)* |
| `interview-fail.json` | Joins that fail or are unsupported (add-device error states). *(M3)* |
| `pairing-demo.json` | An empty network where a device joins 10 s after permit-join (e2e of the add-device flow). *(M1)* |
| `one-light.json` | One dimmable light: the smoke scenario for unit and integration tests. *(M1)* |
| `rig-like.json` | The reference rig's Tuya switches and remote, plus a light and a contact sensor; three timed joins (successful, unsupported, failed). Local development with `serve --sim`. *(M1)* |

### 5.3 Control API
In M1, tests drive the simulator in-process through Go methods (`Report`, `SetAvailable`, `SetBridgeOnline`, `Leave`, `Received`); the HTTP control API below arrives with the load scenarios.
Local HTTP on the sim, used by tests:
- `POST /scenario`: load a scenario
- `POST /devices/{ieee}/report`: push a state
- `POST /devices/{ieee}/availability`
- `POST /join`: simulate a device joining (fixture name)
- `POST /fault`: `{bridge_offline | slow_set | drop_set | interview_fail}`
- `GET /received`: commands received, with timestamps

### 5.4 Fixtures
`sim/capture` connects to a **real** Z2M on the rig and records `bridge/devices` entries and sample payloads per device model into `sim/fixtures/<vendor>-<model>.json`. These fixtures are the source of truth for the simulator **and** for the adapter unit tests. They are refreshed with every Z2M upgrade (stack.md §5) and the differences reviewed, which is how Z2M API changes get caught.

---

## 6. Reference rig

The rig is the only place where footprint, latency, wear and recovery numbers count.

### 6.1 Hardware
| Item | Spec | Status |
|---|---|---|
| **Target** | Raspberry Pi 4 Model B, `total_mem=1024`, Raspberry Pi OS Lite 64-bit, official PSU | ✅ have |
| Storage | Class A1 SD card, 32 GB, plus a **second** card for restore tests (G-20) | |
| Network | Ethernet to the LAN | |
| **Coordinator 1** | Silicon Labs EZSP (e.g. SONOFF ZBDongle-E) on a USB extension cable | required for M1 |
| Coordinator 2 | TI Z-Stack (e.g. SONOFF ZBDongle-P) | before 1.0 |
| Coordinator 3 | ConBee II or III | before 1.0 |
| **USB hub with per-port power switching** | A model on `uhubctl`'s supported list. Used to "unplug" the coordinator (G-09). | before M5 |
| **Power-cut switch** | A smart plug or relay that the controller can switch, powering the Pi's PSU (G-10) | before M7 |
| **Controller host** | A separate always-on Linux machine (a spare Pi or mini PC; your PC with WSL in the meantime) that runs the GitHub self-hosted runner and drives the target over SSH | before M1 nightly |

**Why a separate controller:** a runner agent on the target would use RAM and CPU and spoil G-01/G-02. A target can't cut its own power for G-10 or check its own recovery either. The target runs only thin-HA and `sshd`.

### 6.2 Reference devices (one per FR-03 class)
| Class | Real device needed? | Rig check |
|---|---|---|
| Light: on/off + dimmable + colour temperature | **Yes** (1 white-ambiance bulb) | When a bulb is added |
| Light: colour | Yes | When a bulb is added |
| Plug with power metering | **Yes** | M3 (owner's plugs) |
| Contact sensor | **Yes** | M3 if the owner has one, else when added |
| Motion/occupancy (+ illuminance) | **Yes** | M3 if the owner has one, else when added |
| Temperature + humidity | **Yes** | M3 if the owner has one, else when added |
| Button / remote | **Yes** | M3 (Tuya TS0044) |
| Cover / blind motor | Yes (before 1.0) | When one is added |
| Thermostat / TRV | Yes (before 1.0) | When one is added |
| Water leak | Yes (cheap) | When one is added |
| Lock | Sim only, unless one is available | — |
| Smoke | Sim only (testing real smoke alarms is impractical) | — |

"Sim only" classes are covered by recorded fixtures of real models. Until a class has its real device, a synthetic fixture stands in. Each class is checked on the rig when its device is added, and every "Yes" row before `1.0.0-rc.1` ([decision 0009](decisions/0009-m3-device-verification.md)).

---

## 7. Benchmark matrix (G-01…G-22)

Every `bench/` script prints exactly one CSV line per measurement:
```
id,value,unit,target,pass,env,commit
G-05,142,ms,250,true,rig,a1b2c3d
```
Frequency: **PR** = every pull request · **N** = nightly · **RC** = every release candidate · **FR** = once per feature release · **M** = manual procedure.

| ID | Measure | Method / script | Target | Env | When |
|---|---|---|---|---|---|
| G-01 | Idle RSS, core + Z2M, 50 devices | `bench/footprint` — `smem` after 1 h idle with `home-50` | ≤ 175 MB | rig | N, RC |
| G-01 (proxy) | Core-only RSS with sim | Same script, core only | ≤ 50 MB | CI | PR |
| G-02 | Idle CPU | `bench/footprint` — `pidstat 60 10` | ≤ 3 % | rig | N, RC |
| G-03 | Installed size | `du -sb` of the extracted package | ≤ 300 MB | CI | every package build |
| G-04 | Cold start → UI + Zigbee ready | `bench/startup` — 10 runs, median | ≤ 15 s | rig | N, RC |
| G-04 (proxy) | Core ready (no Z2M) | Same, core only | ≤ 1 s | CI | PR |
| G-05 | UI command → frame sent | `bench/latency-command` — 1000 WS commands; command sent → `<ieee>/set` frame on the broker, in-process with the simulator (CI) or Z2M serial log (rig) | p95 ≤ 250 ms | CI + rig | PR, N |
| G-06 | Report → actions dispatched | `bench/latency-automation` — 1000 reports; report published on the broker → automation action dispatched, in-process with the simulator (CI) or trace timestamps (rig) | p95 ≤ 100 ms | CI + rig | PR, N |
| G-07 | Disk writes per day | `bench/writes` — `/proc/<pid>/io` `write_bytes` with `home-50` after a 5.5 min warm-up, extrapolated to a day (default 15 min; `WRITES_S=86400` for 24 h); core only in CI, core + Z2M on the rig | ≤ 50 MB/day | CI (`make bench-load`) + rig | N (extrapolated), RC (24 h) |
| G-08 | Uptime without crashes | Soak: `home-50` + random commands and automations for 30 days; watcher checks `/health` every minute | 30 days, 0 restarts | rig | FR |
| G-09 | Self-recovery | `bench/faults` — coordinator off/on (`uhubctl`), `kill -9` core, kill Z2M, drop the network | Working ≤ 60 s, no manual step | rig | N (subset), RC (all) |
| G-10 | Power-cut safety | `bench/powercut` — 100 cycles: random cut while under load, boot, integrity check + config diff | 0 corruptions | rig | FR |
| G-11 | Release cadence | Release log check | ≤ 1 feature release / quarter | — | M (at release) |
| G-12 | No breaking changes | Upgrade tests from every earlier schema + CT-5 | 0 breaking | CI | PR |
| G-13 | Direct deps | Manifest check vs `docs/dependencies.md` | ≤ 15 | CI | PR |
| G-14 | Core LOC | `cloc` on core packages | ≤ 25 000 | CI | PR |
| G-15 | Coverage | `go test -cover` on the core packages | ≥ 80 % | CI | PR |
| G-16 | First-run usability | §8 protocol | ≤ 15 min, ≥ 4 of 5 succeed | people | M |
| G-17 | No-code automations | e2e: build every rule type through the editor UI | 100 % of types | CI | N |
| G-18 | Offline | Rig with the WAN blocked (firewall): full e2e smoke + automations | All v1 features | rig | N |
| G-19 | Security | `bench/authscan` — every route without auth → 401 (except the public list); no default credentials; TLS present; a change from a foreign origin refused. The same on the remote listener (FR-67): the setup answers 404, LAN sessions are refused, guessing passwords doesn't lock logins at home. `AUTHSCAN_HOST=…` scans the Pi, `AUTHSCAN_REMOTE=…` also its public address | 0 findings | CI + rig | PR, RC |
| G-20 | Backup → restore on a new Pi | `bench/restore` — back up, swap SD card, install, restore, devices respond | ≤ 5 min, no re-pairing | rig | RC |
| G-21 | Update rollback | `bench/update` — install a deliberately broken signed test package; check rollback | ≤ 2 min | rig | N, RC |
| G-22 | Scale | `bench/scale` — `load-150` + 200 automations + 5 WS clients (`tools/wsload`) for 60 s; re-check G-01 (≤ 200 MB) and G-05 (command ack p95) | Within targets | CI (`make bench-load`, core only) + rig | N |

Regressions: nightly results are stored ([cicd.md §7](cicd.md#7-benchmark-history)). A value more than 10 % worse than the 7-day median fails the nightly run, even if it is still within target, so slow drift is caught early.

---

## 8. Usability test (G-16)

- **Participants:** 5 people who have never used Home Assistant or thin-HA. Comfortable with a phone. At least 2 have never used a terminal.
- **Setup:** a blank SD card, a Pi 4B, a coordinator, one bulb in its box, a laptop with Raspberry Pi Imager installed, and the printed one-page install guide.
- **Task:** "Make this bulb turn on from your phone." No help unless they are stuck for more than 3 minutes (which counts as a failure of that step).
- **Measure:** time per step ([ux.md §4](ux.md#4-first-run-walkthrough-g-16--15-min-no-cli)), where people got stuck, and what they said.
- **Pass:** ≥ 4 of 5 finish in ≤ 15 min.
- **CLI exception (until an SD image exists):** pasting the given install command block is allowed. Typing any other command counts as a failure ([ux.md §4](ux.md#4-first-run-walkthrough-g-16--15-min-no-cli)).
- **Output:** `docs/acceptance/G-16-<date>.md` with the raw times and the findings, each turned into an issue.

---

## 9. Fault injection & soak details

| Fault | How | Expected (arch §11) |
|---|---|---|
| Coordinator unplugged 30 s, then replugged | `uhubctl -a off/on -p <port>` | Banner within 15 s; working ≤ 60 s after replug |
| Core killed | `kill -9` | systemd restart; working ≤ 45 s |
| Z2M killed | `kill -9` on the child | Supervisor restart ≤ 30 s |
| Z2M hung | `kill -STOP` | Health probe kills and restarts it ≤ 3 min |
| Power cut under load | Smart plug off 5 s, on | Boots; WAL recovers; 0 config differences; ≤ 30 s of history lost |
| Disk full | Fill the data partition with a file | Read-only mode, control still works, notification |
| Broken update | Signed test package whose core exits at start | Rollback ≤ 2 min, notification |
| Clock jump | `date -s` ±2 h | Time triggers follow; no burst of missed triggers |
| Automation loop | An automation that toggles its own trigger | Paused after 20 runs / 10 s |

The soak (G-08) runs the `home-50` scenario plus a random command every 10 s and 30 automations for 30 days, while the controller records RSS, CPU and writes hourly. **Any** restart or RSS growth over 10 % from day 1 to day 30 is a failure, since it points to a leak.

---

## 10. Policies

- **Flaky tests:** quarantined (moved to a `flaky` tag that doesn't block merges) within 24 h, with an issue. Fixed or deleted within 2 weeks. The quarantine list is in CI output.
- **Test data:** synthetic only. Device fixtures are scrubbed of IEEE addresses from real homes (the capture tool replaces them).
- **Time:** all time-dependent code takes a `Clock` interface. Tests never sleep for real time beyond 100 ms.
- **Test speed:** unit + contract + integration ≤ 5 min in CI. The e2e smoke suite ≤ 3 min.
- **Where results live:** CI artifacts, plus the bench history ([cicd.md §7](cicd.md#7-benchmark-history)). Manual procedures write to `docs/acceptance/`.
