# thin-home-assistant — Architecture

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [requirements.md](requirements.md) · [stack.md](stack.md) · [versioning.md](versioning.md) · [package.md](package.md) |

This document describes how thin-HA v1 is built: its processes, components, data, main flows and failure handling. The technology choices and versions are in [stack.md](stack.md). The requirement IDs (G-xx, FR-xx, NFR-xx, AC-xx) refer to [requirements.md](requirements.md).

---

## 1. Overview & drivers

thin-HA is **one Go service** (the *core*) plus **one helper process** (Zigbee2MQTT, *Z2M*) on a Raspberry Pi. The core owns everything the user sees: the UI, the API, users, areas, entities, automations, scenes, history, backups and updates. Z2M handles the Zigbee radio only, and the core talks to it over an MQTT broker that runs inside the core. While the user has remote access turned on, the core also runs `tailscaled` (§2, [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)).

Architecture drivers, in priority order:

| Driver | Requirement IDs | Architectural response |
|---|---|---|
| Small, predictable footprint | G-01–G-04, AC-01, AC-02 | Two processes; static Go binary; no containers; embedded broker and DB |
| Stability across releases | G-11, G-12, AC-05, AC-06 | Versioned schemas and API; declarative automations; Z2M hidden behind an adapter |
| SD-card protection | G-07, NFR-03 | Writes batched and throttled; logs in RAM; Z2M write settings tuned |
| Self-recovery | G-08, G-09, G-10, NFR-04, NFR-05 | systemd watchdog; core supervises Z2M; WAL; reconciliation on reconnect |
| Usable without a terminal | G-16, G-17 | All configuration in the UI; core generates Z2M config |
| Security by default | G-19, NFR-06 | Auth on everything; broker on localhost only; least-privilege service user |

---

## 2. System context

```
                 LAN (Wi-Fi / Ethernet)
   ┌───────────┐       HTTPS / WSS        ┌─────────────────────────────────────┐
   │ Phone PWA │◄────────────────────────►│  Raspberry Pi 4 (1 GB)              │
   │ Browser   │                          │                                     │
   └───────────┘                          │  ┌───────────────────────────────┐  │
   ┌───────────┐   REST + token (opt.)    │  │ thin-ha core (Go)             │  │
   │ Scripts / │◄────────────────────────►│  │  UI · API · engine · broker   │  │
   │ Node-RED  │                          │  └──────────────▲────────────────┘  │
   └───────────┘                          │                 │ MQTT 127.0.0.1    │
                                          │  ┌──────────────┴────────────────┐  │
     optional outbound only:              │  │ zigbee2mqtt (Node)            │  │
     · NTP (OS)                           │  └──────────────┬────────────────┘  │
     · update check (can be disabled)     │                 │ USB serial        │
     · Sensibo API (only with a key)      │                 │                   │
     · Tailscale (only with remote on) ◄─►│  tailscaled     │ (→ core :8443)    │
                                          └─────────────────┼───────────────────┘
                                                  ┌─────────▼─────────┐
                                                  │ Zigbee coordinator│
                                                  └─────────┬─────────┘
                                                   Zigbee mesh (2.4 GHz)
                                         bulbs · plugs · sensors · remotes · TRVs
```

- **Remote access** (FR-73, off by default; [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)):
  - The only path from the internet is through `tailscaled`, which runs only while remote access is on.
  - tailscaled connects out to Tailscale. In mode `public`, Tailscale Funnel passes the encrypted stream from `https://<hub>.<tailnet>.ts.net` to the Pi, where tailscaled ends TLS. In mode `tailnet`, only the user's own tailnet devices can connect.
  - In both modes tailscaled proxies to the core's **remote listener on `127.0.0.1:8443`**, which applies the remote policy (§10, FR-67).
  - Nothing listens on a public port, and the router needs no change.
- The only outbound traffic is:
  - NTP and the optional update check (NFR-11, G-18);
  - HTTPS to `home.sensibo.com`, only while a Sensibo API key is set ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)). The Sensibo adapter follows no redirects and reaches no other host; it is exempt from G-18;
  - Tailscale's control plane and relays, only while remote access is on, with tailscaled's log upload turned off. Remote access is exempt from G-18.

---

## 3. Process & deployment view

### 3.1 Processes
| Process | Started by | Runs as | Notes |
|---|---|---|---|
| `thin-ha serve` (core) | systemd `thin-ha.service` | user `thinha` | `Type=notify`, `WatchdogSec=30s`, `Restart=always`, `RestartSec=2s` |
| `node z2m/index.js` (Z2M) | the core's `supervisor` component | user `thinha` (inherited) | Child process; `Pdeathsig=SIGTERM`, so it dies with the core; stdout/stderr piped to the core |
| `tailscaled` (only while remote access is on) | the core's `remote` component | user `thinha` (inherited) | Child process like Z2M; `--tun=userspace-networking` (no root, no TUN device, no extra capability), `--no-logs-no-support`, state in `/var/lib/thin-ha/tailscale/`, socket in the core's runtime dir; stdout/stderr piped to a RAM ring buffer ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) |

Why the core supervises Z2M instead of a second systemd unit:
- The core writes Z2M's configuration before each start (§5.3). The settings exist in one place.
- Backup, restore and coordinator changes have to stop Z2M, change its data and start it again, in an order the core controls (§8.5).
- The core already monitors Z2M's health over MQTT and can restart it with backoff (§11).
- If the core is killed, Z2M is killed with it, so no orphan process holds the serial port.

### 3.2 systemd unit (summary)
```ini
[Service]
Type=notify
User=thinha
Group=thinha
SupplementaryGroups=dialout
ExecStart=/opt/thin-ha/current/bin/thin-ha serve --https :443 --http :80
WatchdogSec=30s
Restart=always
RestartSec=2s
# hardening
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/thin-ha
RuntimeDirectory=thin-ha                  # mode 0700, tailscaled's socket
DevicePolicy=closed
DeviceAllow=char-ttyUSB rw
DeviceAllow=char-ttyACM rw
AmbientCapabilities=CAP_NET_BIND_SERVICE   # to bind :443/:80
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
```

