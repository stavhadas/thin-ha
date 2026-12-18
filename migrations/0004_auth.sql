-- 0004: users, sessions and API tokens (arch §6.1, §10; FR-60–FR-63).
-- Forward only. Never edit after it ships in a release (CF-2).
--
-- Passwords are argon2id hashes in PHC format. Session and token secrets are
-- stored only as SHA-256 hashes: both are 256 random bits, so a fast hash is
-- enough.

CREATE TABLE users (
    id           TEXT PRIMARY KEY,                       -- usr_<ULID>
    username     TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('admin', 'user')),
    pw_hash      TEXT NOT NULL,
    created_at   INTEGER NOT NULL                        -- Unix milliseconds
) STRICT;

CREATE TABLE sessions (
    id         TEXT PRIMARY KEY,                         -- ses_<ULID>, the public ID
    id_hash    TEXT NOT NULL UNIQUE,                     -- SHA-256 of the cookie value
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL,                         -- at most one hour behind
    user_agent TEXT NOT NULL DEFAULT '',
    ip         TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE api_tokens (
    id         TEXT PRIMARY KEY,                         -- tok_<ULID>
    token_hash TEXT NOT NULL UNIQUE,                     -- SHA-256 of the secret
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used  INTEGER                                   -- NULL: never used
) STRICT;

CREATE INDEX api_tokens_user ON api_tokens (user_id);
