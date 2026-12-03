-- Initial schema.
--
-- Shape: typed columns for anything that gets filtered, sorted or joined on;
-- JSONB for the deeply nested parts of a record that are always read and
-- written as a whole (vectors, strength blocks, per-test input maps).
-- Splitting those into tables would buy referential integrity over data that
-- is never queried piecewise, at the cost of a dozen join tables.
--
-- Every table is keyed (user_id, id). Both users' data lives in one database
-- and every read in the application is already scoped to a user, so the
-- composite key makes that scoping structural rather than a convention that
-- one forgotten WHERE clause can break.
--
-- Dates that the domain treats as calendar days (a session's date, a metric's
-- day) are stored as TEXT in YYYY-MM-DD, matching the Go structs. They are
-- compared lexically, which is correct for that format, and it avoids a
-- timezone round-trip turning "the 5th" into "the 4th at 23:00". Actual
-- instants (an activity's start) are TIMESTAMPTZ.

CREATE TABLE IF NOT EXISTS users (
    id                   INT PRIMARY KEY,
    username             TEXT NOT NULL UNIQUE,
    name                 TEXT NOT NULL,
    email                TEXT,
    role                 TEXT,
    timezone             TEXT,
    home_altitude_m      INT  NOT NULL DEFAULT 0,
    shift_worker         BOOLEAN NOT NULL DEFAULT FALSE,
    work_start           TEXT,
    work_end             TEXT,
    units                TEXT NOT NULL DEFAULT 'imperial',
    experience           TEXT,
    typical_weekly_hours DOUBLE PRECISION
);

CREATE TABLE IF NOT EXISTS activities (
    user_id            INT NOT NULL,
    id                 INT NOT NULL,
    sport              TEXT NOT NULL,
    sub_sport          TEXT,
    start_time         TIMESTAMPTZ NOT NULL,
    duration_s         INT NOT NULL DEFAULT 0,
    distance_m         DOUBLE PRECISION,
    elevation_gain_m   DOUBLE PRECISION,
    avg_hr             INT,
    avg_power          INT,
    name               TEXT,
    intensity          TEXT,
    pack_weight_kg     DOUBLE PRECISION,
    -- Nested and always read whole.
    vectors            JSONB NOT NULL DEFAULT '{}'::jsonb,
    contrib            JSONB NOT NULL DEFAULT '{}'::jsonb,
    strength_sets      JSONB,
    -- Link back to the plan. Nullable: most activities are unplanned.
    planned_session_id INT,
    link_confidence    DOUBLE PRECISION,
    link_source        TEXT,
    PRIMARY KEY (user_id, id)
);
-- The dominant read is "this user's activities, newest first" and the load
-- model walks a date window, so order the index that way.
CREATE INDEX IF NOT EXISTS activities_user_start ON activities (user_id, start_time DESC);
CREATE INDEX IF NOT EXISTS activities_user_session ON activities (user_id, planned_session_id)
    WHERE planned_session_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS daily_metrics (
    user_id            INT NOT NULL,
    date               TEXT NOT NULL,
    hrv_ms             INT,
    resting_hr         INT,
    sleep_h            DOUBLE PRECISION,
    sleep_score        INT,
    body_battery_high  INT,
    stress_avg         INT,
    PRIMARY KEY (user_id, date)
);

CREATE TABLE IF NOT EXISTS plans (
    user_id      INT NOT NULL,
    id           INT NOT NULL,
    week_start   TEXT NOT NULL,
    generated_at TEXT,
    tier         INT NOT NULL DEFAULT 0,
    model        TEXT,
    summary      TEXT,
    cost_usd     DOUBLE PRECISION NOT NULL DEFAULT 0,
    status       TEXT,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS plans_user_week ON plans (user_id, week_start DESC);

CREATE TABLE IF NOT EXISTS planned_sessions (
    user_id             INT NOT NULL,
    id                  INT NOT NULL,
    plan_id             INT,
    date                TEXT NOT NULL,
    start_time          TEXT,
    sport               TEXT NOT NULL,
    duration_min        INT NOT NULL DEFAULT 0,
    intensity           TEXT,
    title               TEXT,
    description         TEXT,
    rationale           TEXT,
    vectors             JSONB NOT NULL DEFAULT '{}'::jsonb,
    key                 BOOLEAN NOT NULL DEFAULT FALSE,
    status              TEXT NOT NULL DEFAULT 'planned',
    venue               TEXT,
    -- Supersets: structural grouping, read and written as a unit.
    blocks              JSONB,
    planned_strength    JSONB,
    shared_with_user_id INT,
    linked_activity_id  INT,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS sessions_user_date ON planned_sessions (user_id, date);

CREATE TABLE IF NOT EXISTS shifts (
    user_id    INT NOT NULL,
    date       TEXT NOT NULL,
    id         INT NOT NULL DEFAULT 0,
    shift_type TEXT NOT NULL,
    start_time TEXT,
    end_time   TEXT,
    source     TEXT,
    locked     BOOLEAN NOT NULL DEFAULT FALSE,
    -- One shift per day per user: the store is a map keyed by date, and this
    -- makes the upsert on SetShift a plain ON CONFLICT.
    PRIMARY KEY (user_id, date)
);

CREATE TABLE IF NOT EXISTS calendar_blocks (
    user_id    INT NOT NULL,
    id         INT NOT NULL,
    date       TEXT NOT NULL,
    start_time TEXT,
    end_time   TEXT,
    busy       BOOLEAN NOT NULL DEFAULT TRUE,
    label      TEXT,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS blocks_user_date ON calendar_blocks (user_id, date);

CREATE TABLE IF NOT EXISTS events (
    user_id            INT NOT NULL,
    id                 INT NOT NULL,
    name               TEXT NOT NULL,
    kind               TEXT NOT NULL,
    date               TEXT NOT NULL,
    end_date           TEXT,
    priority           TEXT,
    location           TEXT,
    altitude_m         INT NOT NULL DEFAULT 0,
    arrive_days_before INT NOT NULL DEFAULT 0,
    notes              TEXT,
    -- Per-discipline legs of a multi-sport event.
    sub_events         JSONB,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS events_user_date ON events (user_id, date);

CREATE TABLE IF NOT EXISTS targets (
    user_id       INT NOT NULL,
    id            INT NOT NULL,
    event_id      INT NOT NULL,
    discipline    TEXT NOT NULL DEFAULT '',
    target_time_s INT NOT NULL DEFAULT 0,
    version       INT NOT NULL DEFAULT 1,
    active        BOOLEAN NOT NULL DEFAULT TRUE,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS targets_user_event ON targets (user_id, event_id);

CREATE TABLE IF NOT EXISTS goals (
    user_id       INT NOT NULL,
    id            INT NOT NULL,
    name          TEXT NOT NULL,
    kind          TEXT,
    discipline    TEXT,
    target_date   TEXT,
    event_id      INT,
    description   TEXT,
    metric        TEXT,
    target_value  DOUBLE PRECISION,
    current_value DOUBLE PRECISION,
    unit          TEXT,
    priority      TEXT,
    active        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TEXT,
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS test_results (
    user_id    INT NOT NULL,
    id         INT NOT NULL,
    kind       TEXT NOT NULL,
    date       TEXT NOT NULL,
    -- Protocol-specific measurement maps; the key set differs per protocol,
    -- which is exactly what a column set cannot express.
    inputs     JSONB NOT NULL DEFAULT '{}'::jsonb,
    derived    JSONB NOT NULL DEFAULT '{}'::jsonb,
    display    JSONB NOT NULL DEFAULT '{}'::jsonb,
    notes      TEXT,
    conditions TEXT,
    applied    BOOLEAN NOT NULL DEFAULT FALSE,
    caveat     TEXT,
    PRIMARY KEY (user_id, id)
);
CREATE INDEX IF NOT EXISTS tests_user_kind_date ON test_results (user_id, kind, date DESC);

CREATE TABLE IF NOT EXISTS custom_protocols (
    user_id           INT NOT NULL,
    id                INT NOT NULL,
    name              TEXT NOT NULL,
    discipline        TEXT,
    measures          TEXT,
    unit              TEXT,
    higher_is_better  BOOLEAN NOT NULL DEFAULT TRUE,
    description       TEXT,
    steps             JSONB,
    retest_after_days INT NOT NULL DEFAULT 0,
    kind              TEXT NOT NULL,
    pinned            BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (user_id, id)
);

-- Which test kinds are starred onto the dashboard. A row per pin rather than
-- an array column, so adding and removing one is an insert or a delete.
CREATE TABLE IF NOT EXISTS pinned_tests (
    user_id INT NOT NULL,
    kind    TEXT NOT NULL,
    PRIMARY KEY (user_id, kind)
);

CREATE TABLE IF NOT EXISTS training_blocks (
    user_id INT NOT NULL,
    id      INT NOT NULL,
    -- BuildBlock output is a computed tree (weeks, each with its own targets)
    -- that is regenerated wholesale rather than edited in place.
    data    JSONB NOT NULL,
    PRIMARY KEY (user_id, id)
);

CREATE TABLE IF NOT EXISTS assessments (
    user_id      INT NOT NULL,
    event_id     INT NOT NULL,
    generated_at TEXT NOT NULL,
    data         JSONB NOT NULL,
    -- History matters here: the point of a weekly assessment is the trend of
    -- verdicts over time, so keep every run rather than upserting the latest.
    PRIMARY KEY (user_id, event_id, generated_at)
);

-- AthleteRefs: the reference performances the predictors key off. One row per
-- user, no id — it is a singleton per athlete, updated in place.
CREATE TABLE IF NOT EXISTS athlete_refs (
    user_id            INT PRIMARY KEY,
    run_ref_distance_m DOUBLE PRECISION NOT NULL DEFAULT 0,
    run_ref_time_s     DOUBLE PRECISION NOT NULL DEFAULT 0,
    run_exponent       DOUBLE PRECISION NOT NULL DEFAULT 0,
    ftp_watts          DOUBLE PRECISION NOT NULL DEFAULT 0,
    swim_css_per_100_s DOUBLE PRECISION NOT NULL DEFAULT 0,
    weight_kg          DOUBLE PRECISION NOT NULL DEFAULT 0
);

-- NextID() hands out ids across every entity from one sequence, matching the
-- in-memory store's single counter. A table rather than a Postgres SEQUENCE so
-- that allocation participates in the caller's transaction.
CREATE TABLE IF NOT EXISTS id_counter (
    only_row BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (only_row),
    next_id  INT NOT NULL
);
INSERT INTO id_counter (only_row, next_id) VALUES (TRUE, 1)
    ON CONFLICT DO NOTHING;
