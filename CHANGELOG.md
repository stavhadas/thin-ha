# Changelog

All notable changes to thin-HA are recorded here, in [Keep a Changelog](https://keepachangelog.com/) format. Versions follow [SemVer](docs/versioning.md). Each release entry uses the sections listed in [versioning.md §9.4](docs/versioning.md#94-changelog).

## [Unreleased]
### Breaking changes
None.
### Added
- Helpers ([rule-format.md §8](docs/rule-format.md#8-helpers)): `toggle` (on/off) and `timer` (start, pause, cancel; `finished` and `cancelled` events) entities that belong to no device and are always available. `GET`/`POST /api/v1/helpers`, `PATCH`/`DELETE /api/v1/helpers/{entity_id}`; a slug in use returns `409 slug_taken`. A toggle comes back with its last state or its `initial`; an active timer keeps running across a restart (`restore`, with the 5-minute rule of §6.2), and a paused one stays paused. `start` without a duration resumes a paused timer.
- Scenes ([rule-format.md §7](docs/rule-format.md#7-scenes)): `GET`/`POST /api/v1/scenes`, `GET`/`PUT`/`DELETE /api/v1/scenes/{id}` with `ETag`/`If-Match`, `POST …/capture` (a draft from current states, with skipped entities and why) and `POST …/apply` (different entities in parallel, each entity's commands in order; failures listed). Scene records list targets whose entity no longer exists as `problems`.
- The full automation engine ([rule-format.md §3–§6](docs/rule-format.md#3-triggers)): `state` (with `attribute` and `for`), `event` (button presses and timer helpers), `time` (weekdays, daylight saving time), `sun` (sunrise or sunset at the configured location, with an offset) and `numeric` (crossing into a range, re-armed when it leaves) triggers; `state`, `numeric`, `time` (windows across midnight), `sun` and `and`/`or`/`not` conditions; `command`, `scene`, `delay`, `wait`, `notify` (with its placeholders) and `if` actions. Run modes `single` and `restart`, loop protection that turns the automation off and sends a notification, and one trace per run. Delays, waits and `for` timers survive a restart: a deadline passed by up to 5 minutes fires at once, an older one is dropped. Changing the timezone or location re-schedules time and sun triggers.
- Automations API: `GET`/`POST /api/v1/automations`, `POST …/validate`, `GET`/`PUT`/`PATCH`/`DELETE /api/v1/automations/{id}` with `ETag`/`If-Match`, `POST …/run` (`202 {run_id}`, `409 already_running`) and `GET …/trace`. Records carry `problems` (deleted entities or scenes), `running`, `last_run_at` and `last_result`. WebSocket topic `automation_run` (`started` and `finished` with the result).
- Notifications inbox (FR-26): `GET /api/v1/notifications` (newest first, `unread`, paginated, with `unread_count`), `PATCH`/`DELETE /api/v1/notifications/{id}`, `POST …/read_all`; the newest 500 are kept. WebSocket topic `notification`.
- Automations in the UI (FR-30–FR-35, FR-40, FR-41, FR-26, G-17): an Automations tab with chips for automations, scenes and helpers; a list with an on/off switch, the last result and a "Needs attention" group; a visual editor (When / Only if / Then) for every trigger, condition and action type, with each row as a sentence, validation while editing, run mode, Run now, Delete and a warning instead of overwriting a change made elsewhere; a Last run page; a scene editor that captures current states, with "Try it"; a helpers page; an Inbox tab with an unread badge; and the automations that use an entity on its page (FR-24).
- `GET /api/v1/adapters`: the status and pairing state of every device adapter.
- Yeelight lights over the local LAN protocol, with no cloud ([decision 0013](docs/decisions/0013-yeelight-local-adapter.md)). While pairing is open, every Yeelight on the LAN with LAN control on is added. A ceiling light gives two `light` entities: the white main light and its colour `ambient` light; bulbs give one, with colour temperature and colour. States come from the device's pushes; a device that loses power shows unavailable within about 30 s and comes back by itself, also at a new address. Commands stay within the device's rate limit. `serve -yeelight=false` turns the adapter off; with `-sim`, a scenario's `yeelights` are simulated (`sim/scenarios/yeelight-demo.json`).
### Changed
- The core runs several device adapters side by side: commands, removal and availability follow each device's own adapter, and `POST /api/v1/zigbee/permit_join` opens pairing on every adapter, failing only if none could open it. A `503` names the adapter that isn't ready, and its title is now "Adapter unavailable".
- Automations are saved in the database and edited through the API. The M1 rule file `automations.json` is imported once at startup and renamed `automations.json.imported` ([decision 0011](docs/decisions/0011-automations-next.md)).
### Fixed
None.

## [0.2.0] — 2026-12-12
### Breaking changes
None.
### Added
- Areas can be created, renamed, reordered and deleted: `POST /api/v1/areas`, `PATCH` and `DELETE /api/v1/areas/{id}`, `PUT /api/v1/areas/order`. Area responses carry an `ETag`; a stale `If-Match` returns `412 conflict`. Devices and entities in a deleted area become unassigned.
- `PATCH /api/v1/devices/{id}` renames a device or moves it to an area (FR-04). Entity names that start with the old device name follow the new one.
- `PATCH /api/v1/entities/{id}` changes an entity's name, area, icon, hidden and favorite flags; entity IDs never change (FR-11).
- `DELETE /api/v1/devices/{id}` removes a device from the Zigbee network and thin-HA (FR-04). A device that doesn't answer the leave request returns `409 device_not_responding`; `?force=true` removes it anyway. A removed device can be paired again. The simulator answers `device/remove` and lets removed devices join again.
- `sensor` entities (FR-03, FR-12): temperature, humidity, illuminance, pressure, power, energy, voltage, current, battery, CO₂, PM2.5 and signal strength, in metric units (mV, Wh, mA, kW and Pa are converted). Battery, battery voltage and signal strength are hidden by default. Home shows the value with its unit.
- `event` entities for buttons and remotes: the state is the time of the last press, `event_type` the action (e.g. `1_single`) and `event_types` all of them.
- Colour lights: `rgb` in `turn_on` and as an attribute, `color_mode` `rgb`, with Z2M's xy and hue/saturation converted.
- `cover` (`open`, `close`, `stop`, `set_position`; states `open`, `closed`, `opening`, `closing`), `climate` (`set_temperature` clamped to the device range and step, `set_mode` within `hvac_modes`; `current_temperature`, `target_temperature`, `hvac_action`) and `lock` (`lock`, `unlock`; `jammed`) entities (FR-12, FR-22).
- Simulator fixtures for a colour bulb, a roller blind, a radiator thermostat and a door lock; the simulator moves a cover, a lock's state and a light's colour mode as a real device would.
- Simulator fixtures for a temperature/humidity sensor, a motion sensor with illuminance, a metering plug, a water-leak sensor and a smoke detector (synthetic until real devices are captured, decision 0009).
- WebSocket: `subscribe_states` delivers `entity_updated` and `entity_removed`; topic `device` includes `device_removed`.
- `GET` and `PATCH /api/v1/settings` (FR-72, JSON merge patch, `ETag`/`If-Match`). New section `zigbee.availability`: a mains-powered device is marked unavailable after `mains_timeout_min` (default 10) minutes of silence, a battery device after `battery_timeout_h` (default 25) hours (FR-05). Changing them restarts Zigbee2MQTT with the new configuration. The other sections are stored; they take effect in the milestones that use them.
- History recorder (FR-50, G-07): state changes go to the new `history_states` table, and state changes of non-numeric entities, availability, button presses and device joins, interviews and removals go to `history_events` (the logbook). Rows are appended in batches every 5 minutes or 500 rows, and when the core stops; history and logbook queries flush first. Numeric values are stored only when they move by more than a deadband, or every 15 min. Every 6 h the current state of every entity is written. Rows older than `history.retention_days` (default 7) are purged every hour. At startup each entity gets back its last recorded state until its device reports. Database migration `0002_history`; see [decision 0010](docs/decisions/0010-history-write-layout.md).
- `GET /api/v1/history` (FR-51): recorded states of 1–20 entities, oldest first, paginated; each entity starts with its state at `from`.
- `GET /api/v1/logbook` (FR-52): state changes, availability, button presses, commands with their source (a user or an automation) and device joins, set-ups and removals, newest first; filters by time, area, device and entity; paginated.
- Simulator: a scenario device can `report` periodically (numbers that wander, values that switch, seeded so runs repeat). New scenarios `home-50.json` (50 devices of every class at realistic rates), `load-150.json` and `interview-fail.json`.
- `make bench-load`: `bench/writes` (G-07 proxy, core only) and `bench/scale` (G-22 smoke: 150 devices, 200 automations, 5 WebSocket clients via `tools/wsload`).
- Simulator: a scenario device can `flap` (go offline for `down` once every `every`); new `flapping.json` scenario.
- Web UI shell: Home and Settings tabs at the bottom on phones and as a side rail from 900 px; every screen has a bookmarkable address (`#/entity/<id>`, `#/device/<id>`, `#/settings/...`). One shared model follows entities, devices, rooms and the Zigbee status over the WebSocket, so a change on one screen shows on all of them.
- Home tiles for every domain: "On · 40%", "Open · 40%", "Heat · 20.5 °C", "Locked", sensor values with units, a button's last press. Tapping a light or switch toggles it; "⋯" (or tapping any other tile) opens its page (FR-21).
- Entity page (FR-11, FR-21, FR-22): brightness, white tone and colour swatches for lights; open, stop, close and position for covers; target temperature and mode for thermostats; lock and unlock, with a confirmation before unlocking; rename, Show in Favorites, Hide from Home; "Unavailable since …"; a history graph with a 6 h / 24 h / 7 days picker (FR-51) and recent activity from the logbook. The graph uses uPlot, loaded only when a graph is first shown.
- Add device: each device that is set up gets a Name & room step (name, room chips, "＋ New room", the entities it provides); "Save & add another" or "Save & done". A device thin-HA can't control can be removed right there (FR-02, FR-04).
- Settings (FR-04, FR-12, FR-50, FR-52, FR-05): Devices (room, model, battery or mains, online/offline) and a page per device (rename, room, entities, details, remove with confirmation and "Remove anyway" when it doesn't answer); Rooms (add, rename, reorder, delete); History ("Keep history for N days"); Zigbee (offline timeouts); Activity (the logbook, filtered by room, device and time).
- e2e: a third simulated core runs `home-50`; Playwright and axe cover every domain's controls, the naming flow, rooms, devices, history and Zigbee settings, the activity page and dark mode.
- Linked devices ([rule-format.md §11](docs/rule-format.md#11-links-linked-devices), new `schemas/link.v1.json`). A link keeps 2–10 lights, switches or toggles in the same on/off state, both ways, and dimmable lights also at the same brightness. A switch turning a bulb on leaves the bulb's brightness alone. A link can also hold button presses (an `event` entity and one of its `event_types`, e.g. `1_single`); a press turns everything off if anything is on, otherwise on. Members that already match get no command, a commanded member's own reports are ignored for 2 s, and more than 20 propagations in 10 s pause the link until it is saved again. Commands carry the source `link`. An entity can be in one link at most.
- `GET`/`POST /api/v1/links`, `GET`/`PUT`/`DELETE /api/v1/links/{id}` with `ETag`/`If-Match`; records carry `paused` and `problems` (a member that no longer exists). WebSocket topic `link`: `link_added`, `link_updated`, `link_removed`.
- Linked devices in the UI: a light or switch page shows what it is linked with, "Link with…" (devices that aren't linked yet, by room), "Control with a button…" (a button, then the press in words, e.g. "Button 1 · Single press", or "Press it now"), and Unlink with a confirmation; a paused link can be resumed. A button's page lists what each press controls and can pair it with a device. Home tiles of linked entities show 🔗.
### Fixed
- A button that has never been pressed already lists its `event_types`; an entity's fixed attributes are there from the start, not only after its first report.
- `GET /api/v1/zigbee` shows the coordinator's detected serial port instead of an empty string.

## [0.1.0] — 2026-12-09
### Breaking changes
None.
### Added
- `thin-ha serve` and `thin-ha version`. `GET /health` answers with the status, version and uptime.
- Web UI scaffold, embedded in the core binary: shows the core version from `/health`.
- Embedded MQTT broker on `127.0.0.1:1883` (`serve --mqtt`); it refuses non-loopback addresses.
- `serve --sim <scenario>` runs a Zigbee2MQTT simulator for development and tests.
- Project licence: Apache-2.0 ([decision 0001](docs/decisions/0001-license-apache-2.0.md)).
- REST API for the M1 slice: `GET /api/v1/areas`, `/devices`, `/devices/{id}`, `/entities`, `/entities/{id}`, `/states`, `/zigbee`; `POST /api/v1/entities/{id}/command`; `POST` and `DELETE /api/v1/zigbee/permit_join`. Errors are RFC 9457 problems with the codes of contracts.md §2.5.
- `GET /api/v1/devices`, `/entities` and `/states` document a `400 validation_failed` response for invalid query parameters (additive).
- Zigbee2MQTT adapter for `light`, `switch` and `binary_sensor` entities, with pairing (permit-join) and availability.
- The core runs Zigbee2MQTT as a supervised child process with a generated configuration, network identity and MQTT credentials.
- WebSocket API at `/api/v1/ws` (ws-protocol v1): `hello`, `ping`, `subscribe_states` with a snapshot and gap-free `seq`, `subscribe_events` (`zigbee`, `device`), `command` (50 per second), `permit_join`, `unsubscribe`; slow clients get `resync_required`.
- Minimal automation engine: `state` triggers and `command` actions, read from `automations.json`, with loop protection and per-run traces ([rule-format.md](docs/rule-format.md)).
- `thin-ha serve` runs the whole core: database and state in `--data` (default `/var/lib/thin-ha`), the Zigbee2MQTT supervisor (or the simulator with `--sim`), the API and the automation engine. It reports readiness and feeds the watchdog over systemd's notify protocol. New flags: `--data`, `--z2m`, `--node`, `--serial-port`, `--adapter`.
- Home screen: live tiles grouped as Favorites, areas and Unassigned; a tap toggles a light or switch at once and is confirmed by the device or rolled back after 5 s; unavailable tiles, "Reconnecting…" and Zigbee banners; light and dark themes. The WebSocket client reconnects with backoff and resubscribes after gaps. A service worker caches the app shell (it registers on HTTPS or localhost).
- Add device screen: opens pairing for 120 s with a countdown and pairing tips, lists devices as they join and are set up (ready, unsupported or failed), and offers "Try again" when nothing was found. Naming and rooms come in M2.
- `bench/latency-command` (G-05) and `bench/latency-automation` (G-06) measure real p95 latencies in CI instead of reporting `na`.
- The `-dev` package bundles Node.js 24.23.0 and Zigbee2MQTT 2.14.4 (built on arm64 by `packaging/build-runtime.sh`), `systemd/thin-ha.service` and a development installer (`install/install.sh`: service user, `/opt/thin-ha` release, `/var/lib/thin-ha`, RAM-only journald, the 128 MB GPU memory reserve of decision 0004).
### Bundled components
- Zigbee2MQTT 2.14.4 (first bundled)
- Node.js 24.23.0 (first bundled)
