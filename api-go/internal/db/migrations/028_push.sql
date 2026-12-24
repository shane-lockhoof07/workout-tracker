-- Browsers that agreed to notifications (internal/push.go). An endpoint is one
-- browser, so it belongs to one user: whoever turned them on there last.
-- reported_week is the last week whose report it was sent.
CREATE TABLE IF NOT EXISTS push_subscriptions (
    user_id       INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint      TEXT NOT NULL UNIQUE,
    reported_week TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, endpoint)
);

-- What this server signs notifications with. A new one would silence them all.
CREATE TABLE IF NOT EXISTS push_key (
    only_row    BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (only_row),
    private_key TEXT NOT NULL
);
