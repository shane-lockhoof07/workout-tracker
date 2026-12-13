-- What a planned session was made of, so that working it out again gives the
-- same thing: "lower=goblet-squat;core=plank" (internal/menu.go).
ALTER TABLE planned_sessions ADD COLUMN IF NOT EXISTS recipe TEXT;
