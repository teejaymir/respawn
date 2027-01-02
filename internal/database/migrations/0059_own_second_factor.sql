-- One-time codes that Respawn checks itself (#283): at most one app per account, and recovery codes for a lost phone.

-- secret_ciphertext is encrypted with APP_SECRET_KEY (internal/secrets). last_used_step is the 30-second step of the last
-- accepted code, so none is valid twice; the code that proves the setup is the first one used.
CREATE TABLE user_second_factors (
    id                BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id           BIGINT NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    secret_ciphertext TEXT NOT NULL CHECK (secret_ciphertext <> ''),
    last_used_step    BIGINT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Recovery codes that are still valid; using one deletes its row. A code has 80 random bits, so a plain SHA-256 is enough, and
-- the codes stay valid with another APP_SECRET_KEY.
CREATE TABLE user_recovery_codes (
    factor_id BIGINT NOT NULL REFERENCES user_second_factors (id) ON DELETE CASCADE,
    code_hash BYTEA NOT NULL CHECK (octet_length(code_hash) = 32),
    PRIMARY KEY (factor_id, code_hash)
);

-- A new kind of security incident: too many wrong one-time codes for an account. Somebody knows its password.
-- The list is the one of 0051 plus this kind, so every existing row stays valid.
ALTER TABLE security_incidents DROP CONSTRAINT security_incidents_kind_check;
ALTER TABLE security_incidents ADD CONSTRAINT security_incidents_kind_check CHECK (kind IN ('login_blocked',
    'registration_blocked', 'registration_bot_rejected', 'email_confirmation_blocked', 'password_reset_blocked',
    'payment_lookup_blocked', 'account_password_blocked', 'team_changes_blocked', 'second_factor_blocked', 'csp_violation',
    'unblocked', 'suppressed'));
