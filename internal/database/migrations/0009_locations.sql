-- Locations and seating plans (package internal/locations). Events refer to them
-- (see 0010_events).

-- ---------- Locations ----------

CREATE TABLE locations (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    street      TEXT        NOT NULL, -- street and house number
    postal_code TEXT        NOT NULL,
    city        TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX locations_name_key ON locations (lower(name));

-- ---------- Seating plans ----------

-- Seating plan: grid width × height; cells contains only cells that are not floor:
-- [{"x":0,"y":0,"type":"wall"}, {"x":3,"y":1,"type":"arrow","direction":"up"}, {"x":5,"y":2,"type":"label","text":"L"}]
-- Walls have no direction: the editor connects them straight and diagonally with
-- their neighboring walls. seat_count is counted when saving (for lists,
-- without evaluating JSON).
--
-- seat_groups: groups for seats in the order of the editor, e.g.
-- [{"name":"A","numbering":"rows"},{"name":"B","numbering":"columns"}]. Which
-- seat belongs to which group and what number it has is stored in cells
-- (fields "group" and "number" for type "seat").
CREATE TABLE seating_plans (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    location_id BIGINT      NOT NULL REFERENCES locations (id) ON DELETE CASCADE,
    name        TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    width       INTEGER     NOT NULL CHECK (width BETWEEN 5 AND 120),
    height      INTEGER     NOT NULL CHECK (height BETWEEN 5 AND 120),
    cells       JSONB       NOT NULL DEFAULT '[]',
    seat_groups JSONB       NOT NULL DEFAULT '[]',
    seat_count  INTEGER     NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (id, location_id) -- target of the composite foreign key from events
);
CREATE UNIQUE INDEX seating_plans_name_key ON seating_plans (location_id, lower(name));

-- Orga: manage locations and seating plans
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'locations.manage' FROM roles WHERE name = 'Orga';
