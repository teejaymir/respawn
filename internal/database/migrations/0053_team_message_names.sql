-- "You were removed from the team" survives the end of the team.
--
-- A message about a removal pointed to its team only through team_id, and with ON DELETE CASCADE it disappeared when
-- the team was dissolved before it was sent. The row now carries the name of the team like the message about a
-- dissolved team does (0038), and a deleted team only empties the reference. The other kinds that point to a team
-- (start, next match, new captain) stay as well, but without their team they are outdated and are dropped when sending.

-- ---------- Queue of the notification core ----------

-- The old rule comes first: it allows a team name only for a dissolved team, so filling the names below would fail.
ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_dissolved_team_check;

-- All rows about a removal get the name, also sent and dropped ones: the new rule holds for every row. Their team should
-- exist, because the foreign key deleted the others together with it. A row without one gets an empty name instead of
-- keeping the application from starting.
UPDATE notification_messages message
SET team_name = COALESCE((SELECT team.name FROM tournament_teams team WHERE team.id = message.team_id), '')
WHERE message.kind = 'tournament_member_removed';

-- A name exactly for the two kinds that outlive their team; a dissolved team is never referenced.
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_team_name_check
    CHECK ((kind IN ('tournament_team_dissolved', 'tournament_member_removed')) = (team_name IS NOT NULL)
        AND (kind <> 'tournament_team_dissolved' OR team_id IS NULL));

ALTER TABLE notification_messages DROP CONSTRAINT notification_messages_team_id_fkey;
ALTER TABLE notification_messages ADD CONSTRAINT notification_messages_team_id_fkey
    FOREIGN KEY (team_id) REFERENCES tournament_teams (id) ON DELETE SET NULL;

-- ---------- Indexes ----------

-- Two uses: a team change looks for the messages of its recipients about earlier and later changes of the tournament
-- (listNewerTeamChangesInTx reads sent and dropped ones too, so the state cannot be part of the condition), and the
-- cascade looks for everything about a deleted tournament. Both compare tournament_id, so rows about anything else –
-- above all the circular mails, which are never deleted – stay out of the index.
CREATE INDEX notification_messages_tournament_idx ON notification_messages (tournament_id, recipient_user_id)
    WHERE tournament_id IS NOT NULL;

-- Foreign keys whose parent rows disappear by the dozen in one statement: a reset deletes up to 255 matches, a
-- tournament its teams, a ticket its posts, an account its tickets. For each of them PostgreSQL searched the whole
-- queue, while the tournament or the ticket stays locked. Measured with 100,000 rows of circular mails, before and after:
--   reset of 255 matches       1780 ms    34 ms
--   tournament                 2322 ms    72 ms
--   ticket with 20 posts        159 ms     6 ms
--   account with 20 tickets     207 ms    48 ms
-- A deleted account or event is one search of about 10 ms for its own rows, so recipient_user_id and event_id get no index.
CREATE INDEX notification_messages_match_idx ON notification_messages (match_id) WHERE match_id IS NOT NULL;
CREATE INDEX notification_messages_team_idx ON notification_messages (team_id) WHERE team_id IS NOT NULL;
CREATE INDEX notification_messages_ticket_idx ON notification_messages (ticket_id) WHERE ticket_id IS NOT NULL;
CREATE INDEX notification_messages_ticket_post_idx ON notification_messages (ticket_post_id) WHERE ticket_post_id IS NOT NULL;
