// Database access for planned sending: planning a draft, cancelling the planning and the mails that are due.

package circulars

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/news"
)

// ---------- Planning ----------

// markScheduledInTx turns a draft the caller has locked into a mail planned by sender: with a moment for a
// fixed time, with nil for the time of its news.
func markScheduledInTx(ctx context.Context, tx pgx.Tx, circularID int64, moment *time.Time, sender mailSender) error {
	_, err := tx.Exec(ctx, `
		UPDATE circular_mails SET status = 'scheduled', scheduled_at = $2, is_scheduled_with_news = $3,
		       sender_user_id = $4, sender_name = $5, edit_count = edit_count + 1, updated_at = now()
		WHERE id = $1`, circularID, moment, moment == nil, sender.UserID, sender.Name)
	return err
}

// checkNewsScheduledInTx refuses planning with the news unless the news post of the mail is still
// scheduled.
func checkNewsScheduledInTx(ctx context.Context, tx pgx.Tx, circularID int64) error {
	var isScheduled bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM circular_mails circular JOIN news ON news.id = circular.source_news_id
			WHERE circular.id = $1 AND news.published_at > now())`, circularID).Scan(&isScheduled)
	if err != nil {
		return err
	}
	if !isScheduled {
		return ErrNewsNotScheduled
	}
	return nil
}

// hasSourceInTx reports whether a circular mail has a recipient source.
func hasSourceInTx(ctx context.Context, tx pgx.Tx, circularID int64) (bool, error) {
	var hasSource bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM circular_mail_sources WHERE circular_mail_id = $1)`, circularID).Scan(&hasSource)
	return hasSource, err
}

// Unschedule cancels the planning: the circular mail is a draft again. Errors: ErrNotFound,
// ErrNotScheduled (a draft, or sent already).
func (s *Store) Unschedule(ctx context.Context, circularID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// the lock waits for a send in progress, whose outcome then counts
		circular, err := lockInTx(ctx, tx, circularID)
		if err != nil {
			return err
		}
		if circular.Status != StatusScheduled {
			return ErrNotScheduled
		}
		_, err = tx.Exec(ctx, `
			UPDATE circular_mails SET status = 'draft', scheduled_at = NULL, is_scheduled_with_news = false,
			       sender_user_id = NULL, sender_name = '', edit_count = edit_count + 1, updated_at = now()
			WHERE id = $1`, circularID)
		return err
	})
}

// ---------- Due mails ----------

// dueCondition selects the planned circular mails ("circular") whose time has come. One planned
// with its news follows the time of the news and waits while the news is a draft or gone.
var dueCondition = `circular.status = 'scheduled' AND CASE WHEN circular.is_scheduled_with_news
	THEN EXISTS (SELECT 1 FROM news WHERE news.id = circular.source_news_id AND ` + news.PublishedCondition("news") + `)
	ELSE circular.scheduled_at <= now() END`

// ListDue returns the IDs of the planned circular mails whose time has come.
func (s *Store) ListDue(ctx context.Context) ([]int64, error) {
	rows, err := s.db.Query(ctx, `SELECT circular.id FROM circular_mails circular WHERE `+dueCondition+` ORDER BY circular.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// lockDueInTx locks a planned circular mail whose time has come and returns who planned it. ErrNotDue if it
// is not due (any more) or another run is sending it.
func lockDueInTx(ctx context.Context, tx pgx.Tx, circularID int64) (mailSender, error) {
	var sender mailSender
	err := tx.QueryRow(ctx, `SELECT circular.sender_user_id, circular.sender_name FROM circular_mails circular
		WHERE circular.id = $1 AND `+dueCondition+` FOR UPDATE SKIP LOCKED`, circularID).Scan(&sender.UserID, &sender.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return mailSender{}, ErrNotDue
	}
	return sender, err
}
