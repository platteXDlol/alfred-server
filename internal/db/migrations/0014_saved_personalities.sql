-- T26: saved personalities; the single custom text of T21 moves into the list as "Custom".
CREATE TABLE personality (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    text       TEXT NOT NULL,
    created_at TEXT NOT NULL
) STRICT;
-- shortcut: NOCASE folds only ASCII ("Ärger" and "ärger" count as two names); fine for one owner's list.
CREATE UNIQUE INDEX personality_name ON personality (name COLLATE NOCASE);

INSERT INTO personality (id, name, text, created_at)
    SELECT 'pers_' || lower(hex(randomblob(6))), 'Custom', trim(personality_text), strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
    FROM settings WHERE trim(personality_text) <> '';
-- SET NULL: deleting a personality clears the choice; the store also sets an active custom back to butler.
ALTER TABLE settings ADD COLUMN personality_id TEXT REFERENCES personality (id) ON DELETE SET NULL;
UPDATE settings SET personality_id = (SELECT id FROM personality);
UPDATE settings SET personality_preset = 'butler' WHERE personality_preset = 'custom' AND personality_id IS NULL;
ALTER TABLE settings DROP COLUMN personality_text;
