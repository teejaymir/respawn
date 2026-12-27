-- Seat reservation for events (package internal/seats, issue #65): paid participants pick a
-- seat of the event's seating plan while the orga has opened the selection; the orga assigns,
-- moves and releases seats and blocks seats (e.g. for the orga tables) at any time.

-- ---------- Selection window ----------

-- seat_reservation_opens_at: from when paid participants may pick their seat themselves.
-- NULL = seat selection off (only the orga assigns seats) – so every existing event stays as it
-- was. seat_reservation_closes_at: after it the seats are fixed for participants; NULL = open
-- until the end of the event. A closing time only makes sense with an opening time.
ALTER TABLE events
    ADD COLUMN seat_reservation_opens_at  TIMESTAMPTZ,
    ADD COLUMN seat_reservation_closes_at TIMESTAMPTZ,
    ADD CONSTRAINT events_seat_reservation_window_check CHECK (
        seat_reservation_closes_at IS NULL
        OR (seat_reservation_opens_at IS NOT NULL AND seat_reservation_closes_at > seat_reservation_opens_at));

-- Target of the foreign key from event_seats: (event, seating plan). The id alone is unique
-- already; the pair exists so that a reservation can name the plan it was made in.
ALTER TABLE events ADD CONSTRAINT events_id_seating_plan_key UNIQUE (id, seating_plan_id);

-- ---------- Reserved and blocked seats ----------

-- One row per occupied seat of an event. A seat has no ID of its own (the cells of a seating
-- plan are one JSON value, see 0009_locations), so it is named by its group and number – the
-- seat label A-07. Seats without a group cannot be reserved.
--
-- user_id NULL = blocked by the orga (block_note says why, e.g. "Orga-Tisch"); otherwise the
-- participant sitting there.
--
-- The database guarantees the rules that matter under concurrent requests:
--   - one person or block per seat: the primary key;
--   - one seat per person: UNIQUE (event_id, user_id) – NULLs are distinct, so any number of
--     blocks;
--   - withdrawing or being removed frees the seat: the foreign key to the registration cascades
--     (like team_presence in 0011_team_planning);
--   - the seating plan of the event cannot change while seats are reserved or blocked: the
--     foreign key to events (id, seating_plan_id) refuses the update (NO ACTION). Changing the
--     plan locks the event row FOR UPDATE (a key column changes), which also waits for a
--     reservation that is being saved – there is no gap between checking and writing.
-- The seat itself (does A-07 exist in the plan?) is checked by the store in the same
-- transaction that inserts the row; the seating plan editor in turn refuses to remove a seat
-- that an event which has not ended yet still uses.
CREATE TABLE event_seats (
    event_id        BIGINT      NOT NULL,
    seating_plan_id BIGINT      NOT NULL,
    seat_group      TEXT        NOT NULL CHECK (char_length(seat_group) BETWEEN 1 AND 5),
    seat_number     INTEGER     NOT NULL CHECK (seat_number BETWEEN 1 AND 999),
    user_id         BIGINT,
    block_note      TEXT        NOT NULL DEFAULT '' CHECK (char_length(block_note) <= 100),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, seat_group, seat_number),
    CONSTRAINT event_seats_user_key UNIQUE (event_id, user_id),
    -- a block carries no person, a reservation no note
    CHECK (user_id IS NULL OR block_note = ''),
    CONSTRAINT event_seats_attendee_fkey FOREIGN KEY (event_id, user_id)
        REFERENCES event_attendees (event_id, user_id) ON DELETE CASCADE,
    CONSTRAINT event_seats_event_plan_fkey FOREIGN KEY (event_id, seating_plan_id)
        REFERENCES events (id, seating_plan_id) ON DELETE CASCADE
);

-- "Which seats of this plan do running and upcoming events use?" (seating plan editor)
CREATE INDEX event_seats_seating_plan_idx ON event_seats (seating_plan_id);

-- Orga: assign, move, release and block seats
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'seats.manage' FROM roles WHERE name = 'Orga';
