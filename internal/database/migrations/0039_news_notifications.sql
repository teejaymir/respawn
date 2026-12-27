-- News notifications: every post can announce itself once when it is published, by Web-Push to
-- subscribers and by a post in a Discord channel. This migration only holds the schema; the
-- sending is done by the notification core.

-- ---------- News ----------

-- Per-post switch. New posts default to on; posts that are already public are switched off
-- because they are never announced afterwards (drafts and scheduled posts keep the default).
ALTER TABLE news ADD COLUMN notifies_on_publish BOOLEAN NOT NULL DEFAULT true;
UPDATE news SET notifies_on_publish = false WHERE published_at <= now();

-- ---------- Discord settings ----------

-- Channel post for a published news post, with an optional role mention (same shape as the tickets).
ALTER TABLE discord_settings ADD COLUMN news_channel_id TEXT NOT NULL DEFAULT ''
    CONSTRAINT discord_settings_news_channel_id_check CHECK (news_channel_id = '' OR news_channel_id ~ '^[0-9]{17,20}$');
ALTER TABLE discord_settings ADD COLUMN news_mention_role_id TEXT NOT NULL DEFAULT ''
    CONSTRAINT discord_settings_news_mention_role_id_check CHECK (news_mention_role_id = '' OR news_mention_role_id ~ '^[0-9]{17,20}$');
ALTER TABLE discord_settings ADD COLUMN notifies_news_published BOOLEAN NOT NULL DEFAULT true; -- channel post when a post is published

-- ---------- Announcements ----------

-- Which posts were announced. Rows are only written by the scan of the notification core; this
-- migration deliberately adds none for old posts (they are switched off above).
CREATE TABLE notification_news_announcements (
    news_id      BIGINT      PRIMARY KEY REFERENCES news (id) ON DELETE CASCADE,
    announced_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------- Queue of the notification core ----------

-- A new subject of a queued message. Existing rows stay valid: they have no news post.
ALTER TABLE notification_messages ADD COLUMN news_id BIGINT REFERENCES news (id) ON DELETE CASCADE;

ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_subject_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_subject_check
    CHECK (num_nonnulls(tournament_id, ticket_id, event_id, circular_mail_id, news_id) = 1);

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
    'circular_mail',
    -- news
    'news_published', 'channel_news_published'));

-- Channel posts have no recipient and the checks from 0017 name them, so both must learn the new one.
ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_recipient_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_recipient_check
    CHECK ((kind IN ('channel_tournament_started', 'channel_ticket_created', 'channel_ticket_user_reply',
                     'channel_news_published'))
           = (recipient_user_id IS NULL));

ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_channel_post_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_channel_post_check
    CHECK (kind NOT IN ('channel_tournament_started', 'channel_ticket_created', 'channel_ticket_user_reply',
                        'channel_news_published')
           OR channel = 'discord');

-- A news message belongs to a post (and only these kinds do); the per-member message goes out by push only
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_news_check
    CHECK ((kind IN ('news_published', 'channel_news_published')) = (news_id IS NOT NULL)
        AND (kind <> 'news_published' OR channel = 'push'));

CREATE INDEX notification_messages_news_idx ON notification_messages (news_id) WHERE news_id IS NOT NULL;

-- ---------- Preferences ----------

-- New topic "news" under Mein Konto → Benachrichtigungen
ALTER TABLE notification_preferences DROP CONSTRAINT notification_preferences_topic_check;
ALTER TABLE notification_preferences ADD CONSTRAINT notification_preferences_topic_check
    CHECK (topic IN ('tournaments', 'support', 'support_team', 'events', 'circulars', 'news'));
