-- 0003: automations, scenes, links, helpers, pending timers, traces and
-- notifications (arch §6.1, §7.3, §7.4; rule-format.md; decision 0011).
-- Forward only. Never edit after it ships in a release (CF-2).
--
-- Documents are stored as the JSON the API accepts (rule-format.md), with
-- their format version, so a later format can migrate them at startup
-- (arch §6.2). Name, enabled and mode live inside the document.

CREATE TABLE automations (
    id           TEXT PRIMARY KEY,                       -- aut_<ULID>
    rule         TEXT NOT NULL CHECK (json_valid(rule)),
    rule_version INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,                       -- Unix milliseconds
    updated_at   INTEGER NOT NULL
) STRICT;

CREATE TABLE scenes (
    id            TEXT PRIMARY KEY,                      -- scn_<ULID>
    scene         TEXT NOT NULL CHECK (json_valid(scene)),
    scene_version INTEGER NOT NULL,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
) STRICT;

-- Linked devices: members that keep the same on/off state and brightness,
-- and buttons that toggle them (rule-format §11).
CREATE TABLE links (
    id           TEXT PRIMARY KEY,                       -- lnk_<ULID>
    link         TEXT NOT NULL CHECK (json_valid(link)),
    link_version INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
) STRICT;

CREATE TABLE helpers (
    entity_id  TEXT PRIMARY KEY,                         -- toggle.<slug> or timer.<slug>
    config     TEXT NOT NULL CHECK (json_valid(config)),
    state      TEXT CHECK (state IS NULL OR json_valid(state)),  -- last state, for restore
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

-- Delays, waits, `for` timers and running timer helpers that must survive a
-- restart (arch §7.3, rule-format §6.2).
CREATE TABLE pending_timers (
    id      TEXT PRIMARY KEY,
    kind    TEXT NOT NULL,                               -- delay, wait, for, timer
    owner   TEXT NOT NULL,                               -- automation or helper id
    fire_at INTEGER NOT NULL,                            -- Unix milliseconds
    payload TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(payload))
) STRICT;

CREATE INDEX pending_timers_owner ON pending_timers (owner);

-- The last run of each automation (rule-format §6.4).
CREATE TABLE traces (
    automation_id TEXT PRIMARY KEY REFERENCES automations (id) ON DELETE CASCADE,
    trace         TEXT NOT NULL CHECK (json_valid(trace))
) STRICT;

CREATE TABLE notifications (
    id          TEXT PRIMARY KEY,                        -- ntf_<ULID>, in time order
    created_at  INTEGER NOT NULL,
    title       TEXT NOT NULL,
    message     TEXT NOT NULL DEFAULT '',
    read        INTEGER NOT NULL DEFAULT 0,
    source_kind TEXT NOT NULL DEFAULT '',
    source_id   TEXT NOT NULL DEFAULT ''
) STRICT;
