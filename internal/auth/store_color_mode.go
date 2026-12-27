// Database access: the colour mode of an account.

package auth

import (
	"context"
	"fmt"
)

// SetColorMode stores the colour mode of an account. ErrUnknownColorMode for any other value,
// ErrNotFound if there is no such account.
func (s *Store) SetColorMode(ctx context.Context, userID int64, colorMode string) error {
	if !IsKnownColorMode(colorMode) {
		return ErrUnknownColorMode
	}
	result, err := s.db.Exec(ctx, `UPDATE users SET color_mode = $2 WHERE id = $1`, userID, colorMode)
	if err != nil {
		return fmt.Errorf("storing colour mode: %w", err)
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
