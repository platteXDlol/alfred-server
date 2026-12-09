-- AI provider connections (LLM, STT, TTS endpoints).
CREATE TABLE provider (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('openai-compatible', 'anthropic-compatible')),
    base_url    TEXT NOT NULL,
    -- API key encrypted with secret.key (internal/secretbox); NULL = no key.
    api_key_enc TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
) STRICT;
