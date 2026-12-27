-- Restricted events (issue #156): the orga can limit an event to the holders of selected roles.
-- Who may see such an event is decided in package internal/eventaccess.

-- ---------- Flag on the event ----------

-- Existing events stay public. A flag of its own instead of "has rows in event_visible_roles":
-- deleting the last selected role must not turn a restricted event public.
ALTER TABLE events ADD COLUMN is_restricted BOOLEAN NOT NULL DEFAULT false;

-- ---------- Roles that see it ----------

-- Only read while is_restricted is set. Without a row the event is visible to the orga and to
-- the registered people alone.
CREATE TABLE event_visible_roles (
    event_id BIGINT NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    role_id  BIGINT NOT NULL REFERENCES roles (id) ON DELETE CASCADE,
    PRIMARY KEY (event_id, role_id)
);
CREATE INDEX event_visible_roles_role_idx ON event_visible_roles (role_id);
