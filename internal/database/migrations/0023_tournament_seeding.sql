-- Seeding of tournaments (package internal/tournaments, issue #27): before the start the
-- orga may rank the strongest teams (1, 2, 3 …). The start places them by standard seeding
-- (knockout brackets), spreads them over the groups in snake order or pairs the first Swiss
-- round top half against bottom half; all other teams are drawn as before.
--
-- seeding_position is an ordering key, not the final rank: the start and the preview rank
-- the seeded teams that still take part (complete, not disqualified) by
-- ORDER BY seeding_position, id – a gap left by a removed team needs no renumbering.
-- NULL = not seeded, so every existing team behaves exactly as before.
-- Not to be confused with seed, the draw number the start assigns (last tie-break of the
-- tables).

ALTER TABLE tournament_teams ADD COLUMN seeding_position INTEGER CHECK (seeding_position >= 1);

-- One team per position and tournament. Checked at commit, not per row: saving a new
-- order renumbers all seeded teams in one UPDATE, and swapping 1 and 2 would collide
-- halfway with an immediate check. NULLs are distinct, so unseeded teams never collide.
ALTER TABLE tournament_teams ADD CONSTRAINT tournament_teams_seeding_position_key
    UNIQUE (tournament_id, seeding_position) DEFERRABLE INITIALLY DEFERRED;
