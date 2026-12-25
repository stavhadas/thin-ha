# thin-home-assistant — WebSocket Protocol

| | |
|---|---|
| Status | Draft v0.1 (contract) |
| Date | 2026-11-29 |
| Protocol version | `1` |
| Related | [contracts.md](contracts.md) · [entity-model.md](entity-model.md) · [`api/openapi.yaml`](../api/openapi.yaml) |

The WebSocket API carries **live state** and **low-latency commands**. The UI uses it for everything that changes while you're looking at it (FR-23), and for sending commands from controls (G-05). Every operation it offers also exists in the REST API. WebSocket is never the only way to do something. It is part of contract item **C-1** ([versioning.md §2](versioning.md#2-the-public-contract)).

---

## 1. Connection

| | |
|---|---|
| URL | `wss://<host>/api/v1/ws` |
| Subprotocol | none |
| Frames | Text frames only, one JSON object per frame, UTF-8 |
| Max frame size | 64 KB in either direction. A bigger client frame closes the connection with code `1009`. |
| Compression | `permessage-deflate` is supported (negotiated by the client) |

### 1.1 Authentication
One of:
1. **Session cookie** (the UI): the cookie is sent with the upgrade request, so the connection is authenticated straight away. The `Origin` header must match the server's origin (CSRF protection, arch §10).
2. **API token** (scripts): connect without a cookie, then send this as the **first message within 5 s**:
   ```json
   { "id": 1, "type": "auth", "token": "<api token>" }
   ```
   The reply is `result` with `ok: true`, or `ok: false` with code `unauthenticated` followed by a close (`4401`). On success the hello follows.

Until authentication succeeds, every other message is answered with `unauthenticated`. Roles apply the same way as in REST: a `user` session can't do admin-only actions ([contracts.md §2.8](contracts.md#28-authentication--roles)).

### 1.2 Hello
Right after the connection is authenticated, the server sends:
```json
{ "type": "hello", "protocol": 1, "api_version": 1, "server_version": "1.4.0", "user": { "id": "usr_…", "role": "admin" } }
```
A client must check `protocol`. If it doesn't support that version, it should close and tell the user to reload or upgrade.

`role` is the role for the whole connection. When an admin changes it, the server closes the connection with `1012`, and the client gets the new role by connecting again.

### 1.3 Keep-alive
- The client sends `ping` at least every **30 s**. The server replies with a `result`.
- A connection with no client message for **60 s** is closed (`4408`).
- The server also uses WebSocket-level ping frames. Clients don't need to handle these explicitly.

---

## 2. Message envelope

### 2.1 Client → server
```json
{ "id": 42, "type": "<message type>", … }
```
- `id`: an integer chosen by the client, unique and increasing within the connection. It is returned in the matching `result`.
- Every client message gets **exactly one** `result`.

