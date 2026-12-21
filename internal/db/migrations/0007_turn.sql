-- Voice turns with route and timings (T17). Pruned on insert: at most 1000, none older than 30 days.
-- device_id is plain text: browser devices only have a temporary ID, and history outlives a deleted device.
CREATE TABLE turn (
    id             TEXT PRIMARY KEY,
    device_id      TEXT NOT NULL,
    started_at     TEXT NOT NULL, -- UTC, fixed-width RFC 3339, so text order = time order
    path           TEXT NOT NULL CHECK (path IN ('home-assistant-intent', 'fast-model', 'full-model')),
    transcript     TEXT NOT NULL,
    -- Milliseconds from end of speech; NULL = stage not reached.
    speech_to_text INTEGER,
    first_token    INTEGER,
    first_audio    INTEGER,
    total          INTEGER
) STRICT;

CREATE INDEX turn_started_at ON turn (started_at);
