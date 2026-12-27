-- Circular mails (package internal/circulars, issue #101): the orga writes a mail like a news
-- post (Markdown) and sends it to recipient sources – participants of an event, the team, own
-- groups and roles – right away or at a planned time. Delivery goes through the queue of the
-- notification core (internal/notifications), one message per recipient.

-- ---------- Groups ----------

-- Own recipient groups of the orga, e.g. "Aufbau-Team".
CREATE TABLE circular_groups (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       TEXT        NOT NULL CONSTRAINT circular_groups_name_check
        CHECK (char_length(name) BETWEEN 1 AND 100 AND name !~ '[[:cntrl:]]'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX circular_groups_name_key ON circular_groups (lower(name));

CREATE TABLE circular_group_members (
    group_id BIGINT      NOT NULL REFERENCES circular_groups (id) ON DELETE CASCADE,
    user_id  BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    added_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id)
);

CREATE INDEX circular_group_members_user_idx ON circular_group_members (user_id);

-- ---------- Circular mails ----------

-- draft: can be edited and deleted. scheduled: waits for its time, read-only until the planning
-- is cancelled. sent: read-only for good, it documents what went out.
CREATE TABLE circular_mails (
    id                     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- the subject becomes a mail header: no line breaks or other control characters
    subject                TEXT        NOT NULL CONSTRAINT circular_mails_subject_check
        CHECK (char_length(subject) BETWEEN 1 AND 200 AND subject !~ '[[:cntrl:]]'),
    body                   TEXT        NOT NULL CONSTRAINT circular_mails_body_check
        CHECK (char_length(body) BETWEEN 1 AND 100000), -- Markdown
    status                 TEXT        NOT NULL DEFAULT 'draft' CONSTRAINT circular_mails_status_check
        CHECK (status IN ('draft', 'scheduled', 'sent')),
    -- raised with every change of the draft: the confirmation page sends back what it showed,
    -- so nobody sends a text that changed after they checked it
    edit_count             INTEGER     NOT NULL DEFAULT 0 CHECK (edit_count >= 0),
    -- planned sending: either a fixed time or "together with the news it was made from"
    -- (then the time of the news counts, wherever the news is moved to)
    scheduled_at           TIMESTAMPTZ,
    is_scheduled_with_news BOOLEAN     NOT NULL DEFAULT false,
    source_news_id         BIGINT      REFERENCES news (id) ON DELETE SET NULL,
    -- names are copies, so they survive the deletion of the account
    author_user_id         BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    author_name            TEXT        NOT NULL CHECK (char_length(author_name) <= 100),
    sender_user_id         BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    sender_name            TEXT        NOT NULL DEFAULT '' CHECK (char_length(sender_name) <= 100),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at                TIMESTAMPTZ,
    CONSTRAINT circular_mails_sent_check CHECK ((status = 'sent') = (sent_at IS NOT NULL)),
    CONSTRAINT circular_mails_schedule_check
        CHECK (status <> 'scheduled' OR is_scheduled_with_news OR scheduled_at IS NOT NULL),
    CONSTRAINT circular_mails_with_news_check CHECK (NOT is_scheduled_with_news OR status = 'scheduled')
);

CREATE INDEX circular_mails_listing_idx ON circular_mails (status, updated_at DESC);

-- The next run of the queue looks for planned mails that are due
CREATE INDEX circular_mails_scheduled_idx ON circular_mails (scheduled_at) WHERE status = 'scheduled';

-- ---------- Recipient sources ----------

-- Where the recipients of a circular mail come from; resolved when it is sent. A deleted event,
-- group or role empties the reference, the source then matches nobody and says so.
CREATE TABLE circular_mail_sources (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    circular_mail_id BIGINT      NOT NULL REFERENCES circular_mails (id) ON DELETE CASCADE,
    kind             TEXT        NOT NULL CONSTRAINT circular_mail_sources_kind_check
        CHECK (kind IN ('event', 'team', 'group', 'role')),
    event_id         BIGINT      REFERENCES events (id) ON DELETE SET NULL,
    statuses         TEXT[]      NOT NULL DEFAULT '{}' CONSTRAINT circular_mail_sources_statuses_check
        CHECK (statuses <@ ARRAY['registered', 'paid', 'orga']::text[]),
    group_id         BIGINT      REFERENCES circular_groups (id) ON DELETE SET NULL,
    role_id          BIGINT      REFERENCES roles (id) ON DELETE SET NULL,
    -- names when added, refreshed at sending: shown after a deletion and in the footer of the mail
    event_name       TEXT        NOT NULL DEFAULT '' CHECK (char_length(event_name) <= 200),
    group_name       TEXT        NOT NULL DEFAULT '' CHECK (char_length(group_name) <= 100),
    role_name        TEXT        NOT NULL DEFAULT '' CHECK (char_length(role_name) <= 100),
    matched_count    INTEGER     CHECK (matched_count >= 0),   -- accounts of the source, NULL until sent
    recipient_count  INTEGER     CHECK (recipient_count >= 0), -- counted under this source, NULL until sent
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- the reference of the own kind may become NULL (deleted), those of other kinds never exist
    CONSTRAINT circular_mail_sources_reference_check CHECK (CASE kind
        WHEN 'event' THEN group_id IS NULL AND role_id IS NULL AND cardinality(statuses) >= 1
        WHEN 'team'  THEN event_id IS NULL AND group_id IS NULL AND role_id IS NULL AND cardinality(statuses) = 0
        WHEN 'group' THEN event_id IS NULL AND role_id IS NULL AND cardinality(statuses) = 0
        WHEN 'role'  THEN event_id IS NULL AND group_id IS NULL AND cardinality(statuses) = 0
    END)
);

-- Every source only once per mail
CREATE UNIQUE INDEX circular_mail_sources_event_key ON circular_mail_sources (circular_mail_id, event_id) WHERE kind = 'event';
CREATE UNIQUE INDEX circular_mail_sources_team_key ON circular_mail_sources (circular_mail_id) WHERE kind = 'team';
CREATE UNIQUE INDEX circular_mail_sources_group_key ON circular_mail_sources (circular_mail_id, group_id) WHERE kind = 'group';
CREATE UNIQUE INDEX circular_mail_sources_role_key ON circular_mail_sources (circular_mail_id, role_id) WHERE kind = 'role';

CREATE INDEX circular_mail_sources_mail_idx ON circular_mail_sources (circular_mail_id);
CREATE INDEX circular_mail_sources_event_idx ON circular_mail_sources (event_id) WHERE event_id IS NOT NULL;
CREATE INDEX circular_mail_sources_group_idx ON circular_mail_sources (group_id) WHERE group_id IS NOT NULL;
CREATE INDEX circular_mail_sources_role_idx ON circular_mail_sources (role_id) WHERE role_id IS NOT NULL;

-- ---------- Recipients ----------

-- Frozen at sending: later changes of an event or a group do not change a mail already sent.
-- source_id is the first source that brought the account in; skip_reason is why it got no
-- message (same codes as notification_messages.dropped_reason), empty = queued.
CREATE TABLE circular_mail_recipients (
    circular_mail_id BIGINT NOT NULL REFERENCES circular_mails (id) ON DELETE CASCADE,
    user_id          BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    source_id        BIGINT NOT NULL REFERENCES circular_mail_sources (id) ON DELETE CASCADE,
    skip_reason      TEXT   NOT NULL DEFAULT '' CHECK (char_length(skip_reason) <= 50 AND skip_reason ~ '^[a-z_]*$'),
    PRIMARY KEY (circular_mail_id, user_id)
);

CREATE INDEX circular_mail_recipients_user_idx ON circular_mail_recipients (user_id);
CREATE INDEX circular_mail_recipients_source_idx ON circular_mail_recipients (source_id);

-- ---------- Queue of the notification core ----------

-- A new subject of a queued message; the kind and subject checks are replaced by longer ones.
-- Existing rows stay valid: they have no circular mail.
ALTER TABLE notification_messages ADD COLUMN circular_mail_id BIGINT REFERENCES circular_mails (id) ON DELETE CASCADE;

ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_subject_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_subject_check
    CHECK (num_nonnulls(tournament_id, ticket_id, event_id, circular_mail_id) = 1);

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
    'event_seat_selection_opened', 'event_seat_changed',
    -- circular mails
    'circular_mail'));

-- Circular mails go out by e-mail only
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_circular_check
    CHECK ((kind = 'circular_mail') = (circular_mail_id IS NOT NULL) AND (kind <> 'circular_mail' OR channel = 'email'));

CREATE INDEX notification_messages_circular_idx ON notification_messages (circular_mail_id, recipient_user_id)
    WHERE circular_mail_id IS NOT NULL;

-- New topic "circulars" under Mein Konto → Benachrichtigungen (e-mail only, on by default)
ALTER TABLE notification_preferences DROP CONSTRAINT notification_preferences_topic_check;
ALTER TABLE notification_preferences ADD CONSTRAINT notification_preferences_topic_check
    CHECK (topic IN ('tournaments', 'support', 'support_team', 'events', 'circulars'));

-- ---------- Permissions ----------

-- Orga: write circular mails (and manage groups) and send them. The role already has
-- management.access (0022_management_area).
INSERT INTO role_permissions (role_id, permission)
SELECT id, permission FROM roles, unnest(ARRAY['circulars.manage', 'circulars.send']) AS permission
WHERE name = 'Orga'
ON CONFLICT DO NOTHING;
