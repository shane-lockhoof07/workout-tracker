-- Garmin's own hydration total, per day.
--
-- Deliberately not rows in fluid_intake. Coaster water is pushed *to* Garmin,
-- so ingesting Garmin's total back as intake rows would count our own writes
-- a second time. Keeping it in its own table makes that mistake structurally
-- impossible rather than a filter every future query has to remember.
--
-- This is what the page shows for water: it includes the coaster's pushes and
-- anything logged by hand in the Garmin app, which is the whole reason the
-- number comes from Garmin rather than from us.
CREATE TABLE IF NOT EXISTS garmin_hydration_day (
    user_id    INT  NOT NULL,
    local_date DATE NOT NULL,
    total_ml   DOUBLE PRECISION NOT NULL DEFAULT 0,
    -- When we last read this from Garmin. Drives the "as of" on the page and
    -- tells a stale snapshot from a genuinely empty day.
    synced_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, local_date)
);
