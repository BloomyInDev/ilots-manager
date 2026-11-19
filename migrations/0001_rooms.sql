CREATE TABLE rooms (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    -- In clear: MultiServer takes both as arguments. Empty password means none.
    password        TEXT NOT NULL DEFAULT '',
    server_password TEXT NOT NULL,
    port            INTEGER NOT NULL UNIQUE,
    seed_name       TEXT NOT NULL,
    ap_version      TEXT NOT NULL,
    created_at      INTEGER NOT NULL
) STRICT;

CREATE TABLE slots (
    room_id TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    slot    INTEGER NOT NULL,
    name    TEXT NOT NULL,
    game    TEXT NOT NULL,
    type    TEXT NOT NULL,
    PRIMARY KEY (room_id, slot)
) STRICT;
