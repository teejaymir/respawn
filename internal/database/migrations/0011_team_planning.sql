-- Team planning per event (package internal/teamplan): attendance grid and
-- shift plan for members with registration status "orga".

-- ---------- Attendance ----------

-- Attendance window and block length; one row = team planning created.
CREATE TABLE team_plans (
    event_id           BIGINT      PRIMARY KEY REFERENCES events (id) ON DELETE CASCADE,
    presence_starts_at TIMESTAMPTZ NOT NULL,
    presence_ends_at   TIMESTAMPTZ NOT NULL,
    block_hours        INTEGER     NOT NULL DEFAULT 2 CHECK (block_hours IN (1, 2, 3, 4, 6, 12)),
    CHECK (presence_ends_at > presence_starts_at)
);

-- Ticked blocks (start of the block). The foreign key to the registration
-- also deletes the attendance when someone withdraws or is removed.
CREATE TABLE team_presence (
    event_id    BIGINT      NOT NULL,
    user_id     BIGINT      NOT NULL,
    block_start TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (event_id, user_id, block_start),
    FOREIGN KEY (event_id, user_id) REFERENCES event_attendees (event_id, user_id) ON DELETE CASCADE
);

-- ---------- Shifts ----------

-- Shift type: name, length and number of people as a suggestion for new shifts.
CREATE TABLE shift_types (
    id               BIGINT  GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id         BIGINT  NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    name             TEXT    NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    duration_minutes INTEGER NOT NULL CHECK (duration_minutes BETWEEN 15 AND 1440),
    capacity         INTEGER NOT NULL CHECK (capacity BETWEEN 1 AND 50)
);
CREATE UNIQUE INDEX shift_types_name_key ON shift_types (event_id, lower(name));

-- Single shift of a shift type with its own number of people (end = start +
-- length, stored along for queries).
CREATE TABLE shifts (
    id            BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    shift_type_id BIGINT      NOT NULL REFERENCES shift_types (id) ON DELETE CASCADE,
    starts_at     TIMESTAMPTZ NOT NULL,
    ends_at       TIMESTAMPTZ NOT NULL,
    capacity      INTEGER     NOT NULL CHECK (capacity BETWEEN 1 AND 50),
    CHECK (ends_at > starts_at)
);

-- Who is in which shift. event_id is included so that the foreign key
-- references the registration (withdraw → shift entries removed).
CREATE TABLE shift_assignments (
    shift_id   BIGINT      NOT NULL REFERENCES shifts (id) ON DELETE CASCADE,
    event_id   BIGINT      NOT NULL,
    user_id    BIGINT      NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (shift_id, user_id),
    FOREIGN KEY (event_id, user_id) REFERENCES event_attendees (event_id, user_id) ON DELETE CASCADE
);
