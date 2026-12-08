-- ilots: foreign_keys=off
-- Rooms lose their fixed port: MultiServer now takes a free private one at each start, and
-- players reach it through the entry points. SQLite cannot drop a UNIQUE column, hence the rebuild.
CREATE TABLE rooms_new (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    password        TEXT NOT NULL DEFAULT '',
    server_password TEXT NOT NULL,
    seed_name       TEXT NOT NULL,
    ap_version      TEXT NOT NULL,
    owner_id        INTEGER REFERENCES users (id),
    created_at      INTEGER NOT NULL
) STRICT;

INSERT INTO rooms_new (id, name, password, server_password, seed_name, ap_version, owner_id, created_at)
    SELECT id, name, password, server_password, seed_name, ap_version, owner_id, created_at FROM rooms;

DROP TABLE rooms;
ALTER TABLE rooms_new RENAME TO rooms;
CREATE INDEX rooms_owner ON rooms (owner_id);

-- A pool address held by a room. An inactive row is a free address that remembers its last room,
-- so the room gets it back on its next wake unless another room needed it meanwhile.
CREATE TABLE leases (
    entrypoint TEXT NOT NULL,
    -- The port (port pool) or the IP (IP pool).
    slot       TEXT NOT NULL,
    room_id    TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    active     INTEGER NOT NULL,
    last_used  INTEGER NOT NULL,
    PRIMARY KEY (entrypoint, slot)
) STRICT;

CREATE INDEX leases_room ON leases (room_id);
