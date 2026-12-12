-- The coach's workout library: reference sessions written in the admin page
-- and offered to the week planner as examples (internal/library.go).
--
-- Household-wide rather than per athlete: it is the coach's standard, and
-- selection per athlete happens when a week is planned. The entry is JSONB
-- because its shape (phases, tags) is edited as a whole and validated in Go;
-- sport and active are columns so they can be filtered without unpacking it.
CREATE TABLE IF NOT EXISTS workout_library (
    id         SERIAL PRIMARY KEY,
    sport      TEXT NOT NULL,
    active     BOOLEAN NOT NULL DEFAULT TRUE,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
