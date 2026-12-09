-- A room's choice of entry points. A missing row means the entry point's `default`: rooms from
-- before this table, and entry points added to the config later, follow it until an owner chooses.
CREATE TABLE room_entrypoints (
    room_id    TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    entrypoint TEXT NOT NULL,
    enabled    INTEGER NOT NULL,
    PRIMARY KEY (room_id, entrypoint)
) STRICT;
