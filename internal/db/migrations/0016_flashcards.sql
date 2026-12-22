-- T24: flashcard decks and cards with their SM-2 state (quiz: T25).
CREATE TABLE deck (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL
) STRICT;
-- shortcut: NOCASE folds only ASCII ("Übung" and "übung" count as two decks); fine for one owner.
CREATE UNIQUE INDEX deck_name ON deck (name COLLATE NOCASE);

CREATE TABLE card (
    id            TEXT PRIMARY KEY,
    deck_id       TEXT NOT NULL REFERENCES deck (id) ON DELETE CASCADE,
    front         TEXT NOT NULL,
    back          TEXT NOT NULL,
    repetitions   INTEGER NOT NULL DEFAULT 0,  -- right answers in a row
    interval_days INTEGER NOT NULL DEFAULT 0,
    ease          REAL NOT NULL DEFAULT 2.5,   -- SM-2 ease factor
    due           TEXT,                        -- local date YYYY-MM-DD; NULL = new, never asked
    created_at    TEXT NOT NULL
) STRICT;
CREATE INDEX card_deck_due ON card (deck_id, due);
