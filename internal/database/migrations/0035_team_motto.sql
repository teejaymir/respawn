-- Team motto (issue #123): the one-line "task" of a team member becomes a free "motto" of up to
-- 120 characters shown on the team page. The old tasks (e.g. "Netzwerk") are deliberately not
-- carried over: they were functions, not mottos, so every member starts with an empty motto.

ALTER TABLE team_profiles RENAME COLUMN task TO motto;
UPDATE team_profiles SET motto = '';
