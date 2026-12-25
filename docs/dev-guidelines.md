# thin-home-assistant — Development Guidelines

| | |
|---|---|
| Status | Draft v0.1 |
| Date | 2026-11-29 |
| Related | [arch.md](arch.md) · [contracts.md](contracts.md) · [testing.md](testing.md) · [cicd.md](cicd.md) · [versioning.md §9](versioning.md#9-git-tags--changelog-conventions) |

How code is written, reviewed and merged in thin-HA. Each rule says how it is **enforced**: by a linter (**lint**), by a CI job (**CI**), or by the review checklist (**review**). A rule nobody enforces gets removed rather than left as decoration.

---

## 1. Go

| # | Rule | Enforced |
|---|---|---|
| GO-1 | Code is formatted with `gofmt` and imports with `goimports` | lint |
| GO-2 | `go vet` and `staticcheck` are clean, through `golangci-lint` with the repo's `.golangci.yml` (linters: `govet`, `staticcheck`, `errcheck`, `errorlint`, `gosec`, `depguard`, `bodyclose`, `contextcheck`, `noctx`, `revive`) | lint |
| GO-3 | **Errors:** wrap with `fmt.Errorf("doing x: %w", err)`, compare with `errors.Is/As`, never compare strings. Return errors; don't log and return the same one. | lint (`errorlint`) + review |
| GO-4 | **No `panic`** outside `main` and `init`. A recovered panic in a goroutine is a bug and is logged at `error` with a stack trace. | review |
| GO-5 | **Context:** every function that blocks or does I/O takes `ctx context.Context` first and respects cancellation. No `context.Background()` outside `main` and tests. | lint (`contextcheck`, `noctx`) |
| GO-6 | **Goroutine ownership:** whoever starts a goroutine is responsible for stopping it (with a context or a close channel) and waits for it on shutdown. No goroutine may outlive its owner. | tests use `goleak.VerifyNone` + review |
| GO-7 | **Shared state:** prefer passing messages over channels or the event bus. Mutexes protect one struct's fields, are documented in a comment, and are never held during I/O or while sending on a channel. | review + `-race` in CI |
| GO-8 | **Time:** use the injected `Clock`, not `time.Now()` / `time.After` directly, in `automation`, `link`, `scheduler`, `history`, `auth`, `update` and `remote` | lint (`forbidigo` rule) |
| GO-9 | **Logging:** `log/slog` only. Message text is lowercase and constant, and data goes in keys. Fixed key names: `entity`, `device`, `automation`, `run`, `user`, `op`, `err`, `dur_ms`. **Never log** passwords, tokens, session IDs, network keys or full request bodies. | lint (`sloglint`) + review |
| GO-10 | **Package boundaries** (arch §4.2): only `internal/adapter/z2m` imports Z2M-specific code and topics, only `internal/adapter/yeelight` the Yeelight protocol, and only `internal/adapter/sensibo` Sensibo's API; `httpapi` imports `service`, not `store`; `store` imports no other internal package | lint (`depguard`) |
| GO-11 | **Exported API of each package** is small and documented. Package docs say what the package owns. | lint (`revive: exported`) |
| GO-12 | **No global mutable state** except in `main` wiring | review |
| GO-13 | **SQL:** only in `internal/store`; parameterized queries only; each query has a test | lint (`gosec G201/G202`) + review |
| GO-14 | **Performance:** allocation-sensitive paths (state apply, trigger lookup, WS fan-out) have benchmarks (`go test -bench`), and a PR that touches them includes before/after numbers | review |

## 2. Frontend (Svelte + TypeScript)

| # | Rule | Enforced |
|---|---|---|
| FE-1 | TypeScript `strict`; no `any` without a `// reason:` comment | `tsc` + ESLint |
| FE-2 | ESLint + Prettier with the repo config | lint |
| FE-3 | Components ≤ 200 lines; logic that isn't about rendering lives in plain TS modules with Vitest tests | review |
| FE-4 | **API types are generated** from `api/openapi.yaml` (build-time `openapi-typescript`). No hand-written copies of API shapes. | CI (generation must match the committed output) |
| FE-5 | All user-visible text comes from the i18n catalogue | lint (no literal strings in markup, ESLint rule) |
| FE-6 | Accessibility: axe checks have no violations in e2e; interactive elements are real `<button>`/`<a>`; touch targets ≥ 44 px | CI (Playwright + axe) |
| FE-7 | **Bundle budget:** initial load ≤ 150 KB gzipped (excluding the uPlot chunk) | CI |
| FE-8 | No runtime dependencies beyond Svelte and uPlot without the admission checklist (§6) | CI (dependency manifest check) |
| FE-9 | Commands apply optimistically and are confirmed or rolled back by the WebSocket state, with a 5 s timeout (ux.md U-5) | review + e2e |

## 3. Contracts, storage & formats

| # | Rule | Enforced |
|---|---|---|
| CF-1 | Any change to `api/`, `schemas/` or the WS protocol follows [contracts.md §8](contracts.md#8-changing-a-contract): machine-readable spec and prose in the same PR, plus fixtures | CI (CT-1…CT-7) + review |
| CF-2 | **Migrations** are numbered SQL files, forward only, and never edited after release. Each new migration comes with an upgrade test from **every** earlier released schema (fixtures in `migrations/testdata/`). | CI |
| CF-3 | Rule, scene and helper format changes follow [rule-format.md §9](rule-format.md#9-evolution-of-these-formats), including an automatic migration for old documents | CI (fixtures) + review |
| CF-4 | New error codes are added to [contracts.md §2.5](contracts.md#25-errors) | CI (CT-6) |
| CF-5 | Nothing outside `adapter/z2m` may depend on Z2M payload shapes | lint (GO-10) |

## 4. Tests

| # | Rule | Enforced |
|---|---|---|
| TS-1 | New logic has unit tests. Bug fixes start with a failing test. | review |
| TS-2 | New user flows have an e2e test, and new API operations have an integration test | review + CT-3/CT-4 |
| TS-3 | Coverage of the core packages stays ≥ 80 % (G-15). A PR may not lower it by more than 0.5 points. | CI |
| TS-4 | Tests are deterministic: fake clock, fixed seeds, no real network, no sleeps > 100 ms | review (+ flaky policy, testing.md §10) |
| TS-5 | Table-driven tests for evaluators and mappers; fixtures from `sim/fixtures/` | review |

## 5. Performance & SD wear

| # | Rule | Enforced |
|---|---|---|
| PF-1 | A PR that touches a **hot path** (command dispatch, state apply, trigger index, WS fan-out) includes the `bench/latency-*` output (G-05, G-06) | review (PR template box) |
| PF-2 | A PR that touches a **write path** (store, history, traces, logs) includes the `bench/writes` 1-hour output (G-07) | review |
| PF-3 | No polling where an event exists. Timers are used only for real deadlines. | review |
| PF-4 | Nothing writes to disk outside `internal/store` and `internal/backup` (logs stay in RAM) | review |

## 6. Dependencies

| # | Rule | Enforced |
|---|---|---|
| DP-1 | A new **runtime** dependency needs the feature admission checklist (requirements §2.3) in the PR, an entry in `docs/dependencies.md` (name, version, licence, why, how to remove it), and stays within G-13 (≤ 15) | CI (manifest vs `dependencies.md`) + review |
| DP-2 | Dev and build tools don't count toward G-13, but are pinned too | CI |
| DP-3 | Licences must be on the allowlist: MIT, BSD-2/3, Apache-2.0, ISC, MPL-2.0, Unlicense/public domain. Z2M's GPL-3.0 is allowed only as the separately bundled process (stack.md §6). | CI (licence scan) |
| DP-4 | Dependency updates come through Renovate batches (cicd.md §6), never as surprise bumps inside a feature PR | review |

## 7. Security

Every PR author goes through this list. A PR that touches **auth, sessions, tokens, crypto, update, backup or the HTTP layer** is **security-sensitive** (§9.3).

- [ ] Input is validated at the boundary (schema or explicit checks), and sizes and lengths are limited (contracts.md §2.9)
- [ ] Authorization is checked in `service`, not only in the handler or the UI (contracts.md §2.8)
- [ ] No secrets in logs, errors, traces or API responses
- [ ] Secrets are compared in constant time; tokens and sessions are stored only as hashes
- [ ] File paths from users or packages are never joined without a cleaning check (package.md §5.3 rules)
- [ ] New endpoints appear in `bench/authscan` expectations, for both listeners (G-19)
- [ ] `gosec` findings are fixed or justified inline

## 8. Git & pull requests

| # | Rule | Enforced |
|---|---|---|
| GT-1 | Branch from `main` with a short name (`feat/automation-wait`, `fix/dst-skip`). Branches live ≤ 1 week; split bigger work behind a feature flag or into smaller PRs. | review |
| GT-2 | **Conventional Commits** for PR titles (`feat:`, `fix:`, `docs:`, …; `!` for breaking) ([versioning.md §9.3](versioning.md#93-commits)) | CI (PR title check) |
| GT-3 | **Squash merge** to `main`; the PR title becomes the commit message. Linear history. | branch protection |
| GT-4 | A PR is ≤ ~400 changed lines of non-generated code where possible | review |
| GT-5 | Every PR uses the template (§8.1) | CI (template sections present) |
| GT-6 | Docs and changelog are updated in the same PR as the behaviour change | review |

### 8.1 PR template
```markdown
## What & why
<!-- one paragraph; link the issue -->

## Requirements touched
<!-- FR-xx / G-xx / NFR-xx / AC-xx, or "none" -->

## Contract impact
- [ ] none  - [ ] additive  - [ ] deprecation  - [ ] breaking (needs open major)

## Checklist
- [ ] Tests added/updated (unit / integration / e2e)
- [ ] Docs updated (which: …)
- [ ] CHANGELOG entry (or "no user-visible change")
- [ ] Security checklist done (dev-guidelines §7) — security-sensitive: yes/no
- [ ] Bench output attached if a hot path or write path changed (PF-1/PF-2)
```

## 9. Definition of done & review

### 9.1 Definition of done
A change is done when all of these are true:
1. The code follows this document, and every **lint** and **CI** rule passes.
2. Tests at the right levels exist and pass (§4).
3. Contracts, docs and the changelog are updated (§3, GT-6).
4. Bench output is attached where §5 asks for it.
5. It has been merged by squash into `main`, and `main` is green.

### 9.2 Review (solo developer)
thin-HA starts with one developer, so "review" means a disciplined **self-review**:
1. Wait until CI is green, then read the **diff on GitHub** (not in the editor), top to bottom.
2. Go through the PR template checklist and the security list honestly. Unticked boxes need a written reason.
3. If you couldn't explain a part of the diff to someone else, simplify it before merging.

### 9.3 Security-sensitive changes
PRs that touch auth, sessions, tokens, crypto, update, backup or the HTTP layer:
- wait **at least 24 hours** after the PR is opened, then get a **second self-review pass** with fresh eyes, specifically against §7
- or get a review from a trusted outside reviewer when one is available. Once there are other contributors, this becomes required.

## 10. Documentation

| # | Rule | Enforced |
|---|---|---|
| DC-1 | The specs in `docs/` describe the current behaviour of `main`. A PR that changes behaviour updates them. | review |
| DC-2 | Decisions that change a guideline, contract or architecture rule get a decision record in `docs/decisions/` (dev-flow step 7) | review |
| DC-3 | All Markdown links and anchors resolve | CI (CT-7) |
