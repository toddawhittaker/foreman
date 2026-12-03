-- Add the metrics scope (SPEC 12.10). SQLite cannot change a CHECK, so the
-- table is rebuilt: no other table references api_tokens, and the runner's
-- transaction makes the rebuild all or nothing.
CREATE TABLE api_tokens_new (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT    NOT NULL COLLATE NOCASE,
    scope        TEXT    NOT NULL CHECK (scope IN ('read', 'operate', 'admin', 'metrics')),
    secret_hash  TEXT    NOT NULL UNIQUE,
    created_at   INTEGER NOT NULL,
    period_start INTEGER NOT NULL,
    revoked_at   INTEGER,
    last_used_at INTEGER,
    reminded     INTEGER NOT NULL DEFAULT 0 CHECK (reminded IN (0, 1, 2))
);
INSERT INTO api_tokens_new (id, user_id, name, scope, secret_hash, created_at,
    period_start, revoked_at, last_used_at, reminded)
SELECT id, user_id, name, scope, secret_hash, created_at,
    period_start, revoked_at, last_used_at, reminded
FROM api_tokens;
DROP TABLE api_tokens;
ALTER TABLE api_tokens_new RENAME TO api_tokens;
CREATE UNIQUE INDEX api_tokens_name ON api_tokens (user_id, name)
    WHERE revoked_at IS NULL;
CREATE INDEX api_tokens_user_id ON api_tokens (user_id);
