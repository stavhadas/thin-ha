-- 0001: the M1 registry (arch §6.1, entity-model.md, api/openapi.yaml).
-- Forward only. Never edit after it ships in a release (CF-2).

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL CHECK (json_valid(value))
) STRICT;

CREATE TABLE areas (
    id   TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    sort INTEGER NOT NULL DEFAULT 0 CHECK (sort >= 0)
) STRICT;

CREATE TABLE devices (
    id           TEXT PRIMARY KEY,                -- IEEE address for Zigbee
    adapter      TEXT NOT NULL,
    name         TEXT NOT NULL DEFAULT '',
    area_id      TEXT REFERENCES areas (id) ON DELETE SET NULL,
    manufacturer TEXT,
    model        TEXT,
    firmware     TEXT,
    power_source TEXT NOT NULL DEFAULT 'unknown' CHECK (power_source IN ('mains', 'battery', 'unknown')),
    status       TEXT NOT NULL DEFAULT 'interviewing' CHECK (status IN ('interviewing', 'ready', 'unsupported', 'removed'))
) STRICT;

CREATE TABLE entities (
    id           TEXT PRIMARY KEY,                -- <domain>.<object_id>
    device_id    TEXT REFERENCES devices (id),
    domain       TEXT NOT NULL,
    property     TEXT NOT NULL,                   -- adapter property it maps (e.g. state_left)
    name         TEXT NOT NULL DEFAULT '',
    area_id      TEXT REFERENCES areas (id) ON DELETE SET NULL,  -- NULL: follow the device's area
    icon         TEXT,
    hidden       INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1)),
    favorite     INTEGER NOT NULL DEFAULT 0 CHECK (favorite IN (0, 1)),
    device_class TEXT,
    capabilities TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(capabilities))
) STRICT;

CREATE INDEX entities_device ON entities (device_id);
