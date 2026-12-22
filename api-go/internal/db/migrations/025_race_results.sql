-- Race results (internal/races.go): the times an athlete has raced, by event.
-- PRs are worked out from these when read, so nothing here marks one.
CREATE TABLE IF NOT EXISTS race_results (
    user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id      INT NOT NULL,
    event   TEXT NOT NULL,
    date    TEXT NOT NULL,
    time_s  INT NOT NULL CHECK (time_s > 0),
    name    TEXT NOT NULL DEFAULT '',
    notes   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS race_results_user_event ON race_results (user_id, event, time_s);
