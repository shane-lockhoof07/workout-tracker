-- Suggestions on the dashboard's goals that the athlete doesn't want
-- (internal/goal_plan.go). goal is the event's date, course and goal times when
-- they said so: once any of those changes, the suggestion is a new one.
CREATE TABLE IF NOT EXISTS dismissed_fixes (
    user_id  INT NOT NULL,
    event_id INT NOT NULL,
    fix      TEXT NOT NULL,
    goal     TEXT NOT NULL,
    PRIMARY KEY (user_id, event_id, fix),
    FOREIGN KEY (user_id, event_id) REFERENCES events (user_id, id) ON DELETE CASCADE
);
