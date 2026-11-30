-- A webhook's revision grows by one with each edit. An edit names the
-- revision it read and is refused when the row has moved on, so two edits
-- of the same webhook never overwrite each other (SPEC 8.10).
ALTER TABLE webhooks ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
