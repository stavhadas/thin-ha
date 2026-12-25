# thin-home-assistant — UX

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [requirements.md](requirements.md) · [contracts.md](contracts.md) · [entity-model.md](entity-model.md) · [rule-format.md](rule-format.md) |
| Mockups | [`docs/ux/index.html`](ux/index.html): open in a browser and click through |

This document defines how thin-HA looks and behaves for its users. The clickable low-fidelity mockups in [`docs/ux/`](ux/) show the screens. This doc gives the rules they follow, the screen inventory, and the first-run walkthrough that requirement G-16 depends on. The mockups decide **layout and flow**. Visual design (colours, type, icons) is decided when the UI is built, within the rules in §1.

---

## 1. Principles

| # | Principle | In practice |
|---|---|---|
| U-1 | **Phone first** | Designed at 360 px wide first, then scaled up. Every action can be done with one thumb. |
| U-2 | **One tap to control** | A tap on a tile toggles it (light, switch, plug, toggle helper). Details are one more tap away (⋯ or long-press). The tile of an air conditioner or thermostat that is on is highlighted like a light and has − and + for its target temperature. |
| U-3 | **Rooms, not devices** | Home is grouped by area. Devices and entities are technical details, kept in Settings. |
| U-4 | **No jargon, no code** | No YAML, entity IDs, "exposes", "interview" or "coordinator" in user-facing text. Automations read like sentences. ("Zigbee stick" is fine.) |
| U-5 | **Honest state** | "Unavailable" is always visible (dashed tile, ⚠). The UI never shows a stale value as if it were current. After a command, the change is shown right away and confirmed or rolled back within 5 s (arch §8.3). |
| U-6 | **Safe by default** | Unlocking asks for confirmation. Destructive actions (remove device, delete, restore, update) ask once and say what will happen. Scenes never include locks. |
| U-7 | **Works offline** | No screen depends on the internet. Without it, only the update check, Sensibo devices and remote access are affected; the LAN UI at `thin-ha.local` keeps working. |
| U-8 | **Calm** | No animations beyond state transitions, no badges that can't be cleared, and nothing changes position while the user is looking at it. |
| U-9 | **Accessible** | WCAG 2.1 AA: contrast, focus order, labels, touch targets ≥ 44 px, and state is never shown by colour alone (NFR-10). |
| U-10 | **Light and dark** | Follows the OS setting (FR-25). |

---

## 2. Navigation

| Phone (< 900 px) | Desktop (≥ 900 px) |
|---|---|
| Bottom tabs: **Home · Automations · Inbox · Settings** | Side rail: Home · Automations · Scenes · Inbox · Settings |
| Details open as full pages or bottom sheets | Details open in a side panel |

- **Scenes and helpers** live next to Automations, as chips at the top of that tab, on phones. The desktop rail shows Scenes as its own entry.
- The Inbox tab shows a count of unread items.
- The **Add device** button is on Home (and in Settings → Devices). It's the most common setup action.
- Every URL can be bookmarked (e.g. `/entity/light.0x…`), so the PWA can be pinned to a specific room or device later.

---

## 3. Screen inventory

