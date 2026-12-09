-- 0002: history and logbook (arch §6.1, §9; FR-50–52).
-- Forward only. Never edit after it ships in a release (CF-2).
--
-- Rows are appended in batches by the recorder (internal/history) and purged
-- hourly by age. Rows go in roughly in time order, so the purge walks the
-- rowid and needs no index on ts.

CREATE TABLE history_states (
    entity_id TEXT NOT NULL,
    ts        INTEGER NOT NULL,                  -- Unix milliseconds
    state     TEXT NOT NULL CHECK (json_valid(state)),               -- JSON: string, number or null
    attrs     TEXT CHECK (attrs IS NULL OR json_valid(attrs))        -- numeric attributes only
) STRICT;

CREATE INDEX history_states_entity_ts ON history_states (entity_id, ts);

CREATE TABLE history_events (
    id        INTEGER PRIMARY KEY,               -- newest first = id DESC
    ts        INTEGER NOT NULL,                  -- Unix milliseconds
    kind      TEXT NOT NULL,
    entity_id TEXT,
    device_id TEXT,
    data      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(data))
) STRICT;

CREATE INDEX history_events_entity ON history_events (entity_id, id) WHERE entity_id IS NOT NULL;
CREATE INDEX history_events_device ON history_events (device_id, id) WHERE device_id IS NOT NULL;
