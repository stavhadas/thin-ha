# thin-home-assistant — Dependencies

| | |
|---|---|
| Status | Living document (canonical list) |
| Related | [stack.md §3](stack.md#3-dependency-budget-g-13--15-direct-runtime-dependencies) · [dev-guidelines §6](dev-guidelines.md#6-dependencies) · [requirements §2.3](requirements.md) |

Every direct dependency of thin-HA is listed here. CI checks this file against `go.mod`, `web/package.json` and `packaging/versions.env` (G-13): a direct dependency that is missing from this file fails the build, and so does a count of `runtime` dependencies above **15**.

**Kinds:**
- `runtime`: ships on the device. Counts toward G-13. Adding one needs the feature admission checklist (DP-1).
- `test`: used only by Go tests or the simulator test harness. Never ships. Pinned (DP-2).
- `build`: build, lint and CI tools. Never ships. Pinned (DP-2).

**Status:** `planned` = chosen in stack.md but not yet in the code; `in use` = present in a manifest.

## Runtime (counts toward G-13): 10 of 15

| # | Name | Layer | Licence | Why | How to remove it | Status |
|---|---|---|---|---|---|---|
| 1 | Zigbee2MQTT | Zigbee | GPL-3.0 (separate process, stack §6) | Coordinator drivers and the device converter database | Not realistically | in use (2.14.4, bundled) |
| 2 | Node.js runtime | Zigbee | MIT | Runs Z2M | Only together with Z2M | in use (24.23.0, bundled) |
| 3 | `github.com/mochi-mqtt/server/v2` | Core | MIT | Embedded MQTT broker; avoids a third process (AC-01) | External Mosquitto, at the cost of a process | in use (v2.7.9) |
| 4 | `modernc.org/sqlite` | Core | BSD-3-Clause | Embedded datastore without cgo (AC-03) | Not realistically | in use (v1.64.0) |
| 5 | `github.com/coder/websocket` | Core | ISC | WebSocket endpoint | Not realistically (no stdlib WebSocket) | in use (v1.8.16) |
| 6 | `golang.org/x/crypto` | Core | BSD-3-Clause | argon2id password hashing | Not realistically | in use (v0.62.0) |
| 7 | `github.com/nathan-osman/go-sunrise` | Core | MIT | Sunrise and sunset times | Vendor or rewrite (~200 LOC) | in use (v1.1.0) |
| 8 | `svelte` | UI | MIT | UI framework (mostly compiled away) | Not realistically | in use (5.60.0) |
| 9 | `uplot` | UI | MIT | History charts; loaded on first use as its own chunk (FE-7) | Hand-written canvas charts | in use (1.6.32) |
| 10 | Tailscale (`tailscaled`, `tailscale`) | Remote access | BSD-3-Clause (separate process) | Public link and private access without a router change; runs only while remote access is on ([decision 0017](decisions/0017-remote-access-details.md)) | Cloudflare Tunnel, or no remote access | in use (1.106.6, bundled) |

## Test (does not count)

| Name | Licence | Why | Status |
|---|---|---|---|
| `go.uber.org/goleak` | MIT | Goroutine leak checks in tests (GO-6) | in use (v1.3.0) |
| `github.com/santhosh-tekuri/jsonschema/v6` | Apache-2.0 | CT-4: validates API responses against `api/openapi.yaml` in `internal/testkit` | in use (v6.0.3) |
| `github.com/dlclark/regexp2` | MIT | ECMAScript patterns (lookahead) in the specs, for the CT-4 validator | in use (v1.11.0) |
| `gopkg.in/yaml.v3` | MIT, Apache-2.0 | Reads `api/openapi.yaml` for CT-4 | in use (v3.0.1) |

## Build & CI tools (do not count)

| Name | Licence | Why | Status |
|---|---|---|---|
| Go toolchain | BSD-3-Clause | Compiler; pinned by the `toolchain` line in `go.mod` | in use (go1.27.4) |
| `golangci-lint` | GPL-3.0 (tool only, never linked) | Go linters (GO-1, GO-2); pinned in the `Makefile` | in use (v2.15.0) |
| Node.js LTS (build) | MIT | Runs the frontend tooling; pinned by `.nvmrc` | in use (26) |
| `vite`, `@sveltejs/vite-plugin-svelte`, `svelte-check` | MIT | Frontend build and type check | in use (8.4.1, 7.3.2, 4.7.9) |
| `typescript`, `@tsconfig/svelte`, `@types/node` | Apache-2.0, MIT, MIT | Type checking (FE-1). TypeScript stays on 5.x until typescript-eslint and openapi-typescript support 7 | in use (5.9.3, 5.0.9, 26.6.11) |
| `eslint`, `@eslint/js`, `typescript-eslint`, `eslint-plugin-svelte`, `globals` | MIT | Frontend lint (FE-2) | in use (10.16.0, 10.0.1, 8.74.0, 3.24.1, 17.15.0) |
| `prettier`, `prettier-plugin-svelte` | MIT | Frontend format (FE-2) | in use (3.10.1, 4.2.0) |
| `vitest` | MIT | Frontend unit tests | in use (5.1.2) |
| `@playwright/test`, `@axe-core/playwright` | Apache-2.0, MPL-2.0 | End-to-end and accessibility tests (FE-6) | in use (1.65.2, 4.14.1) |
| `openapi-typescript` | MIT | Generated API types (FE-4) | in use (7.13.0) |
| `ajv`, `ajv-formats`, `@redocly/cli`, `yaml` | MIT, MIT, MIT, ISC | Contract checks CT-1, CT-2, CT-3, CT-5 (`tools/ci`) | in use (8.20.0, 3.0.1, 2.87.0, 2.9.1) |
| `oasdiff` | Apache-2.0 | Breaking-change check CT-5; pinned in `scripts/install-tools.sh` | in use (v1.41.0) |
| `lychee` | Apache-2.0 / MIT | Docs links check CT-7; pinned with sha256 | in use (0.24.2) |
| `cloc` | GPL-2.0 (tool only) | LOC budget G-14; pinned with sha256 | in use (2.12) |
| `go-licenses`, `license-checker-rseidelsohn` | Apache-2.0, BSD-3-Clause | Licence allowlist DP-3 | in use (v2.0.1, 5.0.1) |

## Changing this list
1. Runtime: fill in the feature admission checklist (requirements §2.3) in the PR and add a row here in the same PR (DP-1).
2. Test or build: add a row; pin the version (DP-2).
3. Removing a dependency: delete its row in the same PR that removes it from the manifest.
