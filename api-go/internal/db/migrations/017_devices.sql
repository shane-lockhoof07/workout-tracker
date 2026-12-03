-- Devices that post to the intake port (the smart coaster). Each has its own
-- token, shown once when created; only its SHA-256 is stored. A device logs
-- for its owner only: the owner is the row's user, never the payload.
CREATE TABLE devices (
    id           SERIAL PRIMARY KEY,
    user_id      INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    token_hash   TEXT NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ
);
CREATE INDEX devices_user ON devices (user_id);