### 3.3 Filesystem layout
```
/opt/thin-ha/
  releases/
    1.0.0/  bin/thin-ha  node/  z2m/  systemd/  VERSION
    1.1.0/  ...
  current -> releases/1.1.0          # atomic symlink switch on update
/var/lib/thin-ha/
  db/thin-ha.db (+ -wal, -shm)       # SQLite, single source of truth
  z2m/                               # Z2M data dir: configuration.yaml (generated),
                                     #   database.db, coordinator_backup.json, state.json
  tls/                               # mode 0700: ca-with-key.pem, hub-with-key.pem,
                                     #   uploaded-with-key.pem (decision 0016)
  tailscale/                         # tailscaled state (node key, ts.net cert); only once remote access is used
  backups/thin-ha-<ts>.tar.gz        # scheduled + pre-update backups (keep N)
  update/                            # staging area for downloaded releases
```
Only `/var/lib/thin-ha` is writable by the service (G-07, NFR-06). At most 2 releases are kept on disk (the current one and the one before it, for rollback).

### 3.4 Network ports
| Port | Bind | Purpose |
|---|---|---|
| 443 | 0.0.0.0 | HTTPS: UI, REST, WebSocket |
| 80 | 0.0.0.0 | Redirects to 443, and answers `/health`. Serves the UI over plain HTTP if an admin allows it (`network.http_enabled`, off by default) |
| 1883 (configurable) | **127.0.0.1** | Embedded MQTT broker, only for Z2M |
| 8443 (configurable) | **127.0.0.1** | Remote listener: plain HTTP, only for tailscaled, served with the remote policy (§10). Open only while remote access is on. Meanwhile, loopback clients get only `/health` on ports 443 and 80 ([decision 0017](decisions/0017-remote-access-details.md)) |

---

## 4. Component view (core)

```
                       ┌────────────────────────── thin-ha core ──────────────────────────┐
  Browser ───HTTPS────►│ httpapi ──► auth                                                  │
  (REST, WS)           │    │                                                              │
                       │    ▼                                                              │
                       │ ┌─────────┐   commands   ┌─────────┐  adapter API  ┌───────────┐  │
                       │ │ service │─────────────►│  state  │◄─────────────►│ adapter/  │  │
                       │ │ layer   │◄─────────────│  + bus  │    events     │   z2m     │  │
                       │ └────┬────┘   events     └────┬────┘               └─────┬─────┘  │
                       │      │                        │ events                   │inline  │
                       │      ▼                        ▼                          │client  │
                       │ registry   rules   link    automation ◄── scheduler      ▼        │
                       │      │        │       │        │                     ┌────────┐   │
                       │      └────────┴───────┴────────┴──► store (SQLite) ◄─│ broker │   │
                       │                       history ────► (batched)        └───┬────┘   │
                       │ backup · update · system · supervisor · web              │        │
                       └──────────────────────────────────────────────────────────┼────────┘
                                                                         MQTT     │
                                                                     zigbee2mqtt ◄┘
```

### 4.1 Packages
| Package | Responsibility | Key requirements |
|---|---|---|
| `cmd/thin-ha` | Entry point, subcommands, wiring, startup order | G-04 |
| `internal/httpapi` | REST routes `/api/v1/*`, WebSocket `/api/v1/ws`, static UI, `/health`. Two listeners on one router: LAN (`:443`) and remote (`127.0.0.1:8443`); each request carries which one it came in on, so `service` and `auth` can apply the remote policy (§10) | FR-100–102, FR-23, FR-67 |
| `internal/auth` | Users, roles, sessions, API tokens, login rate limiting, CSRF checks; the remote login limits and session origin (FR-67) | FR-60–65, FR-67 |
| `internal/service` | Use cases called by the API (pair, rename, run automation, …). Checks permissions. Also scenes (capture, apply), toggle and timer helpers (they appear as normal entities) and the notification inbox ([decision 0012](decisions/0012-scenes-helpers-inbox-in-service.md)) | FR-26, FR-40–42 |
| `internal/registry` | Areas, devices, entities (create/update/delete, naming, area assignment, visibility) | FR-04, FR-10–12 |
| `internal/state` | In-memory current state of all entities; **event bus** (in-process pub/sub) | FR-23, G-05, G-06 |
| `internal/adapter` | The `Adapter` interface and shared types (AC-04) | AC-04 |
| `internal/adapter/z2m` | Z2M implementation: MQTT topic mapping, exposes → entities, commands, availability, Z2M backup | FR-01–09 |
| `internal/adapter/yeelight` | Yeelight LAN protocol: discovery on 239.255.255.250:1982, one TCP connection per device with a heartbeat, `props` pushes → entity states, light commands → method calls under the device's rate limit ([decision 0013](decisions/0013-yeelight-local-adapter.md)) | — (named exception) |
| `internal/adapter/sensibo` | Sensibo cloud API v2 over HTTPS: one poll of every pod a minute, AC state → `climate`, readings → `sensor`, display light → `switch`; commands to one pod merged for a second into one state; waits on HTTP 429 as told; the API key comes from the core ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)) | — (named exception) |
| `internal/broker` | Embedded mochi-mqtt broker: localhost listener, auth hook, inline client | AC-01 |
| `internal/supervisor` | Writes the Z2M config, starts, stops and restarts Z2M, captures its logs, monitors it. Its child-process restart and backoff logic is also used by `remote` | G-09, NFR-05 |
| `internal/remote` | Remote access: starts and stops `tailscaled` while remote access is on, drives it through the bundled `tailscale` CLI (`status --json`, `serve`, `funnel`, login), publishes its status (`off`, `starting`, `needs_login`, `needs_funnel_approval`, `online`, `unreachable`) through `service`, which stores the mode and sends the notifications ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) | FR-73 |
| `internal/rules` | Automation, scene and helper documents: strict decoding into typed structs, schema and server checks (no runtime JSON-Schema library) | FR-30, FR-40–42 |
| `internal/automation` | The engine: trigger index, time and sun jobs, condition evaluator, action runner, run modes, loop protection, delays and waits saved across restarts, traces. Documents are parsed and checked by `internal/rules` | FR-30–36 |
| `internal/link` | Linked devices: keeps link members in the same on/off state and brightness, toggles them on a button press (rule-format §11) | FR-30 |
| `internal/scheduler` | Time, sun and delay timers; persistent pending timers; restored after restart | FR-31, FR-36, FR-42 |
| `internal/history` | Recorder: coalescing, throttling, batched writes, retention purge, queries | FR-50–52, G-07 |
| `internal/store` | SQLite connection, pragmas, migrations, transactions, `VACUUM INTO` snapshots | AC-03, AC-05, G-10 |
| `internal/backup` | Create, verify and restore backup archives; scheduled backups; retention | FR-80–83, G-20 |
| `internal/update` | Check for, download, verify, install and roll back releases | FR-90–93, G-21 |
| `internal/system` | Settings, health metrics, log ring buffers, clock status, onboarding state | FR-53, FR-70–72, NFR-07, NFR-08 |
| `internal/web` | The built PWA embedded with `go:embed` | FR-20, AC-07 |

