-- Accounts: users with personal details and LAN card, roles, permissions and
-- sessions including impersonation (package internal/auth).
--
-- Permissions themselves are defined in the code (auth.Define); here only it is
-- stated which role has which permission. Each area migration grants the orga its permissions.

-- ---------- Users ----------

-- Personal details (type auth.Profile): nickname, name, address,
-- date of birth and clan. Login uses the email address.
--
-- How a login can be checked (see package internal/credentials):
--   * password_hash set, keycloak_subject NULL: local password only.
--   * keycloak_subject set: the account is linked to Keycloak; password_hash is then
--     either NULL (Keycloak alone knows the password) or a local copy (setting
--     "keep local passwords", for leaving Keycloak later).
--   * both NULL: no way to log in; only an administrator can set a password.
CREATE TABLE users (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    nickname      TEXT        NOT NULL, -- publicly visible
    email         TEXT        NOT NULL,
    password_hash TEXT, -- bcrypt; NULL = no local password (account lives in Keycloak)
    first_name    TEXT        NOT NULL,
    last_name     TEXT        NOT NULL,
    street        TEXT        NOT NULL, -- street and house number
    postal_code   TEXT        NOT NULL, -- text, not a number: leading zeros, countries with letters
    city          TEXT        NOT NULL,
    birth_date    DATE, -- NULL = not provided yet (only accounts created from a Keycloak login)
    clan          TEXT        NOT NULL DEFAULT '', -- optional, empty = no clan
    -- LAN card: ID of the RFID card for the check-in, in uppercase letters.
    -- Optional (NULL = no card) and visible and editable only in the admin area;
    -- the user himself cannot see it.
    lan_card_id   TEXT,
    keycloak_subject TEXT, -- Keycloak user id (sub claim); NULL = not linked
    is_active     BOOLEAN     NOT NULL DEFAULT true,
    -- The account from the initial setup (/setup or sample data): the emergency door of
    -- the system. It is never deleted or locked, keeps its administrator role and always
    -- stays in the local database (also when an external login is used later).
    is_first_admin BOOLEAN NOT NULL DEFAULT false,
    -- When the account confirmed its email address through a link (internal/mail); NULL = not
    -- confirmed. Notification mails only go to confirmed addresses; changing the address
    -- empties it again.
    email_confirmed_at TIMESTAMPTZ,
    -- Login is blocked until the address is confirmed. Only self-registration sets it, and only
    -- while Admin → E-Mail requires it; setup, accounts created by the orga, sample data and
    -- Keycloak accounts stay false.
    requires_email_confirmation BOOLEAN NOT NULL DEFAULT false,
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Case does not matter: "Lenox" and "lenox" would be indistinguishable on the team page,
-- and email addresses are independent of it anyway.
-- The index names are translated into messages for the user by auth.mapUniqueViolation
-- ("E-Mail bereits vergeben", "Nickname bereits vergeben", "Karte bereits vergeben").
CREATE UNIQUE INDEX users_email_key ON users (lower(email));
CREATE UNIQUE INDEX users_nickname_key ON users (lower(nickname));

-- Each card belongs to at most one account; unique only where one is entered.
CREATE UNIQUE INDEX users_lan_card_id_key ON users (lan_card_id) WHERE lan_card_id IS NOT NULL;
-- Each Keycloak user belongs to at most one account.
CREATE UNIQUE INDEX users_keycloak_subject_key ON users (keycloak_subject) WHERE keycloak_subject IS NOT NULL;
-- At most one account is the first administrator.
CREATE UNIQUE INDEX users_first_admin_key ON users (is_first_admin) WHERE is_first_admin;

-- ---------- Roles ----------

CREATE TABLE roles (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name         TEXT        NOT NULL,
    description  TEXT        NOT NULL DEFAULT '',
    color        TEXT        NOT NULL DEFAULT '#8f96ad',
    is_superuser BOOLEAN     NOT NULL DEFAULT false, -- implicitly has all permissions
    is_default   BOOLEAN     NOT NULL DEFAULT false, -- assigned at registration
    is_system    BOOLEAN     NOT NULL DEFAULT false, -- cannot be deleted
    -- Property "Team" (package internal/team): every active user with at least one
    -- such role counts as part of the team – there is no separate member list.
    -- It is here instead of in 0008_team, because the default roles below already arise with it.
    is_team      BOOLEAN     NOT NULL DEFAULT false,
    keycloak_group_id TEXT, -- Keycloak group of the role (below the parent group of the account sync); NULL = not created yet
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX roles_name_key ON roles (lower(name));
CREATE UNIQUE INDEX roles_keycloak_group_id_key ON roles (keycloak_group_id) WHERE keycloak_group_id IS NOT NULL;

CREATE TABLE role_permissions (
    role_id    BIGINT NOT NULL REFERENCES roles (id) ON DELETE CASCADE,
    permission TEXT   NOT NULL, -- key from auth.Define, e.g. "news.create"
    PRIMARY KEY (role_id, permission)
);

CREATE TABLE user_roles (
    user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role_id BIGINT NOT NULL REFERENCES roles (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, role_id)
);

CREATE INDEX user_roles_role_idx ON user_roles (role_id);

-- ---------- Sessions ----------

-- Only the SHA-256 hash of the cookie token is stored: whoever reads the database
-- cannot log in as someone else with it.
--
-- Impersonation: a session can additionally point to an impersonated user.
-- Then that user applies for the website; user_id stays the real
-- (logged-in) user. If the impersonated account is deleted, the
-- impersonation ends (SET NULL).
CREATE TABLE sessions (
    token_hash               TEXT        PRIMARY KEY,
    user_id                  BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at               TIMESTAMPTZ NOT NULL,
    user_agent               TEXT        NOT NULL DEFAULT '',
    ip                       TEXT        NOT NULL DEFAULT '',
    impersonated_user_id     BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    impersonation_started_at TIMESTAMPTZ
);

CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

-- ---------- Default roles ----------

-- Colors from the color scheme (web/static/css/tokens.css): red, blue, yellow-green.
-- By default the orga is the team.
INSERT INTO roles (name, description, color, is_superuser, is_default, is_system, is_team) VALUES
    ('Administrator', 'Uneingeschränkter Zugriff auf alle Bereiche.', '#e5483d', true,  false, true,  false),
    ('Orga',          'Organisationsteam der LAN-Party.',             '#8191e3', false, false, false, true),
    ('Teilnehmer',    'Standardrolle für registrierte Teilnehmer.',   '#a3cf3c', false, true,  true,  false);

-- Orga: open the admin area and view users (only administrators manage them)
INSERT INTO role_permissions (role_id, permission)
SELECT id, permission FROM roles, unnest(ARRAY['admin.access', 'users.view']) AS permission
WHERE name = 'Orga';
