-- Archiving: keep a record, stop reasoning from it.
--
-- Some recorded data is real but should not shape the plan: a GPS glitch, a
-- duplicate upload, a walk the watch called a run, a test done while ill, a
-- planned session that no longer applies. Deleting loses the record — and an
-- activity deleted here comes straight back on the next Garmin sync — so
-- these are flagged instead, and every planning, compliance, load and
-- readiness path skips them.
ALTER TABLE activities       ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE planned_sessions ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE test_results     ADD COLUMN IF NOT EXISTS archived BOOLEAN NOT NULL DEFAULT FALSE;

-- Whole tests archived from the library, standard or custom, by kind. Their
-- results are kept but treated as archived, and the test is hidden from the
-- library and the due list until restored.
CREATE TABLE IF NOT EXISTS archived_tests (
    user_id INT  NOT NULL,
    kind    TEXT NOT NULL,
    PRIMARY KEY (user_id, kind)
);
