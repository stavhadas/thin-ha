# thin-home-assistant — Entity Model

| | |
|---|---|
| Status | Draft v0.1 (contract) |
| Date | 2026-11-29 |
| Related | [contracts.md](contracts.md) · [rule-format.md](rule-format.md) · [ws-protocol.md](ws-protocol.md) · [arch.md §5.4](arch.md#54-mapping-exposes--entities) |
| Machine-readable | [`schemas/common.json`](../schemas/common.json), [`schemas/command.v1.json`](../schemas/command.v1.json) |

This document is the shared vocabulary of thin-HA: what an entity is, how it is identified, and the states, attributes and commands of each domain. The REST API, the WebSocket protocol, automations and scenes all use these terms. It is part of the public contract: entity IDs are contract item **C-4**, and domain states and commands are part of **C-1** and **C-2** ([versioning.md §2](versioning.md#2-the-public-contract)).

---

## 1. Identifiers

### 1.1 Device ID
A 64-bit ID, written as lowercase hex with a `0x` prefix. It never changes; for Zigbee and Yeelight it is fixed by the hardware.
- **Zigbee:** the IEEE address, e.g. `0x00158d0001a2b3c4`.
- **Yeelight:** the device's LAN-protocol `id`, e.g. `0x00000000267f5344` ([decision 0013](decisions/0013-yeelight-local-adapter.md)).
- **Sensibo:** the first 64 bits of SHA-256 of `sensibo:<pod id>`, since Sensibo's pod IDs are short strings such as `JisXKeqk` ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)).

### 1.2 Entity ID
```
<domain>.<object_id>
```
| Kind | `object_id` | Example |
|---|---|---|
| Device entity | `<device_id>_<property>` | `binary_sensor.0x00158d0001a2b3c4_contact` |
| Helper | `<slug>` (chosen at creation) | `toggle.guest_mode`, `timer.laundry` |

Rules:
- Pattern: `^[a-z][a-z_]{0,30}\.[a-z0-9_]{1,100}$` (`common.json#/$defs/entity_id`).
- `<property>` is the device property, normalized to `[a-z0-9_]`. Devices with several endpoints get a suffix, e.g. `switch.0x…_switch_l1`, `switch.0x…_switch_l2`.
- **IDs are stable.** Renaming an entity or device, moving it to another area, or upgrading thin-HA or Zigbee2MQTT never changes an entity ID (G-12). If a converter change would rename a property, the adapter keeps the old ID ([arch.md §5.5](arch.md#55-reconciliation)).
- **IDs are never reused.** After an entity is deleted, its ID is never given to a different entity. (A device that is removed and paired again gets its old IDs back, because they come from its IEEE address.)
- A helper's slug is set when the helper is created and **cannot be changed**. Its display name can be changed.

### 1.3 Other IDs
Users, sessions, tokens, areas, automations, scenes, backups, notifications and operations use prefixed ULIDs ([contracts.md §2.2](contracts.md#22-identifiers)).

---

## 2. The entity object

Returned by `GET /api/v1/entities` and `GET /api/v1/entities/{id}`, and pushed over WebSocket.

```json
{
  "id": "light.0x0017880102a1b2c3_light",
  "domain": "light",
  "device_id": "0x0017880102a1b2c3",
  "name": "Hallway ceiling",
  "area_id": "area_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2",
  "icon": null,
  "hidden": false,
  "favorite": true,
  "device_class": null,
  "state": "on",
  "attributes": {
    "brightness_pct": 40,
    "color_mode": "color_temp",
    "color_temp_kelvin": 2700,
    "supported_color_modes": ["brightness", "color_temp"],
    "min_color_temp_kelvin": 2200,
    "max_color_temp_kelvin": 6500
  },
  "available": true,
  "last_changed": "2027-04-02T19:41:07.512Z",
  "last_updated": "2027-04-02T19:41:07.512Z"
}
```

| Field | Type | Writable | Meaning |
|---|---|---|---|
| `id` | entity ID | no | §1.2 |
| `domain` | string | no | §4. Clients must accept domains they don't know. |
| `device_id` | device ID or `null` | no | `null` for helpers |
| `name` | string (1–100) | yes | Display name. Defaults to the device name plus the property. |
| `area_id` | area ID or `null` | yes | Defaults to the device's area |
| `icon` | string or `null` | yes | Icon name from the UI icon set; `null` = the domain's default |
| `hidden` | bool | yes | Hidden from the generated dashboard (still usable in automations) |
| `favorite` | bool | yes | Shown in Favorites (FR-21) |
| `device_class` | string or `null` | no | §4.3, §4.4 |
| `state` | string, number or `null` | via commands | §3 |
| `attributes` | object | via commands | Per domain, §4. Clients must ignore attributes they don't know. |
| `available` | bool | no | `false` when the device is offline. `state` is then `"unavailable"`. |
| `last_changed` | timestamp | no | When `state` last changed |
| `last_updated` | timestamp | no | When `state` or any attribute last changed |

Fields a client can write are changed with `PATCH /api/v1/entities/{id}` (FR-11). State and attributes change only through commands (§4) or device reports.

---

## 3. Common states

| State | Meaning |
|---|---|
| `unavailable` | The device is offline (FR-05), or the Zigbee adapter is down. `available` is `false`. |
| `unknown` | Online, but no value has been reported yet (e.g. right after pairing) |

Every domain can be in these two states, in addition to its own states. The rules for how automations treat them are in [rule-format.md §3.1](rule-format.md#31-state).

All other string states are **lowercase**.

---

## 4. Domains (v1)

The canonical machine-readable command definitions are in [`schemas/command.v1.json`](../schemas/command.v1.json). Commands are always sent as:
```json
{ "command": "<name>", "params": { … } }
```
Commands are **domain-level**: they describe what the user wants, not what Zigbee does. `adapter/z2m` translates them, for example `brightness_pct` 0–100 → Z2M `brightness` 0–254. Z2M payloads never appear in the contract.

Units in the contract are **always metric** (§5). Imperial units are for display only.

### 4.1 `light`
| | |
|---|---|
| **States** | `on`, `off` |
| **Attributes** | `brightness_pct` int 0–100 · `color_mode` (`onoff` \| `brightness` \| `color_temp` \| `rgb`) · `color_temp_kelvin` int · `rgb` [r,g,b] 0–255 · `supported_color_modes` array · `min_color_temp_kelvin`, `max_color_temp_kelvin` int |
| **Commands** | `turn_on` {`brightness_pct`? 0–100, `color_temp_kelvin`? 1000–10000, `rgb`? [r,g,b], `transition`? 0–300 s} — `rgb` and `color_temp_kelvin` cannot be used together · `turn_off` {`transition`?} · `toggle` {} |
| **Notes** | A value outside the light's supported range is clamped, and the clamp is noted in the command result. `turn_on` with `brightness_pct: 0` turns the light off. |

### 4.2 `switch`
| | |
|---|---|
| **States** | `on`, `off` |
| **Attributes** | — (power and energy measured by a plug are separate `sensor` entities) |
| **Commands** | `turn_on`, `turn_off`, `toggle` (no params) |

### 4.3 `binary_sensor`
| | |
|---|---|
| **States** | `on`, `off`. The meaning of `on` depends on `device_class`. |
| **Device classes** | `contact` (on = open) · `motion` / `occupancy` (on = detected) · `water_leak` (on = leak) · `smoke` (on = smoke) · `tamper` (on = tampered) · `vibration` (on = vibrating) · `battery_low` (on = low) |
| **Attributes** | — |
| **Commands** | none |

### 4.4 `sensor`
| | |
|---|---|
| **State** | A JSON **number** for numeric sensors, a string for enum sensors, `null` if unknown |
| **Device classes and units** | `temperature` °C · `humidity` % · `illuminance` lx · `pressure` hPa · `power` W · `energy` kWh · `voltage` V · `current` A · `battery` % · `co2` ppm · `pm25` µg/m³ · `signal_strength` LQI 0–255 (hidden by default) |
| **Attributes** | `unit` string · `state_class` (`measurement` \| `total_increasing`) |
| **Commands** | none |

### 4.5 `event`
Button presses and other momentary actions. An event is something that happens, not a state.
| | |
|---|---|
| **State** | Timestamp of the last event, or `unknown` |
| **Attributes** | `event_type` (the last event, e.g. `single`, `double`, `hold`, `release`, `brightness_up`) · `event_types` (all event types this entity can fire) |
| **Commands** | none |
| **Notes** | Use the `event` trigger in automations, not a state trigger ([rule-format.md §3.2](rule-format.md#32-event)). |

### 4.6 `cover`
| | |
|---|---|
| **States** | `open`, `closed`, `opening`, `closing` |
| **Attributes** | `position` int 0–100 (0 = closed, 100 = open), only if `supports_position` · `supports_position` bool |
| **Commands** | `open`, `close`, `stop` (no params) · `set_position` {`position` 0–100, required} |

### 4.7 `climate`
| | |
|---|---|
| **States** | The HVAC mode: `off`, `heat`, `cool`, `auto`, `dry`, `fan_only` |
| **Attributes** | `current_temperature` °C · `target_temperature` °C, `null` in a mode without one (an AC's `auto` or `fan_only`) · `min_temp`, `max_temp`, `temp_step` · `hvac_modes` array · `hvac_action` (`off` \| `idle` \| `heating` \| `cooling`), optional · optional, for air conditioners ([decision 0014](decisions/0014-sensibo-cloud-adapter.md)): `fan_mode` and `fan_modes`, `swing_mode` and `swing_modes`, `swing_horizontal_mode` and `swing_horizontal_modes`; the values are lowercase names the device reports, e.g. `low`, `high`, `auto`, `stopped`, `range_full`, `fixed_top` |
| **Commands** | `set_temperature` {`temperature` 5–35 °C, required; clamped to the device's `min_temp`/`max_temp`; an AC rounds it to a value its remote offers} · `set_mode` {`mode`, required; must be in `hvac_modes`} · `set_fan_mode` {`fan_mode`, required; must be in `fan_modes`} · `set_swing_mode` {`swing_mode`, required; must be in `swing_modes`} · `set_swing_horizontal_mode` {`swing_horizontal_mode`, required; must be in `swing_horizontal_modes`}. An AC's settings can differ by mode; a value the current mode doesn't offer is refused with `not_supported`. |

### 4.8 `lock`
| | |
|---|---|
| **States** | `locked`, `unlocked`, `jammed` |
| **Attributes** | — |
| **Commands** | `lock`, `unlock` (no params) |
| **Notes** | The UI asks for confirmation before `unlock` (FR-22). The API does not; callers are responsible. |

### 4.9 `toggle` (helper)
| | |
|---|---|
| **States** | `on`, `off` |
| **Attributes** | — |
| **Commands** | `turn_on`, `turn_off`, `toggle` |
| **Config** | [rule-format.md §8](rule-format.md#8-helpers) |

### 4.10 `timer` (helper)
| | |
|---|---|
| **States** | `idle`, `active`, `paused` |
| **Attributes** | `duration` (duration string of the current or last run) · `remaining` (duration string, when active or paused) · `finishes_at` (timestamp, when active) |
| **Commands** | `start` {`duration`?, defaults to the configured `default_duration`; starting an active timer restarts it; `start` without `duration` resumes a paused timer} · `pause` · `cancel` |
| **Events** | Fires `finished` (it ran out) or `cancelled`. Use the `event` trigger with `event_type` ([rule-format.md §3.2](rule-format.md#32-event)). |

### 4.11 Command results
A command is **accepted** when it has been validated and sent to the device. thin-HA does not wait for the device to confirm (arch §7.2, G-05). The new state comes later, as a `state_changed` event. Errors:

| Code | When |
|---|---|
| `validation_failed` | Unknown command for the domain, or invalid params |
| `entity_not_found` | No such entity |
| `entity_unavailable` | The entity is `unavailable` |
| `adapter_unavailable` | The Zigbee adapter is not ready |
| `not_supported` | The command is valid for the domain but not for this device (e.g. `set_position` without `supports_position`, an `rgb` light command on a white-only bulb) |

---

## 5. Units

- **The contract uses metric units only:** temperatures in °C, plus the units in §4.4. This applies to states, attributes, command params and automation thresholds.
- The user's unit setting (`metric` \| `imperial`, FR-72) affects **display only**. The UI converts values when it shows them and converts input back when it saves.
- This means changing the unit setting never changes what an automation does. A rule with `"below": 18.5` always means 18.5 °C.

---

## 6. Evolution

| Change | Allowed in |
|---|---|
| New domain, device class, attribute, command or optional command param | MINOR (clients must accept unknown values, [contracts.md §2.1](contracts.md#21-json)) |
| New state value in an existing domain | MINOR, if existing states keep their meaning |
| Renaming or removing a domain, state, attribute or command; changing a unit or range | MAJOR |
| Changing the entity ID scheme | MAJOR (C-4) |
