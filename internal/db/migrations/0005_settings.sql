-- Assistant settings (T10): one row, plus one model choice per job.
CREATE TABLE settings (
    id                 INTEGER PRIMARY KEY CHECK (id = 1),
    assistant_name     TEXT NOT NULL DEFAULT 'Alfred',
    form_of_address    TEXT NOT NULL DEFAULT '',
    ha_url             TEXT,
    -- Secrets sealed with secret.key (internal/secretbox); NULL = none.
    ha_token_enc       TEXT,
    search_kind        TEXT CHECK (search_kind IN ('searxng', 'brave', 'tavily')),
    search_url         TEXT,
    search_api_key_enc TEXT,
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
) STRICT;

INSERT INTO settings (id) VALUES (1);

-- No row = job not set. RESTRICT: a provider in use cannot be deleted.
CREATE TABLE model_choice (
    role        TEXT PRIMARY KEY CHECK (role IN ('speechToText', 'textToSpeech', 'fastModel', 'fullModel')),
    provider_id TEXT NOT NULL REFERENCES provider (id) ON DELETE RESTRICT,
    model       TEXT NOT NULL,
    voice       TEXT CHECK (voice IS NULL OR role = 'textToSpeech')
) STRICT;

CREATE INDEX model_choice_provider_id ON model_choice (provider_id);
