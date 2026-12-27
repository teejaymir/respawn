// Database access for the team notifications (internal/notifications), read-only: is a person still
// in a team, and still its captain? notifications asks right before sending, so a message
// about a team change is dropped when the situation has moved on (the person was removed and
// joined again, the captaincy changed hands once more).

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TeamMembership is the standing of one person in one team as it is now.
type TeamMembership struct {
	// TeamName is the current name of the team; empty for a team of size 1 (the nickname is
	// shown there).
	TeamName string
	// IsMember: the person has an entry in the team.
	IsMember bool
	// IsCaptain: the person is the captain of the team.
	IsCaptain bool
}

// GetTeamMembership returns the standing of the user in the team; found is false when the
// team does not exist (any more).
func (s *Store) GetTeamMembership(ctx context.Context, teamID, userID int64) (membership TeamMembership, found bool, err error) {
	err = s.db.QueryRow(ctx, `
		SELECT team.name, team.captain_user_id = $2,
		       EXISTS (SELECT 1 FROM tournament_entries entry WHERE entry.team_id = team.id AND entry.user_id = $2)
		FROM tournament_teams team WHERE team.id = $1`, teamID, userID).
		Scan(&membership.TeamName, &membership.IsCaptain, &membership.IsMember)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamMembership{}, false, nil
	}
	return membership, err == nil, err
}
