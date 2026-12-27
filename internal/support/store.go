// Database access for support tickets: the lists and pages of the members and the orga, and the events a
// ticket can refer to. store_posts.go has posts, history and read markers, store_changes.go everything that
// writes a ticket, store_categories.go the categories, store_locks.go the row locks.
//
// Object checks live in the SQL: everything a member route loads or changes is limited
// with author_user_id = <member>, and member routes only ever read posts with
// is_internal_note = false.

package support

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/eventaccess"
)

// Store encapsulates all SQL queries of the support area.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Tickets ----------

// Which event a ticket names depends on who reads it: the orga gets every event (ticketColumns with
// ticketTables), a member only one the member may see (ownTicketColumns with ownTicketTables).

// commonTicketColumns are the columns that pgx reads into Ticket by name, without the event and without
// is_unread, which every query adds itself: unreadForMember, unreadForStaff or false.
const commonTicketColumns = `t.id, t.author_user_id, author.nickname AS author_nickname, t.subject, t.category_id,
	COALESCE(category.name, '') AS category_name, t.status, t.assignee_user_id,
	COALESCE(assignee.nickname, '') AS assignee_nickname, t.created_at, t.last_activity_at, t.closed_at`

// commonTicketTables joins a ticket with its author and the optional references except the event.
const commonTicketTables = `support_tickets t
	JOIN users author ON author.id = t.author_user_id
	LEFT JOIN support_categories category ON category.id = t.category_id
	LEFT JOIN users assignee ON assignee.id = t.assignee_user_id`

// ticketColumns and ticketTables are a ticket for the orga and the notifications, with its event.
const (
	ticketColumns = commonTicketColumns + `, t.event_id, COALESCE(event.name, '') AS event_name`
	ticketTables  = commonTicketTables + ` LEFT JOIN events event ON event.id = t.event_id`
)

// ownTicketColumns are a ticket for its author. ID and name of the event come from the join, never from the
// ticket: a restricted event the member may not see (any more, or one the orga set) is missing as a whole.
const ownTicketColumns = commonTicketColumns + `, event.id AS event_id, COALESCE(event.name, '') AS event_name`

// ownTicketTables belongs to ownTicketColumns; $1 and $2 are UserID and SeesAll of the member.
var ownTicketTables = commonTicketTables + ` LEFT JOIN events event ON event.id = t.event_id AND ` + eventaccess.Condition("event", "$1", "$2")

// readMarkerJoin joins the read marker of the viewer ($1).
const readMarkerJoin = ` LEFT JOIN support_ticket_reads viewer_read ON viewer_read.ticket_id = t.id AND viewer_read.user_id = $1`

// unreadForMember: a public post of someone else after the viewer ($1) last opened the
// ticket. Internal notes never count – the member must not learn that they exist.
const unreadForMember = `EXISTS (SELECT 1 FROM support_ticket_posts unread_post
	WHERE unread_post.ticket_id = t.id AND NOT unread_post.is_internal_note
	  AND unread_post.author_user_id IS DISTINCT FROM $1
	  AND unread_post.created_at > COALESCE(viewer_read.read_at, '-infinity')) AS is_unread`

// unreadForStaff: like unreadForMember, but internal notes of other orga members count too.
const unreadForStaff = `EXISTS (SELECT 1 FROM support_ticket_posts unread_post
	WHERE unread_post.ticket_id = t.id
	  AND unread_post.author_user_id IS DISTINCT FROM $1
	  AND unread_post.created_at > COALESCE(viewer_read.read_at, '-infinity')) AS is_unread`

// collectTickets reads the rows of a ticket query.
func collectTickets(rows pgx.Rows, err error) ([]Ticket, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Ticket])
}

// collectTicket reads the only row of a ticket query; ErrNotFound if there is none.
func collectTicket(rows pgx.Rows, err error) (Ticket, error) {
	if err != nil {
		return Ticket{}, err
	}
	ticket, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Ticket])
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	return ticket, err
}

// GetTicket loads any ticket (orga pages); ErrNotFound if it does not exist.
func (s *Store) GetTicket(ctx context.Context, ticketID int64) (Ticket, error) {
	return getTicket(ctx, s.db, ticketID)
}

