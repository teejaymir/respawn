// Database access of the queue (notification_messages): putting messages in, claiming them for sending, recording what
// became of them, cleaning up. queueMessagesInTx is the one way in: it leaves out who was deleted in the meantime, so
// one missing account never costs the others their message.
//
// Every transaction that queues runs in the same order: lock the subject and look whether it still exists
// (store_subjects.go) → record the announcement, if there is one → collect all messages → one call of
// queueMessagesInTx. Accounts come after every subject in the lock order of the application, and only one call
// for all messages locks them ascending. (Circular mails write their many rows in one statement, but keep to the
// same order: insertCircularMessagesInTx.)

package notifications

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// ---------- Rows ----------

// newMessage is a row for the queue on Channel: about a tournament (TournamentID), a ticket (TicketID), an event
// (EventID) or a news post (NewsID). RecipientUserID nil = channel post; MatchID nil = tournament start without a
// playable match; TeamID = the recipient's team; TicketPostID = the post the ticket message is about (nil for an
// assignment).
type newMessage struct {
	Channel         string
	Kind            string
	RecipientUserID *int64
	TournamentID    *int64
	MatchID         *int64
	TeamID          *int64
	TicketID        *int64
	TicketPostID    *int64
	EventID         *int64
	NewsID          *int64
	// EventPaymentID / EventPaymentShareID: the payment (event_payment_completed) or the share
	// (the other payment kinds) the mail reports – the mail is built from them when sent.
	EventPaymentID      *int64
	EventPaymentShareID *int64
	// TeamName is set for tournament_team_dissolved and tournament_member_removed only: these messages outlive the
	// team, so the row carries its name.
	TeamName *string
	// SeatChangeReason is the optional reason the orga gave for a seat it assigned or moved (only
	// event_seat_changed); the mail and the push text are built from the row, so the row carries it.
	SeatChangeReason *string
	CreatedAt        time.Time
	ExpiresAt        time.Time
}

// newTournamentMessage builds a tournament row created now that expires after messageLifetime.
func newTournamentMessage(channel, kind string, recipientUserID *int64, tournamentID int64, matchID, teamID *int64, now time.Time) newMessage {
	return newMessage{Channel: channel, Kind: kind, RecipientUserID: recipientUserID, TournamentID: &tournamentID, MatchID: matchID,
		TeamID: teamID, CreatedAt: now, ExpiresAt: now.Add(messageLifetime)}
}

// newTicketMessage builds a ticket row created now that expires after ticketMessageLifetime.
func newTicketMessage(channel, kind string, recipientUserID *int64, ticketID int64, ticketPostID *int64, now time.Time) newMessage {
	return newMessage{Channel: channel, Kind: kind, RecipientUserID: recipientUserID, TicketID: &ticketID, TicketPostID: ticketPostID,
		CreatedAt: now, ExpiresAt: now.Add(ticketMessageLifetime)}
}

// newEventMessage builds an event row created now that expires after eventMessageLifetime.
func newEventMessage(channel, kind string, recipientUserID int64, eventID int64, now time.Time) newMessage {
	return newMessage{Channel: channel, Kind: kind, RecipientUserID: &recipientUserID, EventID: &eventID,
		CreatedAt: now, ExpiresAt: now.Add(eventMessageLifetime)}
}

// newNewsMessage builds a news row created now that expires after newsMessageLifetime;
// recipientUserID nil = the post in the Discord news channel.
func newNewsMessage(channel, kind string, recipientUserID *int64, newsID int64, now time.Time) newMessage {
	return newMessage{Channel: channel, Kind: kind, RecipientUserID: recipientUserID, NewsID: &newsID,
		CreatedAt: now, ExpiresAt: now.Add(newsMessageLifetime)}
}

// ---------- Queueing ----------

// queueMessagesInTx queues the messages, due at once, and returns the number of new rows. It locks all recipients
// first (auth.LockUsersInTx) and leaves out the messages to accounts that are gone; a channel post has no recipient
// and always stays. The transaction has locked the subject of the messages before and calls this only once.
func queueMessagesInTx(ctx context.Context, tx pgx.Tx, messages []newMessage) (int, error) {
	var recipientUserIDs []int64
	for _, message := range messages {
		if message.RecipientUserID != nil {
			recipientUserIDs = append(recipientUserIDs, *message.RecipientUserID)
		}
	}
	isExisting, err := auth.LockUsersInTx(ctx, tx, recipientUserIDs)
	if err != nil {
		return 0, err
	}
	queuedCount := 0
	for _, message := range messages {
		if message.RecipientUserID != nil && !isExisting[*message.RecipientUserID] {
			continue
		}
		if err := insertQueuedMessageInTx(ctx, tx, message); err != nil {
			return 0, err
		}
		queuedCount++
	}
	return queuedCount, nil
}

