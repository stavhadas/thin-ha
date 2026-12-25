# thin-home-assistant — Requirements

| | |
|---|---|
| Status | Draft v0.2 |
| Related | [arch.md](arch.md) · [stack.md](stack.md) · [versioning.md](versioning.md) · [package.md](package.md) |
| Date | 2026-11-29 |
| Scope | v1 (Zigbee-first hub for Raspberry Pi) |

---

## 1. Purpose & scope

### 1.1 Problem
Home Assistant (HA) can do nearly anything, and that has a cost:
- **Size.** About 3000 integrations, an add-on platform, voice, energy, cloud and more. Most installations use a small part of it.
- **Churn.** A feature release every month, frequent breaking changes and deprecations, and many patch releases. Owners have to keep reading release notes and fixing configs.
- **Weight.** A typical HA OS install uses hundreds of MB of RAM, wears out SD cards through the recorder, and depends on a deep chain of Python packages that fail in many ways.

### 1.2 Goal
**thin-HA** is a small, stable, local-only home hub for a Raspberry Pi. It covers the jobs most users actually have:

1. **Connect** Zigbee devices.
2. **Control** them from a phone or a browser.
3. **Automate** them with simple rules.
4. **Trust** it: it keeps running for months without anyone looking after it.

### 1.3 Target user
- A home owner with **5–100 Zigbee devices**, who is not a developer.
- Comfortable flashing an SD card and opening a web page. Not expected to use SSH, YAML or Docker.

### 1.4 Non-goals
- Competing with HA on breadth of integrations.
- A plugin or add-on marketplace that runs third-party code.
- Cloud services, accounts or telemetry.
- Native mobile apps.
- Voice assistants, LLM agents, cameras and media.

### 1.5 Fixed decisions
| Decision | Value |
|---|---|
| v1 radio protocol | Zigbee only, via a USB coordinator. The device layer is pluggable for later protocols. |
| Minimum hardware | Raspberry Pi 4, 1 GB RAM, 64-bit Raspberry Pi OS Lite, SD card or USB SSD |
| Implementation stack | Not fixed by this document. Chosen in a design doc, within the limits in §2 and §6. |
| Phone experience | One responsive web UI that installs as a PWA |

### 1.6 Glossary
| Term | Meaning |
|---|---|
| **Coordinator** | The USB Zigbee radio that forms and runs the Zigbee network. |
| **Device** | A physical Zigbee node, for example a bulb or a sensor. |
| **Entity** | One controllable or observable function of a device, for example a light, a temperature reading or a button. A device has 1..n entities. |
| **Domain** | The type of an entity (light, switch, sensor, …). The domain decides which states and commands the entity has. |
| **Area** | A room or zone that groups devices, for example "Kitchen". |
| **Automation** | A rule: *when* a trigger happens, *if* the conditions hold, *then* run the actions. |
| **Scene** | A saved set of target states that are applied together. |
| **Helper** | A virtual entity with no hardware behind it (a toggle or a timer). |

Requirement keywords **MUST**, **SHOULD** and **MAY** follow RFC 2119.

---

## 2. Guidelines (measurable)

These guidelines are the project's constitution. Each one has a metric, a target and a way to measure it. Every release candidate is measured against **all** of them on the reference rig (§7). A release ships only if all of them pass.

### 2.1 Principles
1. **Less is the feature.** Every capability must justify its cost in RAM, code, dependencies and maintenance.
2. **Stability over novelty.** Releases are rare. Nothing breaks within a major version.
3. **Local first.** Everything works with no internet connection.
4. **Recover by itself.** Unplugging, power loss and radio glitches are recovered from without a human.
5. **Protect the SD card.** Writes are budgeted the same way RAM is.
6. **No-code by default.** Normal use never needs a terminal or a text config.
7. **Stability over thinness.** Footprint guidelines steer design and catch regressions. They are never met by capping resources or trading speed or robustness for memory, and thin-HA doesn't restrict the OS or the hardware to look thinner ([decision 0005](decisions/0005-stability-over-thinness.md)).

### 2.2 Guideline table

