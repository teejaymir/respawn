-- Support tickets (package internal/support): members write tickets and read the
-- answers, the orga (permission support.manage) sees all tickets under Admin → Support,
-- assigns them, answers, writes internal notes and sets the status.
--
-- Texts are plain text with line breaks (no Markdown, no images). The database stores
-- no finished UI texts: the ticket history keeps action + parameters, the templates
-- build the sentence ("orga01 hat das Ticket orga02 zugewiesen").
--
-- Notifications about tickets (Discord, e-mail) are their own area: 0017_notifications.sql.

-- ---------- Categories ----------

-- Maintained under Admin → Support → Kategorien. Only active categories are offered when
-- writing a ticket; deleting a category keeps its tickets ("ohne Kategorie").
-- sort_order determines the order (smaller = further up).
CREATE TABLE support_categories (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    description TEXT        NOT NULL DEFAULT '' CHECK (char_length(description) <= 300),
    sort_order  INTEGER     NOT NULL DEFAULT 0 CHECK (sort_order BETWEEN 0 AND 999),
    is_active   BOOLEAN     NOT NULL DEFAULT true,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX support_categories_name_key ON support_categories (lower(name));

-- Start contents, editable afterwards
INSERT INTO support_categories (name, description, sort_order) VALUES
    ('Technik & Netzwerk',    'Probleme mit Netzwerk, Strom oder dem Rechner am Platz.', 1),
    ('Anmeldung & Bezahlung', 'Fragen zur Anmeldung, zum Bezahlen und zum Platz.',        2),
    ('Turniere',              'Fragen zu Turnieren, Teams und Ergebnissen.',              3),
    ('Sonstiges',             'Alles andere.',                                            4);

-- ---------- Tickets ----------

-- Status: open (Offen – the orga has to act), waiting (Wartet auf Antwort – the orga
-- answered publicly), closed (Erledigt). closed_at is set exactly while closed.
-- last_activity_at is the time of the last thing the author can see (public post,
-- status change); the lists sort by it. Internal notes do not move it, so the order of
-- the member's list reveals nothing about them.
-- Deleting the author deletes the ticket; a deleted assignee, category or event only
-- empties the reference.
CREATE TABLE support_tickets (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    author_user_id   BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    subject          TEXT        NOT NULL CHECK (char_length(subject) BETWEEN 3 AND 150),
    category_id      BIGINT      REFERENCES support_categories (id) ON DELETE SET NULL,
    event_id         BIGINT      REFERENCES events (id) ON DELETE SET NULL,
    status           TEXT        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'waiting', 'closed')),
    assignee_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_activity_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_at        TIMESTAMPTZ,
    CHECK ((status = 'closed') = (closed_at IS NOT NULL))
);

-- Tabs of the orga list: "Alle offenen"/"Erledigt" (status), "Mir zugewiesen"
-- (assignee), "Meine Tickets" of a member (author) – each sorted by last activity
CREATE INDEX support_tickets_status_idx ON support_tickets (status, last_activity_at DESC);
CREATE INDEX support_tickets_assignee_idx ON support_tickets (assignee_user_id, last_activity_at DESC);
CREATE INDEX support_tickets_author_idx ON support_tickets (author_user_id, last_activity_at DESC);

-- ---------- Posts ----------

-- The first post is the text of the ticket. Internal notes are only visible to the orga
-- and are never loaded for the member pages. A deleted author keeps the post
-- ("Gelöschtes Konto").
CREATE TABLE support_ticket_posts (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ticket_id        BIGINT      NOT NULL REFERENCES support_tickets (id) ON DELETE CASCADE,
    author_user_id   BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    is_internal_note BOOLEAN     NOT NULL DEFAULT false,
    body             TEXT        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 5000),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX support_ticket_posts_ticket_idx ON support_ticket_posts (ticket_id, created_at);

-- ---------- History ----------

-- Changes that are not posts: assignment, status, category and event. Stored as action
-- plus the new value in the matching column; the template builds the sentence.
-- NULL in the value column means "none" (unassigned is its own action) or a value
-- that has been deleted in the meantime.
CREATE TABLE support_ticket_events (
    id               BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ticket_id        BIGINT      NOT NULL REFERENCES support_tickets (id) ON DELETE CASCADE,
    actor_user_id    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    action           TEXT        NOT NULL
        CHECK (action IN ('assigned', 'unassigned', 'status_changed', 'category_changed', 'event_changed')),
    assignee_user_id BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    status           TEXT        CHECK (status IN ('open', 'waiting', 'closed')),
    category_id      BIGINT      REFERENCES support_categories (id) ON DELETE SET NULL,
    event_id         BIGINT      REFERENCES events (id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX support_ticket_events_ticket_idx ON support_ticket_events (ticket_id, created_at);

-- ---------- Read markers ----------

-- When a user last opened a ticket: posts of others after read_at mark the ticket as
-- "Neu" in the lists (for the author only public posts count).
CREATE TABLE support_ticket_reads (
    ticket_id BIGINT      NOT NULL REFERENCES support_tickets (id) ON DELETE CASCADE,
    user_id   BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    read_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, user_id)
);

-- ---------- Permission ----------

-- Orga: see and handle all tickets, maintain categories
INSERT INTO role_permissions (role_id, permission)
SELECT id, 'support.manage' FROM roles WHERE name = 'Orga';
