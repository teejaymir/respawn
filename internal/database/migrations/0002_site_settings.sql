-- Site-wide settings as key/value pairs (package internal/site):
-- page title, banner, favicon, public address, team photo … New settings need no
-- migration of their own this way. Empty values are not stored (then the
-- default from the code applies).
CREATE TABLE site_settings (
    key        TEXT        PRIMARY KEY, -- e.g. "site.title", "banner.media_id"
    value      TEXT        NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- the public address of Respawn (links in mails and Discord messages, Discord redirect,
    -- SMTP EHLO name) is a setting like the others; it has a length limit of its own
    -- because other systems receive it. Not stored = not set.
    CONSTRAINT site_settings_public_url_length CHECK (key <> 'site.public_url' OR char_length(value) <= 200)
);
