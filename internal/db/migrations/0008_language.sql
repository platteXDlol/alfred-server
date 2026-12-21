-- T16: answer language as an ISO 639-1 code; NULL = the language the user speaks.
ALTER TABLE settings ADD COLUMN language TEXT CHECK (language IS NULL OR (length(language) = 2 AND language GLOB '[a-z][a-z]'));
