// Everything that writes a ticket. Limits (tickets and answers per member, posts per ticket) are checked in
// the same transaction that writes, behind a row lock (SELECT … FOR UPDATE), and every change of the orga
// leaves an entry in the history. The locks are taken in the order ticket, event, account (store_locks.go).

package support

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/eventaccess"
)

// ---------- Limits per account ----------

// checkOpenTicketLimit locks the member's row and fails with ErrTooManyOpenTickets if the
// member already has maxOpenTicketsPerUser tickets that are not closed.
func checkOpenTicketLimit(ctx context.Context, tx pgx.Tx, authorUserID int64) error {
	if err := lockMemberInTx(ctx, tx, authorUserID); err != nil {
		return err
	}
	var openTicketCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM support_tickets WHERE author_user_id = $1 AND status <> 'closed'`,
		authorUserID).Scan(&openTicketCount); err != nil {
		return err
	}
	if openTicketCount >= maxOpenTicketsPerUser {
		return ErrTooManyOpenTickets
	}
	return nil
}

// checkTicketCreationRate fails with ErrTooManyTicketsPerHour or ErrTooManyTicketsPerDay if
// the member created too many tickets recently. Closed tickets still count: otherwise
// opening and closing tickets in a loop would get around the limit of open tickets.
// The caller holds the member's row lock (checkOpenTicketLimit), so parallel tabs cannot
// both slip under the limit. Time is compared with now() in SQL, not with the Go clock.
func checkTicketCreationRate(ctx context.Context, tx pgx.Tx, authorUserID int64) error {
	var ticketsLastHour, ticketsLastDay int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE created_at > now() - interval '1 hour'), count(*)
		FROM support_tickets
		WHERE author_user_id = $1 AND created_at > now() - interval '1 day'`, authorUserID).
		Scan(&ticketsLastHour, &ticketsLastDay); err != nil {
		return err
	}
	if ticketsLastHour >= maxNewTicketsPerHour {
		return ErrTooManyTicketsPerHour
	}
	if ticketsLastDay >= maxNewTicketsPerDay {
		return ErrTooManyTicketsPerDay
	}
	return nil
}

// checkMemberReplyRate fails with ErrTooManyRepliesPerHour if the member already wrote
// maxMemberRepliesPerHour replies in the last hour. It locks the member's row to
// serialize parallel requests. The first post of a ticket is not a reply: it is written
// by CreateTicket with the same transaction time as the ticket (now()), so
// p.created_at > t.created_at leaves it out; the ticket limits already cover creating.
func checkMemberReplyRate(ctx context.Context, tx pgx.Tx, authorUserID int64) error {
	if err := lockMemberInTx(ctx, tx, authorUserID); err != nil {
		return err
	}
	var replyCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM support_ticket_posts p
		JOIN support_tickets t ON t.id = p.ticket_id AND t.author_user_id = $1
		WHERE p.author_user_id = $1 AND NOT p.is_internal_note
			AND p.created_at > now() - interval '1 hour' AND p.created_at > t.created_at`,
		authorUserID).Scan(&replyCount); err != nil {
		return err
	}
	if replyCount >= maxMemberRepliesPerHour {
		return ErrTooManyRepliesPerHour
	}
	return nil
}

// ---------- Tickets and posts ----------

// CreateTicket saves a new ticket with its first post (check inputs beforehand with
// Validate). author.UserID is the member who writes it. The category must be active, the event
// running, upcoming or ended at most recentEventDays ago and visible to the author. Errors:
// ErrTooManyOpenTickets, ErrTooManyTicketsPerHour, ErrTooManyTicketsPerDay, ErrCategoryNotFound,
// ErrEventNotFound.
func (s *Store) CreateTicket(ctx context.Context, author eventaccess.Viewer, input TicketInput) (Ticket, Post, error) {
	authorUserID := author.UserID
	var (
		ticket Ticket
		post   Post
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the event, then check the limits (locks the member's row)
		if input.EventID != nil {
			if err := lockEventForTicket(ctx, tx, *input.EventID); err != nil {
				return err
			}
		}
		if err := checkOpenTicketLimit(ctx, tx, authorUserID); err != nil {
			return err
		}
		if err := checkTicketCreationRate(ctx, tx, authorUserID); err != nil {
			return err
		}

		// 2. References: only what the form offers
		if input.CategoryID != nil {
			var isActiveCategory bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM support_categories WHERE id = $1 AND is_active)`,
				*input.CategoryID).Scan(&isActiveCategory); err != nil {
				return err
			}
			if !isActiveCategory {
				return ErrCategoryNotFound
			}
		}
		if input.EventID != nil {
			var isChoosable bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events
				WHERE id = $1 AND ends_at >= now() - make_interval(days => $2)
				  AND `+eventaccess.Condition("events", "$3", "$4")+`)`,
				*input.EventID, recentEventDays, author.UserID, author.SeesAll).Scan(&isChoosable); err != nil {
				return err
			}
			if !isChoosable {
				return ErrEventNotFound
			}
		}

		// 3. Ticket, first post and read marker of the author
		var ticketID, postID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO support_tickets (author_user_id, subject, category_id, event_id)
			VALUES ($1, $2, $3, $4) RETURNING id`, authorUserID, input.Subject, input.CategoryID, input.EventID).
			Scan(&ticketID); err != nil {
			return referenceError(err)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO support_ticket_posts (ticket_id, author_user_id, body) VALUES ($1, $2, $3) RETURNING id`,
			ticketID, authorUserID, input.Body).Scan(&postID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO support_ticket_reads (ticket_id, user_id) VALUES ($1, $2)`, ticketID, authorUserID)
		if err != nil {
			return err
		}
		ticket, post, err = getTicketAndPost(ctx, tx, ticketID, postID)
		return err
	})
	if err != nil {
		return Ticket{}, Post{}, err
	}
	return ticket, post, nil
}

