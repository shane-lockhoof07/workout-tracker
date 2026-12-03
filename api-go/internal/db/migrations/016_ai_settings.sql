-- AI settings, set in the admin page: providers (keys encrypted with the
-- master key from WT_MASTER_KEYS, which never lives in the database), which
-- provider and model answer each route, and monthly spend limits.
--
-- Spend itself is model_usage (migration 006).
CREATE TABLE ai_providers (
    id                 SERIAL PRIMARY KEY,
    name               TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 64),
    kind               TEXT NOT NULL CHECK (kind IN ('anthropic', 'google', 'openai_compatible')),
    base_url           TEXT,
    api_key_ciphertext TEXT,
    key_last4          TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One row per route that differs from the built-in defaults.
--   fallback: Anthropic's refusal fallback: NULL/'default', 'off', or a model.
--   backup_*: a second provider tried when the first fails.
CREATE TABLE ai_routes (
    route              TEXT PRIMARY KEY,
    provider_id        INT REFERENCES ai_providers(id) ON DELETE SET NULL,
    model              TEXT,
    effort             TEXT,
    fallback           TEXT,
    backup_provider_id INT REFERENCES ai_providers(id) ON DELETE SET NULL,
    backup_model       TEXT,
    backup_effort      TEXT,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE app_settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE ai_user_limits (
    user_id       INT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    monthly_cents INT NOT NULL CHECK (monthly_cents >= 0)
);

