# 0001 — Project licence: Apache-2.0

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-02 |
| Resolves | requirements **Q-4** |
| Related | [stack.md §6](../stack.md#6-licensing) · [dev-guidelines DP-3](../dev-guidelines.md#6-dependencies) |

## Context
The licence for thin-HA's own code was open (Q-4). M0 needs it: the repository gets a `LICENSE` file, the licence allowlist check (DP-3) runs from the first PR, and release packages carry `LICENSES/` ([package.md §3](../package.md#3-archive-layout)).

Constraints:
- Zigbee2MQTT is GPL-3.0 and is bundled **unmodified** as a separate process that talks over MQTT. The core is not a derivative work of it ([stack.md §6](../stack.md#6-licensing)), so the core's licence is not dictated by Z2M.
- Every other dependency is permissive (MIT, BSD, Apache-2.0, public domain).

## Decision
thin-HA's own code is licensed under the **Apache License 2.0**.

## Alternatives considered
| Option | Why not |
|---|---|
| MIT | Equally simple to use, but has no explicit patent grant. |
| GPL-3.0 | Would keep forks open, but makes reuse of parts (adapter, rule engine) by other projects harder. That is not a goal worth the friction for a small project. |
| Decide later | Every file written before the decision would need a licence review later. |

## Consequences
- `LICENSE` holds the unmodified Apache-2.0 text. Contributions are accepted under the same licence (inbound = outbound, see `CONTRIBUTING.md`). No CLA.
- Release packages put the thin-HA licence in `LICENSES/` next to the Z2M, Node.js and dependency licences.
- The allowlist in DP-3 already includes Apache-2.0, so no rule changes.
