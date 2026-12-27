-- News (package internal/news).
--
-- The status follows from published_at: empty = draft, in the future =
-- scheduled, otherwise published. This way scheduled news appear without a background job.
CREATE TABLE news (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title        TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    body         TEXT        NOT NULL, -- Markdown
    -- Display name at the time of writing; kept when the account is deleted
    author_name  TEXT        NOT NULL,
    author_id    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    is_pinned    BOOLEAN     NOT NULL DEFAULT false,
    published_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Public overview: pinned first, then newest
CREATE INDEX news_listing_idx ON news (is_pinned DESC, published_at DESC) WHERE published_at IS NOT NULL;

-- ---------- Seed data ----------

INSERT INTO news (title, body, author_name, is_pinned, published_at) VALUES (
    'Willkommen bei Respawn',
    E'Das System ist eingerichtet und läuft.\n\nHier erscheinen ab sofort alle Neuigkeiten rund um die LAN-Party: Anmeldung, Turniere, Sitzplan und Catering folgen nach und nach.',
    'Orga-Team',
    true,
    now()
);

-- Orga: write, edit and delete news
INSERT INTO role_permissions (role_id, permission)
SELECT id, permission FROM roles, unnest(ARRAY['news.create', 'news.edit', 'news.delete']) AS permission
WHERE name = 'Orga';
