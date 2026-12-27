-- Notifications about changes to a team: the team was dissolved, a member was removed, a new
-- captain was assigned. Existing rows stay valid: they have no team name.

-- ---------- Queue of the notification core ----------

ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_kind_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_kind_check CHECK (kind IN (
    -- tournaments
    'tournament_started', 'next_match', 'channel_tournament_started',
    'tournament_team_dissolved', 'tournament_member_removed', 'tournament_captain_assigned',
    -- support tickets
    'channel_ticket_created', 'channel_ticket_user_reply',
    'ticket_assigned', 'ticket_user_reply', 'ticket_staff_reply', 'support_team_ticket_created',
    -- events
    'event_registered', 'event_payment_completed', 'event_payment_refunded',
    -- seats
    'event_seat_selection_opened', 'event_seat_changed',
    -- circular mails
    'circular_mail'));

-- A dissolved team no longer exists: team_id has ON DELETE CASCADE and would delete the
-- message together with the team, so the row carries the team name itself instead.
ALTER TABLE notification_messages ADD COLUMN team_name TEXT
    CONSTRAINT notification_messages_team_name_length_check CHECK (char_length(team_name) <= 40);

ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_dissolved_team_check
    CHECK ((kind = 'tournament_team_dissolved') = (team_name IS NOT NULL)
        AND (kind <> 'tournament_team_dissolved' OR team_id IS NULL));
