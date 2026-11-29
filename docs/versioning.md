# thin-home-assistant — Versioning

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [requirements.md](requirements.md) · [arch.md](arch.md) · [stack.md](stack.md) · [package.md](package.md) |

This document sets how thin-HA releases are numbered, what each number promises users, and the rules for upgrades, support, deprecation, branches and changelogs. It puts into practice requirements **G-11** (at most one feature release per quarter) and **G-12** (no breaking changes within a major version).

---

## 1. Scheme: SemVer 2.0.0

Releases follow [Semantic Versioning 2.0.0](https://semver.org/): **`MAJOR.MINOR.PATCH`**, for example `1.3.2`.

| Part | Meaning for thin-HA | Frequency |
|---|---|---|
| **MAJOR** | The **only** release type that may contain a breaking change to the public contract (§2). | At most once per 12 months. |
| **MINOR** | A feature release. Adds features and makes compatible changes. May change the DB schema (migrated automatically) and upgrade Z2M or Node.js. | At most once per quarter (G-11). |
| **PATCH** | Bug and security fixes only. No new features, no new settings, no changes to the API, the automation format or the backup format. No Z2M or Node.js upgrade unless it fixes a security issue. | As needed. |

**Before 1.0** (`0.y.z`): the project is in development. A MINOR bump may contain breaking changes, and each one is listed in the changelog. The G-12 promise starts at `1.0.0`.

---

## 2. The public contract

A change is **breaking** (and needs a MAJOR) if a user or an integration that worked on version *N* stops working on *N+1* without the user doing something. The public contract is:

| # | Contract item | Breaking examples |
|---|---|---|
| C-1 | **REST and WebSocket API** (`/api/v1/*`, the OpenAPI document) | Removing or renaming an endpoint, field or enum value; changing a type or meaning; making an optional field required |
| C-2 | **Automation rule format** (and automation templates) | Removing a trigger, condition or action type; changing what an existing field means |
| C-3 | **Scene and helper formats** | Same as C-2 |
| C-4 | **Entity IDs** (`<domain>.<ieee>_<property>`) | A changed ID scheme; an existing entity's ID changes after an upgrade |
| C-5 | **Backup restore** | A backup taken on a supported earlier version (§5.3) can no longer be restored |
| C-6 | **Supported platforms and hardware** | Dropping a Pi model, OS release, coordinator family or device class listed as supported |
| C-7 | **Paths and ports users rely on** | Moving `/var/lib/thin-ha`, changing default ports, renaming `thin-ha.local` |
| C-8 | **CLI recovery commands** (`thin-ha backup`, `restore`, `reset-password`, `update`) | Removing a command or changing its arguments |

**Not part of the contract** (can change in a MINOR):
- the internal DB schema (migrated automatically, AC-05)
- Z2M's MQTT topics and payloads (`adapter/z2m` absorbs them, [stack.md §5](stack.md#5-version-pinning--upgrade-policy))
- how the UI looks and is laid out
- log message text
- the layout of the system health page
- the contents of internal files under `/opt/thin-ha`

**Z2M upgrades that change a device's exposes** must be absorbed in the adapter, so the C-4 entity IDs stay stable. If that is impossible, the old entity is marked `unavailable` (never deleted) and a new one is added. This is allowed in a MINOR only if a release note explains it.

---

## 3. Version bump decision table

| Change | Bump |
|---|---|
| Fix a crash in the automation engine | PATCH |
| Fix a security issue in Z2M by upgrading it to a patched version | PATCH |
| Update the translation catalogue or fix a UI layout bug | PATCH |
| Add a new action type (for example `notify_push`) | MINOR |
| Add a new optional field to an API response | MINOR |
| Add a DB migration (new table or column) | MINOR |
| Upgrade Z2M to a new minor or major version (adapter absorbs changes) | MINOR |
| Support a new device class (for example `fan`) | MINOR |
| Deprecate an API endpoint (it keeps working) | MINOR |
| Remove a deprecated API endpoint | MAJOR |
| Change the entity ID scheme | MAJOR |
| Drop Raspberry Pi 4 support or an OS release | MAJOR |
| Change the meaning of an existing automation field | MAJOR |
| Raise the minimum backup version that can be restored | MAJOR |

When in doubt, the bump is the higher one.

---

## 4. Internal version numbers

Apart from the product version, a few formats have their own **integer** version. Each starts at `1`, only goes up, and is stored with the data it describes. All of them are recorded in the package manifest ([package.md §4](package.md#4-manifestjson)).

| Version | Where it lives | Increments when | Max change allowed in |
|---|---|---|---|
| **API version** | URL path `/api/v<N>`; manifest `api_version` | A breaking API change (C-1) | MAJOR only. The old path is served for the whole following major. |
| **DB schema version** | `schema_version` table; manifest `schema_version` | Any migration | MINOR (never in PATCH) |
| **Rule format version** | `version` field in each automation; manifest `rule_format` | A new type or field is added (old rules migrate automatically) | MINOR for additions, MAJOR for removals |
| **Scene / helper format version** | `scene_version` / `config.version` | Same as the rule format | Same as the rule format |
| **Backup format version** | `manifest.json` inside the backup; manifest `backup_format` | The archive structure changes | MINOR (restore of older formats is kept, C-5) |
| **Package format version** | `package_format` in the release manifest | The release archive structure changes | See [package.md §11](package.md#11-package-format-versioning) |
| **Bundled components** | manifest `components` (Z2M, Node.js versions) | Upgraded | MINOR (PATCH only for security) |

Users see only the product version. The internal numbers are shown on the system health page to help with support.

---

## 5. Compatibility & upgrade paths

### 5.1 Upgrades within a major
Any `X.a.b` can upgrade **directly** to any later `X.c.d`. Migrations are numbered and run in order at startup, so skipped versions are no problem. CI tests direct upgrades from **every** earlier minor of the current major to the release candidate (G-12).

### 5.2 Crossing a major
To install `X+1.*`, the device must be on the **latest minor of `X`**. Each release manifest has a `min_upgrade_from` field ([package.md §4](package.md#4-manifestjson)), and the updater refuses packages whose `min_upgrade_from` is newer than the installed version. The UI then offers the needed intermediate update first. This keeps migration code from piling up for ever: the migrations of an old major can be dropped one major later.

### 5.3 Backups
A backup taken on version *B* can be restored on version *R* when:
- *R* and *B* have the same major and *R* ≥ *B*, **or**
- *B* is the last minor of major *R*−1.

Restoring a backup from a **newer** version is refused, with a clear message.

### 5.4 Downgrades
There is no direct downgrade, because DB migrations run forward only. A device goes back to an older version in two ways:
1. **Automatic rollback** when the post-update health check fails ([arch.md §8.6](arch.md#86-update-with-rollback)). It restores the pre-update DB snapshot.
2. **Manual rollback** from the UI or CLI to the previous release still on disk. This restores the pre-update backup, so changes made since the update are lost, and the UI says so before going ahead.

---

## 6. Pre-releases & update channels

| Stage | Version | Who gets it |
|---|---|---|
| Development | `X.Y.Z-dev+<shortsha>` | Developers only. **The updater never installs these.** |
| Beta (feature freeze) | `X.Y.0-beta.N` | `beta` channel |
| Release candidate | `X.Y.0-rc.N` | `beta` channel; also the reference-rig G-xx release gate (requirements §7.3) |
| Stable | `X.Y.Z` | `stable` channel (default) |

- The channel is a setting, `stable` by default. Switching to `beta` is admin-only and shows a warning.
- A device on `beta` gets the final stable `X.Y.0` too (it sorts after its rc versions under SemVer).
- Pre-releases go through the same packaging, signing and verification as stable releases.

---

## 7. Support policy

| Line | Receives | For how long |
|---|---|---|
| Latest minor (`X.Y`) | All bug fixes and security fixes | Until `X.Y+1.0` |
| Previous minor (`X.Y-1`) | Security fixes only | 3 months after `X.Y.0` |
| Last minor of the previous major | Security fixes only | 6 months after `X+1.0.0` |

Users are expected to stay on the latest minor. Because minors never break (G-12), that upgrade is always safe.

---

## 8. Deprecation policy

1. A feature, endpoint or field can be **deprecated** only in a MINOR release.
2. Deprecation is announced in three places:
   - the release notes (a "Deprecations" section)
   - a UI notice to admins, shown only if they use the feature, for example an automation that uses a deprecated action
   - for API items, the HTTP `Deprecation` and `Sunset` headers on responses
3. A deprecated item **keeps working** until the next MAJOR, and at least **2 minor releases** must pass between the deprecation and the removal.
4. Removals only happen in a MAJOR and are listed under "Breaking changes".

---

## 9. Git, tags & changelog conventions

### 9.1 Branches
- **`main`**: trunk. Always buildable. Feature work merges here through PRs.
- **`release/X.Y`**: cut from `main` when `X.Y.0-beta.1` is tagged. Only fixes go in, cherry-picked from `main` (fix first on `main`, then backport). Patch releases `X.Y.Z` are tagged from this branch.
- Feature branches are short-lived and use any name.

### 9.2 Tags
- Format: **`vX.Y.Z`** (`v1.3.0`, `v1.4.0-rc.2`).
- Tags are **annotated and signed**. CI builds release packages only from signed tags ([package.md §9](package.md#9-build-pipeline)).
- Tags are never moved or deleted after they are published.

### 9.3 Commits
[Conventional Commits](https://www.conventionalcommits.org/):
- `fix:` → suggests a PATCH
- `feat:` → suggests a MINOR
- `feat!:` or a `BREAKING CHANGE:` footer → MAJOR. **CI rejects these on `main` unless a major is open** (G-12 guard).
- Other types (`docs:`, `test:`, `chore:`, `refactor:`, `perf:`, `build:`, `ci:`) have no effect on the version.

### 9.4 Changelog
- `CHANGELOG.md` at the repo root, in [Keep a Changelog](https://keepachangelog.com/) format, drafted automatically from commits and edited by hand.
- Every release entry has these sections, in this order. **"Breaking changes" is always present** and says *"None"* within a major (FR-92):
  ```
  ## [1.4.0] — 2027-04-02
  ### Breaking changes
  None.
  ### Added
  ### Changed
  ### Deprecated
  ### Fixed
  ### Security
  ### Bundled components
  - Zigbee2MQTT 2.x.y → 2.x.z
  ```
- The entry for each release is copied into the package as `RELEASE_NOTES.md` and shown in the UI before an update (FR-92).

---

## 10. Where the version appears

| Place | Shows |
|---|---|
| `thin-ha --version` | `thin-ha 1.4.0 (commit a1b2c3d, go1.xx, z2m 2.x.y, node 2x.y.z)` |
| `GET /health` | `"version": "1.4.0"` |
| UI → Settings → About | Product version, channel, bundled component versions, internal format versions |
| Release package | File name `thin-ha_1.4.0_linux-arm64.tar.gz` and `manifest.json` ([package.md](package.md)) |
| Backups | `manifest.json` in the backup (`thin_ha_version`, `schema_version`, `backup_format`) |
| On disk | `/opt/thin-ha/releases/1.4.0/` |

The version string is injected at build time (`-ldflags -X`) from the git tag. A build without a tag reports `X.Y.Z-dev+<shortsha>`.
