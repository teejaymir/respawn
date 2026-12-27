-- Mail server (package internal/mail), maintained under Admin → E-Mail, and the confirmation
-- of e-mail addresses (links in confirmation mails). Notification mails themselves go through
-- the common queue notification_messages (0017).

-- ---------- Settings ----------

-- Exactly one row (id = 1). The password is stored encrypted (internal/secrets, key
-- APP_SECRET_KEY) – the database alone must not reveal it; '' = no password.
CREATE TABLE mail_settings (
    id                 SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_enabled         BOOLEAN     NOT NULL DEFAULT false, -- mails are only sent when true
    host               TEXT        NOT NULL DEFAULT '' CHECK (char_length(host) <= 253),
    port               INTEGER     NOT NULL DEFAULT 587 CHECK (port BETWEEN 1 AND 65535),
    -- none = plain SMTP, starttls = upgrade required (never falls back to plain), tls = TLS from the start
    encryption         TEXT        NOT NULL DEFAULT 'starttls' CHECK (encryption IN ('none', 'starttls', 'tls')),
    username           TEXT        NOT NULL DEFAULT '' CHECK (char_length(username) <= 254),
    password_encrypted TEXT        NOT NULL DEFAULT '' CHECK (char_length(password_encrypted) <= 2000),
    from_address       TEXT        NOT NULL DEFAULT '' CHECK (char_length(from_address) <= 254),
    from_name          TEXT        NOT NULL DEFAULT '' CHECK (char_length(from_name) <= 100),
    reply_to_address   TEXT        NOT NULL DEFAULT '' CHECK (char_length(reply_to_address) <= 254), -- '' = none
    -- new self-registered accounts must confirm their address before they can log in
    -- (users.requires_email_confirmation); only offered while the mail server is enabled
    requires_registration_confirmation BOOLEAN NOT NULL DEFAULT false,
    -- the last failure of sending (shown under Admin → E-Mail); '' = none
    last_error         TEXT        NOT NULL DEFAULT '' CHECK (char_length(last_error) <= 500),
    last_error_at      TIMESTAMPTZ,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO mail_settings (id) VALUES (1);

-- ---------- Confirmation of addresses ----------

-- Tokens from confirmation links. Only the SHA-256 hash of the token is stored (hex), so the
-- database alone cannot confirm anything. A token belongs to one account and one address
-- (changing the address makes it useless), is valid until expires_at (48 h) and only once
-- (used_at). purpose: registration (unlocks the login) or notifications (double opt-in for
-- notification mails); both set users.email_confirmed_at.
CREATE TABLE email_confirmation_tokens (
    token_hash TEXT        PRIMARY KEY CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email      TEXT        NOT NULL CHECK (char_length(email) <= 254),
    purpose    TEXT        NOT NULL CHECK (purpose IN ('registration', 'notifications')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ -- NULL = not used yet
);
CREATE INDEX email_confirmation_tokens_user_idx ON email_confirmation_tokens (user_id);
-- Cleanup of expired tokens (emailconfirm.Store.DeleteOldRows: expires_at < now() - 1 day),
-- once a minute from the ticker of the notifications.
CREATE INDEX email_confirmation_tokens_expires_idx ON email_confirmation_tokens (expires_at);

-- Every confirmation mail that was sent, for the limits: at most one every 5 minutes and 10 a
-- day per account, at most 10 a day per address (counted case-insensitively). Kept apart from
-- the tokens because a token may be deleted or replaced while the count must stay. Rows older
-- than a day are no longer needed and may be deleted.
CREATE TABLE email_confirmation_sends (
    id      BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email   TEXT        NOT NULL CHECK (char_length(email) <= 254),
    sent_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX email_confirmation_sends_user_idx ON email_confirmation_sends (user_id, sent_at);
CREATE INDEX email_confirmation_sends_email_idx ON email_confirmation_sends (lower(email), sent_at);
-- Cleanup of old sends (emailconfirm.Store.DeleteOldRows: sent_at < now() - 1 day); the two
-- indexes above start with user_id or the address and do not help a search by time alone.
CREATE INDEX email_confirmation_sends_sent_idx ON email_confirmation_sends (sent_at);
