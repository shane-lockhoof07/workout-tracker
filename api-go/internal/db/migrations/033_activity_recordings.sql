-- An activity from moment to moment as Garmin recorded it, read when its laps
-- do not show the planned repeats (internal/recording.go).
CREATE TABLE IF NOT EXISTS activity_recordings (
    user_id     INT NOT NULL,
    activity_id INT NOT NULL,
    recording   JSONB NOT NULL,
    read_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, activity_id),
    FOREIGN KEY (user_id, activity_id) REFERENCES activities (user_id, id) ON DELETE CASCADE
);
