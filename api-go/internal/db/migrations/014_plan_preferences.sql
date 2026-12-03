-- Standing planning preferences, per athlete: session-count bounds per
-- discipline ("at most one swim a week") and free-text instructions.
--
-- Typed into the week dialog, a preference shaped one week and was then
-- forgotten — the next week brought three swims back, and the weekly
-- assessment kept recommending two. Stored here, they go with every brief.
CREATE TABLE IF NOT EXISTS plan_preferences (
    user_id    INT PRIMARY KEY,
    data       JSONB NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