### 4.2 Dependency rules
1. **Only `internal/adapter/z2m` knows about Z2M** (its topic names and payload formats), **only `internal/adapter/yeelight` knows the Yeelight protocol** and **only `internal/adapter/sensibo` knows Sensibo's API**. Everything else uses `internal/adapter` types. A CI import-lint check enforces this (AC-04). The fakes (`sim/yeelight`, `sim/sensibo`, and `sim/tailscale` for rule 2) are imported only by their adapter's tests, the test kit and the `-sim` wiring.
2. **Only `internal/remote` knows Tailscale** (its CLI, flags and status format). Only `service`, the wiring in `cmd/thin-ha` and `internal/testkit` import it. depguard enforces this like rule 1.
3. `httpapi` calls `service` only. It never calls `store` directly.
4. `store` imports no other internal package.
5. Packages talk through the `state` event bus or direct calls. No package imports itself in a cycle (enforced by the Go compiler).

---

## 5. Device adapter layer

### 5.1 Adapter interface
```go
package adapter // internal/adapter/adapter.go

type Adapter interface {
    Name() string                                   // stored on each device: "zigbee", "yeelight", "sensibo"
    Run(ctx context.Context) error                  // connect and work until ctx is cancelled
    Status() Status                                 // Starting | Ready | Degraded | Down (+ reason, permit-join)
    Devices() []Device                              // current device list with capabilities
    PermitJoin(ctx context.Context, seconds int) error // open pairing (1–254 s), or close it with 0
    Command(ctx context.Context, cmd Command) error  // returns once sent, not once the device changed
    RemoveDevice(ctx context.Context, id string, force bool) error
    Events() <-chan Event                           // status, devices, state, availability, joined,
                                                    // interview, left; closed when Run returns
}

type Device struct {
    ID           string          // stable, protocol-level (Zigbee: IEEE "0x00158d0001a2b3c4")
    Manufacturer, Model, Firmware string
    Name         string          // default name for a new device, e.g. Sensibo's room name; "" = manufacturer + model
    PowerSource  string          // mains | battery | unknown
    Interview    string          // pending | successful | failed
    Supported    bool            // false = generic/unknown device
    Capabilities []Capability    // → become entities (§5.4)
}

type Command struct {             // one domain command for one capability (entity-model §4)
    DeviceID, Key, Name string    // e.g. Name "turn_on"
    Params   map[string]any       // already validated: {"brightness_pct":40,"transition":0.5}
}

// Credentialed is an adapter that needs an account credential (decision 0014).
type Credentialed interface {
    SetCredential(ctx context.Context, secret string) error // check with the service, then use; "" removes
    HasCredential() bool
}
```
The core works only with this interface. **Several adapters run side by side** ([decision 0013](decisions/0013-yeelight-local-adapter.md)): `cmd/thin-ha` wires the Zigbee adapter as the primary one and the Yeelight and Sensibo adapters next to it. The service reads every adapter's events in one loop, routes each command and removal to the adapter named in the device's registry row, and judges a device's availability by its own adapter's status. Pairing (`PermitJoin`) opens on every adapter and is open while any of them is; it fails only if no adapter could open it. A device whose adapter isn't wired is shown unavailable and can only be deleted. A future MQTT, Matter or Z-Wave adapter would implement the same interface (§14).

An adapter that needs an account credential implements `Credentialed` ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)). The service stores the credential in `settings` under `adapter.<name>.credential` after the adapter has checked it, `cmd/thin-ha` hands it over at start, and `GET /adapters` reports only whether one is set. Without one the adapter is `down` with the reason `no_credential`; its devices stay in the registry, unavailable.

### 5.2 Z2M adapter: MQTT mapping
Base topic: `thinha/z2m`. Each device's friendly name is its IEEE address (§5.3), so device topics are `thinha/z2m/<ieee>`.

| Purpose | Topic | Direction | Notes |
|---|---|---|---|
| Bridge online/offline | `…/bridge/state` | Z2M → core | Retained; drives `Status()` |
| Bridge info (coordinator, network) | `…/bridge/info` | Z2M → core | Retained; shown on the system health page |
| Device list + exposes | `…/bridge/devices` | Z2M → core | Retained; full list; diffed against the registry |
| Join and interview events | `…/bridge/event` | Z2M → core | `device_joined`, `device_interview`, `device_leave` |
| Permit join | `…/bridge/request/permit_join` | core → Z2M | `{"time":120}`; reply on `…/bridge/response/permit_join` |
| Remove device | `…/bridge/request/device/remove` | core → Z2M | `{"id":"<ieee>","force":false}` |
| Network backup | `…/bridge/request/backup` | core → Z2M | Reply contains a zip of the data dir (base64) |
| Device state | `…/<ieee>` | Z2M → core | JSON state report |
| Device command | `…/<ieee>/set` | core → Z2M | JSON values |
| Availability | `…/<ieee>/availability` | Z2M → core | `{"state":"online"|"offline"}` |

Every request has a `transaction` ID. The adapter matches responses to requests, with a 10 s timeout. A timeout becomes an error in the UI.

### 5.3 Z2M configuration (owned by the core)
The `supervisor` component writes `/var/lib/thin-ha/z2m/configuration.yaml` **before every Z2M start**, from core settings (YAML is written as JSON, which is valid YAML, so no YAML library is needed). Z2M's own changes to the file are not used. The core's database is the only source of truth.

