-- Articles (package internal/articles): permanent texts without a
-- publication date (imprint, terms, privacy, FAQ …), reachable
-- under /articles/<slug>.
CREATE TABLE articles (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug         TEXT        NOT NULL CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 80),
    title        TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    body         TEXT        NOT NULL DEFAULT '', -- Markdown
    is_published BOOLEAN     NOT NULL DEFAULT false,
    -- Where the article is linked: nowhere, in the footer next to the copyright
    -- or in the dropdown of the menu item "Infos". Drafts never appear.
    placement    TEXT        NOT NULL DEFAULT 'none' CHECK (placement IN ('none', 'footer', 'info_menu')),
    updated_by   BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now() -- appears as "Zuletzt aktualisiert"
);

-- The name is translated in articles.mapSlugViolation ("Kurzadresse vergeben").
CREATE UNIQUE INDEX articles_slug_key ON articles (slug);

-- ---------- Seed data ----------

-- Prepared articles, already published and linked: this way one sees right
-- away, during setup, how articles, footer and the Infos menu work together.
INSERT INTO articles (slug, title, body, is_published, placement) VALUES
    ('impressum',   'Impressum',            '_Dieser Text muss noch geschrieben werden._', true, 'footer'),
    ('agb',         'AGBs',                 '_Dieser Text muss noch geschrieben werden._', true, 'footer'),
    ('disclaimer',  'Disclaimer',           '_Dieser Text muss noch geschrieben werden._', true, 'footer'),
    ('datenschutz', 'Datenschutzerklärung', '_Dieser Text muss noch geschrieben werden._', true, 'footer'),
    ('faq',         'FAQ',                  '_Dieser Text muss noch geschrieben werden._', true, 'info_menu');
