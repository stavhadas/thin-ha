-- 0002: history and logbook (arch §6.1, §9; FR-50–52; decision 0010).
-- Forward only. Never edit after it ships in a release (CF-2).
--
-- Both history tables are append-only in time order, and the only index is
-- on time, so a batch of rows touches only the last few pages (G-07).
-- History rows name their entity by a small integer (history_entities) to
-- keep rows and the index small. Queries by entity scan a time range; the
-- recorder writes every entity's state every 6 h (a keyframe), so the state
-- at the start of a range is never far back.

CREATE TABLE history_entities (
    id        INTEGER PRIMARY KEY,
    entity_id TEXT NOT NULL UNIQUE
) STRICT;

CREATE TABLE history_states (
    eid   INTEGER NOT NULL,                                          -- history_entities.id
    ts    INTEGER NOT NULL,                                          -- Unix milliseconds
    state TEXT NOT NULL CHECK (json_valid(state)),                   -- JSON: string, number or null
    attrs TEXT CHECK (attrs IS NULL OR json_valid(attrs))            -- numeric attributes only
) STRICT;

CREATE INDEX history_states_ts ON history_states (ts, eid);

CREATE TABLE history_events (
    id        INTEGER PRIMARY KEY,               -- in time order; newest first = id DESC
    ts        INTEGER NOT NULL,                  -- Unix milliseconds
    kind      TEXT NOT NULL,
    entity_id TEXT,
    device_id TEXT,
    data      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(data))
) STRICT;
