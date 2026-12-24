-- An activity's laps as Garmin recorded them, read the first time someone
-- opens it (internal/laps.go). Apart from the activity because every page
-- loads all activities, and almost none needs laps.
CREATE TABLE IF NOT EXISTS activity_laps (
    user_id     INT NOT NULL,
    activity_id INT NOT NULL,
    laps        JSONB NOT NULL,
    read_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, activity_id),
    FOREIGN KEY (user_id, activity_id) REFERENCES activities (user_id, id) ON DELETE CASCADE
);