Each screen is listed with the requirements it covers and the API it uses ([contracts.md §7](contracts.md#7-traceability-v1-must-frs-with-an-api-surface)).

| Screen | Mockup | FRs | API |
|---|---|---|---|
| Login | [login](ux/login.html) | FR-62, FR-65 | `login`, `getMe` |
| Onboarding | [onboarding](ux/onboarding.html) | FR-01, FR-60, FR-70, FR-72, FR-81 | `getOnboarding`, `onboardingCreateAdmin`, `onboardingSetLocation`, `getZigbee`, `onboardingComplete`, `restoreBackup` |
| Home | [home](ux/home.html) | FR-05, FR-20–23 | WS `subscribe_states`, WS `command`, `listAreas` |
| Add device | [add-device](ux/add-device.html) | FR-02, FR-03, FR-04 | `startPermitJoin`, `stopPermitJoin`, WS topic `zigbee`, `updateDevice`, `updateEntity`, `removeDevice` |
| Light details | [entity-light](ux/entity-light.html) | FR-11, FR-22, FR-24, FR-51 | `getEntity`, WS `command`, `getHistory`, `getLogbook`, `updateEntity` |
| Climate details: − and +, a slider that jumps to any temperature, mode, fan and swing. Changes in quick succession are shown at once and sent as one command | — | FR-11, FR-22, FR-24 | `getEntity`, WS `command`, `getLogbook`, `updateEntity` |
| Sensor details | [entity-sensor](ux/entity-sensor.html) | FR-24, FR-51, FR-52 | `getEntity`, `getHistory`, `getLogbook` |
| Linked devices (a section of the light, switch and button pages) | — | FR-30 ([rule-format §11](rule-format.md#11-links-linked-devices)) | `listLinks`, `createLink`, `replaceLink`, `deleteLink`, WS topic `link` |
| Turn on with a door (a section of the light, switch and door sensor pages): on while the door is open, then for a chosen time after it closes, optionally only when dark. Saved as an ordinary automation; a light has one door, and one that was already on is left on | — | FR-30 | `listAutomations`, `getAutomation`, `createAutomation`, `replaceAutomation`, `deleteAutomation`, `getSettings` |
| Automations | [automations](ux/automations.html) | FR-30, FR-35 | `listAutomations`, `setAutomationEnabled`, WS topic `automation_run` |
| Automation editor | [automation-editor](ux/automation-editor.html) | FR-30–35 | `validateAutomation`, `createAutomation`, `replaceAutomation`, `runAutomation`, `deleteAutomation` |
| Last run | [automation-trace](ux/automation-trace.html) | FR-35 | `getAutomationTrace` |
| Scenes | [scenes](ux/scenes.html) | FR-40 | `listScenes`, `captureScene`, `createScene`, `replaceScene`, `applyScene`, `deleteScene` |
| Inbox | [inbox](ux/inbox.html) | FR-26 | `listNotifications`, `updateNotification`, `markAllNotificationsRead`, WS topic `notification` |
| Settings | [settings](ux/settings.html) | FR-04, FR-41, FR-42, FR-50, FR-53, FR-61–64, FR-72, FR-80–82, NFR-07 | `listDevices`, `listAreas`, `setAreaOrder`, `listHelpers`, `createHelper`, `listUsers`, `listSessions`, `listTokens`, `listBackups`, `createBackup`, `getSystemHealth`, `getSystemLogs`, `getSettings`, `updateSettings`, `getTls`, `uploadTls`, `resetTls` |
| Remote access (Settings › Remote access) | [remote.html](ux/remote.html) | FR-67, FR-73 | `getRemote`, `updateRemote`, `logoutRemote`, `listSessions` (origin), `listTokens` (`remote_allowed`), WS topic `remote`. One choice of **Off**, **Public link** and **Private** (Tailscale app). Steps: choose → sign in to Tailscale (opens the login URL) → allow the public link (a link to Tailscale, if it isn't allowed yet) → the URL as text and a QR code to open on the phone, with the status. A change that can cut off an admin who is connected remotely asks first. Recommends TOTP once it is available (v1.x). The remote URL is a separate origin from `thin-ha.local`, so the phone logs in and installs the PWA once per URL ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)) |
| Update | [update](ux/update.html) | FR-90–93 | `getUpdates`, `checkForUpdates`, `installUpdate`, `uploadUpdate`, `rollbackUpdate`, `getOperation` |

FR-25 (themes) applies to every screen. FR-36 (automations survive restarts) has no screen of its own. It shows up in the trace as `dropped_after_restart` when it matters.

**Login and onboarding have no address of their own.** They appear in place of the page that was asked for, and that page opens after the login, so a bookmark or a notification link keeps working. The same happens when a session ends while the UI is open.

**Onboarding** goes on where it was left: closing the page after creating the account doesn't start it over. Restoring a backup joins the first step in M5.

**Settings pages for M4:**
- *Users & access*: people (admins only), my password, where I'm logged in, and API tokens. A new token is shown once, with a copy button.
- *Location and time* (admins only): the same form as in onboarding. The unit setting isn't shown until something uses it.
- *HTTPS certificate* (admins only): which certificate is in use, how to trust the hub on Android and iOS, uploading one's own, and allowing plain HTTP.

### 3.1 Automation editor rules
- Three fixed blocks in plain language: **When** (any trigger), **Only if** (all conditions), **Then** (actions in order). These map one-to-one to `triggers`, `conditions` and `actions` ([rule-format.md §2](rule-format.md#2-automation-document)).
- Each "＋" opens a picker listing the v1 types in user words, e.g. "Control a device", "Wait until…". "Set a helper" saves as a `command` on `toggle.*` / `timer.*`.
- Each row opens a small form with pickers: entity (searchable, grouped by room), state values from [entity-model.md](entity-model.md), durations as "number + unit", times as a time picker.
- Each row shows one sentence describing it (e.g. "Turn on **Hallway ceiling** at **40%**"). The same sentence generator is used in the list view and in traces.
- **Validation runs while editing** (`validateAutomation`, debounced 500 ms). Errors appear next to the row they belong to, using the `errors[].path` from the API.
- Only valid automations can be saved. A draft can't be saved half-finished in v1.
- Editing conflicts (`412 conflict`) show "Changed somewhere else — reload?" and never overwrite silently.

### 3.2 Live updates
- Home and every detail page subscribe to states over WebSocket ([ws-protocol.md](ws-protocol.md)).
- When the connection drops, a thin banner says "Reconnecting…" and the tiles show a faded "last known" style. After reconnecting, a fresh snapshot replaces everything.
- `resync_required` is handled silently by subscribing again.

---

## 4. First-run walkthrough (G-16: ≤ 15 min, no CLI)

The path a non-expert follows from a blank SD card to switching a light from their phone. Each step has a time budget, and the G-16 usability test (n ≥ 5) checks against it.

| # | Step | Where | Budget |
|---|---|---|---|
| 1 | Flash Raspberry Pi OS Lite with Raspberry Pi Imager (hostname, Wi-Fi, SSH set in the Imager) | PC | 5 min |
| 2 | Paste the install command block from the docs page into an SSH session ([package.md §7.1](package.md#71-fresh-install)). This is the only terminal step; a ready-made SD image would remove it (requirements Q-5). | PC → Pi | 3 min |
| 3 | Open `https://thin-ha.local`, accept the certificate warning (the docs show the screen). Trusting the hub's own certificate, which ends the warning and lets the phone install the app, can wait: Settings › HTTPS certificate has the steps. | Phone | 1 min |
| 4 | Onboarding: account → location and time zone → Zigbee stick detected → done | Phone | 2 min |
| 5 | Add device: put the bulb in pairing mode, wait for it, name it, choose a room | Phone | 3 min |
| 6 | Tap the tile; the light turns on | Phone | 0.5 min |
| | **Total** | | **14.5 min** |

> Step 2 uses a terminal once, to paste the install commands. G-16 says "no CLI", so until a ready-made SD image exists (requirements Q-5), the usability test counts step 2 as passed if the participant only **pastes the given command block** and types nothing else. This exception is recorded in [testing.md §8](testing.md#8-usability-test-g-16). Whether to ship an SD image for 1.0, which would remove the exception, is decided in the decision log.

---

## 5. States every screen must design for

| State | Rule |
|---|---|
| **Loading** | Skeleton tiles or rows, never a blank page. Show a spinner only after 300 ms. |
| **Empty** | One sentence explaining the screen plus a single primary action (see Home, Automations) |
| **Unavailable entity** | Dashed tile with ⚠ and a "since" time. Controls are disabled, not hidden. |
| **Zigbee down** | A banner on Home and Add device. Helpers and automations without Zigbee keep working. |
| **Disconnected** | "Reconnecting…" banner, faded values |
| **Error from the API** | The message from the `code` (translated). Validation errors appear on the field. Never show raw JSON. |
| **No permission (`user` role)** | Admin-only actions are hidden. Pages that are read-only for this role say so. |

---

## 6. Copy & i18n

- Plain, short, active voice: "Turn on", not "Activate". "Unavailable", not "Offline (LQI 0)".
- All strings are in the i18n catalogue (NFR-09). English only in v1. Layouts allow for 30 % longer text and right-to-left scripts. No text is drawn into images.
- Times and dates use the device's locale. Units follow the user setting (display only, [entity-model.md §5](entity-model.md#5-units)).

---

## 7. Not in v1

- Custom dashboards or a card editor (requirements §3.6: Later)
- Maps, energy dashboard, media, cameras
- Push notifications (FR-27, v1.x; the inbox covers v1)
- Network map and OTA UI (FR-07, FR-08, v1.x)
- Native apps (the PWA covers them)

---

## 8. How the mockups are built

- Plain HTML plus one shared [`mock.css`](ux/mock.css) and a ~30-line [`mock.js`](ux/mock.js) that switches between states of a screen (e.g. *Listening → Found → Name it*). No framework and no external assets.
- Yellow dashed boxes are **annotations**, not product UI. The last annotation on each page lists the FRs and API calls the screen covers.
- Each page follows the OS light/dark setting. Below 430 px the phone frame fills the screen.
- When the real UI exists, the mockups stay as the reference for **flow**. They are not updated to match visual design.
