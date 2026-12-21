-- T19: uploaded custom voices. The recording is <data dir>/voices/<id>.pcm (24 kHz mono 16-bit).
CREATE TABLE voice (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    reference_text TEXT NOT NULL,
    duration_ms    INTEGER NOT NULL,
    created_at     TEXT NOT NULL
) STRICT;

-- SET NULL: deleting a voice falls back to the provider's default voice (contract).
ALTER TABLE model_choice ADD COLUMN custom_voice_id TEXT REFERENCES voice (id) ON DELETE SET NULL
    CHECK (custom_voice_id IS NULL OR (role = 'textToSpeech' AND voice IS NULL));
