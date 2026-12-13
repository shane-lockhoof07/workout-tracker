-- Every attempt at a model call: what was asked, what came back, and why it
-- failed when it did (internal/call_log.go). model_usage (006) is the
-- accounting and is kept for good; this is for troubleshooting and for
-- turning real use into test cases, and is deleted after 180 days unless
-- pinned.
--
-- It holds health and training detail. Prompts are stored as they were sent,
-- after names and contact details were taken out.

-- The system prompts, once each: they are long and change rarely. The hash is
-- what tells one version of a prompt from the next.
CREATE TABLE model_prompts (
    hash          TEXT PRIMARY KEY,
    system        TEXT NOT NULL,
    first_used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE model_calls (
    id            BIGSERIAL PRIMARY KEY,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    user_id       INT REFERENCES users(id) ON DELETE CASCADE,
    -- Shared by the calls one request or scheduled run made. For a request
    -- run as a job it is the job's id (ai_jobs.id).
    trace_id      TEXT NOT NULL DEFAULT '',
    route         TEXT NOT NULL,
    -- 1, then 2 and on for a retry or the backup provider. 0: the planner
    -- service reported no attempts.
    attempt       INT NOT NULL DEFAULT 0,
    -- skipped: no provider set up, or over the monthly limit.
    status        TEXT NOT NULL CHECK (status IN ('ok', 'failed', 'skipped')),
    error         TEXT NOT NULL DEFAULT '',
    provider      TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    effort        TEXT NOT NULL DEFAULT '',
    max_tokens    INT NOT NULL DEFAULT 0,
    prompt_hash   TEXT REFERENCES model_prompts(hash),
    prompt        TEXT NOT NULL DEFAULT '',
    schema        TEXT NOT NULL DEFAULT '',
    response      TEXT NOT NULL DEFAULT '',
    input_tokens  INT NOT NULL DEFAULT 0,
    output_tokens INT NOT NULL DEFAULT 0,
    latency_ms    INT NOT NULL DEFAULT 0,
    pinned        BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX model_calls_at ON model_calls (created_at);
CREATE INDEX model_calls_trace ON model_calls (trace_id);
CREATE INDEX model_calls_prompt ON model_calls (prompt_hash);
