-- Device token (T6): SHA-256 hex of the token handed out once at pairing; the token itself is never stored.
-- Nullable only because ALTER TABLE cannot add a NOT NULL column without a default; pairing always sets it.
ALTER TABLE device ADD COLUMN token_hash TEXT;
CREATE UNIQUE INDEX device_token_hash ON device (token_hash);
