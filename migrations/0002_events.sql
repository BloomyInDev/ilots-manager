CREATE TABLE events (
    id      INTEGER PRIMARY KEY,
    room_id TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    -- Unix milliseconds.
    ts      INTEGER NOT NULL,
    type    TEXT NOT NULL,
    -- The packet as the room sent it.
    payload TEXT NOT NULL
) STRICT;

CREATE INDEX events_room ON events (room_id, id);
