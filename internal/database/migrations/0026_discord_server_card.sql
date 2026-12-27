-- Discord server card in the sidebar of the public pages (package internal/discord,
-- server_card.go): name, images, member counts and a join button of the Discord server, above the
-- sponsors. Three more columns in the one settings row of 0015_discord.sql.

ALTER TABLE discord_settings
    -- switch of Admin → Discord → Discord-Banner; existing installations start with the card
    -- off, an administrator switches it on
    ADD COLUMN is_server_card_enabled BOOLEAN NOT NULL DEFAULT false,
    -- channel in which the bot creates the permanent invite; '' = none chosen (a server with a
    -- vanity URL needs none)
    ADD COLUMN invite_channel_id TEXT NOT NULL DEFAULT ''
        CHECK (invite_channel_id = '' OR invite_channel_id ~ '^[0-9]{17,20}$'),
    -- code of the invite the bot created, remembered so that a restart does not create a new one
    -- every time; '' = none yet. Discord's invite codes are letters, digits and hyphens.
    ADD COLUMN invite_code TEXT NOT NULL DEFAULT ''
        CHECK (invite_code ~ '^[A-Za-z0-9-]{0,32}$');
