-- Tournament schedule: a changeover time between the rounds, breaks in the schedule, an optional
-- round time per tournament (overriding the template version) and the new status "drawn".
-- Existing rows need no data change: NULL override, no changeover and no breaks give the times
-- they had before.

-- ---------- Round time and changeover ----------

-- round_minutes overrides the round time of the template version; NULL = use the version's value
ALTER TABLE tournaments ADD COLUMN round_minutes INTEGER
    CONSTRAINT tournaments_round_minutes_check CHECK (round_minutes BETWEEN 5 AND 600);

-- changeover_minutes is added between two rounds (not after a break)
ALTER TABLE tournaments ADD COLUMN changeover_minutes INTEGER NOT NULL DEFAULT 0
    CONSTRAINT tournaments_changeover_minutes_check CHECK (changeover_minutes BETWEEN 0 AND 120);

-- ---------- Status ----------

-- The unnamed check of 0012 is replaced by a named one that also allows "drawn"
-- (teams drawn into the schedule, not yet started).
ALTER TABLE tournaments DROP CONSTRAINT tournaments_status_check;
ALTER TABLE tournaments ADD CONSTRAINT tournaments_status_check
    CHECK (status IN ('registration', 'drawn', 'running', 'finished', 'cancelled'));

-- ---------- Breaks ----------

-- A break is a period in which no round may run; rounds that would reach into it
-- start after its end.
CREATE TABLE tournament_breaks (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tournament_id BIGINT      NOT NULL REFERENCES tournaments (id) ON DELETE CASCADE,
    name          TEXT        NOT NULL DEFAULT '' CHECK (char_length(name) <= 60),
    starts_at     TIMESTAMPTZ NOT NULL,
    ends_at       TIMESTAMPTZ NOT NULL,
    CHECK (ends_at > starts_at)
);

CREATE INDEX tournament_breaks_tournament_idx ON tournament_breaks (tournament_id);
