-- Every model call, with what it cost.
--
-- Cost was only ever recorded on the artefact a call produced — a plan row, a
-- block — so routes that produce neither were invisible. The onboarding chat
-- is the worst case: Opus 5 with a 32,000-token budget, multi-turn, several
-- dollars for one setup conversation, and not a single row to show for it.
-- The result was a bill several times larger than anything the app could
-- account for.
--
-- One row per call, written wherever the call is made, so the total is
-- complete by construction rather than by remembering to add each new route.
CREATE TABLE IF NOT EXISTS model_usage (
    id            BIGSERIAL PRIMARY KEY,
    user_id       INT NOT NULL,
    -- Which logical operation: week, block, onboard, assessment, chat, …
    route         TEXT NOT NULL,
    provider      TEXT,
    model         TEXT,
    input_tokens  INT NOT NULL DEFAULT 0,
    output_tokens INT NOT NULL DEFAULT 0,
    cost_usd      DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_ms    INT NOT NULL DEFAULT 0,
    -- Stubbed calls cost nothing but are worth counting: a sudden run of them
    -- means the planner is failing, which is how a billing outage presented
    -- as "why is it writing 'ruck 34 min'".
    stubbed       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS model_usage_user_time
    ON model_usage (user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS model_usage_route
    ON model_usage (route, created_at DESC);
