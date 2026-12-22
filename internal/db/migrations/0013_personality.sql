-- T21: personality preset; butler is the T16 prompt, so existing installations sound as before.
ALTER TABLE settings ADD COLUMN personality_preset TEXT NOT NULL DEFAULT 'butler'
    CHECK (personality_preset IN ('butler', 'friendly', 'brief', 'custom'));
ALTER TABLE settings ADD COLUMN personality_text TEXT NOT NULL DEFAULT '';
