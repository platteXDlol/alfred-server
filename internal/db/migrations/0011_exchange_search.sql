-- T15c: full-text search over past exchanges (session_search tool). External content
-- table: the text lives in exchange once; triggers keep the index in step, also when
-- the 90-day prune or DELETE /sessions removes exchanges (cascades fire triggers).
CREATE VIRTUAL TABLE exchange_search USING fts5(user_text, answer, content = 'exchange', content_rowid = 'rowid');

CREATE TRIGGER exchange_search_insert AFTER INSERT ON exchange BEGIN
    INSERT INTO exchange_search (rowid, user_text, answer) VALUES (new.rowid, new.user_text, new.answer);
END;

CREATE TRIGGER exchange_search_delete AFTER DELETE ON exchange BEGIN
    INSERT INTO exchange_search (exchange_search, rowid, user_text, answer) VALUES ('delete', old.rowid, old.user_text, old.answer);
END;

-- Index the exchanges stored before this migration.
INSERT INTO exchange_search (exchange_search) VALUES ('rebuild');
