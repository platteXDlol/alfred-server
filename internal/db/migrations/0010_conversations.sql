-- T15b: conversations per device (a new one after session_idle_minutes of silence), kept 90 days.
ALTER TABLE settings ADD COLUMN session_idle_minutes INTEGER NOT NULL DEFAULT 15 CHECK (session_idle_minutes BETWEEN 1 AND 120);
-- Context size of an LLM in tokens; NULL = detect it from the provider.
ALTER TABLE model_choice ADD COLUMN context_tokens INTEGER CHECK (context_tokens IS NULL OR
    (context_tokens BETWEEN 512 AND 2000000 AND role IN ('fastModel', 'fullModel')));

CREATE TABLE conversation (
    id         TEXT PRIMARY KEY,
    device_id  TEXT NOT NULL, -- plain text like turn.device_id: history outlives a deleted device
    started_at TEXT NOT NULL, -- UTC, fixed-width RFC 3339, so text order = time order
    last_at    TEXT NOT NULL
) STRICT;

CREATE INDEX conversation_device_last ON conversation (device_id, last_at);

CREATE TABLE exchange (
    conversation_id TEXT NOT NULL REFERENCES conversation (id) ON DELETE CASCADE,
    at              TEXT NOT NULL,
    path            TEXT NOT NULL,
    user_text       TEXT NOT NULL,
    answer          TEXT NOT NULL,
    sources         TEXT -- JSON array of {title, url}; NULL = none
) STRICT;

CREATE INDEX exchange_conversation_at ON exchange (conversation_id, at);