### 2.2 Result
```json
{ "id": 42, "type": "result", "ok": true, "data": { … } }
{ "id": 42, "type": "result", "ok": false, "error": { "code": "validation_failed", "message": "…", "errors": [ { "path": "/params/brightness_pct", "code": "maximum", "message": "must be ≤ 100" } ] } }
```
`error` has the same `code`, `message` and `errors[]` as the REST problem object ([contracts.md §2.5](contracts.md#25-errors)).

### 2.3 Server → client events
```json
{ "type": "event", "sub": 7, "seq": 1532, "event": { "type": "state_changed", … } }
```
- `sub`: the `id` of the subscribe message this event belongs to.
- `seq`: increases by 1 for each event in that subscription, starting at 1. A gap means events were lost; the client should resubscribe (§5).

### 2.4 Other server messages
| Type | Meaning |
|---|---|
| `hello` | §1.2 |
| `resync_required` | `{ "type": "resync_required", "sub": 7, "reason": "slow_consumer" }`. The subscription has been closed; subscribe again for a new snapshot (§5). |
| `shutdown` | `{ "type": "shutdown", "reason": "restart" \| "update" }`. The server is about to close the connection on purpose. Reconnect with backoff. |

---

## 3. Client message types

| Type | Role | Fields | `data` in the result |
|---|---|---|---|
| `auth` | — | `token` | `{ "user": {…} }` |
| `ping` | any | — | `{}` |
| `subscribe_states` | any | `filter`? | Snapshot (§3.1) |
| `subscribe_events` | any (some topics admin) | `topics` | `{}` |
| `unsubscribe` | any | `sub` | `{}` |
| `command` | any | `entity`, `command`, `params`? | `{ "accepted_at": "<timestamp>" }` |
| `permit_join` | admin | `seconds` (0 = stop, 1–254) | `{ "until": "<timestamp>" \| null }` |

Unknown types get `ok: false` with code `unknown_message_type`. The connection stays open.

### 3.1 `subscribe_states`
```json
{ "id": 7, "type": "subscribe_states", "filter": { "entity_ids": ["light.0x…_light"], "area_ids": ["area_…"], "domains": ["light", "switch"] } }
```
- `filter` is optional. All fields are optional and combined with AND; values within a field are combined with OR. With no filter, every entity is included.
- The `result` contains a **snapshot** of all matching entities in their current state: `{ "entities": [ <entity object>, … ] }` ([entity-model.md §2](entity-model.md#2-the-entity-object)).
- After that, the subscription delivers `state_changed`, `entity_added`, `entity_updated` and `entity_removed` events for matching entities, starting from `seq` 1, with no gap and no duplicate between the snapshot and the first event.

### 3.2 `subscribe_events`
```json
{ "id": 8, "type": "subscribe_events", "topics": ["zigbee", "notification", "operation"] }
```
| Topic | Events | Role |
|---|---|---|
| `zigbee` | `adapter_status`, `permit_join`, `device_joined`, `device_interviewed`, `device_left` | admin |
| `device` | `device_added`, `device_updated`, `device_removed` | any |
| `link` | `link_added`, `link_updated`, `link_removed` | any |
| `notification` | `notification` | any |
| `remote` | `remote` | admin |
| `automation_run` | `automation_run` | any |
| `operation` | `operation` | admin |
| `system` | `system_status`, `update_available`, `clock_status` | admin |

Topics the server doesn't know are ignored (they appear in `data.ignored_topics`). A topic that needs `admin` from a `user` session fails with `forbidden`.

### 3.3 `command`
```json
{ "id": 9, "type": "command", "entity": "light.0x…_light", "command": "turn_on", "params": { "brightness_pct": 60 } }
```
- The same validation and errors as `POST /api/v1/entities/{id}/command` ([entity-model.md §4.11](entity-model.md#411-command-results)).
- `ok: true` means **accepted and sent to the device**, not that the device has changed. The change arrives as a `state_changed` event.
- Rate limit: **50 commands per second** per connection. Beyond that: `rate_limited`.

---

## 4. Event types

All events have a `type`. Clients **must ignore event types they don't know**, and fields they don't know.

| Event | Fields |
|---|---|
| `state_changed` | `entity_id`, `state`, `attributes`, `available`, `last_changed`, `last_updated`. Always the **full** new state and attributes, not a diff. |
| `entity_added` | `entity` (full entity object) |
| `entity_updated` | `entity` (full object), sent when metadata changes: name, area, icon, hidden, favorite |
| `entity_removed` | `entity_id` |
| `device_added` / `device_updated` | `device` (full device object, as in REST) |
| `device_removed` | `device_id` |
| `link_added` / `link_updated` | `link` (full link record, as in REST `LinkRecord`). `link_updated` is also sent when loop protection pauses a link. |
| `link_removed` | `link_id` |
| `adapter_status` | `adapter` (`zigbee`), `status` (`starting` \| `ready` \| `degraded` \| `down`), `reason`? |
| `permit_join` | `open` (bool), `remaining` (seconds), `until` (timestamp or null). Sent when permit-join changes and every 5 s while it is open. |
| `device_joined` | `device_id`, `at` |
| `device_interviewed` | `device_id`, `result` (`started` \| `successful` \| `failed`), `supported` (bool, when successful) |
| `device_left` | `device_id`, `at` |
| `notification` | `notification` (full object, as in REST) |
| `remote` | `remote` (full object, as in REST `Remote`), sent when the status of remote access changes |
| `automation_run` | `automation_id`, `run_id`, `phase` (`started` \| `finished`), `result`? (when finished, [rule-format.md §6.4](rule-format.md#64-traces)) |
| `operation` | `operation` (full object: `id`, `kind`, `status`, `progress`, `error`) |
| `system_status` | `status` (`ok` \| `degraded` \| `down`), `problems` (list of codes) |
| `update_available` | `version`, `security` (bool) |
| `clock_status` | `synchronized` (bool) |

Example:
```json
{ "type": "event", "sub": 7, "seq": 12, "event": {
  "type": "state_changed",
  "entity_id": "binary_sensor.0x00158d0001a2b3c4_contact",
  "state": "on", "attributes": {}, "available": true,
  "last_changed": "2027-04-02T19:41:07.512Z", "last_updated": "2027-04-02T19:41:07.512Z"
} }
```

---

## 5. Delivery, ordering & resync

- **Ordering:** events within one subscription arrive in the order they happened. There is no ordering guarantee across subscriptions.
- **At most once:** an event is delivered at most once per subscription. Nothing is replayed after a reconnect. Use a fresh snapshot instead.
- **Slow clients:** the server keeps a queue of at most **1000 events** per connection. If the queue overflows, or a write blocks for more than **5 s**, the server sends `resync_required` for each affected subscription and closes them. The client then subscribes again and gets a new snapshot. This keeps memory bounded (G-01) and means a slow phone can't slow down the hub.
- **Coalescing:** if several `state_changed` events for the **same entity** are waiting in the queue, the server may send only the newest one. State is always sent in full, so the client loses nothing that it needs.
- **Reconnect:** after a disconnect, the client reconnects with exponential backoff (1 s, 2 s, 4 s … capped at 30 s, with jitter), authenticates, and subscribes again.

---

## 6. Limits & close codes

| Limit | Value |
|---|---|
| Frame size | 64 KB |
| Subscriptions per connection | 20 |
| Connections per user | 10 (G-22 asks for 5 concurrent UI clients; this leaves room) |
| Commands | 50 per second per connection |
| Event queue | 1000 per connection |

| Close code | Meaning |
|---|---|
| `1000` | Normal close |
| `1001` | Server going away (restart or update; preceded by `shutdown`) |
| `1009` | Frame too large |
| `1012` | The user's role changed: connect again |
| `4400` | Protocol error (invalid JSON, missing `id` or `type`) |
| `4401` | Not authenticated (no valid cookie, or no `auth` within 5 s) |
| `4403` | Session or token revoked or expired, or user deleted, while connected |
| `4408` | Keep-alive timeout |
| `4429` | Too many connections for this user |

---

## 7. Compatibility rules

| Change | Allowed in |
|---|---|
| New client message type, new event type, new topic, new field in any message | MINOR. Clients must ignore what they don't know; servers reply `unknown_message_type` to unknown client messages. |
| New error code | MINOR (clients must handle unknown codes as generic errors) |
| Changing the envelope (`id`, `type`, `result`, `event`, `sub`, `seq`), the hello, authentication, or the meaning of an existing message or event | MAJOR, with `protocol` +1 |
| Lowering a limit | MAJOR |
