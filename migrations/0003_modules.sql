-- A row means the module is enabled for that room.
CREATE TABLE room_modules (
    room_id TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    module  TEXT NOT NULL,
    PRIMARY KEY (room_id, module)
) STRICT;

CREATE TABLE module_kv (
    module  TEXT NOT NULL,
    room_id TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    key     TEXT NOT NULL,
    value   BLOB NOT NULL,
    PRIMARY KEY (module, room_id, key)
) STRICT;
