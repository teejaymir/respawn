// Database access for the details the check-in desk corrects.

package auth

import "context"

// UpdateIdentityDetails writes first name, last name, birth date and LAN card of an account and leaves
// everything else alone. UpdateUser would write the whole account as the caller loaded it, and so take back
// what somebody else changed meanwhile – above all a block. ErrLANCardTaken if another account has the
// card, ErrNotFound if the account does not exist (any more).
func (s *Store) UpdateIdentityDetails(ctx context.Context, id int64, details IdentityDetails) error {
	return requireRow(s.db.Exec(ctx, `
		UPDATE users SET first_name = $2, last_name = $3, birth_date = $4, lan_card_id = NULLIF($5, ''), updated_at = now()
		WHERE id = $1`, id, details.FirstName, details.LastName, nullableDate(details.BirthDate), details.LANCardID))
}
