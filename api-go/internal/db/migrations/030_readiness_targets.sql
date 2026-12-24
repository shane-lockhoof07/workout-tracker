-- The weights a strength event is for (internal/goal_lifts.go).
ALTER TABLE events ADD COLUMN IF NOT EXISTS goal_lifts JSONB;

-- The model's last review of each event's predictions, and the numbers it
-- judged (internal/prediction.go). Kept in memory before, so every restart
-- dropped them until the next weekly run.
CREATE TABLE IF NOT EXISTS prediction_reviews (
    user_id     INT NOT NULL,
    event_id    INT NOT NULL,
    review      JSONB NOT NULL,
    inputs      JSONB NOT NULL,
    reviewed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, event_id),
    FOREIGN KEY (user_id, event_id) REFERENCES events (user_id, id) ON DELETE CASCADE
);