| Setting | Value | Why |
|---|---|---|
| `mqtt.server`, `user`, `password`, `base_topic` | `mqtt://127.0.0.1:1883`, generated credentials, `thinha/z2m` | Localhost only (G-19) |
| `serial.port`, `serial.adapter` | Detected from `/dev/serial/by-id/*` and known USB VID:PID values | FR-01 (no typed port) |
| `advanced.network_key`, `pan_id`, `ext_pan_id`, `channel` | Generated by the core at first start, stored in `settings` | Network identity is in core backups (G-20, FR-06) |
| `frontend.enabled` | `false` | RAM, attack surface |
| `homeassistant.enabled` | `false` | Not used |
| `availability` | `enabled: true`; `active.timeout` (mains, minutes) and `passive.timeout` (battery, in minutes) from `Settings.zigbee.availability` (default 10 min and 25 h). A change rewrites the config and restarts Z2M. | FR-05 |
| `advanced.log_output` | `["console"]`, level `info` | Logs go to RAM through the core (G-07) |
| `advanced.cache_state_persistent` / similar write-reducing options | Values chosen from spike S-2 | G-07 |
| `ota.disable_automatic_update_check` | `true` | No polling; OTA only when the user starts it (FR-08) |
| `devices.<ieee>.friendly_name` | `<ieee>` | Topics never change; user names live in the core (FR-11) |

### 5.4 Mapping exposes → entities
Z2M describes each device as a list of **exposes**. The adapter turns them into `Capability` values, and `registry` creates one entity for each capability:

| Z2M expose | Entity domain | Notes |
|---|---|---|
| `light` (state, brightness, color_temp, color_xy/hs) | `light` | Features listed in entity attributes (dimmable, ct, color) |
| `switch` (state) | `switch` | Plugs, relays |
| `cover` (state, position) | `cover` | |
| `climate` (setpoints, system_mode, local_temperature) | `climate` | TRVs, thermostats |
| `lock` (state) | `lock` | The UI asks for confirmation before unlocking (FR-22) |
| binary `contact`, `occupancy`, `water_leak`, `smoke`, `tamper`, … | `binary_sensor` | Device class taken from the property name |
| numeric `temperature`, `humidity`, `illuminance`, `power`, `energy`, `voltage`, `battery`, `linkquality` | `sensor` | Unit from the expose; `linkquality` hidden by default |
| enum `action` | `event` | Button presses become events, never state (FR-31 button trigger) |
| anything else | not mapped in v1 | Raw values can be seen on the device page as diagnostics |

**Entity ID scheme:** `<domain>.<ieee>_<property>`, e.g. `binary_sensor.0x00158d0001a2b3c4_contact`. It depends only on the device's IEEE address and the property, so it **does not change** when the user renames the device or moves it to another area (FR-11). Automations and scenes refer to entity IDs. The UI shows display names.

The authoritative definitions of entity IDs and of each domain's states, attributes and commands are in [entity-model.md](entity-model.md). This table only shows how Z2M exposes map onto that model. The adapter also translates domain commands into Z2M payloads (e.g. `brightness_pct` 0–100 → `brightness` 0–254), so Z2M formats never reach the public contract.

### 5.5 Reconciliation
Each time `bridge/devices` arrives (always on connect, because it is retained):
1. New IEEE address → create the device and its entities. They appear in the UI in "Unassigned" until the user picks an area (FR-02, FR-21).
2. A known device whose capabilities changed (for example after a firmware or converter update) → add new entities. Missing entities are marked `unavailable` but kept, so automations that use them don't break (G-12).
3. A known device missing from the list → mark it `removed`. It is deleted only when the user removes it (FR-04).

---

## 6. Data model