// getTicketAndPost loads a ticket and one of its posts in the transaction that wrote them.
func getTicketAndPost(ctx context.Context, tx pgx.Tx, ticketID, postID int64) (Ticket, Post, error) {
	ticket, err := getTicket(ctx, tx, ticketID)
	if err != nil {
		return Ticket{}, Post{}, err
	}
	post, err := getPost(ctx, tx, ticketID, postID)
	return ticket, post, err
}

// AddPost saves a post and applies the status rule (statusAfterPost). PostByMember is
// only allowed for the ticket author (ErrNotFound otherwise) and reopening a closed
// ticket by the author counts against the limit of open tickets (requiresOpenTicketCheck);
// orga answers are never stopped by it. Answers of the member are also limited per
// hour (ErrTooManyRepliesPerHour); orga answers and internal notes never. Errors:
// ErrNotFound, ErrTooManyPosts, ErrTooManyOpenTickets, ErrTooManyRepliesPerHour.
func (s *Store) AddPost(ctx context.Context, ticketID, authorUserID int64, kind PostKind, body string) (Ticket, Post, error) {
	var (
		savedTicket Ticket
		post        Post
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the ticket; members only reach their own
		memberUserID := int64(0)
		if kind == PostByMember {
			memberUserID = authorUserID
		}
		ticket, err := lockTicket(ctx, tx, ticketID, memberUserID)
		if err != nil {
			return err
		}

		// 2. Limits: posts per ticket; reopening by the member counts as a new open ticket
		var postCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM support_ticket_posts WHERE ticket_id = $1`, ticketID).
			Scan(&postCount); err != nil {
			return err
		}
		if postCount >= maxPostsPerTicket {
			return ErrTooManyPosts
		}
		if kind == PostByMember {
			if err := checkMemberReplyRate(ctx, tx, authorUserID); err != nil {
				return err
			}
		}
		newStatus := statusAfterPost(ticket.Status, kind)
		if requiresOpenTicketCheck(ticket.Status, kind) {
			if err := checkOpenTicketLimit(ctx, tx, ticket.AuthorUserID); err != nil {
				return err
			}
		}

		// 3. Post and status; internal notes leave last_activity_at alone (see migration)
		var postID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO support_ticket_posts (ticket_id, author_user_id, is_internal_note, body)
			VALUES ($1, $2, $3, $4) RETURNING id`, ticketID, authorUserID, kind == PostInternalNote, body).
			Scan(&postID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE support_tickets SET status = $2,
				closed_at = CASE WHEN $2 = 'closed' THEN closed_at ELSE NULL END,
				last_activity_at = CASE WHEN $3 THEN last_activity_at ELSE now() END
			WHERE id = $1`, ticketID, newStatus, kind == PostInternalNote)
		if err != nil {
			return err
		}
		savedTicket, post, err = getTicketAndPost(ctx, tx, ticketID, postID)
		return err
	})
	if err != nil {
		return Ticket{}, Post{}, err
	}
	return savedTicket, post, nil
}

// ---------- Status, assignee, category and event ----------

// insertEvent writes a history entry; the value columns are nil where the action has none.
func insertEvent(ctx context.Context, tx pgx.Tx, ticketID, actorUserID int64, action string,
	assigneeUserID *int64, status *string, categoryID, eventID *int64) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO support_ticket_events (ticket_id, actor_user_id, action, assignee_user_id, status, category_id, event_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, ticketID, actorUserID, action, assigneeUserID, status, categoryID, eventID)
	return err
}

// setStatus changes the status of the locked ticket and writes the history entry;
// unchanged status = nothing happens.
func setStatus(ctx context.Context, tx pgx.Tx, ticket Ticket, actorUserID int64, status string) error {
	if ticket.Status == status {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE support_tickets SET status = $2, last_activity_at = now(),
			closed_at = CASE WHEN $2 = 'closed' THEN now() ELSE NULL END
		WHERE id = $1`, ticket.ID, status); err != nil {
		return err
	}
	return insertEvent(ctx, tx, ticket.ID, actorUserID, ActionStatusChanged, nil, &status, nil, nil)
}

