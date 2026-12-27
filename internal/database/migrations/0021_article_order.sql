-- Order of articles (package internal/articles, issue #66): one common order
-- for all articles, used by Admin → Artikel, /info, the Infos menu and the
-- footer. The orga changes it via drag & drop; new articles go to the end.
--
-- First migration that adds to an existing area instead of editing it in place:
-- the demo system can no longer be reset, so its data must carry over.

ALTER TABLE articles ADD COLUMN position INTEGER NOT NULL DEFAULT 0;

-- Existing articles keep the order they were shown in so far (alphabetical by
-- title), so nothing moves on the site until the orga sorts them.
UPDATE articles a SET position = numbered.new_position
FROM (SELECT id, row_number() OVER (ORDER BY lower(title), id) AS new_position FROM articles) numbered
WHERE a.id = numbered.id;

-- Every list of articles is sorted by position (ties by id).
CREATE INDEX articles_position_idx ON articles (position, id);
