-- Tournaments (package internal/tournaments): versioned tournament templates, tournaments
-- per event, teams, entries with paid tokens, matches, time slots,
-- log and highscore submissions. Token budget and orga permission are stored
-- on the event (0010_events).
--
-- Modes: single elimination, double elimination, group mode, Swiss system
-- (both optionally with a knockout round) and highscore. Instead of calculating the path of a winner
-- from round and position, every match stores where the winner and
-- loser go (winner_next_…, loser_next_…). This way loser brackets and
-- knockout rounds after groups work too. Matches belong to a stage
-- (stage) and a time slot (time_slot); the start times apply per time slot,
-- because a time slot can contain matches of several stages.

-- ---------- Templates ----------

CREATE TABLE tournament_templates (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Immutable versions; tournaments refer to a version (RESTRICT: a template
-- with a used version cannot be deleted – the CASCADE of the template fails on it).
-- The parameters of the modes belong to the template (like team size and round time), so that
-- they do not depend on the exact number of teams. Each mode reads only its own.
CREATE TABLE tournament_template_versions (
    id                  BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    template_id         BIGINT      NOT NULL REFERENCES tournament_templates (id) ON DELETE CASCADE,
    version             INTEGER     NOT NULL,
    name                TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    rules               TEXT        NOT NULL, -- Markdown
    format              TEXT        NOT NULL DEFAULT 'single_elimination'
        CHECK (format IN ('single_elimination', 'double_elimination', 'swiss', 'groups', 'highscore')),
    team_size           INTEGER     NOT NULL CHECK (team_size BETWEEN 1 AND 10),
    round_minutes       INTEGER     NOT NULL CHECK (round_minutes BETWEEN 5 AND 600),
    -- Draws only in group and Swiss matches, never in knockouts
    allows_draws        BOOLEAN     NOT NULL DEFAULT false,
    -- Knockout brackets except double elimination: third-place match in its own time slot
    -- before the final (e.g. for a live broadcast) instead of at the same time.
    is_third_place_before_final BOOLEAN NOT NULL DEFAULT false,
    -- Group mode: teams per group (the number of groups results at the start)
    group_size          INTEGER     NOT NULL DEFAULT 4 CHECK (group_size BETWEEN 3 AND 8),
    advancing_per_group INTEGER     NOT NULL DEFAULT 2 CHECK (advancing_per_group BETWEEN 1 AND 4),
    -- Swiss system: 0 = automatic (⌈log₂ team count⌉)
    swiss_round_count   INTEGER     NOT NULL DEFAULT 0 CHECK (swiss_round_count BETWEEN 0 AND 10),
    -- Swiss system: teams of the knockout round afterwards, 0 = none (only the final table)
    playoff_team_count  INTEGER     NOT NULL DEFAULT 0
        CHECK (playoff_team_count = 0 OR playoff_team_count BETWEEN 2 AND 64),
    -- Highscore: points = higher is better, time = shorter is better (value in milliseconds)
    score_kind          TEXT        NOT NULL DEFAULT 'points' CHECK (score_kind IN ('points', 'time')),
    -- Highscore: duration of the submission phase. Own field instead of the round time: its
    -- 600 minutes are not enough for competitions over a whole weekend (up to 3 days)
    submission_minutes  INTEGER     NOT NULL DEFAULT 60 CHECK (submission_minutes BETWEEN 5 AND 4320),
    created_by          BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (template_id, version)
);

-- ---------- Tournaments ----------

-- Cancelled tournaments (cancelled) stay visible with their bracket, but are frozen.
CREATE TABLE tournaments (
    id                  BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id            BIGINT      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    template_version_id BIGINT      NOT NULL REFERENCES tournament_template_versions (id) ON DELETE RESTRICT,
    name                TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    starts_at           TIMESTAMPTZ NOT NULL,
    max_teams           INTEGER     NOT NULL CHECK (max_teams BETWEEN 2 AND 256),
    token_cost          INTEGER     NOT NULL CHECK (token_cost BETWEEN 0 AND 100),
    status              TEXT        NOT NULL DEFAULT 'registration'
        CHECK (status IN ('registration', 'running', 'finished', 'cancelled')),
    -- Number of Swiss rounds fixed at the start (NULL in other modes)
    swiss_round_count   INTEGER,
    -- Highscore: end of the submission phase, set at the start (starts_at +
    -- submission_minutes); NULL before the start and in other modes
    submissions_end_at  TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------- Teams and entries ----------

-- Team; with team size 1 exactly one member, name empty (the nickname is shown).
-- join_password: joining only with the password that is generated when founding.
-- Plain text, because the captain must be able to see it at any time; empty with team size 1.
-- Disqualified teams stay in the tournament, marked.
-- seed: randomly assigned draw at the start, last tie-break of the tables.
-- group_number: group of the team (1 = group A), 0 = no group.
CREATE TABLE tournament_teams (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tournament_id   BIGINT      NOT NULL REFERENCES tournaments (id) ON DELETE CASCADE,
    name            TEXT        NOT NULL DEFAULT '' CHECK (char_length(name) <= 40),
    captain_user_id BIGINT      NOT NULL,
    join_password   TEXT        NOT NULL DEFAULT '',
    is_disqualified BOOLEAN     NOT NULL DEFAULT false,
    seed            INTEGER,
    group_number    INTEGER     NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX tournament_teams_name_key ON tournament_teams (tournament_id, lower(name)) WHERE name <> '';

-- Entries = people in the tournament (with paid tokens). They belong to the account,
-- not to the event registration: running and finished tournaments should stay unchanged
-- when someone withdraws from the event. Entries in the registration phase
-- are removed by the code itself (RemoveIneligibleEntries, with a refund of the tokens).
-- event_id is included so that the token budget per event can be summed up directly.
CREATE TABLE tournament_entries (
    tournament_id BIGINT      NOT NULL REFERENCES tournaments (id) ON DELETE CASCADE,
    team_id       BIGINT      NOT NULL REFERENCES tournament_teams (id) ON DELETE CASCADE,
    event_id      BIGINT      NOT NULL,
    user_id       BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tokens_paid   INTEGER     NOT NULL CHECK (tokens_paid >= 0),
    joined_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tournament_id, user_id)
);

-- Members of a team: counted when joining a team and at the start (team size), and searched
-- by Postgres when a team is deleted (ON DELETE CASCADE). The primary key starts with
-- tournament_id and does not help here.
CREATE INDEX tournament_entries_team_idx ON tournament_entries (team_id);
-- Tokens spent per person and event (spentTokensSQL: event_id = … AND user_id = …). user_id
-- comes first so that the same index serves the ON DELETE CASCADE when an account is deleted.
CREATE INDEX tournament_entries_user_event_idx ON tournament_entries (user_id, event_id);

-- ---------- Matches ----------

-- stage: bracket = single elimination; winners/losers/grand_final = double
-- elimination; group, swiss; playoff = knockout round after groups or Swiss rounds;
-- third_place = third-place match of the single-elimination brackets (bracket and playoff).
--
-- status: walkover (kampflos) = the orga decides the winner without points;
-- skipped = return match of the grand final (double elimination), when the team from the
-- winners bracket wins the first final. A draw is confirmed without a
-- winner with equal points – there is no own status for it.
--
-- Where the winner and loser go: match and slot (1 = team 1, 2 = team 2).
-- NULL = nowhere (final; loser in single elimination). SET NULL instead of
-- CASCADE: matches are only deleted per tournament (reset, deletion).
CREATE TABLE tournament_matches (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tournament_id        BIGINT      NOT NULL REFERENCES tournaments (id) ON DELETE CASCADE,
    stage                TEXT        NOT NULL DEFAULT 'bracket'
        CHECK (stage IN ('bracket', 'winners', 'losers', 'grand_final', 'group', 'swiss', 'playoff', 'third_place')),
    group_number         INTEGER     NOT NULL DEFAULT 0,
    round                INTEGER     NOT NULL,                 -- 1 = first round
    position             INTEGER     NOT NULL,                 -- 0-based within the round
    time_slot            INTEGER     NOT NULL,                 -- see tournament_time_slots
    team1_id             BIGINT      REFERENCES tournament_teams (id) ON DELETE SET NULL,
    team2_id             BIGINT      REFERENCES tournament_teams (id) ON DELETE SET NULL,
    score1               INTEGER,
    score2               INTEGER,
    winner_team_id       BIGINT      REFERENCES tournament_teams (id) ON DELETE SET NULL,
    status               TEXT        NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'reported', 'confirmed', 'bye', 'walkover', 'skipped')),
    reported_by_user_id  BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    reported_at          TIMESTAMPTZ,
    -- Note per match, visible to everyone (server/IP, table, time)
    note                 TEXT        NOT NULL DEFAULT '' CHECK (char_length(note) <= 300),
    winner_next_match_id BIGINT      REFERENCES tournament_matches ON DELETE SET NULL,
    winner_next_slot     SMALLINT    CHECK (winner_next_slot IN (1, 2)),
    loser_next_match_id  BIGINT      REFERENCES tournament_matches ON DELETE SET NULL,
    loser_next_slot      SMALLINT    CHECK (loser_next_slot IN (1, 2)),
    -- Round and position are unique only within stage and group
    -- (winners and losers bracket both have a round 1).
    CONSTRAINT tournament_matches_position_key UNIQUE (tournament_id, stage, group_number, round, position),
    -- Reference and slot only exist together
    CONSTRAINT tournament_matches_winner_next_check
        CHECK ((winner_next_match_id IS NULL) = (winner_next_slot IS NULL)),
    CONSTRAINT tournament_matches_loser_next_check
        CHECK ((loser_next_match_id IS NULL) = (loser_next_slot IS NULL))
);

