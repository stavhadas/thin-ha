-- 0005: remote access (FR-67, decisions 0015 and 0017).
-- Forward only. Never edit after it ships in a release (CF-2).
--
-- Every session so far was started on the LAN, and no token may be used
-- remotely until an admin says so.

ALTER TABLE sessions ADD COLUMN origin TEXT NOT NULL DEFAULT 'lan' CHECK (origin IN ('lan', 'remote'));
ALTER TABLE api_tokens ADD COLUMN remote_allowed INTEGER NOT NULL DEFAULT 0 CHECK (remote_allowed IN (0, 1));
