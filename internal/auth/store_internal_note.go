// Database access: the internal note of the orga (see internal_note.go).

package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// GetInternalNote returns the note of an account ("" = none); ErrNotFound if there is no such
// account. Call it only for pages of the orga.
func (s *Store) GetInternalNote(ctx context.Context, userID int64) (string, error) {
	var note string
	err := s.db.QueryRow(ctx, `SELECT internal_note FROM users WHERE id = $1`, userID).Scan(&note)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("loading internal note: %w", err)
	}
	return note, nil
}

// SetInternalNote normalizes and stores the note of an account; an empty text removes it.
// ErrInternalNoteTooLong for too long a text, ErrNotFound if there is no such account. Whether
// the viewer may edit the account is the caller's check.
func (s *Store) SetInternalNote(ctx context.Context, userID int64, note string) error {
	note = NormalizeInternalNote(note)
	if err := ValidateInternalNote(note); err != nil {
		return err
	}
	result, err := s.db.Exec(ctx, `UPDATE users SET internal_note = $2 WHERE id = $1`, userID, note)
	if err != nil {
		return fmt.Errorf("storing internal note: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListUserIDsWithInternalNote reports which of the accounts have a note, for the mark in the user
// list. It returns only that fact, never the text.
func (s *Store) ListUserIDsWithInternalNote(ctx context.Context, userIDs []int64) (map[int64]bool, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) AND internal_note <> ''`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("listing accounts with internal note: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("reading accounts with internal note: %w", err)
	}
	hasNote := make(map[int64]bool, len(ids))
	for _, id := range ids {
		hasNote[id] = true
	}
	return hasNote, nil
}