| ID | Area | Guideline | Target | How measured |
|---|---|---|---|---|
| G-01 | Footprint | Idle memory (sum of RSS) with 50 Zigbee devices | ≤ 175 MB across all thin-HA processes (raised from 150 MB after spike S-1, [decision 0005](decisions/0005-stability-over-thinness.md)); ≤ 250 MB while remote access is on ([decision 0017](decisions/0017-remote-access-details.md)) | `smem` / `ps` on the reference rig after 1 h idle; CI benchmark |
| G-02 | Footprint | Idle CPU with 50 devices reporting normally | ≤ 3 % average over 10 min (one Pi 4 core = 100 %) | `pidstat 60 10` |
| G-03 | Footprint | Installed size (excluding the OS) | ≤ 300 MB, including the bundled Node.js runtime, Zigbee2MQTT and Tailscale (raised from 150 MB in v0.2; confirmed by spike S-1 at about 217 MB, [S-1](spikes/S-1.md)) | `du -sh` of the install directory |
| G-04 | Startup | Time from service start until the UI is reachable and the Zigbee network is up | ≤ 15 s | timed boot script, median of 10 runs |
| G-05 | Latency | UI command → Zigbee frame sent to the coordinator | p95 ≤ 250 ms | automated end-to-end test, 1000 iterations |
| G-06 | Latency | Device report received → automation actions dispatched | p95 ≤ 100 ms | internal trace timestamps, 1000 events |
| G-07 | SD wear | Disk writes in steady state with 50 devices | ≤ 50 MB/day (Z2M's share ≤ 18 MB/day, the core's ≤ 32 MB/day, [decision 0003](decisions/0003-z2m-write-budget.md)) | `/proc/<pid>/io` `write_bytes` over 24 h |
| G-08 | Stability | Uptime without crashes or restarts under simulated load | ≥ 30 days | soak rig with a device-traffic simulator |
| G-09 | Stability | Recovery after the coordinator is unplugged and replugged, the network drops, or power is lost | Fully working in ≤ 60 s, no manual step | fault-injection test suite |
| G-10 | Data safety | Config or state corrupted by a sudden power cut | 0 in 100 power-cut cycles | relay-driven power-cut test |
| G-11 | Release | Release cadence | ≤ 1 feature release per quarter. Patch releases only for security or bug fixes. | release log |
| G-12 | Compatibility | Breaking changes to config, automations or the public API within a major version | 0. Each stored item carries a schema version and migrates automatically. | migration tests against every earlier schema version |
| G-13 | Dependencies | Direct runtime dependencies | ≤ 15. Each is pinned and has a written reason in `docs/dependencies.md`. | CI manifest check |
| G-14 | Code size | Core code (excluding UI and tests) | ≤ 25 000 LOC. Going over it needs a recorded decision. | `cloc` in CI |
| G-15 | Quality | Line coverage of the core (engine, storage, Zigbee adapter) | ≥ 80 % | CI coverage gate |
| G-16 | Usability | From a fresh flash to the first device paired and controllable, for a non-expert | ≤ 15 min, no CLI | moderated usability test, n ≥ 5, ≥ 4 succeed |
| G-17 | Usability | v1 automation features usable without editing text or code | 100 % of the v1 trigger, condition and action types | feature checklist |
| G-18 | Offline | Features that work with the WAN unplugged | 100 % of v1 features (time comes from an RTC or the last known time, see NFR-08) | test with the WAN cut |
| G-19 | Security | Default credentials and endpoints without auth | 0 of each. HTTPS available (self-signed certificate by default). | security checklist and automated endpoint scan |
| G-20 | Backup | Full backup and restore onto a new Pi | One file; restore ≤ 5 min; Zigbee network keeps working without re-pairing | restore test |
| G-21 | Update | A failed update (health check fails after the update) | Automatic rollback to the previous version in ≤ 2 min | update fault-injection test |
| G-22 | Scale | Maximum supported size | 150 devices, 200 automations, 5 UI clients at once, with G-01 ≤ 200 MB and G-05 still met (the 200 MB figure is re-set when first measured, [decision 0005](decisions/0005-stability-over-thinness.md)) | load test with the simulator |

### 2.3 Feature admission rule
A feature, integration or dependency is added **only if** every item below is true. The checklist goes into the PR description.

- [ ] It serves at least one core job from §1.2 (connect, control, automate, trust).
- [ ] It is likely to be used by most of the target users, or it is needed by a feature that is.
- [ ] After it is added, G-01 to G-22 still pass on the reference rig (the benchmark output is attached).
- [ ] It does not need a breaking change (G-12).
- [ ] It adds no new runtime dependency, or the dependency fits within G-13 and has a written reason.
- [ ] Its configuration can be done in the UI (G-17).

A feature that fails any item goes to "Later" or "Never" in §3.

---

## 3. Home Assistant feature inventory

Every major HA capability, grouped by category. Each has a verdict:
**v1** = in the first release · **v1.x** = after the first release, without breaking changes · **Later** = possible in a future major version · **Never** = deliberately left out.

