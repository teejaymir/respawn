// Row locks on versions that a deletion in another area takes before its own rows.

package revisions

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// LockForUserDeletionInTx locks all versions (ascending by ID) an account saved, before the account is
// deleted: deleting an entry removes its versions one after another, and the deletion of the account
// clears their author – each would hold versions the other one needs.
func LockForUserDeletionInTx(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM revisions WHERE created_by = $1 ORDER BY id FOR NO KEY UPDATE`, userID)
	return err
}
