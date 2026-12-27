// Database access of the message pages (messages_admin.go): counters and the newest rows of a channel with the names they
// are about. What of it a viewer gets to see is decided afterwards (service_messages.go).

package notifications

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// storedMessage is a row of the queue as the database knows it, joined with the names of the recipient and the subject.
// It never reaches a template: newMessageRow leaves out what the viewer may not see.
type storedMessage struct {
	ID                int64
	Kind              string
	CreatedAt         time.Time
	SentAt            *time.Time
	RecipientUserID   *int64 // nil for channel posts
	RecipientNickname string
	// SubjectID and SubjectName: the tournament, ticket, event, circular mail or news post the kind is about
	SubjectID         int64
	SubjectName       string
	TournamentEventID int64 // the event of the tournament, 0 for other subjects
	// TeamName is the current name of the team a message points to; for a team that is gone the name stored in the
	// row, "" when it has none.
	TeamName      string
	AttemptCount  int
	NextAttemptAt time.Time
	DroppedReason string // "" = not dropped
}

// listRecentMessages returns the newest rowCount rows of a channel. Every row has exactly one subject
// (notification_messages_subject_check), so the first reference that is set is the one the kind is about; the joins
// only serve the display, the queue itself keeps references only.
func (s *Store) listRecentMessages(ctx context.Context, channel string, rowCount int) ([]storedMessage, error) {
	rows, err := s.db.Query(ctx, `
		SELECT message.id, message.kind, message.created_at, message.sent_at, message.recipient_user_id,
		       COALESCE(recipient.nickname, ''),
		       COALESCE(message.tournament_id, message.ticket_id, message.event_id, message.circular_mail_id, message.news_id),
		       COALESCE(tournament.name, ticket.subject, message_event.name, circular.subject, news_post.title, ''),
		       COALESCE(tournament.event_id, 0), COALESCE(message_team.name, message.team_name, ''),
		       message.attempt_count, message.next_attempt_at, message.dropped_reason
		FROM notification_messages message
		LEFT JOIN tournaments tournament ON tournament.id = message.tournament_id
		LEFT JOIN tournament_teams message_team ON message_team.id = message.team_id
		LEFT JOIN support_tickets ticket ON ticket.id = message.ticket_id
		LEFT JOIN events message_event ON message_event.id = message.event_id
		LEFT JOIN circular_mails circular ON circular.id = message.circular_mail_id
		LEFT JOIN news news_post ON news_post.id = message.news_id
		LEFT JOIN users recipient ON recipient.id = message.recipient_user_id
		WHERE message.channel = $2
		ORDER BY message.created_at DESC, message.id DESC
		LIMIT $1`, rowCount, channel)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[storedMessage])
}

// countMessages counts the waiting rows of a channel and its rows sent or dropped since a moment.
func (s *Store) countMessages(ctx context.Context, channel string, since time.Time) (MessageCounters, error) {
	var counters MessageCounters
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE sent_at IS NULL AND dropped_reason = ''),
		       count(*) FILTER (WHERE sent_at >= $1),
		       count(*) FILTER (WHERE dropped_reason <> '' AND created_at >= $1)
		FROM notification_messages WHERE channel = $2`, since, channel).
		Scan(&counters.Waiting, &counters.SentRecent, &counters.DroppedRecent)
	return counters, err
}
