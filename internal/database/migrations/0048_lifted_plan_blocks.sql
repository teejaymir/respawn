-- Seats that the seating plan blocks, lifted for a single event (issue #173).
--
-- The seating plan editor can mark seats as blocked ("blocked" and "blockNote" in the JSON of
-- seating_plans.cells – no migration needed there, the keys are simply absent in old plans). A
-- block of the plan applies to every running or upcoming event that uses the plan, without any
-- row in event_seats. This table holds the exceptions: when the orga occupies or unblocks such a
-- seat in the seat assignment of one event, the block is lifted for that event only – the plan
-- and all other events keep the block.
--
-- A row exists only while the block is lifted. "Alle Plätze freigeben" deletes the rows of the
-- event, and changing the seating plan of the event deletes the rows of the old plan first
-- (events.Update), so a lifted block never outlives the plan it was lifted in.
--
-- The seat is named by group and number like in event_seats (0024_event_seats): the cells of a
-- plan have no ID of their own.
CREATE TABLE event_lifted_plan_blocks (
    event_id        BIGINT      NOT NULL,
    seating_plan_id BIGINT      NOT NULL,
    seat_group      TEXT        NOT NULL CHECK (char_length(seat_group) BETWEEN 1 AND 5),
    seat_number     INTEGER     NOT NULL CHECK (seat_number BETWEEN 1 AND 999),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, seat_group, seat_number),
    -- Like event_seats_event_plan_fkey: the row names the plan of the event, and the plan of the
    -- event cannot change while it exists (NO ACTION). Deleting the event deletes the rows.
    CONSTRAINT event_lifted_plan_blocks_event_plan_fkey FOREIGN KEY (event_id, seating_plan_id)
        REFERENCES events (id, seating_plan_id) ON DELETE CASCADE
);
