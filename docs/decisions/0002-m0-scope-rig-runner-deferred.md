# 0002 — M0 scope: rig runner deferred to M6; two contract checks start in M1

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-02 |
| Changes | [roadmap.md](../roadmap.md) M0 and M6 scope; [cicd.md §2.2](../cicd.md#22-mainyml) |
| Related | [testing.md §6.1](../testing.md#61-hardware) · [cicd.md §4](../cicd.md#4-runners) |

## Context
The roadmap put the **controller host and the self-hosted `rig` runner** into M0, together with the `rig-quick` job in `main.yml`. The runner lets CI install a `-dev` package on the reference Pi and measure it on every merge.

At the start of M0:
- the Pi is busy with the spikes S-1…S-4, and later needs a clean install
- there is no always-on controller machine
- nothing measurable exists yet: the core has no broker load, no Z2M and no automations until M1

Separately, two contract checks can't do anything useful before the first `/api/v1` operation exists:
- **CT-4** (responses ↔ spec)
- **CT-6** (returned error codes are documented)

## Decision
1. The controller host, the `rig` runner, `rig-quick` in `main.yml` and the rest of the rig automation move to **M6 (Packaging & updates)**, when release work starts. They are needed there for the release gates anyway.
2. **M0 exit** becomes: an empty PR passes every `pr.yml` gate; `main.yml` builds a `-dev` arm64 package; the package is copied to the Pi **by hand** once, and `bin/thin-ha serve` answers `GET /health`.
3. Until M6, rig numbers (G-01, G-04, G-05 in M1; G-06 in M2; G-07 in M3) are measured **by hand** on the Pi with the same `bench/*` scripts, and recorded in the milestone's tracking notes. The roadmap's "first rig numbers" exits stay.
4. **CT-4 and CT-6** are wired as jobs in M0 but have nothing to check. They become real in M1 with the first `/api/v1` operation. **CT-3** checks one direction (every registered route is in the spec, with a matching `x-role`) until M5, whose exit requires full equality.

## Alternatives considered
| Option | Why not |
|---|---|
| Runner in WSL on the development PC now | Only works while the PC is on; it would be rebuilt anyway once a real controller exists. Little value before there is anything to measure. |
| Runner in M1 | Still earlier than any release need; the person working on it preferred to do all release automation together. |

## Consequences
- The rig regression history (cicd.md §7) starts in M6 instead of M1. Drift between M1 and M6 is caught only by the manual measurements and the CI proxy benchmarks.
- roadmap.md M6 estimate grows by about 1 week (controller host + runner + `rig-quick`). Re-estimated at the end of M5 as usual.
- The security rules in cicd.md §4.1 are unchanged; they apply when the runner is set up.
