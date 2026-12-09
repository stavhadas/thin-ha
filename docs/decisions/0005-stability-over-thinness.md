# 0005 — Stability over thinness; G-01 set from the measured default

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-09 |
| Changes | [requirements.md §2](../requirements.md#2-guidelines-measurable) (principle 7, G-01), [stack.md §4](../stack.md#4-footprint-budget) |
| Related | [S-1](../spikes/S-1.md) · [0003](0003-z2m-write-budget.md) · [0004](0004-spike-platform-findings.md) |

## Context
[S-1](../spikes/S-1.md) measured Z2M at **about 133 MB RSS** (peak 149 MB) after 1 h idle with the planned config, against the 110 MB share that G-01 (≤ 150 MB for all of thin-HA) left it after a ~40 MB core.

The spike also tried Node memory settings:
- capping the V8 heap (`--max-old-space-size=96`)
- a smaller young generation (`--max-semi-space-size=1`)
- fewer malloc arenas (`MALLOC_ARENA_MAX=2`)
- running without the JIT compiler (`--jitless`)

Even all of them together (except the heap cap) ended at 115.5 MB, still over the 110 MB share. `--jitless` slows every message and start-up, and a heap cap turns a memory spike into a crash.

On the 1 GB reference Pi, about 650 MB stayed free in every variant. Nothing the user sees changes between 133 MB and 110 MB.

The goal of thin-HA is **a smart-home system that stays up**. A smaller footprint is a means to that, not the goal, and a Raspberry Pi with more RAM should be free to use it.

## Decision
1. **New principle, "Stability over thinness":** footprint guidelines steer design choices and catch regressions. They are never met by limiting resources in ways that can make thin-HA slower or fail when the hardware has more to give. Concretely:
   - no V8 heap caps, no `--jitless`, no systemd `MemoryMax=` or similar hard limits on thin-HA's processes
   - no settings that trade speed or robustness for memory
   - thin-HA doesn't trim or restrict the OS to look thinner (see [0003](0003-z2m-write-budget.md) rule 4)
   - the 1 GB limit on the reference Pi (`total_mem=1024`) is a **test condition** for the smallest supported board, never something thin-HA applies on users' Pis
2. **G-01 becomes ≤ 175 MB** (sum of RSS across thin-HA's processes, 50 devices, 1 h idle), from the measured default: Z2M about 133 MB plus a core budget of about 40 MB. It stays a regression gate: a release that goes over it needs a recorded decision.
3. **Z2M runs with Node's default memory settings.** The variants measured in S-1 are kept in the spike doc for reference only.
4. **G-22's memory figure (G-01 ≤ 200 MB at 150 devices) is re-set when it is first measured.** It was derived from the old 150 MB budget and is now likely too low; it is not changed until there is a number.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep 150 MB and tune Node (`--max-semi-space-size=1`, `MALLOC_ARENA_MAX=2`, `--jitless`) | `--jitless` costs speed on every message; the safe settings save only about 10 MB and still miss 150 MB. Breaks principle 7. |
| Keep 150 MB and squeeze the core to about 15 MB | Puts the core's own stability margin at risk for a number users don't notice. |
| Cap the heap (`--max-old-space-size`) | Turns a temporary spike into an out-of-memory crash. It also measured slightly worse. |

## Consequences
- stack.md §4 drops the heap-cap mitigation; the footprint table shows the measured values.
- The footprint benchmarks still run in CI and on the rig; G-01 still blocks a release that exceeds it without a recorded decision.
- [0004](0004-spike-platform-findings.md)'s smaller GPU reserve is consistent with this principle: it gives RAM back to the system instead of limiting anything.