### 3.1 Device connectivity
| HA capability | Verdict | Reason |
|---|---|---|
| Zigbee (ZHA / Zigbee2MQTT) | **v1** | Main reason users run a hub. Cheap, local, many devices. |
| MQTT (Tasmota, ESPHome-MQTT, Shelly-MQTT) | v1.x | Low cost to add as a second adapter, and covers DIY and Wi-Fi devices. |
| Matter / Thread / OpenThread Border Router | Later | Heavy stack (IPv6, commissioning, border router). The standard is still changing. |
| Z-Wave (Z-Wave JS) | Later | Smaller and mostly US user base. |
| ESPHome native API | Later | MQTT covers it in the meantime. |
| Bluetooth / BLE and BT proxies | Later | Scanning is CPU-heavy and support varies by device. |
| HomeKit Controller / HomeKit Bridge | Never | Apple ecosystem bridge. Out of scope. |
| Yeelight (local LAN protocol) | **v1** (milestone MY) | Exception to the Wi-Fi row below: the owner's ceiling lights and bulb. A second adapter behind AC-04, local only, with pairing from the hub and no cloud ([decision 0007](decisions/0007-future-device-support.md), [decision 0013](decisions/0013-yeelight-local-adapter.md)). |
| Sensibo (cloud API; controls the owner's AC) | **v1** (milestone MS) | Exception to the cloud row below: the owner's Sky pods have no local interface ([S-6](spikes/S-6.md)). A third adapter behind AC-04; the API key is stored by the core. Works only with internet, so it is exempt from G-18, and its failure affects only its own devices ([decision 0007](decisions/0007-future-device-support.md), [decision 0014](decisions/0014-sensibo-cloud-adapter.md)). |
| Local Wi-Fi integrations (Hue bridge, Shelly HTTP, …) | Never | Each one is its own maintenance burden. Use Zigbee or MQTT instead. |
| Cloud integrations (Tuya, Google, weather, …) | Never | Against the local-first principle. Breaks when vendors change their APIs. |

### 3.2 Discovery & onboarding
| HA capability | Verdict | Reason |
|---|---|---|
| Onboarding wizard (first admin, location, timezone) | **v1** | Needed for G-16. |
| USB discovery of the coordinator | **v1** | The coordinator is detected automatically, so no port has to be typed in. |
| Integration config flows | Never (as a framework) | thin-HA has one fixed adapter set, so it needs no generic flow engine. |
| zeroconf / SSDP / DHCP discovery of network devices | Never | No network integrations. mDNS is used only to advertise the hub (`thin-ha.local`). The one exception is Yeelight's own discovery on 239.255.255.250:1982, part of the Yeelight adapter ([decision 0013](decisions/0013-yeelight-local-adapter.md)). |

### 3.3 Data model
| HA capability | Verdict | Reason |
|---|---|---|
| Devices and entities, with registries | **v1** | Core abstraction. |
| Areas | **v1** | Main way users organise the UI. |
| Floors, labels | Never | Areas are enough for the target size. |
| Domains: light, switch, binary_sensor, sensor, button/event, cover, climate, lock | **v1** | These match the common Zigbee device types. |
| Domain: fan | v1.x | Few Zigbee fans exist. |
| Domains: media_player, camera, vacuum, alarm_control_panel, water_heater, lawn_mower, … | Never | No Zigbee devices of these types, or out of scope. |
| Entity customization (rename, icon, hide) | **v1** | Low cost and needed for a clean UI. |

### 3.4 Helpers
| HA capability | Verdict | Reason |
|---|---|---|
| Toggle (input_boolean) | **v1** | Modes such as "guest mode" or "vacation". |
| Timer | **v1** | Needed for patterns like "turn off after N min". |
| Counter, input_number, input_select, input_text, input_datetime, input_button | Later | Rarely used by the target user. |
| Schedule helper | v1.x | Covered by time triggers in v1. |
| Groups (light/switch groups) | v1.x | Zigbee groups give the same result in the radio. See §3.17. |
| Template entities, derivative, utility meter, threshold, statistics, integral | Never | Power-user features. They need a template engine. |

### 3.5 Automation
| HA capability | Verdict | Reason |
|---|---|---|
| Automations (trigger → condition → action) | **v1** | Core job. |
| Visual automation editor | **v1** | G-17. |
| Scenes | **v1** | Simple and very common. |
| Automation trace / debugger | **v1** (last run only) | Users need to see why a rule did or didn't run. |
| Sun (sunrise/sunset) and time triggers | **v1** | Most common triggers. |
| Scripts (reusable action sequences) | v1.x | Scenes and automations cover most cases. |
| Blueprints | v1.x (as "automation templates") | Lets users share rules without writing code. |
| Jinja2 templates | Never | A large source of complexity and breakage. Structured conditions are used instead. |
| Python scripts, AppDaemon, Node-RED add-on | Never | Arbitrary code. External tools can use the API instead (§4.11). |

### 3.6 User interface
| HA capability | Verdict | Reason |
|---|---|---|
| Auto-generated dashboard (grouped by area) | **v1** | No-code. Works the moment a device is paired. |
| Favorites / pinned entities | **v1** | The phone home screen use case. |
| Responsive PWA | **v1** | The phone experience (§1.5). |
| Light/dark theme (follows the system) | **v1** | Low cost. |
| Custom dashboards with cards (Lovelace) | Later (a simple layout editor) | Large surface area. Auto-generated dashboard plus favorites first. |
| Custom card ecosystem, custom themes | Never | Third-party frontend code. |
| Map, calendar, to-do/shopping list, media browser | Never | Not part of the core jobs. |
| Developer tools (states, services, template, events) | Never (replaced by the entity detail page and the API) | Power-user features. |

### 3.7 Data & history
| HA capability | Verdict | Reason |
|---|---|---|
| Recent state history per entity (graph) | **v1** (≤ 7 days) | "When did the door open?" is a common question. |
| Logbook / event log | **v1** (≤ 7 days) | Same reason. |
| Long-term statistics | Later | Downsampled data fits G-07, but it is not a core job. |
| Energy, water and gas dashboards | Later | Valuable, but large. |
| Multiple DB backends (MariaDB, Postgres) | Never | One embedded store only (§6). |

### 3.8 Users & presence
| HA capability | Verdict | Reason |
|---|---|---|
| Users with admin / user roles, login, sessions | **v1** | Needed for security (G-19) and for family members. |
| MFA (TOTP) | v1.x | Low priority on the LAN. Recommended once remote access is on; remote logins get their own limits instead (FR-67, [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). |
| Persons, zones, device trackers, presence | Later | Needs phone location, and the PWA can't do background location well. |

### 3.9 Mobile
| HA capability | Verdict | Reason |
|---|---|---|
| Native companion apps | Never | The PWA replaces them (§1.5). |
| Push notifications to the phone | v1.x (Web Push) | Depends on the browser, and iOS needs the PWA installed. |
| Phone sensors, widgets, watch apps, NFC tags | Never | Need native apps. |

### 3.10 Notifications
| HA capability | Verdict | Reason |
|---|---|---|
| In-app notifications (UI inbox) | **v1** | Target for the automation "notify" action. Needs no internet. |
| Web Push | v1.x | See §3.9. |
| Notify platforms (email, Telegram, SMS, …) | Later (at most 1–2, chosen when needed) | Each one is an outbound integration. |

### 3.11 Remote access & ecosystems
| HA capability | Verdict | Reason |
|---|---|---|
| Nabu Casa cloud / remote UI | Never | Cloud service. |
| Remote access in general | **v1** (milestone MR) | Built in, off by default: a public link through Tailscale Funnel needs no VPN app on the phone; a private, tailnet-only mode is the VPN fallback. No project-run cloud ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). |
| Alexa / Google Assistant bridges | Never | Cloud. |
| Webhooks (inbound) | Later | Useful for integrations, but they increase the attack surface. |

### 3.12 Voice & AI
| HA capability | Verdict | Reason |
|---|---|---|
| Assist, wake word, STT/TTS, LLM agents | Never (v1) / Later at most | Heavy on CPU and RAM. Not a core job. |

### 3.13 Platform
| HA capability | Verdict | Reason |
|---|---|---|
| Custom OS image (HA OS) | Later (a pre-built SD image) | v1 installs onto stock Raspberry Pi OS Lite with one installer script or package. |
| Supervisor, add-on store | Never | A main cause of HA's complexity. |
| Several install types | Never | Only one supported install type. |
| HACS / custom integrations | Never | Arbitrary third-party code breaks stability guarantees. |
| One-click update | **v1** | With rollback (G-21). |

### 3.14 Operations
| HA capability | Verdict | Reason |
|---|---|---|
| Backup and restore (single file) | **v1** | G-20. |
| Scheduled automatic local backups | **v1** (keep the last N, default 7) | Low cost. A protection against user mistakes. |
| Encrypted backups / cloud backup locations | v1.x (encryption) / Never (cloud) | |
| Logs viewer | **v1** | Support and debugging. |
| System health page (CPU, RAM, disk, uptime, coordinator status) | **v1** | Makes the G-xx metrics visible to users. |
| Repairs / diagnostics download | v1.x (diagnostics bundle) | Support. |
| Analytics / telemetry | Never | Privacy. |
| Network configuration from the UI | Later | The OS handles it in v1. |

### 3.15 Media & cameras
| HA capability | Verdict | Reason |
|---|---|---|
| Cameras, streams (go2rtc), image processing, media players, TTS | Never | Out of scope and heavy. |

### 3.16 APIs & configuration
| HA capability | Verdict | Reason |
|---|---|---|
| REST API | **v1** | Versioned and documented. Used by the UI and by scripts. |
| WebSocket API (live state) | **v1** | Used by the UI. |
| Long-lived access tokens | **v1** | For external scripts and Node-RED. |
| Internal event bus | **v1** (internal) | Not exposed as a general-purpose API. |
| YAML configuration, packages, secrets.yaml | Never | Config lives in the UI and the datastore. Export/import uses JSON. |
| HA-compatible MQTT discovery export | v1.x | Lets thin-HA run next to HA or other tools. |

### 3.17 Zigbee-specific
| HA capability | Verdict | Reason |
|---|---|---|
| Pairing (permit join), interview, remove, rename | **v1** | Core job. |
| Device availability (online/offline) | **v1** | Users need to see dead devices. |
| Coordinator backup and migration to a new coordinator | **v1** | Avoids re-pairing every device (G-20). |
| Support for the common coordinator families (Silicon Labs EZSP / Ember, TI Z-Stack, ConBee/deCONZ) | **v1** | Covers almost all sticks sold. |
| Device quirks / converters database | **v1** (for supported device classes) | Needed for real-world devices. The source of the quirks is decided in the design doc. |
| Network map | v1.x | Useful for troubleshooting weak meshes. |
| OTA firmware updates | v1.x | Useful, but some vendors' OTA is unreliable. |
| Zigbee groups and direct bindings | v1.x | A remote can control a bulb directly, even when the hub is down. |
| Channel change / advanced network settings | Later | Rarely needed. |

---

## 4. Functional requirements (selected feature set)

Requirements are grouped by area. **M** = MUST (v1), **S** = SHOULD (v1.x).

### 4.1 Zigbee
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-01 | M | The system detects a supported USB coordinator and forms or resumes the Zigbee network with no manual configuration. | With one supported stick plugged in on a fresh install, the network is up and shown in System Health within G-04. A stick whose firmware Z2M doesn't support is reported in System Health with the minimum version and a link to the flashing guide ([decision 0004](decisions/0004-spike-platform-findings.md)). |
| FR-02 | M | The user can start pairing from the UI ("Add device"). Permit-join stays open for a configurable time (default 120 s) with a visible countdown. | A bulb, a plug and a sensor each appear in the UI within 60 s of being reset, with entities created. |
| FR-03 | M | The system interviews newly joined devices and creates entities for the supported device classes: on/off and dimmable lights, colour-temperature and colour lights, plugs/switches (incl. power metering if present), contact, motion/occupancy, temperature, humidity, illuminance, battery, buttons/remotes (as events), covers/blinds, thermostats/TRVs, locks, water leak, smoke. | For each class, a reference device from the test list is paired and its entities read and/or control correctly. |
| FR-04 | M | The user can rename a device, assign it to an area, and remove it (with a Zigbee leave request). | A removed device disappears from the UI and can be paired again. |
| FR-05 | M | The system tracks device availability. A mains-powered device is marked offline after ≤ 10 min without communication, a battery device after ≤ 25 h. Both are configurable. | Unplugging a mains device shows it as offline within 10 min. |
| FR-06 | M | The system backs up the coordinator network state (keys, PAN ID, channel, device table) automatically and includes it in the system backup. | Restoring onto a new coordinator of the same family brings back all devices without re-pairing. |
| FR-07 | S | Zigbee network map (nodes, links, LQI). | The map shows all routers and end devices with link quality. |
| FR-08 | S | OTA firmware updates for devices with a known update source, started by the user only. | One reference device updates successfully. The UI shows progress. |
| FR-09 | S | Zigbee groups and direct bindings (remote → bulb) configurable in the UI. | A bound remote controls the bulb while thin-HA is stopped. |

### 4.2 Data model
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-10 | M | Model: Area 1—n Device 1—n Entity. Each entity has a domain, a state, attributes, a last-changed timestamp and an availability value. | The API returns this model for every entity. |
| FR-11 | M | Entity names, icons and visibility can be edited. Entity IDs stay the same after a rename. | Renaming a device keeps its automations working. |
| FR-12 | M | Supported domains in v1: `light`, `switch`, `binary_sensor`, `sensor`, `event` (buttons), `cover`, `climate`, `lock`, plus helpers `toggle` and `timer`. | Each domain has documented states, attributes and commands. |

### 4.3 Control UI
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-20 | M | One responsive web UI, usable from 360 px to 1920 px wide, that installs as a PWA on Android and iOS. | Lighthouse PWA "installable" passes; manual check on one iOS and one Android device. |
| FR-21 | M | Home view generated automatically, grouped by area, with a Favorites section at the top. | A newly paired device shows up in its area with no manual step. |
| FR-22 | M | Controls for each domain: on/off, brightness, colour temperature, colour, cover open/close/stop/position, thermostat target and mode, lock/unlock (with confirmation). | Every control works against a reference device and meets G-05. |
| FR-23 | M | State updates are pushed live to all open clients. | A change made on one client shows on another within ≤ 1 s (p95). |
| FR-24 | M | Entity detail page: current state, attributes, history graph, recent events, the automations that use the entity. | |
| FR-25 | M | Light and dark themes that follow the OS setting. | |
| FR-26 | M | An inbox for in-app notifications from automations, with an unread count. | |
| FR-27 | S | Web Push notifications to installed PWAs. | A notify action reaches a locked Android phone with the PWA installed. |

### 4.4 Automations
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-30 | M | A visual editor to create, edit, enable/disable, duplicate and delete automations, with no text editing. | G-17. |
| FR-31 | M | **Triggers:** entity state change (from/to, optional "for N duration"); button/event fired; time of day (optionally on chosen weekdays); sunrise/sunset with offset; numeric value above/below a threshold. | One test automation per trigger type fires correctly. |
| FR-32 | M | **Conditions:** entity state; numeric comparison; time window and weekdays; before/after sunrise or sunset; AND / OR / NOT groups. | One test per condition type. |
| FR-33 | M | **Actions:** entity command; apply scene; delay; wait until a state is reached (with a timeout); in-app notify; set a toggle helper; start or cancel a timer; if/else branch. | One test per action type. |
| FR-34 | M | Run mode for each automation: `single` (default) or `restart`. | A second trigger while the automation is running behaves as documented. |
| FR-35 | M | "Run now" button and a last-run trace that shows the trigger, each condition result and each action result with timestamps. | A user can see why an automation didn't run. |
| FR-36 | M | Automations survive a restart. Pending delays and timers are restored if they have not expired yet. | Restart during a 10-minute delay; the action still runs on time (±5 s). |
| FR-37 | S | Export/import of automation templates (JSON), with placeholders for entities. | A template exported from one hub imports into another, and the user maps the entities. |
| FR-38 | S | Scripts: named, reusable action sequences that automations and the UI can call. | |

### 4.5 Scenes & helpers
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-40 | M | Create a scene by capturing the current state of chosen entities, then edit it. Apply it from the UI or an automation. | Applying a 10-light scene meets G-05 for each light. |
| FR-41 | M | Toggle helper (virtual on/off). | |
| FR-42 | M | Timer helper (start, pause, cancel; "finished" event). | A timer survives a restart (FR-36). |

### 4.6 History & logs
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-50 | M | Record state changes and events for up to 7 days (configurable, 1–30 days), within the G-07 write budget. | 24 h with 50 devices stays ≤ 50 MB written. |
| FR-51 | M | History graph for each entity (line for numbers, timeline for on/off states). | |
| FR-52 | M | Event log ("logbook") that can be filtered by area, device and time. | |
| FR-53 | M | System log viewer with level filter and download. | |

### 4.7 Users & security
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-60 | M | The onboarding wizard creates the first admin account. No default credentials exist. | G-19. |
| FR-61 | M | Roles: **admin** (everything) and **user** (control and view, no system or device-management changes). | A user-role session gets 403 from admin endpoints. |
| FR-62 | M | Session login with secure, HTTP-only cookies; logout; list and revoke active sessions. | |
| FR-63 | M | Long-lived API tokens, created and revoked by an admin. | |
| FR-64 | M | HTTPS with an automatically generated self-signed certificate. The user can upload their own certificate. HTTP can be turned off. | |
| FR-65 | M | Login rate limiting (≤ 10 failed attempts per 5 min per IP, then a lockout). | Brute-force test. |
| FR-66 | S | TOTP two-factor authentication. | |
| FR-67 | M | Remote requests ([FR-73](#48-setup--settings)) arrive on their own loopback-only listener and get a stricter policy: only the hub's remote host name is accepted; onboarding is never served; a per-account lockout and a global remote login limit apply on top of FR-65, without locking LAN logins; sessions are marked `lan` or `remote` in the session list, and remote ones expire after 7 days idle; API tokens are LAN-only unless an admin allows one remotely; each new remote login sends a system notification; an admin can turn off admin changes from remote sessions ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). | G-19 endpoint scan of both listeners; brute-force test on the remote listener; onboarding answers 404 remotely. |

### 4.8 Setup & settings
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-70 | M | Onboarding wizard: admin account → location (for sun times) → timezone → coordinator detection → "add your first device". | G-16. |
| FR-71 | M | The hub advertises itself as `thin-ha.local` over mDNS. | It is reachable by name from a phone on the same LAN. |
| FR-72 | M | A settings page for location, timezone, units (metric/imperial), history retention and backup schedule. | |
| FR-73 | M | Remote access, off by default, set up and turned off entirely from the UI: sign in to Tailscale, then choose **public link** (Tailscale Funnel; no VPN app on the phone) or **private** (only devices in the user's tailnet). The screen shows the status, the remote URL and a QR code to open it on a phone ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). Needs the internet, so it is exempt from G-18; when it is down, only remote access stops. | A phone on mobile data with no VPN app logs in and toggles a light; with the internet cut, only remote access stops and it recovers by itself. |

### 4.9 Backup & restore
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-80 | M | One-click backup to a single downloadable file containing config, automations, scenes, users, the Zigbee network state, and (optionally) history. | G-20. |
| FR-81 | M | Restore from a file, both in the onboarding wizard and in settings. | Restoring onto a new Pi + coordinator gives a working system in ≤ 5 min. |
| FR-82 | M | Scheduled automatic local backups. The last N are kept (default 7). | |
| FR-83 | S | Backups encrypted with a password. | |

### 4.10 Updates
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-90 | M | The UI shows when an update is available. Only the admin starts an update (one click). There is no automatic install. | |
| FR-91 | M | A backup is taken automatically before each update. If the health check fails after the update, the previous version is restored automatically. | G-21. |
| FR-92 | M | Release notes appear in the UI before the update. Each release states "breaking changes: none" within a major version (G-12). | |
| FR-93 | M | Offline update by uploading a release file. | An update works with no WAN access. |

### 4.11 API
| ID | Pri | Requirement | Acceptance criteria |
|---|---|---|---|
| FR-100 | M | Versioned REST API (`/api/v1/…`) for entities, commands, areas, automations, scenes, history and system. Described by an OpenAPI document. | The UI uses only the public API. |
| FR-101 | M | WebSocket API for state subscriptions and commands. | Used by the UI (FR-23). |
| FR-102 | M | All API endpoints need authentication (session or token), except the health endpoint, which reveals no data. | G-19 endpoint scan. |
| FR-103 | S | MQTT adapter (connect to an external broker; optional HA-compatible discovery export). | A Tasmota plug appears as a switch entity. |

---

## 5. Non-functional requirements

| ID | Requirement | Related guideline |
|---|---|---|
| NFR-01 | Platform: Raspberry Pi 4 (1 GB+) and Pi 5, Raspberry Pi OS Lite 64-bit (current stable). Other aarch64 Debian systems MAY work but are not supported. | — |
| NFR-02 | Resource use within G-01 to G-04 at the 50-device reference load, and within the G-22 limits at maximum scale. | G-01–G-04, G-22 |
| NFR-03 | Writes are batched and coalesced. Frequently changing values (such as power readings) are throttled before storage. Logs go to a size-limited ring (in RAM or a capped file). | G-07 |
| NFR-04 | Every persisted write is atomic (write-ahead log or write-then-rename). The system starts cleanly after any power cut. | G-10 |
| NFR-05 | The service is supervised by the OS (for example systemd) with automatic restart and a watchdog. The Zigbee adapter reconnects with backoff. | G-08, G-09 |
| NFR-06 | Security: auth on every endpoint, passwords hashed with a modern KDF (argon2id / scrypt / bcrypt), CSRF protection for cookie sessions, no secrets in logs, the service runs as an unprivileged user with only serial-port access. | G-19 |
| NFR-07 | Observability: structured logs (JSON or key=value) with levels; a `/health` endpoint (status, version, uptime, coordinator status); a system health page in the UI. | — |
| NFR-08 | Time: NTP when available. Without network access it uses the last known time, a hardware RTC if present (Pi 5), and warns in the UI if the time is unreliable. | G-18 |
| NFR-09 | i18n: all UI strings are kept outside the code. v1 ships in English. | — |
| NFR-10 | Accessibility: the UI meets WCAG 2.1 AA for contrast and keyboard navigation. | — |
| NFR-11 | Privacy: no telemetry and no outbound connections except the update check (which can be turned off) and NTP. While remote access is on, Tailscale's control plane and relays, with its log upload turned off ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). | G-18 |
| NFR-12 | Documentation: install guide, user guide, API reference, supported-device list, and a page on remote access (the built-in public link, the private tailnet mode, and plain WireGuard for users who want neither). | G-16 |

---

## 6. Architecture constraints (stack-neutral)

The design doc picks the language and libraries. Whatever is chosen MUST meet these constraints.

| ID | Constraint | Why |
|---|---|---|
| AC-01 | At most **one** main service process plus **one** optional helper process (for example a Zigbee stack running as a sidecar). In v1 the helper is Zigbee2MQTT ([stack.md §2.2](stack.md#22-zigbee-zigbee2mqtt-as-a-sidecar)). Short-lived oneshot units for updates are allowed. One exception: `tailscaled`, a second helper that runs only while the user has remote access turned on ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). | G-01, G-04, simpler operation |
| AC-02 | No container runtime (Docker, Podman) needed at runtime. | G-01, G-03; HA "install type" sprawl |
| AC-03 | One **embedded** datastore (no separate DB server), with atomic transactions. | G-10, G-13 |
| AC-04 | A **device adapter interface** (discover, pair, entities, command, state stream, availability). Zigbee is the first implementation. The core does not reference Zigbee types directly. | Future MQTT, Matter, Z-Wave |
| AC-05 | Each stored object type (config, automation, scene, …) carries a **schema version**, and migrations run automatically at startup. | G-12 |
| AC-06 | The automation engine uses a **declarative** rule format (JSON), not a general-purpose template or scripting language. | G-12, G-17, security |
| AC-07 | The UI is static files served by the main service. Building the UI is not needed on the Pi. | G-03, G-04 |
| AC-08 | No runtime code loading from third parties (no plugins in v1). | Stability, security |
| AC-09 | Each release is a single artifact (package or archive) that includes all its dependencies. Installing it needs no network access to package registries. | G-13, FR-93 |

---

## 7. Acceptance & benchmark plan

### 7.1 Reference rig
- Raspberry Pi 4 Model B, **1 GB RAM**, a class A1 32 GB SD card, the official PSU, Raspberry Pi OS Lite 64-bit.
- One coordinator from each supported family (EZSP, Z-Stack, ConBee).
- A **device simulator** that emulates 50 devices (and 150 for G-22), with realistic reporting rates (for example: temperature every 60 s, power every 10 s, motion events in bursts). It also keeps a small set of real reference devices (bulb, plug, contact, motion, button, TRV, cover) for FR-03.
- A USB-controlled relay on the PSU to cut power (G-10) and on the coordinator's USB port (G-09).

### 7.2 Benchmark suite
Each G-xx has an automated script in `bench/` (the name is decided in the design doc). The script outputs a machine-readable result (`id, value, target, pass`). Manual guidelines (G-11, G-16) have a written procedure and a results log in `docs/acceptance/`.

### 7.3 Release gate
- **Every PR:** G-13, G-14, G-15, and a quick G-01/G-05 smoke run on CI (emulated or on the rig).
- **Every release candidate:** the full G-01 to G-22 suite on the reference rig. G-08 (30 days) runs once per feature release, on the RC branch.
- A release is published only if **all** guidelines pass, or a waiver is recorded with a reason and an expiry version.

---

## 8. Open questions

| # | Question | Default until decided |
|---|---|---|
| Q-1 | Default history retention (FR-50): 7 days, or shorter on SD cards? | 7 days |
| Q-2 | Should MQTT (FR-103) embed a broker, or only connect to an external one? | **Resolved (v0.2):** embedded broker in the core ([stack.md §2.3](stack.md#23-mqtt-broker-embedded-mochi-mqtt)). |
| Q-3 | Where does the Zigbee device quirks database come from (reuse an existing open-source one, or build our own)? | **Resolved (v0.2):** Zigbee2MQTT's converters, bundled unmodified ([stack.md §2.2](stack.md#22-zigbee-zigbee2mqtt-as-a-sidecar), licensing in [§6](stack.md#6-licensing)). |
| Q-4 | Project license. | **Resolved:** Apache-2.0 ([decision 0001](decisions/0001-license-apache-2.0.md)). |
| Q-5 | Ship a pre-built SD image in v1, or only an installer for stock Pi OS? | Installer only |
| Q-6 | Minimum supported iOS version for PWA and Web Push. | iOS 16.4+ |
