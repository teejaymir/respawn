-- Discord connection (package internal/discord, used by internal/discordsync and by the
-- notification core internal/notifications), maintained under Admin → Discord. The queue of
-- the Discord messages and the baseline of the notifications are not here but in
-- 0017_notifications.sql (one queue for all channels).
--
-- Discord IDs ("snowflakes") are stored as TEXT: they are 64-bit numbers that do not fit
-- losslessly into a float64 and are never calculated with. '' means "not set" wherever a
-- snowflake column is optional; otherwise it must be 17 to 20 digits.

-- ---------- Settings ----------

-- Exactly one row (id = 1). Bot token and client secret are stored encrypted
-- (internal/secrets, key APP_SECRET_KEY) – the database alone must not reveal them.
-- Respawn's public address (OAuth redirect_uri, links in messages) is not here but in the
-- site settings (0002_site_settings.sql, key site.public_url).
CREATE TABLE discord_settings (
    id                       SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_enabled               BOOLEAN     NOT NULL DEFAULT false, -- gateway, sync and messages only run when true
    -- ID of the Discord application; taken over from GET /applications/@me when the bot token is saved
    application_id           TEXT        NOT NULL DEFAULT ''
        CHECK (application_id = '' OR application_id ~ '^[0-9]{17,20}$'),
    -- display name of the bot (its username), taken over together with the token
    bot_name                 TEXT        NOT NULL DEFAULT '' CHECK (char_length(bot_name) <= 100),
    bot_token_encrypted      TEXT        NOT NULL DEFAULT '' CHECK (char_length(bot_token_encrypted) <= 2000), -- '' = not set
    client_secret_encrypted  TEXT        NOT NULL DEFAULT '' CHECK (char_length(client_secret_encrypted) <= 2000), -- '' = not set
    -- the Discord server ("guild") Respawn manages; only IDs from the bot's own server list are saved
    guild_id                 TEXT        NOT NULL DEFAULT ''
        CHECK (guild_id = '' OR guild_id ~ '^[0-9]{17,20}$'),
    -- text or announcement channel for tournament starts; '' = no channel announcement
    announcement_channel_id  TEXT        NOT NULL DEFAULT ''
        CHECK (announcement_channel_id = '' OR announcement_channel_id ~ '^[0-9]{17,20}$'),
    is_nickname_sync_enabled BOOLEAN     NOT NULL DEFAULT true, -- server nickname = Respawn nickname
    notifies_tournament_start BOOLEAN    NOT NULL DEFAULT true, -- direct message and channel post when a tournament starts
    notifies_next_match      BOOLEAN     NOT NULL DEFAULT true, -- direct message when the next match begins
    -- step 5 for support tickets (internal/support): channel for ticket posts, the role
    -- mentioned in them ('' = none) and the three switches for ticket messages
    ticket_channel_id        TEXT        NOT NULL DEFAULT ''
        CHECK (ticket_channel_id = '' OR ticket_channel_id ~ '^[0-9]{17,20}$'),
    ticket_mention_role_id   TEXT        NOT NULL DEFAULT ''
        CHECK (ticket_mention_role_id = '' OR ticket_mention_role_id ~ '^[0-9]{17,20}$'),
    notifies_ticket_created  BOOLEAN     NOT NULL DEFAULT true, -- channel post on a new ticket
    notifies_ticket_user_reply BOOLEAN   NOT NULL DEFAULT true, -- channel post when the author answers
    notifies_ticket_direct_messages BOOLEAN NOT NULL DEFAULT true, -- direct messages about tickets
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO discord_settings (id) VALUES (1);

-- ---------- Linked accounts ----------

-- One Discord account per Respawn account and vice versa, linked through OAuth2 under
-- Mein Konto. Names come from Discord and are inputs like any other: stored shortened.
-- Which messages the member wants is in notification_preferences (0017).
CREATE TABLE discord_links (
    user_id                     BIGINT      PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    discord_user_id             TEXT        NOT NULL UNIQUE CHECK (discord_user_id ~ '^[0-9]{17,20}$'),
    username                    TEXT        NOT NULL CHECK (char_length(username) <= 64),
    display_name                TEXT        NOT NULL DEFAULT '' CHECK (char_length(display_name) <= 64),
    -- direct message channel, opened once and remembered; '' = none yet
    dm_channel_id               TEXT        NOT NULL DEFAULT ''
        CHECK (dm_channel_id = '' OR dm_channel_id ~ '^[0-9]{17,20}$'),
    is_guild_member             BOOLEAN     NOT NULL DEFAULT false, -- currently on the Discord server
    has_blocked_direct_messages BOOLEAN     NOT NULL DEFAULT false, -- Discord refused a DM (error 50007)
    linked_at                   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------- Role mapping ----------

-- Respawn role → Discord role. Roles without a row are not transferred. Several Respawn
-- roles may point at the same Discord role (members get the union).
CREATE TABLE discord_role_mappings (
    role_id         BIGINT PRIMARY KEY REFERENCES roles (id) ON DELETE CASCADE,
    discord_role_id TEXT   NOT NULL CHECK (discord_role_id ~ '^[0-9]{17,20}$')
);
