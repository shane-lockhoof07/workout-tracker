-- An athlete's indoor trainer (internal/bike_power.go), from which a ride's
-- power is worked out when nothing measured it.
CREATE TABLE IF NOT EXISTS bike_setups (
    user_id    INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- What the athlete said about one ride: another resistance level than usual, or
-- the watts themselves. Apart from the activity, which a sync writes over.
CREATE TABLE IF NOT EXISTS ride_power (
    user_id     INT NOT NULL,
    activity_id INT NOT NULL,
    level       INT NOT NULL DEFAULT 0,
    watts       INT NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, activity_id),
    FOREIGN KEY (user_id, activity_id) REFERENCES activities (user_id, id) ON DELETE CASCADE
);
