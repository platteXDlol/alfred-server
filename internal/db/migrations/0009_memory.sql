-- T15a: long-term memory of the (single, v1) person; a missing row is an empty file.
-- memory_size sets the limits (small: USER.md 1375, MEMORY.md 2200 bytes; medium ×2, large ×4).
ALTER TABLE settings ADD COLUMN memory_size TEXT NOT NULL DEFAULT 'small' CHECK (memory_size IN ('small', 'medium', 'large'));

CREATE TABLE memory (
    file    TEXT PRIMARY KEY CHECK (file IN ('user', 'memory')),
    content TEXT NOT NULL
) STRICT;
