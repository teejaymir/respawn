-- Media library (package internal/media): details about the images. The files themselves
-- live in the file system under MEDIA_DIR (original, web view, thumbnail).

-- ---------- Images ----------

CREATE TABLE media (
    id                     UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Kind: normal images have three variants, favicons only one square PNG file
    kind                   TEXT        NOT NULL DEFAULT 'image' CHECK (kind IN ('image', 'favicon')),
    filename               TEXT        NOT NULL, -- original file name (for display only)
    content_type           TEXT        NOT NULL, -- original
    size                   INTEGER     NOT NULL, -- original in bytes
    width                  INTEGER     NOT NULL,
    height                 INTEGER     NOT NULL,
    web_content_type       TEXT        NOT NULL,
    web_size               INTEGER     NOT NULL, -- web view in bytes
    thumbnail_content_type TEXT        NOT NULL,
    thumbnail_size         INTEGER     NOT NULL, -- thumbnail in bytes
    sha256                 TEXT        NOT NULL, -- checksum of the original
    uploaded_by            BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------- Tags ----------

-- Tags: assigned manually or derived automatically from usages (is_auto = true).
CREATE TABLE media_tags (
    media_id UUID    NOT NULL REFERENCES media (id) ON DELETE CASCADE,
    tag      TEXT    NOT NULL,
    is_auto  BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (media_id, tag)
);

CREATE INDEX media_tags_tag_idx ON media_tags (tag);

-- ---------- Usages ----------

-- Where an image is used (news, article, album, banner …). The using area enters the
-- area and label when saving, so that the media library
-- does not need to know the tables of other areas. source_type is at the same time
-- assigned as an automatic tag; used images are protected against
-- deletion.
CREATE TABLE media_usages (
    media_id    UUID   NOT NULL REFERENCES media (id) ON DELETE CASCADE,
    source_type TEXT   NOT NULL, -- e.g. "news", "article", "gallery"
    source_id   BIGINT NOT NULL,
    title       TEXT   NOT NULL, -- name of the source, e.g. the article title; the
                                 -- label shown in the library comes from message
                                 -- media.usage_label (source_type + title)
    url         TEXT   NOT NULL, -- edit page of the source
    PRIMARY KEY (media_id, source_type, source_id)
);

CREATE INDEX media_usages_source_idx ON media_usages (source_type, source_id);

-- ---------- Permissions ----------

-- Orga: view the media library, upload and manage images
INSERT INTO role_permissions (role_id, permission)
SELECT id, permission FROM roles, unnest(ARRAY['media.view', 'media.upload', 'media.manage']) AS permission
WHERE name = 'Orga';
