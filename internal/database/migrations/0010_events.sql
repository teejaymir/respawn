-- Events and registrations (package internal/events).
--
-- An event has a name and a time period. Whether it is upcoming, currently running
-- or over follows from starts_at/ends_at and the current time –
-- without a background job.

-- ---------- Events ----------

CREATE TABLE events (
    id                    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name                  TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    starts_at             TIMESTAMPTZ NOT NULL,
    ends_at               TIMESTAMPTZ NOT NULL,
    -- Registration rules; no default value, so that every event must specify them
    max_participants      INTEGER     NOT NULL CHECK (max_participants BETWEEN 1 AND 10000),
    min_age               INTEGER     NOT NULL CHECK (min_age BETWEEN 0 AND 99), -- 0 = no minimum age
    registration_opens_at TIMESTAMPTZ, -- empty = registration open immediately
    -- Optional: location and one of its seating plans (address public on the event card)
    location_id           BIGINT      REFERENCES locations (id) ON DELETE RESTRICT,
    seating_plan_id       BIGINT,
    -- Tournaments (package internal/tournaments, 0012_tournaments): token budget per
    -- person and whether the orga may take part in tournaments. They are here because they
    -- belong to the event and are edited together with it.
    max_tournament_tokens     INTEGER NOT NULL DEFAULT 10 CHECK (max_tournament_tokens BETWEEN 0 AND 1000),
    can_orga_join_tournaments BOOLEAN NOT NULL DEFAULT false,
    -- Entry fee in cents (EUR); 0 = free, no online payment. Payments keep their own amount
    -- (event_payments.amount_cents, 0019_payments), so a later change does not touch them.
    entry_fee_cents       INTEGER     NOT NULL DEFAULT 0 CHECK (entry_fee_cents BETWEEN 0 AND 100000),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at),
    -- The composite foreign key ensures that the seating plan belongs to the
    -- location (MATCH SIMPLE: without a seating plan nothing is checked).
    -- RESTRICT: what an event uses cannot be deleted.
    FOREIGN KEY (seating_plan_id, location_id) REFERENCES seating_plans (id, location_id) ON DELETE RESTRICT
);

-- Home page and /events query "not finished yet"
CREATE INDEX events_ends_at_idx ON events (ends_at);

-- ---------- Registrations ----------

-- Who takes part in which event. If an event or an account is deleted,
-- its registrations disappear with it.
--
-- Status: registered (angemeldet), paid (bezahlt – only this status takes
-- a seat), orga (belongs to the orga, does not count toward the limit).
CREATE TABLE event_attendees (
    event_id   BIGINT      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    status     TEXT        NOT NULL DEFAULT 'registered' CHECK (status IN ('registered', 'paid', 'orga')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(), -- time of the registration
    PRIMARY KEY (event_id, user_id)
);

-- "For which events is this user registered?" (cards on the home page)
CREATE INDEX event_attendees_user_idx ON event_attendees (user_id);

-- Orga: manage events and view registrations
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'events.manage' FROM roles WHERE name = 'Orga';
