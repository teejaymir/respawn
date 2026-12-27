-- Password reset ("Passwort vergessen?", package internal/passwordreset): single-use links in
-- reset mails and the count of sent reset mails. Kept apart from the e-mail confirmation
-- (0018_mail.sql), so that reset requests by strangers never use up the limits of the
-- confirmation mails.

-- ---------- Tokens ----------

-- Tokens from reset links. Only the SHA-256 hash of the token is stored (hex), so the database
-- alone cannot reset anything. A token belongs either to a Respawn account (user_id) or to a
-- Keycloak user without Respawn account yet (keycloak_subject – the account is only created
-- when the link is redeemed), never both. email is the address the mail went to: for an
-- account it must still be the account's address when the link is redeemed, for a Keycloak
-- user Keycloak checks it. Valid until expires_at (1 h) and only once (used_at).
CREATE TABLE password_reset_tokens (
    token_hash       TEXT        PRIMARY KEY CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    user_id          BIGINT      REFERENCES users (id) ON DELETE CASCADE,
    keycloak_subject TEXT        CHECK (char_length(keycloak_subject) BETWEEN 1 AND 255),
    email            TEXT        NOT NULL CHECK (char_length(email) <= 254),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at       TIMESTAMPTZ NOT NULL,
    used_at          TIMESTAMPTZ, -- NULL = not used yet
    -- exactly one owner: a Respawn account or a Keycloak user
    CONSTRAINT password_reset_tokens_owner_check CHECK ((user_id IS NULL) <> (keycloak_subject IS NULL))
);
-- Invalidating the open links of an account after a reset, and the foreign key.
CREATE INDEX password_reset_tokens_user_idx ON password_reset_tokens (user_id);
-- Invalidating the open links of a Keycloak user after a reset.
CREATE INDEX password_reset_tokens_subject_idx ON password_reset_tokens (keycloak_subject);
-- Cleanup of expired tokens (passwordreset.Store.DeleteOldRows: expires_at < now() - 1 day),
-- once a minute from the ticker of the notifications.
CREATE INDEX password_reset_tokens_expires_idx ON password_reset_tokens (expires_at);

-- ---------- Sent mails ----------

-- Every reset mail that was sent, for the limits per address (counted case-insensitively): at
-- most one every 5 minutes and 5 a day. Kept apart from the tokens because a token may be
-- deleted while the count must stay. user_id is NULL for Keycloak users without Respawn
-- account and is emptied when the account is deleted – the count of the address stays. Rows
-- older than a day are no longer needed and may be deleted.
CREATE TABLE password_reset_sends (
    id      BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    email   TEXT        NOT NULL CHECK (char_length(email) <= 254),
    sent_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX password_reset_sends_email_idx ON password_reset_sends (lower(email), sent_at);
-- Cleanup of old sends (passwordreset.Store.DeleteOldRows: sent_at < now() - 1 day); the index
-- above starts with the address and does not help a search by time alone.
CREATE INDEX password_reset_sends_sent_idx ON password_reset_sends (sent_at);
-- The foreign key: deleting an account empties its rows without scanning the table.
CREATE INDEX password_reset_sends_user_idx ON password_reset_sends (user_id);
