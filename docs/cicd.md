# thin-home-assistant — CI/CD Plan

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Platform | GitHub + GitHub Actions |
| Related | [testing.md](testing.md) · [dev-guidelines.md](dev-guidelines.md) · [package.md §9](package.md#9-build-pipeline) · [versioning.md](versioning.md) · [contracts.md §6](contracts.md#6-contract-testing) |

How every change is checked, built, released and delivered. [testing.md](testing.md) defines the tests and benchmarks. This document decides **when** they run, **where**, and **what they block**.

---

## 1. Principles

1. **`main` is always releasable.** Every merge passes the same gates a release needs, except the slow rig-only ones.
2. **Fast feedback:** PR checks finish in **≤ 10 min** (target 7 min).
3. **Releases are boring:** a signed tag starts one pipeline that builds, gates, signs and publishes. A person approves only the signing step.
4. **Trust nothing from outside:** pinned actions, verified downloads, no secrets anywhere near untrusted code.
5. **Numbers over feelings:** benchmarks run continuously and regressions fail builds (§7).

---

## 2. Workflows

| File | Trigger | Runs on | Purpose |
|---|---|---|---|
| `.github/workflows/pr.yml` | `pull_request` to `main` or `release/*` | GitHub-hosted | All merge gates (§3) |
| `.github/workflows/main.yml` | `push` to `main` | GitHub-hosted + rig | PR gates again on the merged result, a `-dev` package, the quick rig bench |
| `.github/workflows/nightly.yml` | `schedule` 02:00 UTC + manual | rig + GitHub-hosted | Full e2e, rig benchmarks, fault subset, licence scan, regression check |
| `.github/workflows/release.yml` | `push` of a tag `v*` (signed, annotated) | GitHub-hosted (arm64) + rig + protected env | package.md §9 pipeline, RC gates, signing, publishing |
| `.github/workflows/soak.yml` | Manual (`workflow_dispatch`) on an RC tag, plus a daily `schedule` | rig | Starts the 30-day soak (G-08) and the 100-cycle power cut (G-10) as **detached runs on the controller host**. GitHub jobs are limited to 5 days, so the daily scheduled job collects the numbers, fails early on any restart or leak, and gives the final verdict on day 30. |
| `renovate.json` | Renovate app, monthly | — | Grouped dependency update PRs (§6) |

### 2.1 `pr.yml` jobs (run in parallel)
| Job | Contents | Target time |
|---|---|---|
| `lint` | `golangci-lint`, ESLint, Prettier, `tsc`, PR title (Conventional Commits), PR template sections | 2 min |
| `unit` | `go test -race -cover ./...` (with `goleak`), Vitest; coverage gate | 4 min |
| `contract` | CT-1…CT-7, plus "generated API types match the committed output" (FE-4) | 1 min |
| `integration` | Core + broker + sim test kit | 3 min |
| `build` | Cross-compile linux/arm64 + linux/amd64, UI build, bundle budget | 3 min |
| `e2e-smoke` | Playwright smoke (phone + desktop, Chromium + WebKit) against the amd64 build + sim | 3 min |
| `budgets` | G-13 dependency manifest, G-14 `cloc`, licence allowlist, `go mod verify` | 1 min |
| `bench-ci` | Proxy benchmarks with the sim: G-01 (core), G-04 (core), G-05, G-06, G-19 authscan | 3 min |

### 2.2 `main.yml`
Everything in `pr.yml`, plus:
- `package-dev`: builds `thin-ha_X.Y.Z-dev+<sha>_linux-arm64.tar.gz` (unsigned, never published to an index) and checks G-03 and the size budgets (package.md §10)
- `rig-quick` (label `rig`): installs the dev package on the target and runs `bench/startup` + `bench/latency-*` + a 10-minute `bench/footprint`. **Added in M6** together with the `rig` runner ([decision 0002](decisions/0002-m0-scope-rig-runner-deferred.md)); until then these are run by hand on the Pi.

### 2.3 `nightly.yml`
- `e2e-full`: the full Playwright suite including G-17 (every rule type through the editor)
- `rig-bench`: G-01, G-02, G-04, G-05, G-06, G-07 (1 h × 24 extrapolation), G-18 (WAN blocked), G-21 (broken test package), G-22 (`load-150`)
- `rig-faults`: G-09 subset (coordinator unplug, kill core, kill Z2M)
- `licences`: full licence scan of Go modules, npm packages and the bundled Z2M `node_modules`
- `regression`: compare with the 7-day median (§7) and fail if any metric is more than 10 % worse
- `flaky-report`: list quarantined tests and their age (testing.md §10)

### 2.4 `release.yml`
Follows [package.md §9](package.md#9-build-pipeline), steps 1–13:
1. `verify-tag`: the tag is signed by an allowed key, its SemVer matches `CHANGELOG.md`, and the branch is `release/X.Y` (or `main` for `-beta.1`)
2. `gates`: re-run all `pr.yml` gates on the tagged commit
3. `build-arm64`: on `ubuntu-24.04-arm`: UI, core, Node (verified), Z2M via pnpm (`install --frozen-lockfile`, `build`, `prune --prod`; [decision 0004](decisions/0004-spike-platform-findings.md)), prune, assemble, manifest, reproducible tarball
4. `size-gates`: package.md §10
5. `rig-rc` (label `rig`): full G-xx RC suite (testing.md §7, column "RC"), including the 24 h G-07 run and G-20 restore. **This runs for ~26 h.**
6. `sign` (**environment `release-signing`**, manual approval): signs `manifest.json`, puts `manifest.sig` into the archive, and re-checks with the embedded public key
7. `publish`: GitHub Release with the asset and the notes from `CHANGELOG.md`, then regenerates and signs the channel `index.json` (stable or beta, by tag type)

---

## 3. Quality gates

| Check | Workflow(s) | Blocks | Enforces |
|---|---|---|---|
| Lint (Go, TS) | pr, main, release | merge, release | dev-guidelines GO-*, FE-* |
| Unit tests + race | pr, main, release | merge, release | TS-1 |
| Coverage ≥ 80 % core | pr, main, release | merge, release | **G-15** |
| CT-1 spec validity | pr, main, release | merge, release | contracts |
| CT-2 fixtures | pr, main, release | merge, release | contracts |
| CT-3 routes ↔ spec | pr, main, release | merge, release | FR-100, FR-102 |
| CT-4 responses ↔ spec | pr (integration, e2e) | merge, release | FR-100 |
| CT-5 breaking-change diff | pr, release | merge (unless a major is open), release | **G-12** |
| CT-6 error codes documented | pr | merge | contracts §2.5 |
| CT-7 docs links | pr | merge | DC-3 |
| Migration upgrade tests | pr, release | merge, release | **G-12**, CF-2 |
| Integration | pr, main, release | merge, release | — |
| e2e smoke | pr, main | merge | FR flows |
| e2e full incl. editor-only rules | nightly, release | release | **G-17** |
| Dependency manifest ≤ 15 | pr | merge | **G-13** |
| LOC ≤ 25 000 | pr | merge | **G-14** |
| Licence allowlist | pr (direct), nightly (full) | merge, release | DP-3 |
| Bundle ≤ 150 KB | pr | merge | FE-7 |
| Proxy benchmarks (sim) | pr | merge | **G-01, G-04, G-05, G-06** (indicative) |
| Auth scan | pr, release | merge, release | **G-19** |
| Package size, installed size | main, release | release | **G-03** |
| Rig: footprint, CPU, startup, latency | main (quick), nightly, release | release | **G-01, G-02, G-04, G-05, G-06** |
| Rig: writes | nightly (extrapolated), release (24 h) | release | **G-07** |
| Rig: offline | nightly, release | release | **G-18** |
| Rig: faults | nightly (subset), release (all) | release | **G-09** |
| Rig: restore on a new SD card | release | release | **G-20** |
| Rig: update rollback | nightly, release | release | **G-21** |
| Rig: scale | nightly, release | release | **G-22** |
| Soak 30 days | soak (per feature release) | the feature release's `.0` | **G-08** |
| Power-cut 100 cycles | soak (per feature release) | the feature release's `.0` | **G-10** |
| Regression vs 7-day median | nightly | — (opens an issue, marks `main` amber) | drift |
| Release cadence | release (`verify-tag`: fails on a 2nd feature release in a quarter without an override label) | release | **G-11** |
| Usability test | manual ([testing.md §8](testing.md#8-usability-test-g-16)) | `1.0.0`, and any release that changes the first-run flow | **G-16** |

**Every G-xx appears in this table**, so each guideline is enforced by at least one gate.

---

## 4. Runners

| Runner | Use | Notes |
|---|---|---|
| `ubuntu-latest` (GitHub-hosted, x86) | Lint, unit, contract, integration, e2e, budgets | Default |
| `ubuntu-24.04-arm` (GitHub-hosted, arm64) | Release build of Z2M `node_modules` (native addons), arm64 tests | Release and main package builds |
| **Self-hosted `rig`** | Everything that measures the real target | Runs on the **controller host**, not on the target Pi (testing.md §6.1). It drives the target over SSH, switches the USB hub and the power plug. |

### 4.1 Rig security rules
- The `rig` runner accepts jobs only from `main.yml`, `nightly.yml`, `release.yml` and `soak.yml`. It **never** runs `pull_request` jobs, so code from a fork can never reach the home network. This is enforced with a runner group limited to those workflows and to the `main` and `release/*` refs.
- No repository secrets are available to rig jobs. The target is reached with an SSH key that lives only on the controller host.
- The target is on its own VLAN or guest network if possible, because tests open pairing on a real Zigbee network.
- One rig job at a time (concurrency group `rig`), since benchmarks must not overlap.

---

## 5. Repository settings

| Setting | Value |
|---|---|
| Default branch | `main` |
| Branch protection on `main` and `release/*` | Required checks: every `pr.yml` job. Up to date before merge. Linear history (squash only). No force push. No deletion. |
| Tag protection `v*` | Only maintainers can create tags; CI rejects tags that aren't signed |
| Merge methods | Squash only; PR title → commit message (GT-3) |
| Actions permissions | `contents: read` by default; each job asks for more only if needed (e.g. `contents: write` only in `publish`) |
| Fork PR workflows | Need approval to run, and never get secrets |
| Dependabot alerts | On (security alerts only; updates go through Renovate) |
| Secret scanning + push protection | On |

---

## 6. Supply chain & dependency updates

- **Actions pinned by commit SHA** (with the version in a comment). Renovate updates them.
- **Toolchains pinned:** Go via the `toolchain` line, Node via `.nvmrc` for build tools, plus the bundled Node and Z2M versions in `packaging/versions.env`.
- **Verified downloads:** Node arm64 is checked against the upstream `SHASUMS256.txt` and its signature. Z2M is fetched by exact tag and its `pnpm-lock.yaml` hash is compared with a committed value. `go mod verify`. Lockfile-only installs everywhere: `npm ci` (never `npm install`) for our own frontend, `pnpm install --frozen-lockfile` for Z2M.
- **Renovate:**
  - Runs monthly, with these groups: `go-deps`, `ui-deps`, `build-tools`, `actions`, and `z2m+node`, which needs the Z2M upgrade gate in stack.md §5.
  - Update PRs target `main` and are merged only while a feature release is being prepared. Patch releases get only security updates (versioning.md §1).
  - Security advisories are raised as separate PRs as soon as they appear.
- **Licence allowlist:** dev-guidelines DP-3, checked in `pr.yml` and fully in `nightly.yml`.
- **SBOM:** `release.yml` attaches an SPDX SBOM (generated by a build tool) to each GitHub Release.

---

## 7. Benchmark history

- Every `bench/*` run emits CSV lines (`id,value,unit,target,pass,env,commit`, testing.md §7). They are uploaded as an artifact and **appended to `bench/history/<env>.csv` on the `bench-history` branch** by the nightly job. Only the bot can write to that branch.
- `regression` job: for each metric, compare tonight's value with the **median of the last 7 nightly runs**. If it is worse by more than **10 %**, the job fails and opens or updates an issue `bench regression: <id>`, even if the value is still within target.
- A small script generates `bench/history/README.md` with a table of the latest value, the target and the 30-day trend for each G-xx. Charts can come later.

---

## 8. Release process (CD)

Version rules are in [versioning.md](versioning.md). The flow for a feature release `X.Y.0`:

| Step | Who | What |
|---|---|---|
| 1. Feature freeze | you | Create `release/X.Y` from `main`, tag `vX.Y.0-beta.1` |
| 2. Beta | CI | `release.yml` → beta channel (signing approval needed) |
| 3. Fixes | you | Fix on `main`, cherry-pick to `release/X.Y`, tag `-beta.N` as needed |
| 4. Release candidate | you + CI | Tag `vX.Y.0-rc.1`. The full RC gate runs on the rig (~26 h). Then start `soak.yml`. |
| 5. Soak | rig | Power-cut cycles first (~4 h, G-10), then the 30-day soak (G-08). They can't run at the same time, because a power cut would end the soak. Any failure → fix → new rc. |
| 6. Stable | you | Tag `vX.Y.0` on the soaked commit (same code as the last rc). The pipeline re-gates, then you approve signing. Published to the stable channel. |
| 7. Patch releases | you | Fix on `main`, cherry-pick, tag `vX.Y.Z`. RC gates run, but no soak (a patch release changes no features or schema). |

**Pulling a bad release:**
1. Remove it from the channel `index.json` (re-sign the index). Devices that haven't updated will no longer see it.
2. Ship `X.Y.Z+1` with the fix. Devices that already updated get the fix through the normal update path. If the bad release fails its health check, devices have already rolled themselves back (G-21).
3. Mark the GitHub Release as "withdrawn" in its notes. It is never deleted, so the tag stays immutable (versioning.md §9.2).

---

## 9. Secrets & signing

| Secret | Where | Used by |
|---|---|---|
| Release signing key (ed25519, private) | GitHub **environment `release-signing`** secret. That environment has **required reviewer = you** and is limited to tags `v*`. | `release.yml` → `sign` |
| Index signing | Same key, same environment | `release.yml` → `publish` |
| Rig SSH key | Only on the controller host | `rig` jobs |
| Renovate | GitHub App (no stored token) | Renovate |

### 9.1 Key ceremony (one time, before the first signed release)
1. On an offline machine, generate the **current** and **next** ed25519 key pairs (package.md §5.1).
2. Store both private keys encrypted on two separate offline media (e.g. two USB sticks in two places), plus a paper backup of the current key.
3. Put only the **current** private key into the `release-signing` environment secret.
4. Commit both **public** keys to `internal/update/keys/` (they are compiled into the binary).
5. Record the ceremony (date, key IDs, where the backups are) in `docs/decisions/`.

### 9.2 Rotation
Follow [package.md §5.1](package.md#51-keys): switch signing to the next key, generate a new next key, ship a release that embeds the new pair, and replace the environment secret. If the key is lost or leaked, revoke it by shipping a release that drops it, and announce it in the release notes and on the project page.

---

## 10. Environments & channels

| Environment | Built from | Who gets it | Signed |
|---|---|---|---|
| dev | any `main` commit | developers (manual install) | no (refused by the updater) |
| beta | `-beta.N`, `-rc.N` tags | devices on the `beta` channel | yes |
| stable | `X.Y.Z` tags | devices on the `stable` channel (default) | yes |

---

## 11. Pipeline targets

| Metric | Target |
|---|---|
| `pr.yml` wall time | ≤ 10 min (p90) |
| `main.yml` wall time (without the rig) | ≤ 15 min |
| Nightly finishes before | 08:00 local |
| Flaky quarantine age | ≤ 14 days |
| Release from rc tag to stable (no failures) | ≈ 32 days (RC gate ~26 h + power cuts ~4 h + 30-day soak) |
