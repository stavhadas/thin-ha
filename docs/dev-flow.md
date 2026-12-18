# thin-home-assistant — Development Flow

| | |
|---|---|
| Status | Living document |
| Date | 2026-11-29 |
| Related | [requirements.md](requirements.md) · [arch.md](arch.md) · [stack.md](stack.md) · [versioning.md](versioning.md) · [package.md](package.md) |

The order in which thin-HA goes from idea to implementation. Each step has an output and an exit criterion. A step is done when its output is merged and its exit criterion holds. Steps in the same phase can run in parallel unless a dependency says otherwise.

---

## Phase A: Define (done)

| # | Step | Output | Exit criterion | Status |
|---|---|---|---|---|
| 1 | Requirements and measurable guidelines | [requirements.md](requirements.md) | Every G-xx and FR-xx has a number or a testable acceptance criterion | ✅ |
| 2 | Architecture | [arch.md](arch.md) | Every v1 MUST FR and every AC-xx maps to a component (arch §13) | ✅ |
| 3 | Tech stack | [stack.md](stack.md) | ≤ 15 direct runtime dependencies, each with a reason | ✅ |
| 4 | Versioning and release policy | [versioning.md](versioning.md) | The public contract and bump rules are defined | ✅ |
| 5 | Release package format | [package.md](package.md) | Layout, manifest, signing and verification are specified | ✅ |

## Phase B: Validate (before committing to the design)

