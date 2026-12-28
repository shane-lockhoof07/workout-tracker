-- Drinks deleted by hand. Moved out of fluid_intake, so every total forgets
-- them, and kept here for two reasons: a phone or coaster that sends one again
-- must not bring it back, and water already in Garmin has to be taken out.
CREATE TABLE IF NOT EXISTS deleted_drinks (
    user_id           INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id        TEXT NOT NULL,
    local_date        DATE NOT NULL,
    deleted_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- How much of it Garmin holds. 0 when it never got there.
    garmin_ml         DOUBLE PRECISION NOT NULL DEFAULT 0,
    -- Garmin's total just before it was taken out, as for fluid_intake.
    garmin_before_ml  DOUBLE PRECISION,
    garmin_removed_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, session_id)
);
