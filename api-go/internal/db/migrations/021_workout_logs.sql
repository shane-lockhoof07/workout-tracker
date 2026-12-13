-- Workouts logged on the phone (workouts.go): the sets as they are done, saved
-- while the workout is running. The id comes from the phone, so a save that is
-- retried over a bad connection lands on the same row. data names the activity
-- a finished one became.
CREATE TABLE IF NOT EXISTS workout_logs (
    user_id    INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id         TEXT NOT NULL CHECK (length(id) BETWEEN 8 AND 64),
    started_at TIMESTAMPTZ NOT NULL,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, id)
);
