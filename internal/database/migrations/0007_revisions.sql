-- Versions of news and articles (package internal/revisions): on every
-- save with changes, a complete state – title, text and
-- settings as language-neutral pairs – so that changes can be traced and
-- earlier states restored.
CREATE TABLE revisions (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind       TEXT        NOT NULL CHECK (kind IN ('news', 'article')),
    entity_id  BIGINT      NOT NULL, -- news.id or articles.id
    version    INTEGER     NOT NULL, -- consecutive per entry, starting at 1
    title      TEXT        NOT NULL,
    body       TEXT        NOT NULL,
    -- Settings as stored values, e.g. {"status": "published"}; the version
    -- list turns them into labels (revisions.Config.DescribeSetting)
    settings   JSONB       NOT NULL DEFAULT '{}',
    created_by BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, entity_id, version)
);

-- ---------- Seed data ----------

-- The prepared news and articles start with their state as version 1. The
-- settings must look exactly like in revisionSnapshot()
-- (internal/news/revisions.go, internal/articles/revisions.go), otherwise the
-- first unchanged save would show a phantom change. Times in UTC as RFC 3339
-- (Go: time.RFC3339, without fractions of a second).
INSERT INTO revisions (kind, entity_id, version, title, body, settings, created_by, created_at)
SELECT 'news', n.id, 1, n.title, n.body,
       jsonb_build_object(
           'published_at', CASE WHEN n.published_at IS NULL THEN 'draft'
               ELSE to_char(n.published_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') END,
           'is_pinned', CASE WHEN n.is_pinned THEN 'true' ELSE 'false' END),
       n.author_id, n.created_at
FROM news n;

INSERT INTO revisions (kind, entity_id, version, title, body, settings, created_by, created_at)
SELECT 'article', a.id, 1, a.title, a.body,
       jsonb_build_object(
           'status', CASE WHEN a.is_published THEN 'published' ELSE 'draft' END,
           'address', '/articles/' || a.slug)
       || CASE WHEN a.placement = 'none' THEN '{}'::jsonb
               ELSE jsonb_build_object('placement', a.placement)
          END,
       a.updated_by, a.created_at
FROM articles a;
