-- What the Discord server card shows at the top (package internal/discord, server_card.go; chosen
-- under Admin -> Discord -> Discord-Banner): the white Discord logo, the blurple Discord logo or the
-- server's banner image. One more column in the one settings row of 0015_discord.sql, next to the
-- columns of 0026_discord_server_card.sql.

ALTER TABLE discord_settings
    -- The values are the constants web.DiscordCardHeader... in web/web.go. Existing installations (and
    -- the row that is there already) start with the white logo; a server without a banner shows the
    -- white logo whatever is chosen, so 'banner' never leaves the top of the card empty.
    ADD COLUMN server_card_header TEXT NOT NULL DEFAULT 'logo_white'
        CHECK (server_card_header IN ('logo_white', 'logo_blurple', 'banner'));
