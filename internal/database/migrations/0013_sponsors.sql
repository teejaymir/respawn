-- Sponsors and sponsor levels (package internal/sponsors), maintained under
-- Admin → Sponsoren. Contact details and internal notes are for the admin only.

-- ---------- Levels ----------

-- Sponsor levels ("Hauptsponsor", "Gold" …): maintainable instead of fixed in the code.
-- position determines the order (smaller = higher up).
CREATE TABLE sponsor_levels (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    position   INTEGER     NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sponsor_levels_name_key ON sponsor_levels (lower(name));

-- ---------- Sponsors ----------

-- Only the name is required, everything else is optional (empty = '').
-- Inactive = former sponsor, is kept with all data.
-- A deleted level or a deleted logo leaves the sponsor in place.
CREATE TABLE sponsors (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name           TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    info           TEXT        NOT NULL DEFAULT '' CHECK (char_length(info) <= 20000), -- Markdown
    street         TEXT        NOT NULL DEFAULT '' CHECK (char_length(street) <= 100),
    postal_code    TEXT        NOT NULL DEFAULT '' CHECK (char_length(postal_code) <= 100),
    city           TEXT        NOT NULL DEFAULT '' CHECK (char_length(city) <= 100),
    email          TEXT        NOT NULL DEFAULT '' CHECK (char_length(email) <= 254),
    contact_person TEXT        NOT NULL DEFAULT '' CHECK (char_length(contact_person) <= 100),
    phone          TEXT        NOT NULL DEFAULT '' CHECK (char_length(phone) <= 40),
    website_url    TEXT        NOT NULL DEFAULT '' CHECK (char_length(website_url) <= 500),
    internal_notes TEXT        NOT NULL DEFAULT '' CHECK (char_length(internal_notes) <= 2000), -- plain text
    logo_media_id  UUID        REFERENCES media (id) ON DELETE SET NULL,
    level_id       BIGINT      REFERENCES sponsor_levels (id) ON DELETE SET NULL,
    is_active      BOOLEAN     NOT NULL DEFAULT true,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sponsors_name_key ON sponsors (lower(name));

-- Orga: manage sponsors
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'sponsors.manage' FROM roles WHERE name = 'Orga';