// changeTicket locks a ticket, has change write to it and returns it as saved; ErrNotFound if it does not
// exist. change gets the ticket as lockTicket reads it.
func (s *Store) changeTicket(ctx context.Context, ticketID int64, change func(tx pgx.Tx, ticket Ticket) error) (Ticket, error) {
	var savedTicket Ticket
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		lockedTicket, err := lockTicket(ctx, tx, ticketID, 0)
		if err != nil {
			return err
		}
		if err := change(tx, lockedTicket); err != nil {
			return err
		}
		savedTicket, err = getTicket(ctx, tx, ticketID)
		return err
	})
	if err != nil {
		return Ticket{}, err
	}
	return savedTicket, nil
}

// SetStatus sets the status of a ticket (orga); ErrNotFound or ErrUnknownStatus.
func (s *Store) SetStatus(ctx context.Context, ticketID, actorUserID int64, status string) (Ticket, error) {
	if !IsKnownStatus(status) {
		return Ticket{}, ErrUnknownStatus
	}
	return s.changeTicket(ctx, ticketID, func(tx pgx.Tx, ticket Ticket) error {
		return setStatus(ctx, tx, ticket, actorUserID, status)
	})
}

// CloseOwnTicket closes a ticket of the member; already closed = nothing happens.
// ErrNotFound for tickets of others.
func (s *Store) CloseOwnTicket(ctx context.Context, member eventaccess.Viewer, ticketID int64) (Ticket, error) {
	var closedTicket Ticket
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		ticket, err := lockTicket(ctx, tx, ticketID, member.UserID)
		if err != nil {
			return err
		}
		if err := setStatus(ctx, tx, ticket, member.UserID, StatusClosed); err != nil {
			return err
		}
		closedTicket, err = getOwnTicket(ctx, tx, member, ticketID)
		return err
	})
	if err != nil {
		return Ticket{}, err
	}
	return closedTicket, nil
}

// referenceError translates the error of a statement that writes what a ticket refers to: a category, event or
// assignee that was deleted since it was chosen or checked is reported like one that does not exist.
func referenceError(err error) error {
	if !database.IsForeignKeyViolation(err) {
		return err
	}
	switch database.ViolatedConstraintName(err) {
	case "support_tickets_category_id_fkey":
		return ErrCategoryNotFound
	case "support_tickets_event_id_fkey":
		return ErrEventNotFound
	case "support_tickets_assignee_user_id_fkey":
		return ErrAssigneeNotAllowed
	}
	return err
}

// SetAssignee assigns the ticket (assigneeUserID nil = remove the assignment) and writes
// the history entry. Whether the assignee may handle tickets is checked by the service
// beforehand; ErrAssigneeNotAllowed if the account was deleted since then. isChanged is false if the
// assignment stays the same.
func (s *Store) SetAssignee(ctx context.Context, ticketID, actorUserID int64, assigneeUserID *int64) (ticket Ticket, isChanged bool, err error) {
	ticket, err = s.changeTicket(ctx, ticketID, func(tx pgx.Tx, lockedTicket Ticket) error {
		if equalIDs(lockedTicket.AssigneeUserID, assigneeUserID) {
			return nil
		}
		isChanged = true
		if _, err := tx.Exec(ctx, `UPDATE support_tickets SET assignee_user_id = $2 WHERE id = $1`, ticketID, assigneeUserID); err != nil {
			return referenceError(err)
		}
		action := ActionAssigned
		if assigneeUserID == nil {
			action = ActionUnassigned
		}
		return insertEvent(ctx, tx, ticketID, actorUserID, action, assigneeUserID, nil, nil, nil)
	})
	return ticket, isChanged && err == nil, err
}

// SetDetails changes category and event of a ticket (orga; nil = none) and writes a
// history entry per changed value. The orga may choose every existing category (also
// inactive ones) and every event. Errors: ErrNotFound, ErrCategoryNotFound, ErrEventNotFound.
func (s *Store) SetDetails(ctx context.Context, ticketID, actorUserID int64, categoryID, eventID *int64) (Ticket, error) {
	return s.changeTicket(ctx, ticketID, func(tx pgx.Tx, ticket Ticket) error {
		isCategoryChanged, isEventChanged := !equalIDs(ticket.CategoryID, categoryID), !equalIDs(ticket.EventID, eventID)
		if !isCategoryChanged && !isEventChanged {
			return nil
		}

		// Both in one statement and before the history: with a second UPDATE of the ticket PostgreSQL would check all
		// its references again and wait for them while the history already holds the account of actorUserID
		if _, err := tx.Exec(ctx, `UPDATE support_tickets SET category_id = $2, event_id = $3 WHERE id = $1`, ticketID, categoryID, eventID); err != nil {
			return referenceError(err)
		}
		if isCategoryChanged {
			if err := insertEvent(ctx, tx, ticketID, actorUserID, ActionCategoryChanged, nil, nil, categoryID, nil); err != nil {
				return err
			}
		}
		if isEventChanged {
			return insertEvent(ctx, tx, ticketID, actorUserID, ActionEventChanged, nil, nil, nil, eventID)
		}
		return nil
	})
}

// equalIDs compares two optional IDs (nil = none).
func equalIDs(first, second *int64) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return *first == *second
}
