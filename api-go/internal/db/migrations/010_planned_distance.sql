-- Target distance for a planned session, in metres.
--
-- Matching an activity to a session compared elapsed time only, which is the
-- wrong measure for most of what gets planned. A pool swim's time includes
-- every rest at the wall; a set of 800s includes the jog recoveries. The
-- athlete hits the prescription and gets "modified, 30% less load" because
-- the clock ran differently.
--
-- 0 means the session is prescribed by time alone: strength, and easy runs
-- and rides, which are held to a heart-rate ceiling rather than a distance.
ALTER TABLE planned_sessions
    ADD COLUMN IF NOT EXISTS distance_m DOUBLE PRECISION NOT NULL DEFAULT 0;