// getTicket is GetTicket for the pool and for a transaction.
func getTicket(ctx context.Context, q database.Querier, ticketID int64) (Ticket, error) {
	return collectTicket(q.Query(ctx, `SELECT `+ticketColumns+`, false AS is_unread FROM `+ticketTables+` WHERE t.id = $1`, ticketID))
}

// GetOwnTicket loads a ticket of the member; ErrNotFound if it does not exist or
// belongs to someone else (the member must not learn which numbers exist).
func (s *Store) GetOwnTicket(ctx context.Context, member eventaccess.Viewer, ticketID int64) (Ticket, error) {
	return getOwnTicket(ctx, s.db, member, ticketID)
}

// getOwnTicket is GetOwnTicket for the pool and for a transaction.
func getOwnTicket(ctx context.Context, q database.Querier, member eventaccess.Viewer, ticketID int64) (Ticket, error) {
	return collectTicket(q.Query(ctx, `SELECT `+ownTicketColumns+`, false AS is_unread FROM `+ownTicketTables+`
		WHERE t.author_user_id = $1 AND t.id = $3`, member.UserID, member.SeesAll, ticketID))
}

// ListOwnTickets returns one page of the member's tickets, the most recently active
// first, and the total number.
func (s *Store) ListOwnTickets(ctx context.Context, member eventaccess.Viewer, limit, offset int) ([]Ticket, int, error) {
	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM support_tickets WHERE author_user_id = $1`, member.UserID).
		Scan(&total); err != nil {
		return nil, 0, err
	}
	tickets, err := collectTickets(s.db.Query(ctx, `
		SELECT `+ownTicketColumns+`, `+unreadForMember+` FROM `+ownTicketTables+readMarkerJoin+`
		WHERE t.author_user_id = $1
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $3 OFFSET $4`, member.UserID, member.SeesAll, limit, offset))
	return tickets, total, err
}

// ListActiveOwnTickets returns the member's tickets that are not closed, the most recently
// active first – for the personal page "Meine LAN". The number of such tickets per member is
// limited (maxOpenTicketsPerUser), the LIMIT only guards against rows from before that limit.
func (s *Store) ListActiveOwnTickets(ctx context.Context, member eventaccess.Viewer) ([]Ticket, error) {
	return collectTickets(s.db.Query(ctx, `
		SELECT `+ownTicketColumns+`, `+unreadForMember+` FROM `+ownTicketTables+readMarkerJoin+`
		WHERE t.author_user_id = $1 AND t.status <> $3
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $4`, member.UserID, member.SeesAll, StatusClosed, maxOpenTicketsPerUser))
}

// ---------- List of the orga ----------

// unassignedCondition is true for a ticket nobody takes care of: without assignee, or assigned to an account
// that may not handle tickets (any more). $7 are the accounts that may (see filterArguments). Such an account
// is not told about the ticket, so it must not look as if it were in good hands. A closed ticket stays with
// its assignee in any case (like Ticket.mustBeReassigned): nothing is left to do.
const unassignedCondition = `(t.assignee_user_id IS NULL OR (t.status <> 'closed' AND t.assignee_user_id <> ALL($7::bigint[])))`

// viewConditions are the fixed SQL conditions of the tabs ($1 = viewer).
var viewConditions = map[string]string{
	ViewMine:       `t.assignee_user_id = $1 AND t.status <> 'closed'`,
	ViewUnassigned: unassignedCondition + ` AND t.status <> 'closed'`,
	ViewOpen:       `t.status <> 'closed'`,
	ViewClosed:     `t.status = 'closed'`,
}

// filterCondition is the condition of the filters ($2 … $7, see filterArguments).
const filterCondition = `($2 = 0 OR t.category_id = $2)
	AND ($3 = 0 OR t.event_id = $3)
	AND ($4 = 0 OR ($4 = -1 AND ` + unassignedCondition + `) OR t.assignee_user_id = $4)
	AND ($5 = '' OR t.subject ILIKE $5 OR author.nickname ILIKE $5 OR t.id = $6)`

// filterArguments returns $1 … $7 for viewConditions and filterCondition. assignableUserIDs are the accounts
// that may handle tickets; empty is fine, nil is not: it arrives as NULL, and then no assigned ticket counts
// as unassigned.
func filterArguments(filter ListFilter, assignableUserIDs []int64) []any {
	return []any{filter.ViewerUserID, filter.CategoryID, filter.EventID, filter.AssigneeUserID,
		database.SearchPattern(filter.Query), ticketNumberInQuery(filter.Query), assignableUserIDs}
}

// ticketNumberInQuery reads a ticket number from the search ("#42" or "42"); 0 = none.
func ticketNumberInQuery(query string) int64 {
	number, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(query), "#"), 10, 64)
	if err != nil || number < 0 {
		return 0
	}
	return number
}

// ListTickets returns one page of the orga list for the filter, the most recently active
// first, and the total number in the tab. assignableUserIDs as for filterArguments.
func (s *Store) ListTickets(ctx context.Context, filter ListFilter, assignableUserIDs []int64) ([]Ticket, int, error) {
	viewCondition, isKnownView := viewConditions[filter.View]
	if !isKnownView {
		viewCondition = viewConditions[ViewMine]
	}
	arguments := filterArguments(filter, assignableUserIDs)
	var total int
	// The read marker join is not needed for counting, but it uses $1 – Postgres
	// rejects a query with a parameter it cannot infer a type for.
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM `+ticketTables+readMarkerJoin+`
		WHERE `+viewCondition+` AND `+filterCondition, arguments...).Scan(&total); err != nil {
		return nil, 0, err
	}
	tickets, err := collectTickets(s.db.Query(ctx, `
		SELECT `+ticketColumns+`, `+unreadForStaff+` FROM `+ticketTables+readMarkerJoin+`
		WHERE `+viewCondition+` AND `+filterCondition+`
		ORDER BY t.last_activity_at DESC, t.id DESC
		LIMIT $8 OFFSET $9`, append(arguments, filter.Limit, filter.Offset)...))
	return tickets, total, err
}

