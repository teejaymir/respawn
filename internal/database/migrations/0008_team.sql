-- Team (package internal/team).
--
-- Who belongs to the team follows from the roles (column roles.is_team, created
-- with the role table in 0001_accounts): every active user with
-- at least one such role counts as part of the team.

-- Details for the team page, maintained under Admin → Team. A row is only created
-- once someone enters details or changes the order; if someone leaves
-- the team, the row is kept (if the person returns, everything is back).
-- The shared team photo is stored in site_settings (team.photo_media_id, team.photo_caption).
CREATE TABLE team_profiles (
    user_id        BIGINT      PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    task           TEXT        NOT NULL DEFAULT '', -- task/function, e.g. "Netzwerk"
    photo_media_id UUID        REFERENCES media (id) ON DELETE SET NULL,
    position       INTEGER,                         -- order; empty = at the end
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Orga: manage the team
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'team.manage' FROM roles WHERE name = 'Orga';
