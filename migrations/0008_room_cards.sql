-- The room page's cards as a manager arranged them. A room with no row has the default order, and a
-- card with none (a module turned on since) shows last.
CREATE TABLE room_cards (
    room_id  TEXT NOT NULL REFERENCES rooms (id) ON DELETE CASCADE,
    card     TEXT NOT NULL,
    position INTEGER NOT NULL,
    hidden   INTEGER NOT NULL,
    PRIMARY KEY (room_id, card)
) STRICT;
