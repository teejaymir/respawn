-- Notifications about the seat selection (package internal/notifications, issue #65), e-mail
-- only and topic "events":
--   - event_seat_selection_opened: the seat selection of an event has opened – to every paid
--     participant without a seat;
--   - event_seat_changed: the orga assigned, moved or released the recipient's seat.

-- ---------- New kinds of the queue ----------

-- The list of kinds is a CHECK (0017_notifications); a new kind replaces it with the longer list.
ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_kind_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_kind_check CHECK (kind IN (
    -- tournaments
    'tournament_started', 'next_match', 'channel_tournament_started',
    -- support tickets
    'channel_ticket_created', 'channel_ticket_user_reply',
    'ticket_assigned', 'ticket_user_reply', 'ticket_staff_reply', 'support_team_ticket_created',
    -- events
    'event_registered', 'event_payment_completed', 'event_payment_refunded',
    -- seats
    'event_seat_selection_opened', 'event_seat_changed'));

-- ---------- Announced seat selections ----------

-- Which opening of a seat selection is announced already – like the tournament starts in
-- notification_tournament_announcements: the INSERT … ON CONFLICT DO NOTHING decides which run
-- queues the mails, the baseline records the windows that are open when a channel is switched on.
-- Keyed by event and opening time: when the orga moves "Platzwahl ab", the new opening is
-- announced again.
CREATE TABLE notification_seat_selection_announcements (
    event_id     BIGINT      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    opens_at     TIMESTAMPTZ NOT NULL,
    announced_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, opens_at)
);

-- Windows that opened before this migration count as announced: the first run after the update
-- must not mail every event whose seat selection is running already. Openings still to come are
-- announced when they happen.
INSERT INTO notification_seat_selection_announcements (event_id, opens_at)
SELECT id, seat_reservation_opens_at FROM events
WHERE seat_reservation_opens_at IS NOT NULL AND seat_reservation_opens_at <= now();