### 6.1 SQLite tables
| Table | Key columns | Notes |
|---|---|---|
| `schema_version` | `version`, `applied_at` | AC-05 |
| `settings` | `key`, `value` (JSON) | Location, timezone, units, retention, backup schedule, Zigbee network identity, broker credentials |
| `users` | `id`, `username`, `display_name`, `pw_hash`, `role` (`admin`/`user`), `created_at` | FR-60, FR-61 |
| `sessions` | `id`, `id_hash`, `user_id`, `created_at`, `last_seen`, `user_agent`, `ip`, `origin` (`lan`/`remote`, MR) | FR-62, FR-67 |
| `api_tokens` | `id`, `token_hash`, `user_id`, `name`, `created_at`, `last_used`, `remote_allowed` (MR) | FR-63, FR-67 |
| `areas` | `id`, `name`, `sort` | |
| `devices` | `id` (IEEE), `adapter`, `name`, `area_id`, `manufacturer`, `model`, `firmware`, `power_source`, `status` (`interviewing`/`ready`/`unsupported`/`removed`) | Matches the API's `Device` |
| `entities` | `id` (entity ID), `device_id`, `domain`, `property`, `name`, `area_id` (NULL = the device's area), `icon`, `hidden`, `favorite`, `device_class`, `capabilities` (JSON) | Matches the API's `Entity` |
| `automations` | `id`, `rule` (JSON: the whole document, including name, enabled and mode), `rule_version`, `created_at`, `updated_at` | AC-06 |
| `scenes` | `id`, `scene` (JSON document), `scene_version`, `created_at`, `updated_at` | FR-40 |
| `links` | `id`, `link` (JSON document: members and buttons, rule-format §11), `link_version`, `created_at`, `updated_at` | linked devices |
| `helpers` | `entity_id`, `config` (JSON document, with its type), `state` (JSON, for restore), `created_at`, `updated_at` | FR-41, FR-42 |
| `pending_timers` | `id`, `kind` (delay/wait/for/timer), `owner`, `fire_at`, `payload` (JSON) | FR-36 |
| `traces` | `automation_id` (PK, last run only), `trace` (JSON) | FR-35 |
| `notifications` | `id`, `created_at`, `title`, `message`, `read`, `source_kind`, `source_id` | FR-26 |
| `history_entities` | `id`, `entity_id` | Small integer keys for history rows ([0010](decisions/0010-history-write-layout.md)) |
| `history_states` | `eid`, `ts`, `state`, `attrs` (JSON, numeric fields only); index `(ts, eid)` only | FR-50, FR-51; append-only, keyframe every 6 h |
| `history_events` | `id`, `ts`, `kind`, `entity_id`, `device_id`, `data` (JSON); no secondary index | FR-52 (logbook); append-only |

The current live state is **not** stored as a table that is updated on every report. It lives in memory (`state`). It is rebuilt at startup from the newest `history_states` row of each entity (found within 12 h of the newest row, thanks to the 6-hourly keyframes) plus the retained and republished Z2M state. This keeps write volume low (G-07).

### 6.2 Versioned payloads
Automations, scenes and helper configs are stored as JSON with a `*_version` field. At startup, migrations bring old payloads up to the current version, so a config saved in v1.0 runs unchanged in v1.9 (G-12).

### 6.3 Retention
- `history_states` and `history_events`: purged every hour, in batches, older than `retention_days` (default 7, range 1–30, FR-50).
- `notifications`: last 500.
- `sessions`: expire after 30 days of inactivity. `last_seen` (and a token's `last_used`) is kept in memory and written once an hour and at shutdown, so using the hub doesn't wear the SD card (G-07).

---

## 7. Automation engine

### 7.1 Rule format (AC-06)
A declarative JSON document. There is no template language. Each trigger, condition and action is a typed object that is validated against a schema when saved. The authoritative spec is [rule-format.md](rule-format.md) (meaning) and [`schemas/automation.v1.json`](../schemas/automation.v1.json) (shape). This section is a summary.

```json
{
  "version": 1,
  "name": "Hallway light at night",
  "mode": "restart",
  "triggers": [
    { "type": "state", "entity": "binary_sensor.0x00158d0001a2b3c4_occupancy", "to": "on" }
  ],
  "conditions": [
    { "type": "sun", "after": "sunset", "before": "sunrise" },
    { "type": "state", "entity": "toggle.guest_mode", "is": "off" }
  ],
  "actions": [
    { "type": "command", "entity": "light.0x0017880102a1b2c3_light", "command": "turn_on", "params": { "brightness_pct": 40 } },
    { "type": "wait", "until": { "type": "state", "entity": "binary_sensor.0x00158d0001a2b3c4_occupancy", "is": "off", "for": "2m" }, "timeout": "1h", "on_timeout": "continue" },
    { "type": "command", "entity": "light.0x0017880102a1b2c3_light", "command": "turn_off" }
  ]
}
```

Supported types in v1 (FR-31–33):
- **Triggers:** `state` (from/to/for), `event` (button press or timer finished), `time` (at, weekdays), `sun` (sunrise/sunset ± offset), `numeric` (crossing above/below, for).
- **Conditions:** `state`, `numeric`, `time` (window and weekdays), `sun`, `and`, `or`, `not`.
- **Actions:** `command` (any domain command, including helpers: `toggle.*` on/off, `timer.*` start/pause/cancel), `scene`, `delay`, `wait` (until a condition becomes true, with a timeout), `notify`, `if` (conditions → then/else action lists).

The visual editor (FR-30) produces and edits exactly this format. Export and import of automation templates (FR-37, v1.x) uses the same format, with entity placeholders.

### 7.2 Execution model
- **Trigger index:** a map `entity_id → []trigger refs`, rebuilt when an automation is saved. A state change event looks up only the triggers indexed for that entity (O(1)), not every automation. This keeps G-06 within target as the number of automations grows (G-22).
- **Time and sun triggers** are registered in the `scheduler`. It keeps one min-heap of fire times and recalculates sun times every day at 00:05 local time and whenever the location changes.
- **`for` durations** (state or numeric condition holding for N minutes) use scheduler timers that are cancelled if the state changes before they fire.
- **Runs:** each run is a goroutine with a context. Mode `single`: a new trigger is ignored while a run is in progress (and noted in the trace). Mode `restart`: the running context is cancelled and a new run starts (FR-34).
- **Commands** go `automation → service → adapter.Command` without waiting for device confirmation. The action is done once the command has been dispatched (G-06 measures to dispatch).
- **Loop protection:** if the same automation runs more than 20 times in 10 s, it is paused, and a notification and log entry are created.

### 7.3 Persistence across restarts (FR-36)
- When a run reaches `delay`, `wait` or `timer`, a `pending_timers` row is written (one small write) with `fire_at` and enough data to continue (automation ID and action index).
- At startup, after the adapter is ready (or after a 60 s timeout), the scheduler loads the pending timers. Timers whose time has not come yet are re-armed. Timers that expired while the core was down by **≤ 5 min** fire immediately. Timers that are older than that are dropped, and the drop is logged in the trace. This avoids surprising actions after long outages.
- `wait` rows keep their remaining timeout and re-subscribe to their condition.

### 7.4 Traces (FR-35)
Each run builds an in-memory trace: what triggered it, the result of each condition, and each action with its start, end and outcome. When the run ends, the trace replaces the previous one in `traces` (one row per automation, last run only), so traces cost one write per run.

---

## 8. Key flows

### 8.1 Startup (target ≤ 15 s, G-04)
```
systemd ─► core
  1. open SQLite, run migrations                         (~50 ms)
  2. load registry, automations, scenes, helpers          (~50 ms)
  3. start broker (127.0.0.1)                             (~10 ms)
  4. start HTTP server → UI reachable, shows "Zigbee starting…"
  5. sd_notify(READY=1)                                   (core ready ≤ 1 s)
  6. supervisor: detect coordinator, write Z2M config, spawn Z2M
  7. Z2M → bridge/state=online, bridge/devices (retained)
  8. adapter: reconcile devices, status = Ready           (≤ 12 s, spike S-4)
  9. scheduler: restore pending timers; automation engine enabled
```
Automations whose triggers depend on device state are enabled at step 9. Time and sun triggers are enabled at step 2. The UI works from step 4, and devices show as unavailable until step 8.

### 8.2 Pairing (FR-02, FR-03)
```
UI "Add device" ─► POST /api/v1/zigbee/permit_join {seconds:120}
  service ─► adapter.PermitJoin ─► MQTT bridge/request/permit_join
  UI shows countdown (WS pushes remaining time)
Device reset ─► Z2M: bridge/event device_joined ─► adapter Event DeviceJoined ─► UI "Found device…"
Z2M interview ─► bridge/event device_interview(successful) ─► bridge/devices (updated)
  adapter reconcile ─► registry creates device + entities ─► UI "Name it / choose area"
```

### 8.3 UI command → device (G-05: p95 ≤ 250 ms to dispatch)
```
Tap ─► WS {"id":9,"type":"command","entity":"light.…","command":"turn_on"}   (ws-protocol.md §3.3)
  httpapi (auth already done for the session) ─► service (role check)
  ─► adapter/z2m: map entity property → JSON ─► inline publish …/<ieee>/set
  ─► Z2M ─► coordinator                                           [G-05 measured up to here]
Device reports ─► …/<ieee> ─► adapter Event StateReported ─► state ─► WS push to all clients (FR-23)
```
The UI shows the change right away (optimistic update) and confirms it, or rolls it back, when the reported state arrives (timeout 5 s → error toast).

### 8.4 Device report → automation (G-06: p95 ≤ 100 ms)
```
Z2M publishes …/<ieee> ─► broker inline subscriber ─► adapter decode ─► Event
  ─► state.Apply (diff old/new, per entity) ─► bus.Publish(StateChanged…)
       ├─► automation: trigger index lookup ─► conditions ─► actions dispatched   [G-06 ends]
       ├─► history recorder (buffered, §9)
       └─► httpapi WS fan-out
```
Only real changes are published as `StateChanged`. Repeated identical reports update `last_seen`/availability only.

### 8.5 Backup & restore (FR-80–82, G-20)
**Backup** (manual, scheduled, or before an update):
1. Ask Z2M for a network backup (`bridge/request/backup`) → zip of its data dir, including `coordinator_backup.json`.
2. `VACUUM INTO` a snapshot of the SQLite database (consistent, online). If the user chose to exclude history, the history tables are emptied in the snapshot.
3. Write `thin-ha-<ts>.tar.gz` with `manifest.json` (thin-HA version, schema version, Z2M version, coordinator family, created at, sha256 of each part), `db.sqlite`, `z2m.zip`, `tls/` (optional), `tailscale/` (only if remote access was ever used; [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)).
4. Keep the last N (FR-82). The user can download it from the UI.

**Restore** (from the onboarding wizard or settings):
1. Upload → check the manifest and hashes → refuse it if the backup's schema version is newer than the running version.
2. Stop the automation engine and stop Z2M (supervisor).
3. Replace the DB with the snapshot. Migrations bring it up to the current schema.
4. Replace the Z2M data dir with the backed-up one. Regenerate the config from the restored `settings` (network key and PAN IDs come from the backup). If the backup has `tailscale/`, stop tailscaled and replace its state dir, so the hub keeps its remote URL.
5. Start Z2M. With a coordinator of the same family, zigbee-herdsman restores the network from `coordinator_backup.json`, so devices keep working without re-pairing (spike S-3).
6. Restart the core process (systemd brings it back) so everything starts in a clean state.

### 8.6 Update with rollback
Serves FR-90–93 and G-21. The overview is in §16. The package format and verification steps are in [package.md](package.md).
```
1. Admin clicks Update (or uploads a release file, FR-93)
2. download to /var/lib/thin-ha/update/, run package verification (package.md §5.3:
   signature, file hashes, arch, min_upgrade_from, channel, free disk)
3. full backup (§8.5) tagged "pre-update-<from>-<to>"
4. extract to /opt/thin-ha/releases/<new>/        (needs write access: done by a
                                                    privileged helper unit, see below)
5. atomic symlink switch: current → releases/<new>
6. systemctl restart thin-ha
7. new version starts, runs migrations, must reach:
     /health = ok  AND  adapter Ready (or "no coordinator" if none attached)
   within 90 s
8a. success → mark the update done, remove releases older than the previous one
8b. failure / crash loop → thin-ha-rollback.service:
     symlink back to the old release, restore the DB snapshot from step 3 (forward-only
     migrations may have run), restart → old version running in ≤ 2 min, notification created
```
Because `/opt` is read-only for the service, steps 4–5 and the rollback are done by a small **oneshot root unit** (`thin-ha-update@.service`), started over a narrow polkit rule that allows the `thinha` user to start only this unit ([package.md §3](package.md#3-archive-layout)). The rollback is triggered by a health-check timer unit (`thin-ha-healthcheck.timer`, 90 s after the update) that runs `thin-ha update --verify-or-rollback`.

### 8.7 Coordinator unplugged / replugged (G-09: ≤ 60 s)
```
USB removed ─► Z2M exits with an error (or bridge/state=offline)
  supervisor sees the process exit ─► adapter Status=Down ─► UI banner, entities "unavailable"
  supervisor restart loop: backoff 2 s, 4 s, 8 s … capped at 15 s; each attempt first checks
  that /dev/serial/by-id/<coordinator> exists
USB re-inserted ─► next attempt starts Z2M ─► bridge online ─► reconcile ─► Ready
```

---

## 9. Persistence & SD-wear strategy (G-07 ≤ 50 MB/day, G-10)

| Source | Strategy | Expected budget (50 devices) |
|---|---|---|
| History states | Coalesce in memory, flush every **5 min** or every 500 rows in one transaction, appending to time-ordered tables with only a time index ([0010](decisions/0010-history-write-layout.md)). A history or logbook query flushes first, so it sees everything up to now. Numeric values are stored only if they moved by at least a **deadband** for their device class (0.2 °C, 1 % RH, 0.5 hPa, 5 lx or 5 %, 1 W or 1 % power, 0.05 A or 1 % current, 1 V or 1 % voltage, 0.1 kWh, 1 % battery, 20 signal strength; other classes store every change) **or** 15 min have passed since the last stored value. Binary and enum states, and changes of numeric attributes (brightness, position), are always stored. Event entities go to the logbook only. If a write fails, the rows are kept for the next flush, up to 10 000. | ≤ 20 MB/day |
| Logbook events | Same batch as above | ≤ 3 MB/day |
| Traces | One row per automation run, replaced | ≤ 3 MB/day |
| Pending timers | One write per delay/wait start, deleted when done | negligible |
| SQLite WAL | `wal_autocheckpoint` 1000 pages; the batching above keeps checkpoints rare | included above |
| Core logs | RAM ring buffer + journald volatile | 0 |
| Z2M | Console logs only; disk-write options chosen from spike S-2 | ≤ 15 MB/day (S-2 target) |
| Backups | Daily, compressed (history optional) | ~1–5 MB/day |

On SIGTERM (normal stop or update), the recorder flushes before exiting. On a power cut, at most 5 min of history is lost. This is acceptable, because history is not a source of truth. Configuration writes (automations, settings, registry) are separate, immediate transactions (G-10).

---

## 10. Security architecture (G-19, NFR-06)

| Layer | Measure |
|---|---|
| Network | HTTPS on 443 (TLS 1.2+) with a certificate signed by the hub's own CA, which can sign only for `.local` names and private addresses and which phones trust once; renewed by the hub; or an uploaded one (FR-64, [decision 0016](decisions/0016-m4-auth-details.md)); HTTP on 80 only redirects (unless the user opts in); broker on 127.0.0.1 only |
| Authentication | First admin created at onboarding (no defaults, FR-60); a forgotten password is reset over SSH with `thin-ha reset-password`; argon2id hashes; login rate limit of 10 failures / 5 min / IP, then a 15 min lockout (FR-65) |
| Sessions | Random 256-bit ID, only the hash is stored; `HttpOnly; Secure; SameSite=Strict` (over plain HTTP, a separate cookie without `Secure`, [decision 0016](decisions/0016-m4-auth-details.md)); 30-day idle expiry; list and revoke (FR-62). Last use is kept in memory and written at most once an hour (G-07). Ending a session or deleting a user closes their WebSocket connections |
| API | Every route needs a session or a bearer token (FR-102) except the public list of [contracts.md §2.8](contracts.md#28-authentication--roles). `GET /health` returns status, version and uptime only. `nosniff`, no framing by other pages |
| CSRF | Requests that change state over cookies must have a matching `Origin`, or `Sec-Fetch-Site: same-origin` |
| Authorization | Role check in `service` (not only in handlers), so the REST and WS paths can't differ (FR-61). A call without a principal is refused; automations and links act as the system |
| Process | Non-root `thinha` user; systemd sandboxing (§3.2); access only to serial devices; writes only to `/var/lib/thin-ha` |
| Updates | Signed releases (ed25519); privileged install steps limited to one oneshot unit |
| Secrets | Broker credentials, the Zigbee network key and the Sensibo API key live in `settings` (in the DB and in backups); never logged, and the API never returns the Sensibo key; backup encryption in v1.x (FR-83). The tailscale state dir (node key) is in backups too, so a restored hub keeps its remote URL; the old Pi must be off before the restored one starts |
| Z2M | Never exposed: frontend disabled, no LAN-facing listeners |
| Remote access (FR-67, FR-73; [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) | Off by default; can't be turned on before onboarding is done. Reaches the core only through tailscaled, on a loopback listener; a request is remote **because of the listener it arrived on**, never because of a header. Remote policy, checked in `service`/`auth`: only the hub's `ts.net` host name (also added to the CSRF origin list); onboarding never served; per-IP and per-account lockouts (10 failures / 5 min, then 15 min) and a global remote login limit (30 / 5 min, then 5 min), which never lock LAN logins; the client address comes from tailscaled, which replaces a forged one (S-7); sessions marked `remote`, valid only there, 7-day idle expiry; while remote access is on, the LAN listeners answer loopback clients only on `/health`, because tailscaled passes connections of tailnet devices to any port on to `127.0.0.1` ([decision 0017](decisions/0017-remote-access-details.md)); API tokens LAN-only unless marked `remote_allowed`; a system notification for each new remote login; the setting `remote.allow_admin` (on by default) gives remote admin sessions the user role when off. The G-19 endpoint scan runs against both listeners. TOTP stays optional (FR-66, v1.x) |

---

## 11. Failure-handling matrix (G-08, G-09)

| Failure | Detection | Recovery | Target |
|---|---|---|---|
| Core panics or hangs | Process exit / missed systemd watchdog ping (30 s) | systemd restarts (`Restart=always`), Z2M is killed with it and restarted by the new core | ≤ 45 s |
| Sensibo unreachable (internet or Sensibo down) | Two polls in a row fail | Sensibo adapter `Degraded` (`cloud_unreachable`), its ACs unavailable; nothing else affected; polling goes on every 60 s and recovers by itself | next poll after it returns |
| tailscaled crashes (remote access on) | Child process exit | `remote` restarts it with the supervisor's backoff; remote status `unreachable` meanwhile; LAN UI, API and automations unaffected | ≤ 30 s typical |
| Internet or Tailscale down (remote access on) | `tailscale status --json` reports no control connection | Remote status `unreachable`; nothing else affected; tailscaled reconnects by itself (exempt from G-18) | measured in S-7 |
| Tailscale login expired or Funnel not allowed | `tailscale status --json` | Remote status `needs_login` or `needs_funnel_approval`, system notification with what to do; LAN unaffected | user action |
| Z2M crashes | Child process exit | supervisor restarts it with backoff (2 → 15 s cap); after 5 failures in 10 min → adapter `Degraded`, UI banner, keep retrying every 60 s | ≤ 30 s typical |
| Z2M stuck (alive, unresponsive) | No reply to a `bridge/request/health_check` probe every 60 s (2 misses) | supervisor kills and restarts it | ≤ 3 min |
| Coordinator unplugged | Z2M exits / bridge offline | §8.7 | ≤ 60 s after replug |
| Device offline | Z2M availability | Entity `unavailable`; automations that use it skip with a trace note | FR-05 timeouts |
| Power loss | — (boot) | WAL recovery on open; pending timers restored; ≤ 30 s of history lost | ≤ G-04 after boot |
| Disk nearly full (> 90 %) | `system` checks every 10 min | Notification; history purge shortened to 1 day; scheduled backups paused | — |
| Disk full / DB write fails | Write error | Read-only mode: control still works (in memory), config changes are refused with a clear error, notification | — |
| Clock not synchronized | timesyncd status | Banner warning; time triggers still run on the local clock (NFR-08) | — |
| Failed update | Health check timer | Automatic rollback (§8.6) | ≤ 2 min |
| Automation loop | Rate limit (§7.2) | Automation paused + notification | ≤ 10 s |

---

## 12. Observability (NFR-07)

- **`GET /health`** (no auth): `{"status":"ok|degraded|down","version":"1.0.0","uptime_s":…}`. Used by the update health check.
- **System health page** (admin): version, uptime, CPU, RSS of the core, Z2M and tailscaled when it runs (from `/proc`), remote access status, disk usage and bytes written today (from `/proc/<pid>/io`, so users can check G-07 themselves), coordinator type, firmware and channel, device counts (online/offline), clock status, last backup.
- **Logs:** two ring buffers (core, Z2M), filtered by level and downloadable (FR-53).
- **Diagnostics bundle** (v1.x): logs + health snapshot + redacted settings.

---

## 13. Traceability (v1 MUST → components)

| Requirements | Components |
|---|---|
| FR-01–06 (Zigbee) | `adapter/z2m`, `supervisor`, `broker`, `registry`, `backup` |
| FR-10–12 (data model) | `registry`, `state`, `store` |
| FR-20–26 (UI) | `web`, `httpapi` (WS), `state`, `service` (inbox), `history` |
| FR-30–36 (automations) | `automation`, `scheduler`, `service` |
| FR-40–42 (scenes, helpers) | `service`, `rules`, `scheduler` |
| FR-50–53 (history, logs) | `history`, `system` |
| FR-60–65, FR-67 (users, security, remote policy) | `auth`, `httpapi`, `service` |
| FR-70–72 (setup) | `system`, `supervisor` (coordinator detection), OS avahi |
| FR-73 (remote access) | `remote`, `service`, `httpapi` (remote listener), `supervisor` (process helpers) |
| FR-80–82 (backup) | `backup`, `store`, `adapter/z2m` |
| FR-90–93 (updates) | `update`, systemd helper units (§16, [package.md](package.md)) |
| FR-100–102 (API) | `httpapi`, `api/openapi.yaml` |
| NFR-03, NFR-04 | `history`, `store` (§9) |
| NFR-05 | systemd unit, `supervisor` (§11) |
| NFR-06 | `auth`, `httpapi`, systemd sandbox (§10) |
| NFR-07 | `system`, `/health` (§12) |
| NFR-08 | `system`, `scheduler` |
| AC-01 | §3.1 (core + Z2M, plus tailscaled only while remote access is on, [decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) |
| AC-02 | §3, stack.md §2.10 (no containers) |
| AC-03 | `store` (SQLite) |
| AC-04 | `adapter` interface, import-lint rule (§4.2) |
| AC-05 | `store` migrations, versioned payloads (§6.2) |
| AC-06 | Rule format (§7.1) |
| AC-07 | `web` (`go:embed`) |
| AC-08 | No plugin loading anywhere |
| AC-09 | Release tarball (stack.md §2.10) |

---

## 14. Extensibility

- **MQTT adapter (v1.x, FR-103):** a second `Adapter` implementation in `internal/adapter/mqtt`. It reuses the embedded broker (adds an optional LAN listener with separate credentials) and maps devices that use HA-style MQTT discovery or Tasmota topics into the same `Device`/`Capability` model. Nothing above the adapter layer changes.
- **HA-compatible discovery export (v1.x):** a bus subscriber that publishes HA MQTT discovery and state topics, so thin-HA entities can be seen from other systems.
- **Matter / Z-Wave (Later):** would come as new adapters, probably each with its own helper process (python-matter-server or Z-Wave JS). That needs a recorded change to AC-01 at that time.
- **New entity domains:** added in `adapter` (mapping), `registry` (domain definition), the UI (control), and in automation and scene validation. Additive only (G-12).

---

## 15. Repository layout

```
thin-ha/
  cmd/thin-ha/              # main, subcommands
  internal/
    adapter/  adapter/z2m/  adapter/yeelight/  adapter/sensibo/
    auth/ automation/ backup/ broker/ history/ httpapi/ link/
    registry/ remote/ rules/ scheduler/ service/ state/ store/
    supervisor/ system/ update/ web/
  api/openapi.yaml          # public API contract
  migrations/               # numbered SQL files (embedded)
  web/                      # Svelte app (src/, public/, vite.config.ts)
  sim/                      # Z2M-protocol simulator
  bench/                    # G-xx benchmark scripts
  packaging/                # install.sh, systemd units, versions.env, release scripts
  docs/                     # requirements.md, arch.md, stack.md, versioning.md, package.md,
                            # dependencies.md, acceptance/
```

---

## 16. Release & update mechanism

thin-HA updates itself as **one unit**: the core, Node.js and Z2M are always updated together from one signed package. There is no separate package manager on the device, and `apt` never touches thin-HA. Only the OS is updated by `apt`.

```
 release index (signed, per channel) ──daily check──► update component ──► UI: "1.4.0 available" + notes
                                                             │  admin clicks Update / uploads file
                                                             ▼
         verify package (signature, hashes, version rules) ─► pre-update backup (DB snapshot + Z2M data)
                                                             ▼
         install side by side: /opt/thin-ha/releases/<new>  ─► switch `current` symlink ─► restart
                                                             ▼
         health gate (≤ 90 s: /health ok + adapter ready) ──ok──► done; prune old releases
                                                             └─fail─► roll back: old symlink + restore DB snapshot (≤ 2 min)
```

| Aspect | Design | Reference |
|---|---|---|
| Version numbers | SemVer. Only a MAJOR may break the public contract. Minors at most once per quarter. | [versioning.md](versioning.md), G-11, G-12 |
| Package | One self-contained `thin-ha_<ver>_linux-arm64.tar.gz` with a signed manifest | [package.md](package.md), AC-09 |
| Discovery | Daily check of a signed per-channel index (`stable` default, `beta` opt-in). Can be turned off. Sends no identifying data. | [package.md §6](package.md#6-release-index-online-updates), NFR-11 |
| Trigger | Admin only. Never automatic. | FR-90 |
| Offline | Upload the package file in the UI, or `thin-ha update <file>` | FR-93 |
| Trust | ed25519 signature checked with keys compiled into the binary, plus per-file hashes, before anything is installed | [package.md §5](package.md#5-signing--verification), NFR-06 |
| Upgrade path | Direct within a major. Crossing a major requires the latest minor first (`min_upgrade_from`). | [versioning.md §5](versioning.md#5-compatibility--upgrade-paths) |
| Data | Automatic pre-update backup. Forward-only migrations run at the first start of the new version. | §8.5, AC-05 |
| Safety | Two releases kept on disk. Health gate plus automatic rollback. | §8.6, G-21 |
| Privilege | The service cannot write to `/opt`. One oneshot root unit, allowed by a narrow polkit rule, does the install, switch and rollback. | §8.6, NFR-06 |
| Bundled components | Z2M and Node.js upgrades ship only in MINOR releases (PATCH only for security), behind the adapter regression gate | [stack.md §5](stack.md#5-version-pinning--upgrade-policy) |