// insertQueuedMessageInTx writes the row of a message; only queueMessagesInTx calls it.
func insertQueuedMessageInTx(ctx context.Context, tx pgx.Tx, message newMessage) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, match_id, team_id, ticket_id,
		                                   ticket_post_id, event_id, news_id, event_payment_id, event_payment_share_id, team_name,
		                                   seat_change_reason, created_at, expires_at, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $15)`,
		message.Channel, message.Kind, message.RecipientUserID, message.TournamentID, message.MatchID, message.TeamID, message.TicketID,
		message.TicketPostID, message.EventID, message.NewsID, message.EventPaymentID, message.EventPaymentShareID, message.TeamName,
		message.SeatChangeReason, message.CreatedAt, message.ExpiresAt)
	return err
}

// ---------- Sending ----------

// queuedMessage is a claimed row of the queue. PreviousNextAttemptAt is its due time before
// the claim, so a row that was not attempted goes back exactly where it was.
type queuedMessage struct {
	ID                    int64
	Channel               string
	Kind                  string
	RecipientUserID       *int64 // nil = channel post
	TournamentID          *int64 // set for tournament kinds
	MatchID               *int64
	TeamID                *int64
	TicketID              *int64  // set for ticket kinds
	TicketPostID          *int64  // the post a ticket message is about; nil for an assignment
	EventID               *int64  // set for event kinds
	CircularMailID        *int64  // set for circular mails
	NewsID                *int64  // set for news kinds
	EventPaymentID        *int64  // set for event_payment_completed (the payment it reports)
	EventPaymentShareID   *int64  // set for the other payment kinds (the share it reports)
	TeamName              *string // set for tournament_team_dissolved and tournament_member_removed
	SeatChangeReason      *string // set for event_seat_changed when the orga gave a reason
	ExpiresAt             time.Time
	AttemptCount          int
	PreviousNextAttemptAt time.Time
}

// claimQueuedMessages takes the due rows of one channel (personal notifications before bulk
// messages – circular mails and news pushes –, within each the oldest due time first, at most maxMessagesPerRun) and moves their due
// time claimDuration ahead, so a concurrent run skips them (FOR UPDATE SKIP LOCKED) and does not
// send them a second time. One claim per channel: a backlog of one channel never keeps the rows
// of the other out of the run – and a circular mail or news push to hundreds never delays a next match or an
// answer to a ticket by more than one run.
func (s *Store) claimQueuedMessages(ctx context.Context, channel string, now time.Time) ([]queuedMessage, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE notification_messages message SET next_attempt_at = $2
		FROM (SELECT id, next_attempt_at FROM notification_messages
		      WHERE sent_at IS NULL AND dropped_reason = '' AND next_attempt_at <= $1 AND channel = $4
		      ORDER BY (kind IN ('circular_mail', 'news_published')), next_attempt_at, id LIMIT $3
		      FOR UPDATE SKIP LOCKED) due
		WHERE message.id = due.id
		RETURNING message.id, message.channel, message.kind, message.recipient_user_id, message.tournament_id, message.match_id,
		          message.team_id, message.ticket_id, message.ticket_post_id, message.event_id, message.circular_mail_id, message.news_id,
		          message.event_payment_id, message.event_payment_share_id,
		          message.team_name, message.seat_change_reason,
		          message.expires_at, message.attempt_count, due.next_attempt_at`,
		now, now.Add(claimDuration), maxMessagesPerRun, channel)
	if err != nil {
		return nil, err
	}
	queuedMessages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (queuedMessage, error) {
		var message queuedMessage
		err := row.Scan(&message.ID, &message.Channel, &message.Kind, &message.RecipientUserID, &message.TournamentID, &message.MatchID,
			&message.TeamID, &message.TicketID, &message.TicketPostID, &message.EventID, &message.CircularMailID, &message.NewsID,
			&message.EventPaymentID, &message.EventPaymentShareID, &message.TeamName, &message.SeatChangeReason, &message.ExpiresAt,
			&message.AttemptCount, &message.PreviousNextAttemptAt)
		return message, err
	})
	if err != nil {
		return nil, err
	}
	// RETURNING has no order – sort like the queue
	slices.SortFunc(queuedMessages, compareQueueOrder)
	return queuedMessages, nil
}

// compareQueueOrder is the order of the claim: personal notifications before bulk messages
// (isBulkKind), then by the due time before the claim, then by ID.
func compareQueueOrder(first, second queuedMessage) int {
	if isFirstBulk, isSecondBulk := isBulkKind(first.Kind), isBulkKind(second.Kind); isFirstBulk != isSecondBulk {
		if isFirstBulk {
			return 1
		}
		return -1
	}
	return cmp.Or(first.PreviousNextAttemptAt.Compare(second.PreviousNextAttemptAt), cmp.Compare(first.ID, second.ID))
}

