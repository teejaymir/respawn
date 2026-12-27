// Database access for what is in a ticket: posts, history and the markers up to where somebody has read.

package support

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Posts ----------

// postQuery selects posts with the nickname of their author and whether the ticket
// author wrote them.
const postQuery = `SELECT p.id, p.ticket_id, p.author_user_id, COALESCE(post_author.nickname, '') AS author_nickname,
	p.is_internal_note, COALESCE(p.author_user_id = t.author_user_id, false) AS is_from_ticket_author,
	p.body, p.created_at
	FROM support_ticket_posts p
	JOIN support_tickets t ON t.id = p.ticket_id
	LEFT JOIN users post_author ON post_author.id = p.author_user_id`

// collectPosts reads the rows of a post query.
func collectPosts(rows pgx.Rows, err error) ([]Post, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Post])
}

// collectPost reads the only row of a post query; ErrNotFound if there is none.
func collectPost(rows pgx.Rows, err error) (Post, error) {
	if err != nil {
		return Post{}, err
	}
	post, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Post])
	if errors.Is(err, pgx.ErrNoRows) {
		return Post{}, ErrNotFound
	}
	return post, err
}

// ListPublicPosts returns the posts of a ticket without internal notes, the oldest
// first – the only post query of the member pages.
func (s *Store) ListPublicPosts(ctx context.Context, ticketID int64) ([]Post, error) {
	return collectPosts(s.db.Query(ctx, postQuery+` WHERE p.ticket_id = $1 AND NOT p.is_internal_note ORDER BY p.created_at, p.id`, ticketID))
}

// ListAllPosts returns all posts of a ticket including internal notes (orga page), the oldest first.
func (s *Store) ListAllPosts(ctx context.Context, ticketID int64) ([]Post, error) {
	return collectPosts(s.db.Query(ctx, postQuery+` WHERE p.ticket_id = $1 ORDER BY p.created_at, p.id`, ticketID))
}

// GetPost loads one post of a ticket, internal notes included (internal/notifications builds the Discord
// messages and mails from it and drops internal notes itself); ErrNotFound if the post does not exist or
// belongs to another ticket.
func (s *Store) GetPost(ctx context.Context, ticketID, postID int64) (Post, error) {
	return getPost(ctx, s.db, ticketID, postID)
}

// getPost is GetPost for the pool and for a transaction.
func getPost(ctx context.Context, q database.Querier, ticketID, postID int64) (Post, error) {
	return collectPost(q.Query(ctx, postQuery+` WHERE p.ticket_id = $1 AND p.id = $2`, ticketID, postID))
}

// GetFirstPost loads the first post of a ticket – the text the member wrote it with;
// ErrNotFound if the ticket does not exist.
func (s *Store) GetFirstPost(ctx context.Context, ticketID int64) (Post, error) {
	return collectPost(s.db.Query(ctx, postQuery+` WHERE p.ticket_id = $1 ORDER BY p.created_at, p.id LIMIT 1`, ticketID))
}

// ---------- History and read markers ----------

// ListEvents returns the history of a ticket (orga page), the oldest first.
func (s *Store) ListEvents(ctx context.Context, ticketID int64) ([]Event, error) {
	rows, err := s.db.Query(ctx, `
		SELECT history.id, history.ticket_id, COALESCE(actor.nickname, '') AS actor_nickname, history.action,
		       COALESCE(assignee.nickname, '') AS assignee_nickname, COALESCE(history.status, '') AS status,
		       COALESCE(category.name, '') AS category_name, COALESCE(event.name, '') AS event_name, history.created_at
		FROM support_ticket_events history
		LEFT JOIN users actor ON actor.id = history.actor_user_id
		LEFT JOIN users assignee ON assignee.id = history.assignee_user_id
		LEFT JOIN support_categories category ON category.id = history.category_id
		LEFT JOIN events event ON event.id = history.event_id
		WHERE history.ticket_id = $1
		ORDER BY history.created_at, history.id`, ticketID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Event])
}

// MarkRead notes that the user has just opened the ticket ("Neu" disappears); ErrNotFound if the ticket or
// the account was deleted in the meantime.
func (s *Store) MarkRead(ctx context.Context, ticketID, userID int64) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO support_ticket_reads (ticket_id, user_id) VALUES ($1, $2)
		ON CONFLICT (ticket_id, user_id) DO UPDATE SET read_at = now()`, ticketID, userID)
	if database.IsForeignKeyViolation(err) {
		return ErrNotFound
	}
	return err
}
