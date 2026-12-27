// Database access of the announcements: what was announced already. Every kind of announcement has its own table, and its
// INSERT … ON CONFLICT DO NOTHING decides which of two runs queues the messages. The transaction has locked the
// subject before (store_subjects.go).

package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/seats"
	"respawn/internal/tournaments"
)

// ---------- Tournaments ----------

// pairing identifies an announced pairing of a match (primary key of
// notification_match_announcements): a swap or a corrected result gives a new pairing.
type pairing struct {
	MatchID, Team1ID, Team2ID int64
}

// pairingOf returns the pairing of a playable match.
func pairingOf(match tournaments.PlayableMatch) pairing {
	return pairing{MatchID: match.MatchID, Team1ID: match.Team1.TeamID, Team2ID: match.Team2.TeamID}
}

// loadAnnouncedStarts returns which of the tournament starts are announced already (by start log entry ID). Only a
// shortcut: insertAnnouncedStartInTx decides.
func (s *Store) loadAnnouncedStarts(ctx context.Context, startLogEntryIDs []int64) (map[int64]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT start_log_entry_id FROM notification_tournament_announcements WHERE start_log_entry_id = ANY($1)`,
		startLogEntryIDs)
	if err != nil {
		return nil, err
	}
	return collectIDSet(rows)
}

// loadAnnouncedPairings returns which pairings of the matches are announced already. Only a shortcut:
// insertAnnouncedPairingInTx decides.
func (s *Store) loadAnnouncedPairings(ctx context.Context, matchIDs []int64) (map[pairing]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT match_id, team1_id, team2_id FROM notification_match_announcements WHERE match_id = ANY($1)`,
		matchIDs)
	if err != nil {
		return nil, err
	}
	return collectPairingSet(rows)
}

// insertAnnouncedStartInTx records a tournament start as announced and reports whether it was
// new; false means another run (or the baseline) recorded it first.
func insertAnnouncedStartInTx(ctx context.Context, tx pgx.Tx, tournament tournaments.StartedTournament, now time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO notification_tournament_announcements (start_log_entry_id, tournament_id, announced_at)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, tournament.StartLogEntryID, tournament.TournamentID, now)
	return err == nil && tag.RowsAffected() > 0, err
}

// insertAnnouncedPairingInTx records a pairing as announced and reports whether it was new (a
// pairing may be named by both of its teams' start messages, hence ON CONFLICT).
func insertAnnouncedPairingInTx(ctx context.Context, tx pgx.Tx, announced pairing, now time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO notification_match_announcements (match_id, team1_id, team2_id, announced_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, announced.MatchID, announced.Team1ID, announced.Team2ID, now)
	return err == nil && tag.RowsAffected() > 0, err
}

// ---------- Seat selections ----------

// insertAnnouncedSeatSelectionInTx records an opening of a seat selection as announced and reports
// whether it was new; false means another run (or the baseline) recorded it first.
func insertAnnouncedSeatSelectionInTx(ctx context.Context, tx pgx.Tx, openSelection seats.OpenSelection, now time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO notification_seat_selection_announcements (event_id, opens_at, announced_at)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, openSelection.EventID, openSelection.OpensAt, now)
	return err == nil && tag.RowsAffected() > 0, err
}

// ---------- News ----------

// listAnnouncedNews reports which of the posts are announced already.
func (s *Store) listAnnouncedNews(ctx context.Context, newsIDs []int64) (map[int64]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT news_id FROM notification_news_announcements WHERE news_id = ANY($1)`, newsIDs)
	if err != nil {
		return nil, err
	}
	return collectIDSet(rows)
}

// insertAnnouncedNewsInTx records a post as announced and reports whether it was new; false means
// another run (or the baseline) recorded it first.
func insertAnnouncedNewsInTx(ctx context.Context, tx pgx.Tx, newsID int64, now time.Time) (bool, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO notification_news_announcements (news_id, announced_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`, newsID, now)
	return err == nil && tag.RowsAffected() > 0, err
}

// loadNewsAnnouncedAt returns when a post was announced, nil while it was not.
func (s *Store) loadNewsAnnouncedAt(ctx context.Context, newsID int64) (*time.Time, error) {
	var announcedAt time.Time
	err := s.db.QueryRow(ctx, `SELECT announced_at FROM notification_news_announcements WHERE news_id = $1`, newsID).Scan(&announcedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &announcedAt, nil
}

// listPublicNewsIDs returns every post that became public within the window, whatever its switch says: switching a
// channel on never catches up on news, a post that was public already is not announced to the new channel.
func (s *Store) listPublicNewsIDs(ctx context.Context, now time.Time) ([]int64, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM news WHERE published_at > $2 AND published_at <= $1`, now, now.Add(-newsAnnouncementWindow))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// recordPublicNewsInTx records news posts as announced without queueing anything. The posts are locked ascending first;
// one that is being deleted drops out.
func recordPublicNewsInTx(ctx context.Context, tx pgx.Tx, newsIDs []int64, now time.Time) error {
	_, err := tx.Exec(ctx, `
		WITH existing_post AS (SELECT id FROM news WHERE id = ANY($1) ORDER BY id FOR KEY SHARE)
		INSERT INTO notification_news_announcements (news_id, announced_at)
		SELECT id, $2 FROM existing_post
		ON CONFLICT DO NOTHING`, newsIDs, now)
	return err
}
