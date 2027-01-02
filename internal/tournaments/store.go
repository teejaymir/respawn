// Database access for tournaments: templates with versions, tournaments, teams,
// entries (persons who paid tokens) and the matches of the bracket.
//
// Everything that checks rules across several rows (registration, start, results)
// runs in a transaction with FOR UPDATE on the tournament row – otherwise two
// concurrent requests could together break a rule (e.g. exceed the
// team limit). Lock order everywhere: tournament → registration in the
// event (event_attendees, protects the token budget across all tournaments) →
// account that acts (lockActor) → teams, matches and submissions.

package tournaments

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/attendance"
	"respawn/internal/database"
)

// Store wraps all SQL queries of the tournaments.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// maxListedEntries caps the lists of the log and of highscore submissions: a
// highscore tournament over a weekend can collect any number of attempts. The
// store reads one row more to know whether there are older ones; the page then
// says that only the newest are shown.
const maxListedEntries = 1000

// limitSQL returns the LIMIT clause for maxListedEntries + 1 rows as the parameter
// after the given arguments (the condition uses $1 … $n), so that no number is
// written into the SQL text.
func limitSQL(arguments []any) (string, []any) {
	return ` LIMIT $` + strconv.Itoa(len(arguments)+1), append(arguments, maxListedEntries+1)
}

// cutToListLimit shortens rows read with limitSQL to maxListedEntries and
// reports whether there were more.
func cutToListLimit[T any](rows []T) ([]T, bool) {
	if len(rows) > maxListedEntries {
		return rows[:maxListedEntries], true
	}
	return rows, false
}

// ---------- Event data ----------

// GetEventInfo reads the event data for tournaments; ErrEventNotFound.
func (s *Store) GetEventInfo(ctx context.Context, eventID int64) (EventInfo, error) {
	return getEventInfo(ctx, s.db, eventID)
}

// getEventInfo reads the event data inside or outside a transaction.
func getEventInfo(ctx context.Context, connection database.Querier, eventID int64) (EventInfo, error) {
	var event EventInfo
	var entryFeeCents int
	err := connection.QueryRow(ctx, `
		SELECT id, name, starts_at, ends_at, max_tournament_tokens, entry_fee_cents, can_orga_join_tournaments
		FROM events WHERE id = $1`, eventID).
		Scan(&event.ID, &event.Name, &event.StartsAt, &event.EndsAt, &event.MaxTournamentTokens, &entryFeeCents,
			&event.Rules.CanOrgaJoinTournaments)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventInfo{}, ErrEventNotFound
	}
	event.Rules.IsFree = attendance.IsFree(entryFeeCents)
	return event, err
}

// ViewerStatus returns the registration status of the user in the event (empty = not registered).
func (s *Store) ViewerStatus(ctx context.Context, eventID, userID int64) (string, error) {
	var attendeeStatus string
	err := s.db.QueryRow(ctx, `SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2`,
		eventID, userID).Scan(&attendeeStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return attendeeStatus, err
}

// spentTokensSQL returns the tokens a person has spent in an event (sum of
// all tournament entries, 0 without entries) as a subquery. The arguments are
// SQL expressions for the event ID and the account ID (a column or a parameter),
// never user input.
func spentTokensSQL(eventIDSQL, userIDSQL string) string {
	return `COALESCE((SELECT sum(tokens_paid) FROM tournament_entries
		WHERE event_id = ` + eventIDSQL + ` AND user_id = ` + userIDSQL + `), 0)`
}

// TokenBalance returns the tokens spent in the event (sum of all
// tournament entries) and the budget of the event.
func (s *Store) TokenBalance(ctx context.Context, eventID, userID int64) (spent, maxTokens int, err error) {
	err = s.db.QueryRow(ctx, `
		SELECT `+spentTokensSQL("$1", "$2")+`, max_tournament_tokens
		FROM events WHERE id = $1`, eventID, userID).Scan(&spent, &maxTokens)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, ErrEventNotFound
	}
	return spent, maxTokens, err
}
