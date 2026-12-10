# 0012 — Scenes, helpers and the inbox live in the service layer

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-10 |
| Changes | [arch.md §4.1, §15](../arch.md#41-packages) |
| Related | FR-26 · FR-40–42 · [0011](0011-automations-next.md) |

## Context
Arch §4.1 planned three packages: `internal/scene`, `internal/helper` and `internal/notify`. When they were built in M2, each turned out to be a thin layer over things the service layer already owns:
- A **scene** is checked against the registry and applied through `service.Command`, which validates every command and logs its source.
- A **helper** is a registry entity with a state in `state.Store`. Its commands come in through `service.Command`, like any device's, and its saved documents and states are store rows.
- The **inbox** is a few store calls, plus an event on the bus.

As separate packages, each would need the registry, the state store, the command path and the store behind interfaces, and the service would need to call back into them. The result would be the same code spread over two layers, with a cycle to break.

## Decision
- Scenes, helpers and notifications are use cases in `internal/service`: `scene.go`, `helper.go` and `notify.go`.
- Their documents are parsed and checked by `internal/rules`, which imports no other internal package.
- The empty `internal/scene`, `internal/helper` and `internal/notify` packages are removed.
- Web Push (FR-27, v1.x) will get its own sender package when it is built; the inbox stays in the service.

## Consequences
- One command path. A scene target or an automation action on a helper goes through the same validation and logbook entry as a tap in the UI.
- `internal/service` grows. Each use case stays in its own file with its own tests.
- Automations stay in `internal/automation`: the engine is a bus subscriber with its own goroutines and timers, and calls the service through an interface, as before.
