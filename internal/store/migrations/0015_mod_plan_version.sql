-- A pick may keep the release pinned for it on the review page or by the
-- favorite a world was made from (SPEC 9.14, ADR 0046). NULL, as on every
-- pick saved before this, means the newest release that fits.
ALTER TABLE mod_plan_mods ADD COLUMN version TEXT;
