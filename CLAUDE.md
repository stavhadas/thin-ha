# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is
thin-HA: a small, stable smart-home hub for a Raspberry Pi 4/5 (Pi OS Lite 64-bit).
- One static Go binary (`cmd/thin-ha`): HTTP/WS API, embedded Svelte PWA, automation engine, embedded MQTT broker (mochi).
- Zigbee2MQTT runs as a supervised Node sidecar.

The specs in `docs/` describe the current behaviour of `main`, and a PR that changes behaviour updates them (DC-1). Start with:
- **[docs/dev-flow.md](docs/dev-flow.md):** where the project is.
- **[docs/roadmap.md](docs/roadmap.md):** the milestones M0–M7.
- **[docs/requirements.md](docs/requirements.md):** the G-xx guidelines and FRs.
- **[docs/arch.md](docs/arch.md):** the architecture.
- **[docs/dev-guidelines.md](docs/dev-guidelines.md):** coding rules, each with its enforcement.

## Commands
The Makefile needs GNU make and a POSIX shell. On Windows, use WSL. Neither PowerShell nor Git Bash has `make` here, though `go test` and `npm` commands work directly.
- **One-time setup:** `make tools` (pinned Go tools into `.tools/bin`), `make ci-deps` (Node CI tools in `tools/ci`), `make web-deps`.
- **Build:**
  - `make build` → `bin/thin-ha`
  - `make build-arm64` → `bin/linux-arm64/thin-ha`
  - `make web` builds the UI into `internal/web/dist`, which the core embeds; run it before `make build` if you need the real UI.
- **Run locally:** `bin/thin-ha serve --http :8080 --data /tmp/thin-ha --sim sim/scenarios/one-light.json`. The simulator stands in for Zigbee2MQTT. Add `--https :8443` for HTTPS with the hub's own CA (as the systemd unit does on 443); `--http` then only redirects. `cd web && npm run dev` proxies `/api` and `/health` to it.
- **Go tests:**
  - `make test`: race detector + coverage. `make cover-gate` checks core packages ≥ 80 % (G-15).
  - `make test-integration`: build tag `integration`, `internal/testkit`.
  - Single test: `go test -race -run TestName ./internal/broker/`.
- **Lint:** `make lint` (golangci-lint v2, `.golangci.yml`), `make fmt`.
- **Web:**
  - `cd web && npm run check && npm run lint && npm test` (svelte-check, ESLint + Prettier, Vitest)
  - single test: `npx vitest run src/i18n/index.test.ts`
  - `make web-check` runs all of the above plus the generated-types diff and the bundle budget
- **E2E:** `make web-e2e`: Playwright + axe against the real binary on port 18080 with the simulator.
- **Contracts:** `make ct`. It runs:
  - JSON Schemas + fixtures
  - OpenAPI lint
  - registered routes ↔ spec
  - breaking-change check against the last tag
  - Markdown links, offline
- **Budgets and packaging:**
  - `make budgets`: dependency count, LOC, licences, binary size.
  - `make bench-ci`: CI proxies for the G-xx benchmarks.
  - `make package-dev`: unsigned arm64 tarball in `dist/`.

CI (`.github/workflows/_gates.yml`) runs exactly these targets; a PR needs all of them green.

## Architecture rules that span files
- **Package boundaries are lint-enforced** (depguard in `.golangci.yml`, arch.md §4.2):
  - only `internal/adapter/z2m` (plus `cmd/thin-ha` wiring and `internal/testkit`) may know Zigbee2MQTT topics or payloads; everything else uses `internal/adapter` types
  - `internal/httpapi` calls `internal/service`, never `internal/store`
  - `internal/store` imports no other internal package
  - only `internal/broker` imports mochi-mqtt
  - only `internal/remote` knows Tailscale (CLI, flags, status format), and only `service`, `cmd/thin-ha` wiring and `internal/testkit` import it (from milestone MR); remote requests are told apart by the loopback listener they arrive on, never by a header ([decision 0015](docs/decisions/0015-remote-access-tailscale-funnel.md))
- **Time:** `internal/automation`, `link`, `scheduler`, `history`, `auth`, `update` and `remote` must use the injected `clock.Clock` (`internal/clock`, with `clock.Fake` for tests). `time.Now`, `time.After`, `time.Sleep` and similar are forbidden there by forbidigo.
- **Logging:** `log/slog` only, lowercase constant messages, snake_case keys (sloglint). Never log secrets, tokens or network keys.
- **Disk writes** happen only in `internal/store` and `internal/backup`, plus `internal/supervisor` writing Z2M's `configuration.yaml` before each Z2M start (arch §5.3). The child processes (Z2M, and `tailscaled` while remote access is on) write only their own state dirs under `/var/lib/thin-ha`; `internal/remote` deletes `tailscaled`'s when the user signs out. Logs stay in RAM (G-07 SD-wear budget).
- **Wiring:** `cmd/thin-ha/main.go` is the only place components are wired. `internal/testkit` starts the same pieces in-process for integration tests: broker on a random port, `sim`, `httpapi` on httptest, fake clock.
- **Contracts are spec-first:**
  - `api/openapi.yaml` is the API source of truth; `web/src/api/schema.d.ts` is generated from it (`npm run gen:api`), never hand-edited, and CI checks that it matches.
  - Rule, scene and helper formats live in `schemas/` with valid and invalid fixtures.
  - Changing any contract follows docs/contracts.md §8.
- **UI:**
  - All user-visible text comes from `web/src/i18n/en.json`; a custom ESLint rule rejects literal text in markup.
  - Runtime deps are limited to Svelte and uPlot (uPlot only through a dynamic `import()`, so it stays a lazy chunk).
  - Screens read one shared `Hub` (`web/src/hub.svelte.ts`) and route through `web/src/router.ts`.
  - Initial bundle ≤ 150 KB gzipped.
- **Dependencies:** a new runtime dependency needs an entry in `docs/dependencies.md` and must stay within G-13 (≤ 15 direct); CI compares the manifests.

## Working rules
- Principle 7, "stability over thinness" ([decision 0005](docs/decisions/0005-stability-over-thinness.md)): meet footprint targets by design, never with memory caps or speed-for-memory trades, and don't restrict the user's OS or hardware.
- thin-HA doesn't modify other projects' code: Zigbee2MQTT and zigbee-herdsman are bundled unmodified, and there are no upstream PRs ([0003](docs/decisions/0003-z2m-write-budget.md)).
- Decisions that change a guideline, contract or architecture rule get a record in `docs/decisions/NNNN-title.md`.
- Git: commit directly to `main` and push. No feature branches or PRs; this was the owner's choice on 2026-12-09 and overrides GT-1..GT-5.
  - Because no PR CI runs first, run the gates locally in WSL before committing: `make lint test cover-gate ct budgets`, plus `make web-check` when `web/` changes.
  - Conventional Commit messages (`feat(store): …`).
  - Update `CHANGELOG.md` and the docs in the same commit as the behaviour change.
- `spikes/` is throwaway hardware tooling (Phase B), not product code, and is excluded from link checks.
