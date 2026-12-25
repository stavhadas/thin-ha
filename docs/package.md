# thin-home-assistant — Release Package

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [requirements.md](requirements.md) · [arch.md](arch.md) · [stack.md](stack.md) · [versioning.md](versioning.md) |

This document defines what a thin-HA release package is: its name, layout, manifest, signing, verification, distribution, install modes and build pipeline. The update flow that uses the package is described in [arch.md §16](arch.md#16-release--update-mechanism) and [§8.6](arch.md#86-update-with-rollback). Version numbers follow [versioning.md](versioning.md).

---

## 1. Purpose & principles

| Principle | Requirement |
|---|---|
| **One self-contained file per release.** It has everything needed to run (core, Node.js, Z2M), and installing it needs no network access to package registries. | AC-09, FR-93 |
| **Signed; nothing is installed before it is verified.** | NFR-06, G-19 |
| **Installed side by side.** A new release goes into its own directory and is activated by an atomic symlink switch, so the previous release stays available for rollback. | G-21 |
| **The same file for every install path.** Fresh install, in-UI update, offline upload and the CLI all use the same package and the same verification code. | FR-90–93 |
| **Small and checked.** Size limits are enforced in CI. | G-03 |
| **Reproducible where practical.** The same tag gives the same file contents. | — |

---

## 2. File naming

```
thin-ha_<version>_linux-<arch>.tar.gz
```
- `<version>`: SemVer, including any pre-release suffix ([versioning.md §6](versioning.md#6-pre-releases--update-channels)), e.g. `thin-ha_1.4.0_linux-arm64.tar.gz`, `thin-ha_1.5.0-rc.2_linux-arm64.tar.gz`.
- `<arch>`: `arm64` only in v1. The field exists so other architectures can be added later.
- **gzip, not zstd.** Go's standard library reads gzip (`compress/gzip` + `archive/tar`), so the updater needs no extra dependency (G-13). The size difference (~15–20 %) is acceptable within the download budget (§10). Backups use the same `.tar.gz` format, for the same reason.

---

## 3. Archive layout

All paths are relative to the archive root. No absolute paths, no `..` entries, no symlinks that point outside the archive. The updater rejects any of these (§5.3).

```
manifest.json                  # what this package is (§4) — signed
manifest.sig                   # ed25519 signature over manifest.json (§5)
RELEASE_NOTES.md               # this version's changelog entry (versioning.md §9.4)
THIRD_PARTY.md                 # bundled components, versions, licences, source links
LICENSES/                      # full licence texts (thin-HA, Z2M GPL-3.0, Node.js, Go deps, UI deps)
bin/
  thin-ha                      # Go core, static linux/arm64, UI embedded (go:embed)
node/
  bin/node                     # Node.js LTS runtime (binary only; no npm/npx/corepack)
  LICENSE
z2m/
  package.json
  index.js
  dist/ …                      # Zigbee2MQTT, unmodified upstream release
  node_modules/ …              # production deps only (pnpm install, build, prune --prod), arm64 native addons built in CI
tailscale/
  tailscaled                   # Tailscale daemon, unmodified upstream static linux/arm64 build; runs only while remote access is on (decision 0015)
  tailscale                    # its CLI, used by the core's `remote` component
  LICENSE                      # BSD-3-Clause
systemd/
  thin-ha.service              # main service (arch.md §3.2)
  thin-ha-update@.service      # oneshot, root: extract + symlink switch + rollback (arch.md §8.6)
  thin-ha-healthcheck.service  # oneshot: thin-ha update --verify-or-rollback
  thin-ha-healthcheck.timer    # fires 90 s after an update
install/
  install.sh                   # fresh-install script (§7.1)
  journald-thin-ha.conf        # Storage=volatile, RuntimeMaxUse=32M (G-07)
  thin-ha-update.rules         # polkit rule: user thinha may start only thin-ha-update@*.service
```

Not included: source code (linked in `THIRD_PARTY.md`), development tools, `npm`, test fixtures, any user data. Migrations are embedded in `bin/thin-ha`.

---

## 4. `manifest.json`

### 4.1 Example
```json
{
  "package_format": 1,
  "name": "thin-ha",
  "version": "1.4.0",
  "channel": "stable",
  "arch": "arm64",
  "os": "linux",
  "min_upgrade_from": "1.0.0",
  "released": "2027-04-02T10:00:00Z",

  "schema_version": 9,
  "api_version": 1,
  "rule_format": 2,
  "backup_format": 1,

  "components": {
    "core":  { "version": "1.4.0", "commit": "a1b2c3d4e5f6…" },
    "z2m":   { "version": "2.x.y" },
    "node":  { "version": "2x.y.z" },
    "tailscale": { "version": "1.x.y" }
  },
  "build": {
    "date": "2027-04-02T09:41:12Z",
    "go_version": "go1.xx.y",
    "ci_run": "https://github.com/<org>/thin-ha/actions/runs/123456",
    "source_date_epoch": 1806652800
  },

  "installed_size": 231735296,
  "requirements": { "min_free_disk": 600000000, "min_ram": 900000000 },

  "files": [
    { "path": "bin/thin-ha", "sha256": "9f2c…", "size": 28311552, "mode": "0755" },
    { "path": "node/bin/node", "sha256": "41aa…", "size": 104857600, "mode": "0755" },
    { "path": "RELEASE_NOTES.md", "sha256": "0b7e…", "size": 3121, "mode": "0644" }
  ]
}
```

### 4.2 Fields
| Field | Type | Meaning / used by |
|---|---|---|
| `package_format` | int | Layout and manifest version (§11). The updater refuses formats it doesn't know. |
| `name` | string | Always `thin-ha` |
| `version` | SemVer | Product version ([versioning.md §1](versioning.md#1-scheme-semver-200)) |
| `channel` | `stable` \| `beta` | A `beta` package is refused by a device on `stable` unless it is uploaded manually with a confirmation |
| `os`, `arch` | string | Must match the device (`linux`, `arm64`) |
| `min_upgrade_from` | SemVer | The installed version must be ≥ this ([versioning.md §5.2](versioning.md#52-crossing-a-major)) |
| `released` | RFC 3339 | Shown in the UI |
| `schema_version`, `api_version`, `rule_format`, `backup_format` | int | Internal versions ([versioning.md §4](versioning.md#4-internal-version-numbers)); shown on the system health page, used in restore compatibility checks |
| `components` | object | Exact versions of the core, Z2M, Node.js and Tailscale; core commit hash |
| `build` | object | Build provenance |
| `installed_size` | int (bytes) | Checked against G-03 (≤ 300 MB) in CI |
| `requirements.min_free_disk` | int (bytes) | The updater checks free space in `/opt` and `/var/lib/thin-ha` before extracting |
| `requirements.min_ram` | int (bytes) | Fresh install warns below this |
| `files[]` | array | **Every** file in the archive except `manifest.json` and `manifest.sig`: path, sha256, size, mode. Sorted by path. |

---

## 5. Signing & verification

### 5.1 Keys
- **Algorithm:** ed25519 (Go stdlib `crypto/ed25519`, no dependency).
- **Release key:** the private key is stored offline or in the CI's protected secret store, and is used **only** by a separate, protected `sign` job that runs on signed tags ([versioning.md §9.2](versioning.md#92-tags)).
- **Public keys** are compiled into `bin/thin-ha`: the **current** key and the **next** key. To rotate: start signing with the next key, and ship a release that embeds a new next key. Devices more than one rotation behind must reinstall by hand (documented).
- **Key ID:** the first 8 bytes of SHA-256(public key), in hex.

### 5.2 Signature file
`manifest.sig` is one line of text:
```
thin-ha-sig-v1 <key-id-hex> <base64(ed25519_sign(manifest.json bytes))>
```
Only `manifest.json` is signed. Each file is covered by its sha256 in `files[]`, so verifying the manifest and every hash verifies the whole package.

### 5.3 Verification order
The **same function** runs for every install path (§7). The first failure aborts, deletes the staging directory and reports a specific error.

1. **Size limit:** the archive is ≤ 150 MB (download budget §10 plus headroom); stream-limit the decompressed total to ≤ 400 MB.
2. **Extract to staging** `/var/lib/thin-ha/update/<random>/`. Reject absolute paths, `..`, device files, and symlinks or hard links that point outside the archive.
3. **Verify the signature** of `manifest.json` with an embedded public key that has the same key ID.
4. **Parse the manifest.** `package_format` is known, `name` is `thin-ha`, `os`/`arch` match.
5. **Hash every file** listed in `files[]` (sha256, size, mode).
6. **Reject extra files:** any file in staging not listed in `files[]` (other than the manifest and signature).
7. **Version rules:**
   - `version` > installed (equal → "already installed", lower → refused, [versioning.md §5.4](versioning.md#54-downgrades))
   - installed ≥ `min_upgrade_from`
   - the channel is allowed
   - `-dev` builds are refused ([versioning.md §6](versioning.md#6-pre-releases--update-channels))
8. **Resources:** free disk ≥ `requirements.min_free_disk`.
9. **Pass:** the staging directory is handed to the install step ([arch.md §8.6](arch.md#86-update-with-rollback)).

---

## 6. Release index (online updates)

For online update checks, each channel has a signed index:

```
<base_url>/<channel>/index.json
<base_url>/<channel>/index.json.sig      # same format as manifest.sig
```

```json
{
  "index_format": 1,
  "channel": "stable",
  "generated": "2027-04-02T10:05:00Z",
  "releases": [
    {
      "version": "1.4.0",
      "released": "2027-04-02T10:00:00Z",
      "url": "https://github.com/<org>/thin-ha/releases/download/v1.4.0/thin-ha_1.4.0_linux-arm64.tar.gz",
      "sha256": "c0ffee…",
      "size": 88604672,
      "min_upgrade_from": "1.0.0",
      "security": false,
      "notes_url": "https://github.com/<org>/thin-ha/releases/tag/v1.4.0"
    }
  ]
}
```

- **Hosting:** release files are attached to GitHub Releases. The index files are published next to them, at a URL that does not change. The `base_url` is a setting, so self-hosted mirrors work.
- **Check:** once a day at a random time, plus when the user asks. A plain `GET` with a generic `User-Agent: thin-ha/<version>` and **no device identifiers** (NFR-11). It can be turned off in settings.
- **Result:** if a newer allowed version exists, the UI shows it, with the notes. Releases marked `security` are highlighted. Nothing installs until an admin clicks (FR-90).
- **Download:** to staging, the sha256 is checked against the index, then the full verification in §5.3 runs. The index is a convenience. The package's own signature is what is trusted.
- **Multi-step paths:** if the installed version is below the newest release's `min_upgrade_from`, the UI offers the newest release the device *can* install first ([versioning.md §5.2](versioning.md#52-crossing-a-major)).

---

## 7. Install modes

| Mode | Who / how | Steps |
|---|---|---|
| **Fresh install** | User on a stock Raspberry Pi OS Lite 64-bit, one time | §7.1 |
| **In-UI update** | Admin clicks *Update* | §6 download → §5.3 verify → [arch.md §8.6](arch.md#86-update-with-rollback) |
| **Offline upload** | Admin uploads the `.tar.gz` in Settings → Updates (FR-93) | §5.3 verify → arch §8.6 |
| **CLI** | `sudo thin-ha update <file\|url>` over SSH (recovery) | §5.3 verify → arch §8.6 |

### 7.1 Fresh install
```
curl -LO <url>/thin-ha_1.4.0_linux-arm64.tar.gz     # or copy via USB
tar -xzf thin-ha_1.4.0_linux-arm64.tar.gz -C /tmp/thin-ha-install
sudo /tmp/thin-ha-install/install/install.sh
```
`install.sh` runs the binary's own verifier first (`bin/thin-ha package verify <dir>`, the same code as §5.3), then:
1. creates the `thinha` system user (group `dialout`)
2. copies the tree to `/opt/thin-ha/releases/<version>/` and points `current` at it
3. creates `/var/lib/thin-ha/{db,z2m,tls,backups,update}` owned by `thinha` (`tls` with mode 0700), and links `/usr/local/bin/thin-ha` to the current binary
4. installs the `systemd/` units and the polkit rule, and the journald drop-in
5. sets the hostname to `thin-ha` (only if it is still the default `raspberrypi`), and makes sure `avahi-daemon` is installed and running, which announces `<hostname>.local`
6. enables and starts `thin-ha.service`
7. prints `Open https://<hostname>.local to finish setup`, and the IP address

If the only admin forgets their password: `sudo -u thinha thin-ha reset-password <username>` over SSH prints a new one ([decision 0016](decisions/0016-m4-auth-details.md)).

The script can be run again safely. If thin-HA is already installed, it stops and points to the in-UI update.

---

## 8. On-device layout & retention

```
/opt/thin-ha/
  releases/
    1.3.2/        # previous (kept for rollback)
    1.4.0/        # current
  current -> releases/1.4.0
/var/lib/thin-ha/
  update/         # staging; emptied after every attempt
  backups/        # includes pre-update-1.3.2-1.4.0-<ts>.tar.gz
```
- Exactly **two** releases are kept: the current one and the one before it. Older ones are deleted after an update succeeds.
- Release directories are owned by root and read-only for `thinha`. Only `thin-ha-update@.service` writes to `/opt/thin-ha` ([arch.md §8.6](arch.md#86-update-with-rollback)).
- The pre-update backup is kept until the next successful update, even if that goes over the scheduled-backup retention count.

---

## 9. Build pipeline

Runs in CI (GitHub Actions) on a **signed tag** `vX.Y.Z[-pre]`. Builds from untagged commits produce `-dev` packages that are never published to an index.

| Step | Runner | Output |
|---|---|---|
| 1. Check the tag signature and that `CHANGELOG.md` has an entry for the version | any | — |
| 2. Build the UI (`npm ci`, `vite build`) | x86 | `web/dist` |
| 3. Build the core (`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`, `-trimpath`, `-ldflags "-s -w -X …version"`, UI embedded) | x86 | `bin/thin-ha` |
| 4. Fetch the Node.js arm64 binary at the pinned version; check the upstream SHASUMS signature | arm64 | `node/` |
| 5. Fetch Z2M at the pinned tag; with the pnpm version from its `packageManager` field: `pnpm install --frozen-lockfile`, `pnpm run build`, `pnpm prune --prod`, with `node-linker=hoisted` so `node_modules` has no symlinks (§3) (native addons build for arm64; [decision 0004](decisions/0004-spike-platform-findings.md)). Keep `dist/.hash` and leave out `.git`: Z2M then reads its commit as "unknown" and doesn't try to rebuild itself on the Pi. Script: `packaging/build-runtime.sh` | **arm64** | `z2m/` |
| 6. Prune: remove docs, tests, source maps, `.d.ts` files and unneeded native build leftovers from `node_modules` | arm64 | smaller `z2m/` |
| 6a. Fetch the Tailscale static arm64 tarball at the pinned version; check its pinned SHA-256 ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)). Script: `packaging/build-tailscale.sh` | any | `tailscale/` |
| 7. Assemble the tree, write `RELEASE_NOTES.md`, `THIRD_PARTY.md`, `LICENSES/` | any | staging tree |
| 8. Generate `manifest.json` (hash every file) | any | manifest |
| 9. Create the tarball reproducibly: entries sorted by name, `uid/gid=0`, `uname/gname=""`, mtime = `SOURCE_DATE_EPOCH` (the tag's commit time), `gzip -n` | any | `.tar.gz` |
| 10. Size gates (§10) | any | pass/fail |
| 11. **Sign** (protected job, release key) → `manifest.sig` is placed in the tarball | protected | signed package |
| 12. Reference-rig release gate: install, G-xx suite (requirements §7.3) | rig | pass/fail |
| 13. Publish: GitHub Release asset + regenerate and sign the channel `index.json` | protected | published |

The manifest is signed after step 8, and step 11 then adds `manifest.sig` to the archive. Since `files[]` does not cover the signature file, adding it doesn't change the manifest.

---

## 10. Size budgets

| Measure | Budget | Checked |
|---|---|---|
| Download (`.tar.gz`) | ≤ 100 MB | CI step 10 |
| Installed (`installed_size`) | ≤ 300 MB (G-03) | CI step 10; also `du` on the rig |
| Core binary `bin/thin-ha` | ≤ 40 MB | CI step 10 |
| Disk used by updates on the device | ≤ 2 × installed + one staging copy | Updater checks `min_free_disk` |

If a budget is exceeded, the release fails. Raising a budget needs a recorded decision, as with any guideline (requirements §2).

---

## 11. Package format versioning

- `package_format` (integer, now `1`) covers the archive layout (§3), the manifest schema (§4) and the signature format (§5.2).
- **Additive changes** (new optional manifest fields, new files) do **not** bump it. Older updaters ignore fields they don't know, and files not covered by a check are still hashed through `files[]`.
- **Incompatible changes** bump it, and are allowed only in a **MAJOR** release. That release's `min_upgrade_from` guarantees that every device that can install it already runs an updater that understands the new format ([versioning.md §5.2](versioning.md#52-crossing-a-major)).
- The signature line has its own version prefix (`thin-ha-sig-v1`). A new signature algorithm would be `-v2` and would follow the same rule.
