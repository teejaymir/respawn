-- Keycloak connection (package internal/keycloak), maintained under Admin → Keycloak.
-- Exactly one row (id = 1). The client secret is stored encrypted (internal/secrets,
-- key APP_SECRET_KEY) – the database alone must not reveal it.
CREATE TABLE keycloak_settings (
    id                      SMALLINT    PRIMARY KEY CHECK (id = 1),
    is_enabled              BOOLEAN     NOT NULL DEFAULT false,
    issuer_url              TEXT        NOT NULL DEFAULT '', -- public realm URL, e.g. https://id.example.org/realms/respawn
    internal_url            TEXT        NOT NULL DEFAULT '', -- optional: same realm via the container network
    client_id               TEXT        NOT NULL DEFAULT '',
    client_secret_encrypted TEXT        NOT NULL DEFAULT '', -- internal/secrets; '' = not set
    allows_new_users        BOOLEAN     NOT NULL DEFAULT true,  -- unknown Keycloak users may log in and get an account
    keeps_local_passwords   BOOLEAN     NOT NULL DEFAULT false, -- keep a local bcrypt copy (for leaving Keycloak later)
    is_account_sync_enabled BOOLEAN     NOT NULL DEFAULT false, -- Respawn controls groups, account status and names in Keycloak
    group_parent_name       TEXT        NOT NULL DEFAULT 'Respawn', -- name of the top-level group that holds one subgroup per role
    group_parent_id         TEXT        NOT NULL DEFAULT '', -- its Keycloak ID once created; '' = not yet
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO keycloak_settings (id) VALUES (1);
