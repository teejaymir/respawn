-- Image gallery (package internal/gallery): albums with explicitly selected
-- images from the media library. Not every image of the media library appears in the
-- gallery – only what is added to an album.

CREATE TABLE gallery_albums (
    id             BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    title          TEXT        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    description    TEXT        NOT NULL DEFAULT '',
    event_date     DATE,                               -- optional: day of the event
    is_published   BOOLEAN     NOT NULL DEFAULT false, -- only the editors see drafts
    cover_media_id UUID        REFERENCES media (id) ON DELETE SET NULL, -- empty = first image
    created_by     BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Images of an album in a fixed order with an optional caption.
-- An image can appear in several albums, but only once per album.
CREATE TABLE gallery_items (
    album_id BIGINT  NOT NULL REFERENCES gallery_albums (id) ON DELETE CASCADE,
    media_id UUID    NOT NULL REFERENCES media (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    caption  TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (album_id, media_id)
);

CREATE INDEX gallery_items_order_idx ON gallery_items (album_id, position);

-- Orga: manage the gallery
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'gallery.manage' FROM roles WHERE name = 'Orga';
