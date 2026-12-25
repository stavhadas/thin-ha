# thin-home-assistant — Public Contracts

| | |
|---|---|
| Status | Draft v0.1 (contract) |
| Date | 2026-11-29 |
| Related | [versioning.md](versioning.md) · [arch.md](arch.md) · [dev-flow.md](dev-flow.md) (step 8) |

This is the entry point to thin-HA's public contracts: everything a client, a script or a stored document can depend on. Within a major version these only change in backward-compatible ways ([versioning.md §2](versioning.md#2-the-public-contract), G-12). This document lists the contracts, defines the conventions they share, and describes how CI enforces them.

---

## 1. Index

| Contract | Item | Human-readable spec | Machine-readable spec |
|---|---|---|---|
| REST API | C-1 | this doc §3 | [`api/openapi.yaml`](../api/openapi.yaml) (OpenAPI 3.1) |
| WebSocket API | C-1 | [ws-protocol.md](ws-protocol.md) | — (message shapes reuse OpenAPI components) |
| Entity model: IDs, domains, states, commands | C-4, C-1, C-2 | [entity-model.md](entity-model.md) | [`schemas/common.json`](../schemas/common.json), [`schemas/command.v1.json`](../schemas/command.v1.json) |
| Automation format | C-2 | [rule-format.md](rule-format.md) | [`schemas/automation.v1.json`](../schemas/automation.v1.json) |
| Scene and helper formats | C-3 | [rule-format.md §7–8](rule-format.md#7-scenes) | [`schemas/scene.v1.json`](../schemas/scene.v1.json), [`schemas/helper.v1.json`](../schemas/helper.v1.json) |
| Fixtures | — | [`schemas/examples/README.md`](../schemas/examples/README.md) | `schemas/examples/{valid,invalid}/` |

Other contract items in [versioning.md §2](versioning.md#2-the-public-contract), such as backup restore (C-5), platforms (C-6), paths and ports (C-7) and CLI commands (C-8), are specified in [package.md](package.md), [arch.md](arch.md) and [requirements.md](requirements.md).

**When the prose and the machine-readable spec disagree, it's a bug in one of them.** Fix it in the same PR. Until then, the machine-readable spec wins for **shape** and the prose wins for **meaning**.

---

## 2. Shared conventions

### 2.1 JSON
- `application/json`, UTF-8, `snake_case` keys.
- **Tolerant readers:** clients **must ignore unknown fields** and **must accept unknown enum values**, such as a new domain, event type, error code or trace result. They treat an unknown value as "other" and keep working. This rule is what makes additive changes non-breaking.
- **Strict writers:** the server **rejects unknown fields** in request bodies and stored documents with `validation_failed`, so typos are caught early. A newer client talking to an older server gets a clear error, never silent data loss.
- `null` means "no value". An optional field that is absent means "the default".

### 2.2 Identifiers
| Kind | Format | Example |
|---|---|---|
| Entity | [entity-model.md §1.2](entity-model.md#12-entity-id) | `light.0x0017880102a1b2c3_light` |
| Device | IEEE `0x` + 16 hex | `0x0017880102a1b2c3` |
| Everything users create | Prefix + [ULID](https://github.com/ulid/spec) (26 chars, Crockford base32) | `aut_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2` |

Prefixes: `usr_` user · `ses_` session · `tok_` API token · `area_` area · `aut_` automation · `scn_` scene · `bkp_` backup · `ntf_` notification · `op_` operation. Run IDs (traces) are bare ULIDs. IDs are opaque: clients must not parse them, except to read the domain from an entity ID.

### 2.3 Time
- Timestamps: RFC 3339, **UTC**, `Z` suffix, millisecond precision: `2027-04-02T19:41:07.512Z`.
- Local times of day (`"07:30"`) are in the configured timezone. They are used only in rule documents and settings.
- Dates in the UI are formatted by the client, which is responsible for local display.

### 2.4 Durations
Go-style strings with units `h`, `m`, `s` in that order, at least one: `"90s"`, `"10m"`, `"1h30m"`. Signed durations (sun offsets) may start with `-`. Pattern in `common.json#/$defs/duration`. Each field sets its own maximum (e.g. 24h for delays). Fractional seconds (light `transition`) are plain JSON numbers instead.

### 2.5 Errors
REST errors use [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) `application/problem+json` with a stable `code`:
```json
{
  "type": "https://thin-ha.invalid/problems/validation_failed",
  "title": "Validation failed",
  "status": 400,
  "code": "validation_failed",
  "detail": "The automation has 2 errors.",
  "errors": [
    { "path": "/actions/0/params/brightness_pct", "code": "maximum", "message": "must be ≤ 100" },
    { "path": "/triggers/1/entity", "code": "entity_not_found", "message": "light.0x… does not exist" }
  ]
}
```
WebSocket errors carry the same `code`, `message` and `errors[]` ([ws-protocol.md §2.2](ws-protocol.md#22-result)).

**`code` values are part of the contract.** `title`, `detail` and `message` are for people. They may change and may be translated, so clients branch on `code` only. Clients must treat an unknown `code` as a generic error with the given HTTP status.

| Code | HTTP | Meaning |
|---|---|---|
| `validation_failed` | 400 | The body, a query parameter or a document is invalid. See `errors[]`. |
| `unauthenticated` | 401 | No valid session or token |
| `forbidden` | 403 | Authenticated, but the role is too low; or a change from another site (§2.8) |
| `onboarding_completed` | 403 | Onboarding endpoint after onboarding is done |
| `not_found` | 404 | Generic resource not found |
| `entity_not_found` | 404 | Entity not found (also used inside `errors[]`) |
| `conflict` | 412 | `If-Match` ETag is stale |
| `operation_in_progress` | 409 | Another backup, restore or update is running |
| `entity_unavailable` | 409 | Command to an `unavailable` entity |
| `not_supported` | 409 | Valid command, but this device can't do it |
| `device_not_responding` | 409 | The device didn't answer the leave request; remove it again with `force=true` |
| `last_admin` | 409 | Would leave no admin |
| `username_taken` | 409 | Another user has this username |
| `slug_taken` | 409 | Helper slug already used |
| `already_running` | 409 | Manual run of a `single`-mode automation that is running |
| `version_not_installable` | 409 | Update not allowed (`min_upgrade_from`, channel, downgrade) |
| `payload_too_large` | 413 | Upload over the limit |
| `rate_limited` | 429 | Too many requests or login attempts (`Retry-After`) |
| `adapter_unavailable` | 503 | Zigbee adapter not ready |
| `internal` | 500 | Bug. Logged with a correlation ID in `instance`. |

Validation `errors[].code` uses JSON-Schema-style keywords (`required`, `type`, `pattern`, `minimum`, `maximum`, `enum`, `additional_property`) plus the semantic codes above (`entity_not_found`, `scene_not_found`, `not_supported`, `max_depth`).

### 2.6 Pagination
Only collections that grow without limit are paginated: history, logbook, notifications and logs.
- Request: `limit` (1–1000, default 100), `cursor` (opaque).
- Response: `next_cursor`, which is a string, or `null` on the last page.
- Cursors are valid for at least 10 minutes. An expired cursor gives `validation_failed`.

Every other collection (areas, devices, entities, automations, scenes, helpers, users, backups) is returned whole. G-22 bounds their size (≤ 150 devices, ≤ 200 automations).

### 2.7 Concurrency (ETags)
Automations, scenes, areas and settings return an `ETag` header. Writes accept `If-Match: <etag>`. If the resource has changed since then, the write fails with `412 conflict` and the client must re-read. `If-Match` is optional in v1, so scripts can do a blind overwrite, but the UI always sends it. (Making it mandatory later would be a breaking change, so it stays optional for all of v1.)

### 2.8 Authentication & roles
| Mechanism | Who | How |
|---|---|---|
| Session cookie `thinha_session` | The UI | Set by `login` / `onboardingCreateAdmin`. `HttpOnly; Secure; SameSite=Strict`. Over plain HTTP, if it is turned on, the cookie is `thinha_session_http` without `Secure` ([decision 0016](decisions/0016-m4-auth-details.md)). Writes also need a same-origin `Origin` or `Sec-Fetch-Site: same-origin` header (CSRF, arch §10). |
| Bearer token | Scripts, integrations | `Authorization: Bearer thha_…` from `createToken` (FR-63) |

Through remote access (FR-67, [decision 0017](decisions/0017-remote-access-details.md)):
- A session works only on the side where it was started (`Session.origin`), and a token only if it has `remote_allowed`; otherwise the answer is `401`.
- The onboarding operations and `getTlsCa` answer `404`.
- A request for a host name other than the hub's public one gets `421` with no body, on any path.
- With `Settings.remote.allow_admin` off, admins act with the `user` role.

Every operation in OpenAPI has `x-role`:
| Role | Can |
|---|---|
| `public` | Only `login`, `getOnboarding`, onboarding admin creation (until the first user exists), restore during onboarding, the hub's CA certificate (`getTlsCa`) and `/health` |
| `user` | Read everything except admin areas; control entities; apply scenes; run automations; manage own sessions, password and notifications |
| `admin` | Everything, including devices, automations, users, settings, backups, updates, system |

The role is checked in the core's `service` layer, never only in the UI (arch §10), so REST and WebSocket enforce the same rules.

### 2.9 Limits
| Limit | Value |
|---|---|
| JSON request body | 1 MB |
| Upload (backup restore, release package) | 150 MB |
| Entity commands | 50/s per client (REST and WS combined per session) |
| Login failures | 10 per 5 min per IP, then 15 min lockout (FR-65) |
| Remote login failures (FR-67) | 10 per 5 min per IP and per account, then 15 min lockout; 30 per 5 min in total, then 5 min. They never affect logins on the LAN |
| History query | ≤ 20 entities, ≤ 31 days per request |

Lowering any limit is a breaking change. Raising one is not.

### 2.10 Versioning & deprecation
- REST: path prefix `/api/v1`. A new path version comes only with a major release, and the old one is served for that whole major ([versioning.md §4](versioning.md#4-internal-version-numbers)).
- WebSocket: `protocol` in the hello ([ws-protocol.md §7](ws-protocol.md#7-compatibility-rules)).
- Documents: their own `version` field ([rule-format.md §9](rule-format.md#9-evolution-of-these-formats)).
- Deprecated operations and fields are marked `deprecated: true` in OpenAPI. Responses from deprecated operations carry `Deprecation` and `Sunset` headers ([versioning.md §8](versioning.md#8-deprecation-policy)).

---

## 3. REST API

The full spec is [`api/openapi.yaml`](../api/openapi.yaml): 80 operations in 17 tags, each with `operationId`, `x-role`, request and response schemas and error responses. Base URL `https://<host>/api/v1`, except `GET /health`.

### 3.1 Resource overview
| Tag | Paths | Notes |
|---|---|---|
| auth | `/auth/login`, `/auth/logout`, `/auth/me`, `/auth/sessions[/{id}]`, `/tokens[/{id}]` | |
| onboarding | `/onboarding`, `/onboarding/{admin,location,complete}` | Locked after `complete` |
| users | `/users[/{id}]`, `/users/{id}/password` | |
| areas | `/areas[/{id}]`, `/areas/order` | |
| devices | `/devices[/{id}]` | `DELETE` sends a Zigbee leave |
| entities | `/entities[/{id}]`, `/entities/{id}/command`, `/states` | |
| zigbee | `/zigbee`, `/zigbee/permit_join` | |
| automations | `/automations[/{id}]`, `…/run`, `…/trace`, `/automations/validate` | Document = `automation.v1.json` |
| scenes | `/scenes[/{id}]`, `…/apply`, `/scenes/capture` | Document = `scene.v1.json` |
| helpers | `/helpers[/{entity_id}]` | Document = `helper.v1.json`; state via entity commands |
| history | `/history`, `/logbook` | Paginated |
| notifications | `/notifications[/{id}]`, `/notifications/read_all` | Paginated |
| settings | `/settings` | JSON merge patch |
| backups | `/backups[/{id}]`, `…/download`, `/backups/restore` | Long-running |
| updates | `/updates`, `/updates/{check,install,upload,rollback}` | Long-running |
| operations | `/operations/{id}` | |
| system | `/system/{info,health,logs,tls}`, `/health` | |

### 3.2 Documents and records
Stored documents (automations, scenes, helpers) are wrapped in a **record** that adds server-owned fields:
```json
{
  "id": "aut_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2",
  "document": { "version": 1, "name": "Hallway light at night", "...": "..." },
  "problems": [],
  "running": false,
  "last_run_at": "2027-04-02T19:41:07.512Z",
  "last_result": "completed",
  "created_at": "2027-03-01T08:00:00.000Z",
  "updated_at": "2027-03-14T21:12:44.003Z"
}
```
`POST` and `PUT` take the **bare document**. `GET` returns the record. The document in a response always uses the latest format `version`, even if it was saved in an older one ([rule-format.md §9](rule-format.md#9-evolution-of-these-formats)).

### 3.3 Long-running operations
Backup create, restore, update install and rollback return `202` with an `Operation` (`op_…`):
```json
{ "id": "op_01JE…", "kind": "update_install", "status": "running", "progress": 40, "step": "verifying package", "started_at": "…", "finished_at": null, "error": null, "result": null }
```
Clients poll `GET /operations/{id}` or follow the WebSocket `operation` topic. Only **one** operation of these kinds runs at a time (`409 operation_in_progress`). Restore and update end with the core restarting. Clients see the WebSocket `shutdown` message, reconnect, and then read the operation's final state.

### 3.4 Commands
`POST /entities/{id}/command` takes `{ "command": …, "params": … }` ([entity-model.md §4](entity-model.md#4-domains-v1)) and returns `202` once the command is dispatched. The resulting state arrives over WebSocket. The UI sends commands over WebSocket for lower latency (G-05). Both paths share one implementation.

---

## 4. WebSocket API

See [ws-protocol.md](ws-protocol.md). In short: `wss://<host>/api/v1/ws`, an envelope of `{id, type}` messages answered by `result`, snapshot-then-diff state subscriptions, topic event subscriptions, commands, bounded queues with `resync_required`.

---

## 5. Documents

See [rule-format.md](rule-format.md) for meaning and `schemas/*.json` for shape. All documents:
- carry their own `version`
- are strict (unknown fields rejected)
- contain no templates or code (AC-06)
- refer to entities by entity ID and to scenes by scene ID, never by display name

---

## 6. Contract testing

These run in CI on every PR. The CI/CD plan ([dev-flow.md step 12](dev-flow.md#2-scope-of-step-12-cicd-plan-docscicdmd)) adds them to the pipeline.

| # | Check | Fails when |
|---|---|---|
| CT-1 | **Spec validity:** `api/openapi.yaml` validates as OpenAPI 3.1; `schemas/*.json` validate as JSON Schema 2020-12; every `$ref` resolves | The spec is malformed |
| CT-2 | **Fixtures:** every `schemas/examples/valid/*` validates; every `invalid/*` fails | A schema change accepts something it shouldn't, or rejects something it should accept |
| CT-3 | **Routes ↔ spec:** the set of routes in the Go router equals the set of `paths × methods` in OpenAPI, and every operation's `x-role` matches the router's role guard | An endpoint is undocumented, a documented one is missing, or a role differs |
| CT-4 | **Responses ↔ spec:** in Go handler tests and Playwright end-to-end runs, every response body is validated against its OpenAPI schema | The implementation drifts from the spec |
| CT-5 | **Breaking-change diff:** `oasdiff breaking` on OpenAPI, plus a schema diff of `schemas/*.json`, against the **last release tag** | A breaking change, unless the PR is on an open major branch ([versioning.md §9.3](versioning.md#93-commits)) |
| CT-6 | **Error codes:** every `code` returned in tests is listed in §2.5 | A new code was added without documenting it |
| CT-7 | **Docs links:** all Markdown cross-links and anchors resolve | Docs drift |

Tools such as `oasdiff`, the OpenAPI validator and the JSON Schema validator are **CI-only**. They are not runtime dependencies and don't count against G-13.

---

## 7. Traceability (v1 MUST FRs with an API surface)

| FR | Operations / contract elements |
|---|---|
| FR-02 pairing | `startPermitJoin`, `stopPermitJoin`, `getZigbee`; WS `permit_join`, topic `zigbee` |
| FR-03 interview, entities | WS `device_interviewed`, `entity_added`; `getDevice` |
| FR-04 rename/area/remove device | `updateDevice`, `removeDevice` |
| FR-05 availability | `Entity.available`, `Device.available`; WS `state_changed`; timeouts in `Settings.zigbee.availability` |
| FR-06 coordinator backup | Part of `createBackup` / `restoreBackup` |
| FR-10–12 data model | entity-model.md; `listEntities`, `getEntity`, `updateEntity`, `listAreas` … |
| FR-21 home view, favorites | `listAreas`, `listEntities?favorite=`, `updateEntity` (`favorite`) |
| FR-22 controls | `commandEntity`; WS `command`; command.v1.json |
| FR-23 live updates | WS `subscribe_states` |
| FR-24 entity page | `getEntity` (`used_by_automations`), `getHistory`, `getLogbook?entity_id=` |
| FR-25 themes | UI only, no API |
| FR-26 notifications | `listNotifications`, `updateNotification`, `markAllNotificationsRead`, `deleteNotification`; WS topic `notification` |
| FR-30 editor | `createAutomation`, `replaceAutomation`, `setAutomationEnabled`, `deleteAutomation`, `validateAutomation` |
| FR-31–33 triggers/conditions/actions | automation.v1.json; rule-format.md §3–5 |
| FR-34 run modes | `mode`; rule-format.md §6.1 |
| FR-35 run now, trace | `runAutomation`, `getAutomationTrace`; WS topic `automation_run` |
| FR-36 survive restart | rule-format.md §6.2 (behaviour) |
| FR-40 scenes | `createScene`, `captureScene`, `replaceScene`, `applyScene`, … |
| FR-41, FR-42 helpers | `createHelper`, `updateHelper`, `deleteHelper`; `commandEntity` on `toggle.*` / `timer.*` |
| FR-50 retention | `Settings.history.retention_days` |
| FR-51 history graph | `getHistory` |
| FR-52 logbook | `getLogbook` |
| FR-53 logs | `getSystemLogs` |
| FR-60 first admin | `onboardingCreateAdmin` |
| FR-61 roles | `x-role`; `createUser`, `updateUser` |
| FR-62 sessions | `login`, `logout`, `listSessions`, `revokeSession` |
| FR-63 tokens | `listTokens`, `createToken`, `revokeToken` |
| FR-64 HTTPS | `getTls`, `uploadTls`, `resetTls`, `getTlsCa`; `Settings.network.http_enabled` |
| FR-65 rate limit | `login` → `429 rate_limited` |
| FR-67 remote policy | `Session.origin` (`lan` \| `remote`), `Token.remote_allowed`, `Settings.remote.allow_admin`; §2.8, §2.9 ([decision 0017](decisions/0017-remote-access-details.md)) |
| FR-70 onboarding | `getOnboarding`, `onboardingCreateAdmin`, `onboardingSetLocation`, `onboardingComplete` |
| FR-72 settings | `getSettings`, `updateSettings` |
| FR-73 remote access | Planned for MR, added to `api/openapi.yaml` when MR starts: `getRemote` (status, mode, URL, login URL), `updateRemote` (`mode`: `off` \| `public` \| `tailnet`), `logoutRemote`; WS topic `remote` |
| FR-80 backup | `createBackup`, `listBackups`, `downloadBackup`, `deleteBackup` |
| FR-81 restore | `restoreBackup` |
| FR-82 scheduled backups | `Settings.backup` |
| FR-90 update UI | `getUpdates`, `checkForUpdates`, `installUpdate` |
| FR-91 pre-update backup, rollback | `installUpdate` operation steps; `rollbackUpdate` |
| FR-92 release notes | `ReleaseInfo.notes` |
| FR-93 offline update | `uploadUpdate` |
| FR-100 REST | `api/openapi.yaml` |
| FR-101 WebSocket | ws-protocol.md |
| FR-102 auth everywhere | `security` on every operation; `x-role: public` only where listed in §2.8 |

---

## 8. Changing a contract

1. Change the machine-readable spec **and** the prose spec in the same PR. Add or adjust fixtures.
2. Mark the change type in the PR (additive / deprecation / breaking) using the tables in [versioning.md §3](versioning.md#3-version-bump-decision-table) and each spec's evolution section.
3. CT-5 must pass. If it fails, the change is breaking. Either rework it to be additive, or move it to a major branch.
4. Add a changelog entry (under *Added*, *Deprecated* or *Breaking changes*).
