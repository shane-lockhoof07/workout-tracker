-- Persist Garmin's activity id on the activity itself.
--
-- Sync dedup previously used an in-memory map, which is empty after a restart:
-- the next sync would re-add every activity it had already seen. Storing it
-- makes ingest idempotent across restarts, and scopes it per user for free.
ALTER TABLE activities ADD COLUMN IF NOT EXISTS garmin_activity_id BIGINT;

-- Partial: most rows are unplanned or manual and have no Garmin id, and the
-- lookup only ever asks about the ones that do.
CREATE UNIQUE INDEX IF NOT EXISTS activities_user_garmin_id
    ON activities (user_id, garmin_activity_id)
    WHERE garmin_activity_id IS NOT NULL;
