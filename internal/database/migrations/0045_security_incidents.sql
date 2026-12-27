-- Security incidents (issue #157): what Respawn turned away – blocked logins and requests, refused
-- automated registrations, violations of the Content Security Policy – and who lifted a block.
-- Shown under Admin -> Sicherheit (permission security.manage, given to no role here: only
-- administrators have it). The blocks themselves live in memory (package internal/ratelimit).
--
-- Anonymous requests fill this table. Package internal/security therefore limits the new rows per
-- kind and hour and deletes the oldest ones per kind as well as everything older than 90 days.

CREATE TABLE security_incidents (
    id                   BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at          TIMESTAMPTZ NOT NULL,
    kind                 TEXT        NOT NULL CHECK (kind IN ('login_blocked', 'registration_blocked',
                             'registration_bot_rejected', 'email_confirmation_blocked', 'password_reset_blocked',
                             'payment_lookup_blocked', 'csp_violation', 'unblocked', 'suppressed')),
    -- IPv4 address or IPv6 /64 network of the client; empty when the block belongs to an account
    client_network       TEXT        NOT NULL DEFAULT '' CHECK (char_length(client_network) <= 64),
    -- The account concerned, if there is one
    user_id              BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    -- Who lifted the block (kind unblocked)
    unblocked_by_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    -- The e-mail address somebody typed or the page of a CSP violation: untrusted text
    subject              TEXT        NOT NULL DEFAULT '' CHECK (char_length(subject) <= 254),
    -- Parameter of the kind: the limiter, the reason of a refused registration, directive and
    -- blocked address of a CSP violation, the kind that was suppressed
    detail               TEXT        NOT NULL DEFAULT '' CHECK (char_length(detail) <= 500),
    -- Kind suppressed: how many incidents beyond the hourly limit this row stands for
    suppressed_count     INTEGER     NOT NULL DEFAULT 0 CHECK (suppressed_count >= 0)
);

-- ---------- Indexes ----------

-- The list, newest first, and deleting by age
CREATE INDEX security_incidents_occurred_at_idx ON security_incidents (occurred_at DESC, id DESC);
-- The list filtered by kind and the limit per kind
CREATE INDEX security_incidents_kind_idx ON security_incidents (kind, occurred_at DESC, id DESC);
-- Deleting an account looks for its references
CREATE INDEX security_incidents_user_idx ON security_incidents (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX security_incidents_unblocked_by_idx ON security_incidents (unblocked_by_user_id) WHERE unblocked_by_user_id IS NOT NULL;
