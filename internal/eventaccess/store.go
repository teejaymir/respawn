// The query behind the rule: may this viewer know of this event?

package eventaccess

import (
	"context"

	"respawn/internal/database"
)

// IsVisible reports whether the event exists and the viewer may see it. Both are one answer on
// purpose: whoever asks cannot tell a restricted event from a missing one.
func IsVisible(ctx context.Context, db database.Querier, eventID int64, viewer Viewer) (bool, error) {
	var isVisible bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM events WHERE events.id = $1 AND `+
		Condition("events", "$2", "$3")+`)`, eventID, viewer.UserID, viewer.SeesAll).Scan(&isVisible)
	return isVisible, err
}
