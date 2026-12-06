-- The restart schedule's days and its one skipped restart (SPEC 7.12).
-- weekdays is a set of days, bit n for time.Weekday n (Sunday is bit 0),
-- read in the schedule's own zone; every schedule saved before this keeps
-- running every day. skip_at is the set time, in Unix seconds, of the one
-- restart an admin chose to skip, or 0 for none.
ALTER TABLE restart_schedule ADD COLUMN weekdays INTEGER NOT NULL DEFAULT 127 CHECK (weekdays BETWEEN 1 AND 127);
ALTER TABLE restart_schedule ADD COLUMN skip_at INTEGER NOT NULL DEFAULT 0;
