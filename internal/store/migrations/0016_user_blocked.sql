-- A blocked user cannot sign in by any method, and their API tokens are
-- refused, until an admin unblocks them (SPEC 12.12). 0 or 1.
ALTER TABLE users ADD COLUMN blocked INTEGER NOT NULL DEFAULT 0 CHECK (blocked IN (0, 1));
