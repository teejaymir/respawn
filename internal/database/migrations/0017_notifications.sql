-- Notifications (package internal/notifications, the notification core): what each member
-- wants, the baseline, what was announced and the queue of messages for every channel
-- (Discord through internal/discord, e-mail through internal/mail).
--
-- Notifications are their own area with their own migration. It comes after 0016 because the
-- queue refers to support tickets. Before production this file is changed in place like every
-- other migration (no ALTER chains; the dev stack is reset with make dev-reset).

-- ---------- Preferences ----------

-- How a member wants to be notified, per topic and channel. No row = the default of the
-- cell (notifications.IsEnabledByDefault: Discord all on; e-mail support and events on,
-- tournaments and support_team off); a row stores the member's explicit choice.
-- Topics: tournaments (tournament start, next match), support (answers on own tickets; for the
-- orga assignments and answers of the author), support_team (new tickets to everyone with
-- support.manage, e-mail only), events (confirmation of the event registration, e-mail only).
CREATE TABLE notification_preferences (
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    topic      TEXT        NOT NULL CONSTRAINT notification_preferences_topic_check
        CHECK (topic IN ('tournaments', 'support', 'support_team', 'events')),
    channel    TEXT        NOT NULL CONSTRAINT notification_preferences_channel_check
        CHECK (channel IN ('discord', 'email')),
    is_enabled BOOLEAN     NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, topic, channel)
);

-- ---------- Settings of the core ----------

-- Exactly one row (id = 1): the baseline. Tournaments and matches that began before
-- enabled_at count as announced, so switching a channel or a kind of tournament message on
-- does not flood a running event. enabled_at moves whenever a channel or such a kind is
-- switched on (Admin → Discord, later Admin → E-Mail). baseline_applied_at is the enabled_at
-- value the core has already applied (recorded everything that ran then as announced); a
-- different value means the next run records a new baseline first. NULL = none yet.
CREATE TABLE notification_settings (
    id                  SMALLINT    PRIMARY KEY CHECK (id = 1),
    enabled_at          TIMESTAMPTZ,
    baseline_applied_at TIMESTAMPTZ
);
INSERT INTO notification_settings (id) VALUES (1);

-- ---------- Announcements ----------

-- Tournament starts that were announced (once for all channels). The key is the log entry
-- "started": after a reset and a new start there is a new entry, so the new start is
-- announced again.
CREATE TABLE notification_tournament_announcements (
    start_log_entry_id BIGINT      PRIMARY KEY REFERENCES tournament_log_entries (id) ON DELETE CASCADE,
    tournament_id      BIGINT      NOT NULL REFERENCES tournaments (id) ON DELETE CASCADE,
    announced_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Pairings of matches that were announced. A new pairing of the same match (swap,
-- corrected result) is a new key and is announced again.
CREATE TABLE notification_match_announcements (
    match_id     BIGINT      NOT NULL REFERENCES tournament_matches (id) ON DELETE CASCADE,
    team1_id     BIGINT      NOT NULL REFERENCES tournament_teams (id) ON DELETE CASCADE,
    team2_id     BIGINT      NOT NULL REFERENCES tournament_teams (id) ON DELETE CASCADE,
    announced_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (match_id, team1_id, team2_id)
);

-- ---------- Message queue ----------

-- Messages waiting to be delivered on their channel, plus the recently sent and dropped ones.
-- A row stores channel, kind and references, never a finished text: the deliverer builds the
-- text from the current state (team names, opponents, ticket) and drops it when that is
-- outdated. Every row is about exactly one subject: a tournament (tournament_id, optionally
-- match and the recipient's team), a ticket (ticket_id, optionally the post) or an event
-- (event_id). Deleting the subject deletes its rows.
CREATE TABLE notification_messages (
    id                BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    channel           TEXT        NOT NULL CONSTRAINT notification_messages_channel_check
        CHECK (channel IN ('discord', 'email')),
    kind              TEXT        NOT NULL CONSTRAINT notification_messages_kind_check CHECK (kind IN (
        -- tournaments
        'tournament_started', 'next_match', 'channel_tournament_started',
        -- support tickets
        'channel_ticket_created', 'channel_ticket_user_reply',
        'ticket_assigned', 'ticket_user_reply', 'ticket_staff_reply', 'support_team_ticket_created',
        -- events
        'event_registered', 'event_payment_completed', 'event_payment_refunded')),
    -- member who gets the message; NULL = post in a Discord channel
    recipient_user_id BIGINT      REFERENCES users (id) ON DELETE CASCADE,
    tournament_id     BIGINT      REFERENCES tournaments (id) ON DELETE CASCADE,
    match_id          BIGINT      REFERENCES tournament_matches (id) ON DELETE CASCADE, -- NULL: tournament start without a playable match
    team_id           BIGINT      REFERENCES tournament_teams (id) ON DELETE CASCADE,   -- team of the recipient; NULL for the channel
    ticket_id         BIGINT      REFERENCES support_tickets (id) ON DELETE CASCADE,
    ticket_post_id    BIGINT      REFERENCES support_ticket_posts (id) ON DELETE CASCADE, -- the post the message is about; NULL for an assignment
    event_id          BIGINT      REFERENCES events (id) ON DELETE CASCADE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at        TIMESTAMPTZ NOT NULL, -- not sent by then = dropped as 'expired'
    next_attempt_at   TIMESTAMPTZ NOT NULL DEFAULT now(), -- earliest moment of the next attempt (retry backoff)
    attempt_count     INTEGER     NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    sent_at           TIMESTAMPTZ, -- NULL = not sent (yet)
    -- '' or a code why the message was not sent (notifications.DropReason…: 'expired', 'outdated',
    -- 'not_linked', 'notifications_off', 'not_in_guild', 'direct_messages_blocked', 'channel_missing',
    -- 'switched_off', 'rejected', later more for e-mail); the admin pages turn it into text.
    -- Deliberately no fixed list in a CHECK, so a new reason needs no schema change
    dropped_reason    TEXT        NOT NULL DEFAULT ''
        CHECK (char_length(dropped_reason) <= 50 AND dropped_reason ~ '^[a-z_]*$'),
    -- exactly one subject: a tournament, a ticket or an event
    CONSTRAINT notification_messages_subject_check CHECK (num_nonnulls(tournament_id, ticket_id, event_id) = 1),
    -- channel posts have no recipient, every other message has one
    CONSTRAINT notification_messages_recipient_check
        CHECK ((kind IN ('channel_tournament_started', 'channel_ticket_created', 'channel_ticket_user_reply'))
               = (recipient_user_id IS NULL)),
    -- channel posts only exist on Discord
    CONSTRAINT notification_messages_channel_post_check
        CHECK (kind NOT IN ('channel_tournament_started', 'channel_ticket_created', 'channel_ticket_user_reply')
               OR channel = 'discord')
);

-- The queue: messages still waiting, per channel in the order of their next attempt.
CREATE INDEX notification_messages_queue_idx ON notification_messages (channel, next_attempt_at)
    WHERE sent_at IS NULL AND dropped_reason = '';
-- The admin pages list the newest rows of one channel.
CREATE INDEX notification_messages_channel_idx ON notification_messages (channel, created_at DESC);
