-- Personal records (internal/prs.go). The default PRs (mile, 70.3, bench…) are
-- in the code; only what an athlete adds or hides is stored.

-- PRs an athlete made: what is measured, its parts (swim, T1, bike…), and the
-- test it shares results with, if any.
CREATE TABLE IF NOT EXISTS pr_trackers (
    user_id          INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id               INT NOT NULL,
    name             TEXT NOT NULL,
    sport            TEXT NOT NULL DEFAULT '',
    value_type       TEXT NOT NULL,
    unit             TEXT NOT NULL DEFAULT '',
    higher_is_better BOOLEAN NOT NULL,
    parts            JSONB NOT NULL DEFAULT '[]'::jsonb,
    link             JSONB,
    PRIMARY KEY (user_id, id)
);

-- A row per PR taken off the page. tracker is a default's key or "pr_<id>".
CREATE TABLE IF NOT EXISTS pr_hidden (
    user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    tracker TEXT NOT NULL,
    PRIMARY KEY (user_id, tracker)
);

-- value and parts are in base units (seconds, kg, metres) whatever unit the PR
-- is shown in, so changing the unit never touches a result. Which result is
-- the record is worked out when read, so nothing here marks one.
CREATE TABLE IF NOT EXISTS pr_results (
    user_id INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    id      INT NOT NULL,
    tracker TEXT NOT NULL,
    date    TEXT NOT NULL,
    value   DOUBLE PRECISION NOT NULL CHECK (value > 0),
    parts   JSONB NOT NULL DEFAULT '{}'::jsonb,
    name    TEXT NOT NULL DEFAULT '',
    notes   TEXT NOT NULL DEFAULT '',
    applied BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS pr_results_user_tracker ON pr_results (user_id, tracker);