// releaseQueuedMessages gives claimed rows that were not attempted their old due time back. It stops at the first
// error, which names the message; the claims left over simply run out after claimDuration.
func (s *Store) releaseQueuedMessages(ctx context.Context, queuedMessages []queuedMessage) error {
	for _, message := range queuedMessages {
		if _, err := s.db.Exec(ctx, `
			UPDATE notification_messages SET next_attempt_at = $2 WHERE id = $1 AND sent_at IS NULL AND dropped_reason = ''`,
			message.ID, message.PreviousNextAttemptAt); err != nil {
			return fmt.Errorf("message %d: %w", message.ID, err)
		}
	}
	return nil
}

// recordOutcome stores the outcome of an attempt: sent_at, dropped_reason, or the next
// attempt after the backoff.
//
// Once it was claimed for sending, a newer team change may have replaced the message (dropped as outdated, see
// dropWaitingTeamChangesInTx). The run does not read claimed rows again, so the message is still attempted – up
// to claimDuration later – and the outcome decides: sent is sent, and the reason is cleared, or the row would
// count as sent and as dropped. A refusal replaces the reason. After a temporary failure the reason stays, and
// with it the message stays out of the queue – the newer one waits there.
func (s *Store) recordOutcome(ctx context.Context, message queuedMessage, outcome deliveryOutcome, now time.Time) error {
	var err error
	switch {
	case outcome.IsSent:
		_, err = s.db.Exec(ctx, `UPDATE notification_messages SET sent_at = $2, dropped_reason = '', attempt_count = attempt_count + 1 WHERE id = $1`,
			message.ID, now)
	case outcome.IsRetry:
		_, err = s.db.Exec(ctx, `UPDATE notification_messages SET attempt_count = attempt_count + 1, next_attempt_at = $2 WHERE id = $1`,
			message.ID, now.Add(retryDelay(message.AttemptCount+1)))
	default:
		_, err = s.db.Exec(ctx, `UPDATE notification_messages SET dropped_reason = $2 WHERE id = $1`, message.ID, outcome.DropReason)
	}
	return err
}

// updateRecipientInTx changes who gets a queued message, right before it is sent (Service.saveRecipient). The
// transaction holds the account already.
func updateRecipientInTx(ctx context.Context, tx pgx.Tx, messageID, recipientUserID int64) error {
	_, err := tx.Exec(ctx, `UPDATE notification_messages SET recipient_user_id = $2 WHERE id = $1`, messageID, recipientUserID)
	return err
}

// ---------- Looking up messages ----------

// countWaitingMessages returns how many messages are still waiting to be sent.
func (s *Store) countWaitingMessages(ctx context.Context) (int, error) {
	var waitingCount int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM notification_messages WHERE sent_at IS NULL AND dropped_reason = ''`).
		Scan(&waitingCount)
	return waitingCount, err
}

// hasRecentEventMessage reports whether the queue holds a row of kind for the recipient and the
// event that was created after since, sent or not and on any channel. Sent rows stay in the
// table for finishedRowsMaxAge (7 days), longer than the interval checked here.
func (s *Store) hasRecentEventMessage(ctx context.Context, kind string, recipientUserID, eventID int64, since time.Time) (bool, error) {
	var hasRecentMessage bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notification_messages
		WHERE kind = $1 AND recipient_user_id = $2 AND event_id = $3 AND created_at > $4)`,
		kind, recipientUserID, eventID, since).Scan(&hasRecentMessage)
	return hasRecentMessage, err
}

// hasNewerMessage reports whether a newer row of the same kind, channel, event and recipient was
// queued after message – then only that one goes out.
func (s *Store) hasNewerMessage(ctx context.Context, message queuedMessage) (bool, error) {
	var hasNewer bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM notification_messages
		               WHERE kind = $1 AND channel = $2 AND event_id = $3 AND recipient_user_id = $4 AND id > $5)`,
		message.Kind, message.Channel, message.EventID, message.RecipientUserID, message.ID).Scan(&hasNewer)
	return hasNewer, err
}

// ---------- Cleanup ----------

// deleteFinishedMessages deletes the rows that were sent or dropped before a moment (by their sending time, dropped
// ones by their creation – they never live longer than the lifetime of their kind anyway). Rows of circular mails stay:
// the report of a circular mail reads them, and sent circular mails are never deleted.
//
// It skips rows somebody else holds instead of waiting for them: deleting an event or an account reaches the same rows
// through the cascades, in an order nobody can match (tournament by tournament, first the recipient, then the
// tickets), and both would block each other. A skipped row is either gone afterwards or deleted by the next run.
func (s *Store) deleteFinishedMessages(ctx context.Context, before time.Time) error {
	_, err := s.db.Exec(ctx, `
		DELETE FROM notification_messages WHERE id IN (
			SELECT id FROM notification_messages
			WHERE (sent_at IS NOT NULL OR dropped_reason <> '') AND COALESCE(sent_at, created_at) < $1
			  AND circular_mail_id IS NULL
			ORDER BY id FOR UPDATE SKIP LOCKED)`, before)
	return err
}
