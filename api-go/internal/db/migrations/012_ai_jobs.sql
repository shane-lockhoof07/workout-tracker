-- Durable runs of the slow, model-backed routes.
--
-- A week proposal or block design takes a minute or more. Served inline, the
-- answer was lost whenever the tab closed or the phone slept — though the
-- model call still ran and was still billed. Each run is recorded here, the
-- handler finishes on the server regardless, and the client fetches the
-- result by id, or by what it was for, whenever it comes back.
CREATE TABLE IF NOT EXISTS ai_jobs (
    id            TEXT PRIMARY KEY,
    user_id       INT NOT NULL,
    -- The route ("week", "block_preview", "assessment") and what it was for
    -- within it — a week start, an event — so a reopened dialog can find its
    -- own job without having kept the id.
    kind          TEXT NOT NULL,
    key           TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL,
    request       TEXT,
    http_status   INT NOT NULL DEFAULT 0,
    -- TEXT rather than JSONB: it is the handler's response verbatim, and
    -- nothing queries inside it.
    result        TEXT,
    error         TEXT NOT NULL DEFAULT '',
    acknowledged  BOOLEAN NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS ai_jobs_lookup
    ON ai_jobs (user_id, kind, key, created_at DESC);
CREATE INDEX IF NOT EXISTS ai_jobs_running
    ON ai_jobs (status) WHERE status = 'running';