| # | Step | Output | Depends on | Exit criterion | Status |
|---|---|---|---|---|---|
| 6 | **Spikes S-1–S-4** (throwaway POCs on the reference Pi 4B, limited to 1 GB) | `docs/spikes/S-n.md`: method, raw numbers, conclusion | Hardware: Pi 4B, coordinator, 2–3 devices | Each spike has a measured result and a pass/fail against its guideline ([stack.md §8](stack.md#8-spikes-before-implementation)) | 🔄 S-1, S-2, S-4 done; S-3 deferred ([S-3](spikes/S-3.md)); S-5 Yeelight pairing done ([S-5](spikes/S-5.md)); S-6 Sensibo done: no local route, cloud API ([S-6](spikes/S-6.md)); S-7 remote access through tailscaled planned, runs at the start of MR ([S-7](spikes/S-7.md)) |
| 7 | **Decision log** | `docs/decisions/NNNN-<title>.md` (context, decision, alternatives, consequences) | 6 | Every spike result that changes a guideline or the design is recorded, and the open questions (license Q-4, hosting, signing keys) are decided or have an owner | 🔄 Q-4 decided ([0001](decisions/0001-license-apache-2.0.md)); spike results recorded ([0003](decisions/0003-z2m-write-budget.md), [0004](decisions/0004-spike-platform-findings.md), [0005](decisions/0005-stability-over-thinness.md), [0006](decisions/0006-m1-scope-adjustments.md), [0007](decisions/0007-future-device-support.md)); remote access built in through Tailscale Funnel ([0015](decisions/0015-remote-access-tailscale-funnel.md)); hosting and signing keys open |

## Phase C: Specify contracts & ways of working

| # | Step | Output | Depends on | Exit criterion | Status |
|---|---|---|---|---|---|
| 8 | **Public contracts** | [contracts.md](contracts.md) (index, conventions, contract tests), [entity-model.md](entity-model.md), [rule-format.md](rule-format.md), [ws-protocol.md](ws-protocol.md), [`api/openapi.yaml`](../api/openapi.yaml), [`schemas/`](../schemas/) with fixtures | 2 | Covers every v1 MUST FR that has an API or format ([contracts.md §7](contracts.md#7-traceability-v1-must-frs-with-an-api-surface)). Reviewed against versioning.md §2 (C-1–C-4). | ✅ draft v0.1 |
| 9 | **UX design** | [ux.md](ux.md) + clickable mockups in [`docs/ux/`](ux/index.html) (14 screens) | 1, 8 | Each screen maps to its FRs and API calls ([ux.md §3](ux.md#3-screen-inventory)); the G-16 path is walked through with a time per step ([ux.md §4](ux.md#4-first-run-walkthrough-g-16--15-min-no-cli)) | ✅ draft v0.1 |
| 10 | **Test & benchmark strategy** | [testing.md](testing.md): test levels, simulator spec, reference rig hardware list, benchmark matrix, usability protocol | 2, 6 | Every G-xx has a named benchmark or manual procedure ([testing.md §7](testing.md#7-benchmark-matrix-g-01g-22)) | ✅ draft v0.1 |
| 11 | **Development guidelines** | [dev-guidelines.md](dev-guidelines.md) | 3, 4, 10 | Every rule names how it is enforced (lint / CI / review) | ✅ draft v0.1 |
| 12 | **CI/CD plan** | [cicd.md](cicd.md) | 4, 5, 10, 11 | Every G-xx and CT-x is assigned to a gate ([cicd.md §3](cicd.md#3-quality-gates)) | ✅ draft v0.1 |
| 13 | **Roadmap & milestones** | [roadmap.md](roadmap.md) | 7, 8 | Every v1 MUST FR is in exactly one milestone; each milestone ends with G-xx checks; M1 = thin end-to-end slice | ✅ draft v0.1 |

## Phase D: Bootstrap & build

| # | Step | Output | Depends on | Exit criterion | Status |
|---|---|---|---|---|---|
| 14 | **Repo bootstrap** | Repo layout ([arch.md §15](arch.md#15-repository-layout)), `go.mod`, `web/` scaffold, CI pipeline running on an empty project, `CONTRIBUTING.md`, `CHANGELOG.md`, `docs/dependencies.md` | 11, 12 | A PR that does nothing passes every CI gate. A dev `-dev` package builds. | ✅ 2026-12-09 |
| 15 | **Implementation**, milestone by milestone ([roadmap.md](roadmap.md) M1–M7) | Code | 13, 14 | Each milestone: its FRs pass their acceptance criteria and its G-xx benchmarks are green | 🟡 M1 done (0.1.0); M3 done (0.2.0); M2 done in code and UI (0.3.0 tag waits for its Pi checks); M4 done in code and UI ([decision 0016](decisions/0016-m4-auth-details.md); 0.6.0 waits for its Pi checks and second security review), then MR ([decision 0015](decisions/0015-remote-access-tailscale-funnel.md)), M5 ([decision 0011](decisions/0011-automations-next.md)) ([decision 0008](decisions/0008-ui-before-automations.md)) |

Implementation of parts that don't touch Zigbee (API, automation engine, store, UI against the simulator) may start once steps 8 and 14 are done, while the spikes' results are still being turned into decisions. The `adapter/z2m` work waited for S-1; the S-3 gate was dropped, and S-3 runs by M5 at the latest ([decision 0006](decisions/0006-m1-scope-adjustments.md)).

---

## 1. Scope of step 11: development guidelines (`docs/dev-guidelines.md`)

How code is written and merged. It gathers rules that are now spread across the other docs, so contributors have one place to read.

- **Go conventions:** formatting (`gofmt`), lint set (`go vet`, `staticcheck`), package naming, errors (wrapping, no panics outside `main`), `context` usage, concurrency rules (who owns which goroutine, no shared mutable state without a clear owner), logging with `slog` (levels, no secrets, structured keys).
- **Architecture rules:** the dependency rules in [arch.md §4.2](arch.md#42-dependency-rules) (only `adapter/z2m` knows Z2M; `httpapi` calls `service` only). Enforced by an import-lint check.
- **Frontend conventions:** Svelte/TS style, component structure, i18n strings only through the catalogue, accessibility checks (NFR-10), bundle budget.
- **Testing requirements per change:** unit tests for logic, contract tests for the adapter and API, migration test for each new migration, an end-to-end test for each new user flow. Coverage must not drop below G-15.
- **Database and format changes:** how to write a migration; how to evolve the rule format and the API without breaking them ([versioning.md §2](versioning.md#2-the-public-contract)).
- **Dependencies:** the feature admission checklist (requirements §2.3); how to propose a new dependency and record it in `docs/dependencies.md` (G-13).
- **Performance hygiene:** what to benchmark when touching hot paths (G-05, G-06) and write paths (G-07).
- **Security:** input validation, authorization in `service` only, secret handling, review checklist for auth-related code (NFR-06).
- **Commits & PRs:** Conventional Commits and branches ([versioning.md §9](versioning.md#9-git-tags--changelog-conventions)); PR template (what, why, FR/G IDs touched, benchmark output if relevant, docs updated); review rules (at least one approving review, CI green).
- **Definition of done:** code + tests + docs + changelog entry + all CI gates green.
- **Docs rule:** a change to behaviour updates the doc that describes it in the same PR.

## 2. Scope of step 12: CI/CD plan (`docs/cicd.md`)

How code is checked, built, released and delivered. It brings together [stack.md §2.11](stack.md#211-ci--testing), [package.md §9](package.md#9-build-pipeline) and [versioning.md §9](versioning.md#9-git-tags--changelog-conventions) into one pipeline design.

- **Pipelines and triggers:**
  - **PR:** lint, unit tests, coverage gate, build, end-to-end against the simulator, budgets (G-13 dependencies, G-14 LOC, bundle size).
  - **`main`:** the above + a `-dev` package build.
  - **Nightly:** longer tests, the quick benchmark subset on the reference rig, dependency update batch.
  - **Tag:** the full release pipeline (package.md §9).
- **Quality gates:** the exact list of checks that block a merge and a release, each mapped to its G-xx or rule.
- **Runners:** GitHub-hosted x86 and arm64 runners; a **self-hosted runner on the reference Pi 4B** for benchmarks and real-radio tests, with safety rules (only trusted branches, no secrets).
- **Benchmarks in CI:** which G-xx run on every PR (fast, simulated), nightly (rig) and per release (full suite, the 30-day G-08 soak once per feature release). Results stored and charted to catch regressions.
- **Release process (CD):** cut `release/X.Y` → beta → rc → stable; who approves; the protected signing job; publishing the channel index; rollback of a bad release (pull it from the index, ship a patch).
- **Secrets & signing:** where the release key lives, who can trigger the signing job, key rotation steps ([package.md §5.1](package.md#51-keys)).
- **Supply chain:** pinned Actions versions, checksum checks for Node and Z2M downloads, dependency update policy (Renovate/Dependabot batched per [stack.md §5](stack.md#5-version-pinning--upgrade-policy)), license check.
- **Environments:** dev builds (any commit), beta channel, stable channel; what each one gets and from where.
- **Metrics:** pipeline duration targets (PR checks ≤ 10 min), flaky test policy.
