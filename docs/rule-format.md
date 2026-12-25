# thin-home-assistant — Rule Format (automations, scenes, helpers, links)

| | |
|---|---|
| Status | Draft v0.1 (contract) |
| Date | 2026-11-29 |
| Related | [contracts.md](contracts.md) · [entity-model.md](entity-model.md) · [arch.md §7](arch.md#7-automation-engine) |
| Machine-readable | [`schemas/automation.v1.json`](../schemas/automation.v1.json), [`schemas/scene.v1.json`](../schemas/scene.v1.json), [`schemas/helper.v1.json`](../schemas/helper.v1.json), [`schemas/link.v1.json`](../schemas/link.v1.json) |

This document defines what automation, scene and helper documents **mean**. The JSON Schemas define their **shape**. A valid document is one that passes its schema **and** the extra server checks listed here. Together they are contract items **C-2** and **C-3** ([versioning.md §2](versioning.md#2-the-public-contract)).

The format is **declarative**. There are no templates, no expressions and no scripting (AC-06). The visual editor (FR-30) reads and writes exactly this format.

> **Implemented (M2).** Every trigger, condition and action type in this document runs, with run modes, restarts (§6.2), loop protection and traces. Automations are saved through the API ([contracts.md §3](contracts.md#3-rest-api)). The M1 rule file `automations.json` in the data directory, if present, is imported once at startup and renamed `automations.json.imported` ([decision 0011](decisions/0011-automations-next.md)); a document that names an entity or scene that doesn't exist is imported with that problem (§6.5), any other invalid document is skipped with a log line.

---

## 1. Principles

1. **Explicit over clever.** Every behaviour can be read from the document. Defaults are listed in this spec.
2. **Strict documents.** Unknown fields are rejected (`validation_failed`), so typos are caught when the document is saved, not at 3 a.m. when it runs.
3. **Stable meaning.** A document that is valid in version 1.0 does the same thing in every 1.x release (G-12).
4. **Bounded.** Every list, duration and nesting level has a limit, so one rule can't exhaust the Pi.

---

## 2. Automation document

```json
{
  "version": 1,
  "name": "Hallway light at night",
  "description": "",
  "enabled": true,
  "mode": "restart",
  "triggers":   [ … ],
  "conditions": [ … ],
  "actions":    [ … ]
}
```

| Field | Required | Default | Rules |
|---|---|---|---|
| `version` | yes | — | Rule format version. Now `1`. |
| `name` | yes | — | 1–100 characters. Doesn't need to be unique. |
| `description` | no | `""` | ≤ 500 characters |
| `enabled` | no | `true` | A disabled automation is never started by its triggers. A manual run (§6.6) still works. |
| `mode` | no | `single` | §6.1 |
| `triggers` | yes | — | 1–10. **Any** trigger starts a run (OR). |
| `conditions` | no | `[]` | 0–20. **All** must be true (AND) when a trigger fires. |
| `actions` | yes | — | 1–50 at the top level. They run in order. |

The automation's ID (`aut_…`), timestamps and ETag are **not** part of the document. The API puts them around it ([contracts.md §3](contracts.md#3-rest-api)).

**Server checks beyond the schema:**
- Every referenced entity and scene exists.
- A `command` is valid for the target entity's domain **and** supported by that device ([entity-model.md §4.11](entity-model.md#411-command-results)).
- `if` actions and `and`/`or`/`not` groups are nested at most **3** levels deep.
- The total number of actions, including nested ones, is ≤ 100.
- Durations: `for` ≤ 24h, `delay` ≤ 24h, `wait.timeout` ≤ 24h; sun offsets within ±6h.
- `numeric`: if both `above` and `below` are given, `above` < `below`.

Saving an automation that references a **deleted** entity fails. If an entity is deleted **after** an automation has been saved, the automation stays saved and marks the problem in its trace and in the UI (§6.5).

---

## 3. Triggers

A trigger is something that **happens**. When a trigger fires, the conditions are checked (§4) and, if they all pass, a run starts (§6).

### 3.1 `state`
```json
{ "type": "state", "entity": "binary_sensor.0x…_contact", "attribute": null, "from": "off", "to": "on", "for": "30s" }
```
- Fires when the entity's state (or the given `attribute`) **changes**. A report that repeats the same value does nothing.
- `from` / `to`: one value or a list (matches any). If omitted, any value matches. Values are compared as strings; numbers are compared after formatting.
- **`unavailable` and `unknown`:** changes **to or from** these states are ignored, **unless** `from` or `to` names them. So `to: "on"` does not fire when a device comes back online already `on`. To react to a device going offline, use `to: "unavailable"`.
- `for`: the new value must hold for this long. If it changes during that time, the trigger is cancelled. When it fires, the trigger's time is the end of the `for` period.
- `attribute` with no `from`/`to`: fires on any change of that attribute.

### 3.2 `event`
```json
{ "type": "event", "entity": "event.0x…_action", "event_type": ["single", "double"] }
```
- Fires when the entity fires an event. Allowed entity domains: `event` (button presses) and `timer` (`finished`, `cancelled`).
- `event_type`: one value or a list. If omitted, any event fires it.
- Events don't use `unavailable`, and an event that was missed while a device was offline is never replayed.

### 3.3 `time`
```json
{ "type": "time", "at": "07:30", "weekdays": ["mon", "tue", "wed", "thu", "fri"] }
```
- Fires every day at `at` (local time, configured timezone), or only on the given `weekdays`.
- **Daylight saving time:** if `at` falls into the hour skipped in spring, it fires at the first valid minute after it. If `at` falls into the hour repeated in autumn, it fires **once**, the first time.
- If the clock is not synchronized (NFR-08), time triggers still fire on the local clock, and the trace notes `clock_unsynchronized`.
- Missed while thin-HA was not running: not fired later.

### 3.4 `sun`
```json
{ "type": "sun", "event": "sunset", "offset": "-30m" }
```
- Fires at sunrise or sunset at the configured location, shifted by `offset` (±6h, with a leading `-` for before).
- On days without a sunrise or sunset (polar regions), the trigger doesn't fire that day.
- Sun times are recalculated daily and whenever the location changes (arch §7.2).

### 3.5 `numeric`
```json
{ "type": "numeric", "entity": "sensor.0x…_temperature", "below": 18.5, "for": "10m" }
```
- Fires when the value **crosses into** the range: from outside it to inside it. A range is `> above`, `< below`, or both (`above < value < below`, both bounds exclusive).
- It does **not** fire again while the value stays inside the range. It is re-armed when the value leaves the range.
- If the value is already inside the range when the automation is enabled or thin-HA starts, it does **not** fire. It waits for the next crossing.
- `for`: the value must stay inside the range this long.
- Non-numeric values (including `unavailable` / `unknown`) count as **outside** the range, but crossing back in from them does not fire (to avoid firing when a device reconnects).
- Values are in metric units ([entity-model.md §5](entity-model.md#5-units)).

---

## 4. Conditions

Conditions are checked **once**, at the moment a trigger fires. A condition is `false` if any entity it uses is `unavailable` or `unknown`, unless it explicitly asks for those states.

| Type | Fields | True when |
|---|---|---|
| `state` | `entity`, `attribute`?, `is` (value or list), `for`? | The current value is in `is` (and has been for at least `for`) |
| `numeric` | `entity`, `attribute`?, `above`?, `below`? | The current value is numeric and inside the range (exclusive bounds) |
| `time` | `after`?, `before`?, `weekdays`? | The local time is ≥ `after` and < `before`. If `after` > `before`, the window crosses midnight (e.g. 22:00–06:00). `weekdays` counts from the day the window starts. |
| `sun` | `after`?, `after_offset`?, `before`?, `before_offset`? | After the given sun event (+offset) and/or before the other. `after: sunset, before: sunrise` means "dark" and crosses midnight. |
| `and` | `conditions` (1–20) | All are true |
| `or` | `conditions` (1–20) | At least one is true |
| `not` | `conditions` (1–20) | **None** is true |

The `conditions` list of an automation is an implicit `and`.

---

## 5. Actions

Actions run in order. Each one starts when the previous one has finished. Every action has a result in the trace (§6.4).

| Type | Fields | Behaviour |
|---|---|---|
| `command` | `entity`, `command`, `params`?, `continue_on_error`? | Sends a domain command ([entity-model.md §4](entity-model.md#4-domains-v1)). Done once the command has been dispatched to the device (no wait for confirmation). Also used for helpers: `toggle.*` → `turn_on`/`turn_off`/`toggle`; `timer.*` → `start`/`pause`/`cancel`. |
| `scene` | `scene`, `continue_on_error`? | Applies the scene (§7). Done once all its commands are dispatched. |
| `delay` | `duration` (≤ 24h) | Waits. Survives restarts (§6.2). |
| `wait` | `until` (one condition), `timeout` (≤ 24h), `on_timeout` (`stop` default \| `continue`) | Waits until `until` becomes true. Continues immediately if it is already true, and as soon as a `for` inside `until` is fulfilled. On timeout, the run stops or continues. Survives restarts. |
| `notify` | `title` (1–100), `message`? (≤ 1000), `continue_on_error`? | Adds an in-app notification (FR-26). See placeholders below. |
| `if` | `conditions` (1–20, AND), `then` (1–50), `else`? (1–50) | Evaluates the conditions at that moment and runs one branch. |

**Errors:** if a `command`, `scene` or `notify` action fails (e.g. `entity_unavailable`), the run **stops**, unless the action has `continue_on_error: true`. In that case the error is recorded in the trace and the run continues.

**Notify placeholders.** A fixed set of tokens is replaced in `title` and `message`. This is **not** a template language: there are no expressions, filters or conditionals, and tokens that aren't in this list are kept as written.

| Token | Value |
|---|---|
| `{trigger.entity_name}` | Display name of the entity that fired the trigger (empty for time and sun triggers) |
| `{trigger.state}` | Its new state (or event type for `event` triggers) |
| `{automation.name}` | This automation's name |
| `{time}` | Local time of the trigger, `HH:MM` |
| `{date}` | Local date of the trigger, `YYYY-MM-DD` |

---

## 6. Run behaviour

### 6.1 Modes
| Mode | When a trigger fires while a run is in progress |
|---|---|
| `single` (default) | The new trigger is ignored. The trace records `skipped_already_running`. |
| `restart` | The current run is cancelled (any pending delay or wait is dropped), and a new run starts. |

### 6.2 Restarts and power loss
- Pending `delay` and `wait` actions, `for` timers, and active `timer` helpers are saved (arch §7.3).
- After a restart, if a saved deadline has **not** passed, it continues as normal.
- If it passed **≤ 5 minutes ago**, it fires immediately.
- If it passed **more than 5 minutes ago**, the run is dropped and the trace records `dropped_after_restart`. Long outages never cause surprising actions hours later.
- Triggers that would have fired while thin-HA was not running are not fired later.

### 6.3 Loop protection
If one automation starts more than **20 runs in 10 seconds**, it is automatically disabled (`enabled: false`). A notification and a log entry are created, and the user has to turn it on again. Manual runs (§6.6) don't count, and saving the automation (turning it on again included) starts a new 10-second window.

### 6.4 Traces
Each automation keeps the trace of its **last run** (FR-35). It is returned by `GET /api/v1/automations/{id}/trace`. It is read-only and part of the API contract:
```json
{
  "automation_id": "aut_…",
  "run_id": "01JE0…",
  "started_at": "2027-04-02T19:41:07.512Z",
  "finished_at": "2027-04-02T19:41:07.530Z",
  "result": "completed",
  "trigger": { "index": 0, "type": "state", "entity": "binary_sensor.0x…", "from": "off", "to": "on", "at": "…" },
  "conditions": [ { "path": "conditions/0", "result": true }, { "path": "conditions/1", "result": false, "reason": "state is on" } ],
  "steps": [ { "path": "actions/0", "type": "command", "started_at": "…", "finished_at": "…", "result": "ok" } ],
  "notes": []
}
```
`result` is one of `completed`, `conditions_failed`, `stopped_on_error`, `wait_timeout`, `cancelled_by_restart_mode`, `dropped_after_restart`, `skipped_already_running`, `disabled_by_loop_protection`, `cancelled_by_delete`. Clients must accept values not in this list.

- A step's `result` is `ok`, the error code of a failed `command`, `scene` or `notify` (with `error`), `timeout` for a `wait` that timed out, and for an `if` the branch taken: `then`, `else`, or `none` when the conditions are false and there is no `else`.
- `trigger.at` is when the trigger fired: the end of the `for` period, or the scheduled time of a `time` or `sun` trigger.
- Conditions are listed up to the first one that is false.
- A run that continued after a restart (§6.2) has the note `resumed_after_restart`, and its steps start at the delay or wait it resumed. `path` is a JSON pointer–style path into the document (`actions/2/then/0`).

### 6.5 Broken references
If an entity or scene used by a saved automation is deleted, the automation stays enabled. Triggers on the missing entity never fire, conditions on it are `false`, and actions on it fail with `entity_not_found`. The UI marks the automation as needing attention, and the API reports it in the automation's `problems` list.

### 6.6 Manual run
`POST /api/v1/automations/{id}/run` starts a run without a trigger. By default it **skips the conditions**; `{"check_conditions": true}` evaluates them first. `trigger` in the trace is `{"type": "manual"}`, and `{trigger.*}` placeholders are empty. Run modes apply: a manual run of a `single`-mode automation that is already running fails with `409 already_running`, and a `restart`-mode one cancels the current run.

---

## 7. Scenes

```json
{
  "version": 1,
  "name": "Evening",
  "targets": [
    { "entity": "light.0x…_light", "command": "turn_on", "params": { "brightness_pct": 30, "color_temp_kelvin": 2200 } },
    { "entity": "cover.0x…_cover", "command": "close" }
  ]
}
```
- `targets`: 1–100 domain commands.
- **Apply:** commands for **different** entities are sent **in parallel**. Commands for the **same** entity are sent in the order they are listed (e.g. `set_mode` then `set_temperature`). The scene is done once all are dispatched. If some targets fail (e.g. offline), the others still run; the result lists the failures.
- **Capture** (`POST /api/v1/scenes/capture` with a list of entity IDs) returns a scene document built from the current states. This is a starting point for the user to edit and save. It is not saved automatically. Mapping from state to command:
  - `light` on → `turn_on` with the current `brightness_pct` and either `color_temp_kelvin` or `rgb`, depending on `color_mode`; off → `turn_off`
  - `switch` / `toggle` → `turn_on` / `turn_off`
  - `cover` → `set_position` if supported, else `open` / `close`
  - `climate` → `set_mode` with the current mode, followed by `set_temperature` with the current target, then `set_fan_mode`, `set_swing_mode` and `set_swing_horizontal_mode` with the current values the entity reports (all omitted when the mode is `off`, and each omitted when the entity has none)
  - `lock` is **never** captured, so applying a scene can't unlock a door by surprise. It can still be added by hand.
  - Entities that are `unavailable`, or whose domain takes no commands, are skipped and listed in the response.

---

## 8. Helpers

### 8.1 Toggle
```json
{ "version": 1, "type": "toggle", "name": "Guest mode", "slug": "guest_mode", "initial": "restore" }
```
| Field | Rules |
|---|---|
| `slug` | `[a-z0-9_]{1,50}`, unique among toggles. Becomes the entity ID `toggle.<slug>`. **Cannot be changed.** |
| `initial` | State after a restart: `on`, `off`, or `restore` (the last state; default) |

### 8.2 Timer
```json
{ "version": 1, "type": "timer", "name": "Laundry", "slug": "laundry", "default_duration": "1h30m", "restore": true }
```
| Field | Rules |
|---|---|
| `slug` | As for toggles; entity ID `timer.<slug>` |
| `default_duration` | Used by `start` without a duration. ≤ 24h. |
| `restore` | `true` (default): an active timer keeps running across restarts, with the §6.2 rules. `false`: it goes back to `idle` after a restart, without firing. |

---

## 9. Evolution of these formats

| Change | Version effect | Release |
|---|---|---|
| New trigger, condition or action type | `version` (rule format) +1; old documents migrate unchanged | MINOR |
| New optional field with a default that keeps the old behaviour | `version` +1 | MINOR |
| New notify placeholder | none | MINOR |
| Raising a limit (e.g. 50 → 100 actions) | none | MINOR |
| Removing a type or field, changing a meaning or default, lowering a limit | `version` +1 | MAJOR |

The server stores documents in their latest version and migrates old ones at startup ([arch.md §6.2](arch.md#62-versioned-payloads)). The API **accepts** every rule format version of the current major and always **returns** the latest version. A client that wrote version 1 gets back an equivalent document with the current `version`.

## 10. Reserved

- **Automation templates** (FR-37, v1.x): a wrapper document with `$inputs` placeholders for entities. The top-level field names `template`, `inputs` and `$inputs` are reserved and are rejected by v1.0 servers.

---

## 11. Links (linked devices)

A **link** keeps two or more devices in the same state, both ways. Typical uses: two wall switches for one light, a wall switch and a smart bulb, or a wireless button that toggles a lamp. A link is not an automation. It has no triggers, conditions or actions to edit; it is created on an entity page ("Link with…", "Control with a button…").

```json
{
  "version": 1,
  "name": "Entrance button 1 + lamp",
  "entities": ["light.0x00158d0001a2b3c4_light", "switch.0xa4c138d9cd97950f_switch"],
  "buttons": [{ "entity": "event.0x70c59cfffe3e5311_action", "event_type": "1_single" }]
}
```
| Field | Rules |
|---|---|
| `version` | 1 |
| `name` | 1–100 characters |
| `entities` | 1–10 unique `light`, `switch` or `toggle` entities. They keep the same state. |
| `buttons` | 0–10 `{entity, event_type}`: an `event` entity and one of its `event_types` (e.g. `1_single`). That press toggles the link. |

A link has at least two members: two entities, or one entity and a button. Server checks beyond the schema: every entity exists and has the right domain, each `event_type` is one of the button's `event_types`, and an entity is in at most one link.

**What is kept in sync:**
- **On/off.** When a member turns on or off, every other member is turned on or off.
- **Brightness, between dimmable lights.** When a dimmable light that is on changes its brightness, every other dimmable light in the link gets the same `brightness_pct`. A switch has no brightness: a switch turning on turns a bulb on at the bulb's own brightness.
- Colour and colour temperature are not synced.

**How it behaves:**
- **No echo.** A member that already has the target state is not sent a command. When a commanded member reports its new state, nothing differs, so nothing is sent back.
- **Settling.** For 2 s after the link sends a command to a member, that member's own reports don't drive the link (a light reports intermediate brightness during a transition).
- **Unavailable members** are skipped (the core log notes it); they catch up the next time the link changes. Changes to or from `unavailable` and `unknown` never drive the link (as in §3.1).
- **A button press** (§3.2: the button's `event` state changes with that `event_type`) toggles the link: if any available member is on, all turn off; otherwise all turn on. Missed presses are never replayed.
- **Source.** Commands carry the source `link` and the link's ID, so the logbook shows what the link did.
- **Loop protection** as in §6.3: more than 20 propagations in 10 s pause the link (it stays saved, and the API shows `paused: true`) until it is saved again or the core restarts.
- **Broken references** as in §6.5: a member that no longer exists is listed in the link's `problems`; the link keeps working for the other members.
