# 0014 — Sensibo: a cloud adapter now, with the API key stored by the core

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-16 |
| Changes | [requirements.md §3.1](../requirements.md#31-device-connectivity), [roadmap.md](../roadmap.md) (milestone MS; M4–M6 releases move up one minor), [arch.md §5.1](../arch.md#51-adapter-interface), [entity-model.md §1.1, §4.7](../entity-model.md#47-climate), [rule-format.md §7](../rule-format.md) |
| Related | [0007](0007-future-device-support.md) · [0013](0013-yeelight-local-adapter.md) · AC-04 · principle 3 (local first) · principle 4 · G-18 · [S-6](../spikes/S-6.md) |

## Context
[Decision 0007](0007-future-device-support.md) made Sensibo a named "Later" exception and the owner's way to control the AC. The owner wants it now, after Yeelight. They asked for direct control from the hub first and Sensibo's servers only as a fallback.

What is possible (research and spike S-6, 2026-12-16):
- **No local route on the owner's units.** They are three Sensibo Sky v2 pods (ESP8266, firmware SKY30047, the latest offered). A full port scan from the Pi found no open port; they don't advertise HomeKit or Matter, and the API reports `homekitSupported: false`. HomeKit, which is local, exists only on the Sensibo Air and Air Pro.
- **Reflashing** the Sky with ESPHome would make it local, but means opening the case and wiring a USB-serial adapter. The owner declined.
- **Sensibo's cloud API v2** works well: one request returns every pod with its AC state, readings, connection state and the remote's capabilities; a command is confirmed in its own reply (0.4–0.5 s). Polling every 30 s for 10 minutes was never limited; a burst of about 10 requests got HTTP 429 with `Retry-After: 2`.

## Decision
1. **Sensibo moves from Later to v1**, as milestone MS (`0.5.0`) after MY. It is the core's only cloud integration; the general cloud row stays Never.
2. **`internal/adapter/sensibo` uses the cloud API v2** at `https://home.sensibo.com/api/v2` only, over HTTPS with the system's certificate roots and no redirects followed. It polls every pod in one request every 60 s, merges commands to one pod within 1 s into one state, and waits as told on a 429.
3. **It is exempt from G-18** (offline features) and isolated (principle 4): when Sensibo can't be reached, only its devices are unavailable, and the adapter reports `degraded` with the reason `cloud_unreachable`.
4. **The API key is a credential the core stores**, like the Zigbee network key: in the `settings` table (and so in backups), set through `PUT /adapters/{adapter}/credential`, never returned by the API and never logged. Sensibo takes the key as a query parameter, so the adapter strips the URL from every error it returns. Any adapter can take a credential this way (`adapter.Credentialed`).
5. **Adding devices** works like Yeelight: once the key is set, the pods on the account are added when pairing opens. A pod's device ID is the first 64 bits of SHA-256 of `sensibo:<pod id>`, in the existing device ID format; its default name is the room name set in the Sensibo app.
6. **The `climate` domain grows, additively** (entity-model §4.7): the modes `dry` and `fan_only`; the attributes `fan_mode(s)`, `swing_mode(s)` and `swing_horizontal_mode(s)`; the commands `set_fan_mode`, `set_swing_mode` and `set_swing_horizontal_mode`. The AC's display light is a `switch` entity.
7. No new runtime dependency (G-13 unchanged): the client uses the Go standard library.

## Feature admission (requirements §2.3)
- Core job: control the owner's air conditioners.
- Used by most target users: no; accepted as the owner's named exception, as in 0007.
- G-01–G-22: one small HTTPS request a minute; G-18 doesn't apply (point 3). The G-xx checks run at the MS exit on the rig.
- No breaking change: the new routes, adapter name, climate modes, attributes and commands are additive.
- No new dependency.
- Configured in the UI: the key in Settings › Sensibo, adding in Add device.

## Alternatives considered
| Option | Why not |
|---|---|
| Reflash the Skys with ESPHome | Fully local, but needs opening each unit and soldering or jumper wires, and ends the Sensibo app; the owner declined. |
| Replace the Skys with Sensibo Air units and use HomeKit | Local, but new hardware, and HomeKit lacks fan speed and swing on Sensibo. |
| A Zigbee IR blaster per AC | Local and already in scope (decision 0007), but the owner already uses the Sensibos. |
| Webhooks or push from Sensibo | Not offered for account API keys; polling every 60 s matches how often readings change (~90 s). |
| Keep the key in a file or environment variable | Not settable from the UI, and outside backups; the settings table is where the core already keeps secrets. |

## Consequences
- The core makes its first outbound internet connection, only to `home.sensibo.com`, only while a key is set. The security review asked for in 0007 is points 2 and 4.
- Backups now hold the Sensibo API key, as they hold the Zigbee network key, until backup encryption (FR-83).
- `cmd/thin-ha`, `internal/testkit` and the simulator wire a third adapter, with a fake Sensibo API (`sim/sensibo`).
- The milestones after MS release one minor version later than planned.
