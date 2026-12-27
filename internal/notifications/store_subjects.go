// Database access to the subjects of the messages: the row locks on them, and which teams and matches of a locked
// tournament still exist.
//
// Why the locks: a row of notification_messages refers to its subject (tournament, ticket, payment,
// event, news post) and to its recipient. PostgreSQL would lock the recipient first; deleting an account or an
// event locks the subjects before the accounts (internal/userdeletion/locks.go,
// events.Store.Delete). So every transaction that queues messages locks the subject before its first
// INSERT, in the mode of a foreign key (FOR KEY SHARE: the subject can be changed, but not deleted).
//
// Between finding a subject and locking it, somebody may have deleted it. Every lock therefore reports what still
// exists, and the caller leaves the rest out: a foreign key error would end the whole run and keep every other
// announcement waiting.

package notifications

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments"
)

// lockSubjectsInTx runs query, which locks rows by the IDs in $1 ascending and returns their IDs, and reports which
// of them still exist.
func lockSubjectsInTx(ctx context.Context, tx pgx.Tx, query string, subjectIDs []int64) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, query, subjectIDs)
	if err != nil {
		return nil, err
	}
	return collectIDSet(rows)
}

// collectIDSet reads rows of one ID each into a set.
func collectIDSet(rows pgx.Rows) (map[int64]bool, error) {
	isIncluded := map[int64]bool{}
	var id int64
	_, err := pgx.ForEachRow(rows, []any{&id}, func() error {
		isIncluded[id] = true
		return nil
	})
	return isIncluded, err
}

// collectPairingSet reads rows of a match and its two teams into a set.
func collectPairingSet(rows pgx.Rows) (map[pairing]bool, error) {
	isIncluded := map[pairing]bool{}
	var found pairing
	_, err := pgx.ForEachRow(rows, []any{&found.MatchID, &found.Team1ID, &found.Team2ID}, func() error {
		isIncluded[found] = true
		return nil
	})
	return isIncluded, err
}

// lockTournamentsInTx locks tournaments, ascending by ID, before their messages or
// announcements are inserted, and reports which of them still exist.
func lockTournamentsInTx(ctx context.Context, tx pgx.Tx, tournamentIDs ...int64) (map[int64]bool, error) {
	return lockSubjectsInTx(ctx, tx, `SELECT id FROM tournaments WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, tournamentIDs)
}

// lockEventsInTx is lockTournamentsInTx for events.
func lockEventsInTx(ctx context.Context, tx pgx.Tx, eventIDs ...int64) (map[int64]bool, error) {
	return lockSubjectsInTx(ctx, tx, `SELECT id FROM events WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, eventIDs)
}

// lockNewsInTx is lockTournamentsInTx for a news post.
func lockNewsInTx(ctx context.Context, tx pgx.Tx, newsID int64) (bool, error) {
	isExisting, err := lockSubjectsInTx(ctx, tx, `SELECT id FROM news WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, []int64{newsID})
	return isExisting[newsID], err
}

// lockTournamentForTeamChangeInTx locks the tournament of a team change and reports whether it still exists.
// Unlike lockTournamentsInTx (FOR KEY SHARE) it lets only one team change at a time into the queue
// (FOR NO KEY UPDATE): two of them could otherwise not see each other's rows, and both messages would wait.
// Whoever dissolves a team holds the tournament as well, so a team found afterwards stays until the end of tx.
func lockTournamentForTeamChangeInTx(ctx context.Context, tx pgx.Tx, tournamentID int64) (bool, error) {
	result, err := tx.Exec(ctx, `SELECT 1 FROM tournaments WHERE id = $1 FOR NO KEY UPDATE`, tournamentID)
	return err == nil && result.RowsAffected() > 0, err
}

// lockTicketInTx is lockTournamentsInTx for a ticket.
func lockTicketInTx(ctx context.Context, tx pgx.Tx, ticketID int64) (bool, error) {
	isExisting, err := lockSubjectsInTx(ctx, tx, `SELECT id FROM support_tickets WHERE id = ANY($1) ORDER BY id FOR KEY SHARE`, []int64{ticketID})
	return isExisting[ticketID], err
}

// lockEventPaymentsInTx locks the payments that messages name, directly or through a share, before their event –
// the order of a payment completion. Nobody deletes a payment or a share alone, only together with the event
// (cascade): whether they still exist, the lock on the event says afterwards.
func lockEventPaymentsInTx(ctx context.Context, tx pgx.Tx, messages []newMessage) error {
	var paymentIDs, shareIDs []int64
	for _, message := range messages {
		if message.EventPaymentID != nil {
			paymentIDs = append(paymentIDs, *message.EventPaymentID)
		}
		if message.EventPaymentShareID != nil {
			shareIDs = append(shareIDs, *message.EventPaymentShareID)
		}
	}
	if len(paymentIDs) == 0 && len(shareIDs) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM event_payments
		WHERE id = ANY($1) OR id IN (SELECT payment_id FROM event_payment_shares WHERE id = ANY($2))
		ORDER BY id FOR KEY SHARE`, paymentIDs, shareIDs)
	return err
}

// ---------- Teams and matches of a locked tournament ----------

// Both functions below read in a statement of their own after the lock on the tournament, and what they find stays
// until the end of tx: whoever deletes teams or matches or changes a pairing (dissolving a team, starting, swapping,
// resetting) holds the tournament FOR UPDATE meanwhile (lockTournament in internal/tournaments/store_tournaments.go).

// listExistingTeamsInTx reports which of the teams are still in the tournament.
func listExistingTeamsInTx(ctx context.Context, tx pgx.Tx, tournamentID int64, teamIDs ...int64) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM tournament_teams WHERE tournament_id = $1 AND id = ANY($2)`, tournamentID, teamIDs)
	if err != nil {
		return nil, err
	}
	return collectIDSet(rows)
}

// listExistingPairingsInTx returns which pairings of the matches still stand, each match looked up in its own
// tournament; a match that is gone, lost a team or is paired differently is missing.
func listExistingPairingsInTx(ctx context.Context, tx pgx.Tx, matches []tournaments.PlayableMatch) (map[pairing]bool, error) {
	matchIDs, tournamentIDs := make([]int64, len(matches)), make([]int64, len(matches))
	for i, match := range matches {
		matchIDs[i], tournamentIDs[i] = match.MatchID, match.TournamentID
	}
	rows, err := tx.Query(ctx, `
		SELECT existing.id, existing.team1_id, existing.team2_id
		FROM unnest($1::bigint[], $2::bigint[]) AS found (match_id, tournament_id)
		JOIN tournament_matches existing ON existing.id = found.match_id AND existing.tournament_id = found.tournament_id
		WHERE existing.team1_id IS NOT NULL AND existing.team2_id IS NOT NULL`, matchIDs, tournamentIDs)
	if err != nil {
		return nil, err
	}
	return collectPairingSet(rows)
}
