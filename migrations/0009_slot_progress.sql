-- Unix milliseconds of when the server learned of it, null until then. They outlive the room's process.
ALTER TABLE slots ADD COLUMN goal_at INTEGER;
ALTER TABLE slots ADD COLUMN released_at INTEGER;

UPDATE slots SET
    goal_at = (SELECT MIN(ts) FROM events e WHERE e.room_id = slots.room_id AND e.type = 'Goal'
        AND json_extract(e.payload, '$.team') = 0 AND json_extract(e.payload, '$.slot') = slots.slot),
    released_at = (SELECT MIN(ts) FROM events e WHERE e.room_id = slots.room_id AND e.type = 'Release'
        AND json_extract(e.payload, '$.team') = 0 AND json_extract(e.payload, '$.slot') = slots.slot);
