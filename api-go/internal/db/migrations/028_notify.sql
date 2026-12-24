-- Where to tell each athlete their weekly report is ready (internal/notify.go).
-- The ntfy topic's name is the secret, so it is sealed like the AI keys. link is
-- where the notification opens, and reported_week the last week it was sent.
CREATE TABLE IF NOT EXISTS notify_topics (
    user_id       INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    sealed        TEXT NOT NULL,
    link          TEXT NOT NULL DEFAULT '',
    reported_week TEXT NOT NULL DEFAULT ''
);
