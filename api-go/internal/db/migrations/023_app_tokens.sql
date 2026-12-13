-- Other apps the athlete lets read from this one (the morning newspaper).
-- Each has its own token, shown once when created; only its SHA-256 is
-- stored. Kept apart from devices on purpose: a device token can only log
-- drinks, and an app token can only read the feed (internal/feed.go).
CREATE TABLE app_tokens (
    id           SERIAL PRIMARY KEY,
    user_id      INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    token_hash   TEXT NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ
);
CREATE INDEX app_tokens_user ON app_tokens (user_id);
