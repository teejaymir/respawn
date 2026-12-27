// Locks of the support area: the ones a deletion in another area takes on the tickets before its own rows,
// and the ones a change of a ticket or a category starts with.

package support

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ---------- Before a deletion in another area ----------

// LockForEventDeletionInTx locks all tickets about an event (ascending by ID) before
// events.Store.Delete locks the event: changing a ticket holds the ticket while it waits for the
// event it refers to, and the deletion clears that reference.
func LockForEventDeletionInTx(ctx context.Context, tx pgx.Tx, eventID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM support_tickets WHERE event_id = $1 ORDER BY id FOR UPDATE`, eventID)
	return err
}

// LockForUserDeletionInTx locks all tickets (ascending by ID) an account wrote or takes care of,
// before the account is deleted: an answer holds its ticket while it waits for the account that
// writes it (checkMemberReplyRate, foreign keys), and the deletion removes or changes the ticket.
//
// It also locks the tickets the account once assigned to itself. Such a history entry names it twice, so the
// deletion clears two columns of one row, and with the second update of a row in one transaction PostgreSQL
// checks all its foreign keys again, also the one to the ticket. Assigning that ticket to the account again
// (SetAssignee) holds the ticket and waits for the account.
func LockForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `
		SELECT 1 FROM support_tickets
		WHERE author_user_id = $1 OR assignee_user_id = $1
			OR id IN (SELECT ticket_id FROM support_ticket_events WHERE actor_user_id = $1 AND assignee_user_id = $1)
		ORDER BY id
		FOR UPDATE`, userID)
	return err
}

// ---------- Before a change of a ticket ----------

// lockEventForTicket keeps the event a new ticket is about from being deleted until the ticket is
// saved. It comes before the author's account, because the deletion of an event holds the event
// while it changes other rows. A missing event is no error here: CreateTicket reports it after
// the limits (ErrEventNotFound).
func lockEventForTicket(ctx context.Context, tx pgx.Tx, eventID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE id = $1 FOR KEY SHARE`, eventID)
	return err
}

// lockTicket locks a ticket for a change and returns its status, author, assignee,
// category and event. memberUserID > 0 limits it to the tickets of that member
// (member routes); ErrNotFound otherwise.
func lockTicket(ctx context.Context, tx pgx.Tx, ticketID, memberUserID int64) (Ticket, error) {
	var ticket Ticket
	err := tx.QueryRow(ctx, `
		SELECT id, author_user_id, status, assignee_user_id, category_id, event_id FROM support_tickets
		WHERE id = $1 AND ($2 = 0 OR author_user_id = $2)
		FOR UPDATE`, ticketID, memberUserID).
		Scan(&ticket.ID, &ticket.AuthorUserID, &ticket.Status, &ticket.AssigneeUserID, &ticket.CategoryID, &ticket.EventID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Ticket{}, ErrNotFound
	}
	return ticket, err
}

// lockMemberInTx locks the account of a member before its tickets or answers are counted: parallel
// requests of the same member wait here, so two tabs cannot both slip under a limit.
func lockMemberInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID)
	return err
}

// ---------- Before a change of the categories ----------

// lockCategoriesInTx locks the category table against other writers and returns the IDs of all
// categories in their current order. SHARE ROW EXCLUSIVE keeps out every other change of categories
// (move, drag, create, delete) until the transaction ends, but not the reading and not a new ticket
// that points at a category (its foreign key check only takes a row-share lock).
func lockCategoriesInTx(ctx context.Context, tx pgx.Tx) ([]int64, error) {
	if _, err := tx.Exec(ctx, `LOCK TABLE support_categories IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT support_categories.id FROM support_categories`+categoryOrder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