-- Indexes for the foreign keys: when a match is deleted, Postgres searches for the
-- matches that refer to it – without an index that would be a full pass over
-- the whole table per match (a reset deletes up to 255 matches at once).
CREATE INDEX tournament_matches_winner_next_idx ON tournament_matches (winner_next_match_id);
CREATE INDEX tournament_matches_loser_next_idx ON tournament_matches (loser_next_match_id);

-- ---------- Time slots ----------

-- Start per time slot, created at the start (e.g. winners bracket round 2 and
-- losers bracket round 1 at the same time). Own rows instead of a calculation from
-- starts_at + round time, so that the orga can move the schedule from a time slot
-- onwards.
CREATE TABLE tournament_time_slots (
    tournament_id BIGINT      NOT NULL REFERENCES tournaments ON DELETE CASCADE,
    time_slot     INTEGER     NOT NULL,
    starts_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (tournament_id, time_slot)
);

-- ---------- Log ----------

-- Who changed what and when. action names the kind of action, details (JSON)
-- holds its parameters at the time of the action (team names, scores, version
-- numbers – names can change later); the text is built when the log is shown,
-- so the database stores no finished sentence. References
-- to match, team and person become empty on deletion, the entry stays.
CREATE TABLE tournament_log_entries (
    id            BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tournament_id BIGINT      NOT NULL REFERENCES tournaments ON DELETE CASCADE,
    match_id      BIGINT      REFERENCES tournament_matches ON DELETE SET NULL,
    team_id       BIGINT      REFERENCES tournament_teams ON DELETE SET NULL,
    actor_user_id BIGINT      REFERENCES users ON DELETE SET NULL,
    action        TEXT        NOT NULL,
    details       JSONB       NOT NULL DEFAULT '{}',
    reason        TEXT        NOT NULL DEFAULT '' CHECK (char_length(reason) <= 300),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Log of a tournament, newest first.
CREATE INDEX tournament_log_entries_tournament_idx ON tournament_log_entries (tournament_id, created_at DESC);
-- Indexes for the foreign keys (ON DELETE SET NULL): without them every deleted match (a
-- reset deletes up to 255 at once) or team would mean a full pass over the whole log.
CREATE INDEX tournament_log_entries_match_idx ON tournament_log_entries (match_id);
CREATE INDEX tournament_log_entries_team_idx ON tournament_log_entries (team_id);

-- ---------- Highscore submissions ----------

-- Highscore mode: no bracket, the teams submit values (points or time), the
-- orga confirms them, and the best confirmed value per team forms the leaderboard.
-- Every submission of a team is one row (any number of attempts). The
-- accounts only with SET NULL: results stay, even if an account is deleted.
CREATE TABLE tournament_highscore_entries (
    id                   BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tournament_id        BIGINT NOT NULL REFERENCES tournaments ON DELETE CASCADE,
    team_id              BIGINT NOT NULL REFERENCES tournament_teams ON DELETE CASCADE,
    submitted_by_user_id BIGINT REFERENCES users ON DELETE SET NULL,
    -- points or milliseconds
    value                BIGINT NOT NULL CHECK (value >= 0),
    note                 TEXT NOT NULL DEFAULT '' CHECK (char_length(note) <= 300),
    status               TEXT NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted', 'confirmed', 'rejected')),
    submitted_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_by_user_id  BIGINT REFERENCES users ON DELETE SET NULL,
    reviewed_at          TIMESTAMPTZ,
    review_reason        TEXT NOT NULL DEFAULT '' CHECK (char_length(review_reason) <= 300)
);

-- Leaderboard (confirmed) and open submissions per tournament
CREATE INDEX tournament_highscore_entries_status_idx ON tournament_highscore_entries (tournament_id, status);
-- Submissions of a team: searched by Postgres when a team is deleted (ON DELETE CASCADE).
CREATE INDEX tournament_highscore_entries_team_idx ON tournament_highscore_entries (team_id);

-- ---------- Permissions ----------

-- Orga: manage tournaments and templates
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'tournaments.manage' FROM roles WHERE name = 'Orga';
