-- Optional reason the orga gives when it assigns or moves a seat (issue #172). The person reads it
-- in the mail and the push message "Platz geändert"; it is not stored at the seat and shown to
-- nobody else, so it lives only in the queued message and disappears with it.

-- Existing rows have no reason (NULL). The limit counts characters, like the Go limit
-- seats.MaxSeatChangeReasonLength and the note of a blocked seat (event_seats.block_note).
ALTER TABLE notification_messages ADD COLUMN seat_change_reason TEXT
    CONSTRAINT notification_messages_seat_change_reason_length_check
        CHECK (char_length(seat_change_reason) BETWEEN 1 AND 100);

-- Only a seat message can carry one.
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_seat_change_reason_kind_check
    CHECK (seat_change_reason IS NULL OR kind = 'event_seat_changed');
