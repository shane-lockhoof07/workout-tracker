-- Ollama as a provider kind: a local model through Ollama's native API,
-- directly or through model-hub's GPU queue (MODELHUB_URL).
ALTER TABLE ai_providers DROP CONSTRAINT IF EXISTS ai_providers_kind_check;
ALTER TABLE ai_providers ADD CONSTRAINT ai_providers_kind_check
    CHECK (kind IN ('anthropic', 'google', 'openai_compatible', 'ollama'));
