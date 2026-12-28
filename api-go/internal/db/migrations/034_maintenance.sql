-- Looking after equipment (internal/maintenance.go). How much each piece has
-- been used is never stored: it is added up from the activities since the job
-- was last done, so a late sync or an edited ride cannot leave it wrong.
CREATE TABLE IF NOT EXISTS maintenance_items (
    user_id     INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id          INT NOT NULL,
    name        TEXT NOT NULL,
    notes       TEXT NOT NULL DEFAULT '',
    -- every is in metres, sessions, seconds or days, by measure.
    measure     TEXT NOT NULL CHECK (measure IN ('distance', 'sessions', 'time', 'days')),
    every       DOUBLE PRECISION NOT NULL,
    -- What counts: a piece of Garmin gear, or else a sport, or '' for all.
    sport       TEXT NOT NULL DEFAULT '',
    gear_id     TEXT NOT NULL DEFAULT '',
    indoor      BOOLEAN NOT NULL DEFAULT TRUE,
    -- Where counting starts for a job not yet marked as done.
    since       TIMESTAMPTZ NOT NULL,
    -- When the phone was told it is due; NULL once it no longer is.
    notified_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS maintenance_done (
    user_id INT NOT NULL,
    id      INT NOT NULL,
    item_id INT NOT NULL,
    done_at TIMESTAMPTZ NOT NULL,
    used    DOUBLE PRECISION NOT NULL, -- since the time before, as every is
    PRIMARY KEY (user_id, id),
    FOREIGN KEY (user_id, item_id) REFERENCES maintenance_items (user_id, id) ON DELETE CASCADE
);

-- Gear as Garmin Connect has it, and the activities it was used on. Garmin's
-- activity ids rather than ours, as gear can arrive before its activity.
CREATE TABLE IF NOT EXISTS gear (
    user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id      TEXT NOT NULL,
    name    TEXT NOT NULL,
    kind    TEXT NOT NULL DEFAULT '',
    retired BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS gear_activities (
    user_id            INT NOT NULL,
    gear_id            TEXT NOT NULL,
    garmin_activity_id BIGINT NOT NULL,
    PRIMARY KEY (user_id, gear_id, garmin_activity_id),
    FOREIGN KEY (user_id, gear_id) REFERENCES gear (user_id, id) ON DELETE CASCADE
);
