# 0010 — History: append-only layout and a 5-minute flush

| | |
|---|---|
| Status | Accepted |
| Date | 2026-12-10 |
| Changes | [arch.md §6.1, §6.3, §9](../arch.md#9-persistence--sd-wear-strategy-g-07--50-mbday-g-10) |
| Related | G-07 · G-10 · FR-50 · FR-51 · [0003](0003-z2m-write-budget.md) · [0005](0005-stability-over-thinness.md) |

## Context
Arch §9 planned for the recorder to flush history every 30 s into a table indexed by `(entity_id, ts)`. The first `bench/writes` run with `home-50` measured the core alone at **177 MB/day**, more than three times the whole G-07 budget (≤ 50 MB/day, Z2M included).

Parsing the WAL showed why:
- SQLite writes whole 4 KB pages, and each flush rewrote 5–9 of them.
- The per-entity index puts each entity's new rows on a different leaf page, so a flush touches one page per entity in the batch. As the table grows, it gets worse.
- Even an ideal append of about 3 pages per flush, 2,880 times a day, is about 35 MB/day before the shared-memory and checkpoint writes.

The cost is pages per flush times flushes per day, not rows.

## Decision
1. **Append-only layout.**
   - `history_states` and `history_events` are written in time order. History's only index is `(ts, eid)`, and the logbook has no secondary index. A flush touches only the last few pages.
   - History rows name their entity by a small integer from `history_entities`, so rows and index entries are about a quarter of the size.
2. **Keyframes instead of a per-entity index.**
   - Queries by entity scan a time range. Every 6 h the recorder writes the current state of every entity (a keyframe).
   - So "the state at the start of a range" and "the last state at startup" are found within 12 h back, in one indexed range scan.
3. **Flush every 5 minutes** (or at 500 rows, and on stop) instead of every 30 s.
   - History and logbook queries flush pending rows first, so the API and the UI always show everything up to now.
   - A power cut can lose up to 5 minutes of history (it was 30 s). History is not a source of truth. Configuration writes stay separate, immediate transactions (G-10 is unchanged).
4. **Deadbands get floors for noisy plug and diagnostic values:** power 1 W, current 0.05 A, voltage 1 V, energy 0.1 kWh, pressure 0.5 hPa, illuminance 5 lx or 5 %, signal strength 20.

## Alternatives considered
| Option | Why not |
|---|---|
| Keep the per-entity index, flush every 5 min | Still touches one leaf per entity per flush; measured and estimated at ≥ 45 MB/day for the core alone. |
| Smaller SQLite pages (1 KB) | Lowers the measured bytes without writing less data; it games G-07 rather than meeting it by design (principle 7). |
| `locking_mode=EXCLUSIVE` to drop the `-shm` file | Allows a single connection only; reads would wait behind writes. |
| A latest-state table updated on every row | Its updates land on scattered pages, which is the same problem again. |
| Keep 30 s and accept a larger budget | G-07 is a guideline; the 30 s figure was a design estimate, not a requirement. |

## Result
With this layout `bench/writes` measured **37 MB/day for the core alone** with `home-50` (WSL2 ext4, 5.5 min warm-up, 15 min window), down from 177 MB/day. That meets G-07 on its own, but it is over the core's planned share in arch §9: history plus logbook were planned at ≤ 23 MB/day, to leave room for Z2M's ≤ 15 MB/day (0003).

**Open item before the M3 exit:**
- Measure core + Z2M on the rig over 24 h (the authoritative G-07).
- If the total is over 50 MB/day, look next at the SQLite `-shm` writeback and the checkpoint copies. Parsing the WAL accounts for only part of the bytes.
- `home-50`'s plugs report every 10 s, which is chattier than most real plugs, so the CI figure is a worst case.

## Consequences
- A history query covering 7 days scans that week's rows of all entities through the time index. That's about a million rows with `home-50`, read from the index alone. It's slower than a per-entity index, but graphs are mostly 6 h–24 h. Revisit if `getHistory` p95 on the rig is over 500 ms for 7 days.
- A query flushes, so frequent history queries cost extra writes. Opening a graph a few times a day is negligible.
- `bench/writes` needs a window of several flush periods: at least 5.5 min of warm-up and 15 min of measurement. It runs in `make bench-load` (nightly and on the rig), not on every PR.
