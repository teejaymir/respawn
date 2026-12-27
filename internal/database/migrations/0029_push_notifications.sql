-- Web Push, the third channel of the notification core (package internal/webpush for the settings,
-- the devices and the sending; internal/notifications for the queue). Maintained under
-- Admin → Web-Push; members add their devices under Mein Konto → Benachrichtigungen.

-- ---------- Settings ----------

-- Exactly one row (id = 1). The VAPID key pair identifies this Respawn to the push services: the
-- public key is handed to the browsers (and is part of every subscription), the private key is
-- stored encrypted (internal/secrets, key APP_SECRET_KEY) – the database alone must not reveal
-- it; '' = no keys yet (they are generated when push is switched on for the first time).
CREATE TABLE push_settings (
    id                    SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_enabled            BOOLEAN     NOT NULL DEFAULT false, -- push messages are only sent when true
    -- VAPID "sub": a mailto: or https: address the push services may use to reach the operator
    contact               TEXT        NOT NULL DEFAULT '' CHECK (char_length(contact) <= 254),
    -- base64url of the uncompressed P-256 point (65 bytes = 87 characters), '' = none
    public_key            TEXT        NOT NULL DEFAULT '' CHECK (public_key = '' OR public_key ~ '^[A-Za-z0-9_-]{87}$'),
    private_key_encrypted TEXT        NOT NULL DEFAULT '' CHECK (char_length(private_key_encrypted) <= 2000),
    -- the last failure of sending (shown under Admin → Web-Push); '' = none
    last_error            TEXT        NOT NULL DEFAULT '' CHECK (char_length(last_error) <= 500),
    last_error_at         TIMESTAMPTZ,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO push_settings (id) VALUES (1);

-- ---------- Devices ----------

-- One row per browser or installed app that a member allowed to send push messages. The
-- subscription belongs to the login it was made with: with the session (logout, password change,
-- the end of its 30 days) the row is deleted too, so a shared device stops receiving somebody's
-- messages once that person is logged out. endpoint is the secret address at the push service of
-- the browser; p256dh and auth (base64url) are the keys messages are encrypted with (RFC 8291).
-- Generating new VAPID keys deletes every row (a subscription only works with the key it was
-- made for).
CREATE TABLE push_subscriptions (
    id                 BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id            BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_token_hash TEXT        NOT NULL REFERENCES sessions (token_hash) ON DELETE CASCADE,
    endpoint           TEXT        NOT NULL CHECK (char_length(endpoint) BETWEEN 1 AND 2048),
    p256dh             TEXT        NOT NULL CHECK (p256dh ~ '^[A-Za-z0-9_-]{87}$'), -- 65 bytes
    auth               TEXT        NOT NULL CHECK (auth ~ '^[A-Za-z0-9_-]{22}$'),   -- 16 bytes
    device_label       TEXT        NOT NULL DEFAULT '' CHECK (char_length(device_label) <= 100),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_success_at    TIMESTAMPTZ, -- NULL = no message delivered yet
    CONSTRAINT push_subscriptions_endpoint_key UNIQUE (endpoint)
);
CREATE INDEX push_subscriptions_user_idx ON push_subscriptions (user_id);
CREATE INDEX push_subscriptions_session_idx ON push_subscriptions (session_token_hash);

-- ---------- The new channel ----------

-- The list of channels is a CHECK on two tables (0017_notifications); the new channel replaces it
-- with the longer list. Existing rows stay valid. A dropped message needs no schema change for
-- its new reason (dropped_reason only checks a pattern).
ALTER TABLE notification_preferences DROP CONSTRAINT notification_preferences_channel_check;
ALTER TABLE notification_preferences ADD CONSTRAINT notification_preferences_channel_check
    CHECK (channel IN ('discord', 'email', 'push'));
ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_channel_check;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_channel_check
    CHECK (channel IN ('discord', 'email', 'push'));
