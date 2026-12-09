-- Initial schema. Never edit a merged migration: add a new file instead.
-- Timestamps are UTC RFC 3339 text, e.g. 2026-12-09T19:40:00.000Z.

-- Exactly one person in v1 (created by the server on first start).
CREATE TABLE person (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
) STRICT;

CREATE TABLE room (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
) STRICT;

-- "online" is live connection state, not stored.
CREATE TABLE device (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('browser', 'desktop', 'phone', 'hologram', 'satellite')),
    room_id      TEXT REFERENCES room (id) ON DELETE SET NULL,
    last_seen_at TEXT,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
) STRICT;

CREATE INDEX device_room_id ON device (room_id);