// CountTicketsPerView returns the number of tickets per tab for the filters (the tab of
// the filter itself does not matter). assignableUserIDs as for filterArguments.
func (s *Store) CountTicketsPerView(ctx context.Context, filter ListFilter, assignableUserIDs []int64) (map[string]int, error) {
	var mine, unassigned, open, closed int
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE `+viewConditions[ViewMine]+`),
		       count(*) FILTER (WHERE `+viewConditions[ViewUnassigned]+`),
		       count(*) FILTER (WHERE `+viewConditions[ViewOpen]+`),
		       count(*) FILTER (WHERE `+viewConditions[ViewClosed]+`)
		FROM `+ticketTables+` WHERE `+filterCondition, filterArguments(filter, assignableUserIDs)...).Scan(&mine, &unassigned, &open, &closed)
	if err != nil {
		return nil, err
	}
	return map[string]int{ViewMine: mine, ViewUnassigned: unassigned, ViewOpen: open, ViewClosed: closed}, nil
}

// ---------- Event choices ----------

// ListRecentEventChoices returns the events a member can refer to: running, upcoming
// and those that ended at most recentEventDays ago, in chronological order – restricted ones
// only if the member may see them.
func (s *Store) ListRecentEventChoices(ctx context.Context, member eventaccess.Viewer) ([]EventChoice, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, starts_at FROM events
		WHERE ends_at >= now() - make_interval(days => $1) AND `+eventaccess.Condition("events", "$2", "$3")+`
		ORDER BY starts_at, id`, recentEventDays, member.UserID, member.SeesAll)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[EventChoice])
}

// maxEventChoices limits the event selection of the orga (filter, change of event).
const maxEventChoices = 200

// ListAllEventChoices returns the events for the orga, the latest first (at most maxEventChoices).
func (s *Store) ListAllEventChoices(ctx context.Context) ([]EventChoice, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, starts_at FROM events ORDER BY starts_at DESC, id DESC LIMIT $1`,
		maxEventChoices)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[EventChoice])
}
