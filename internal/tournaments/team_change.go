// Changes of a team that its participants cause themselves (leave, dissolve,
// remove a member, hand over the captaincy).
//
// The store returns a TeamChange from the transaction (read before anything is
// deleted); the service fires the hook TeamChanged with it after the commit.
// internal/app points the hook at the notification core, so this
// package does not import notifications (same pattern as seats.SeatChange).
// Removals by the orga are not reported.

package tournaments

import "time"

// TeamChangeKind names what happened to the team.
type TeamChangeKind string

const (
	// TeamChangeDissolved: the captain left, the team is gone and everyone is refunded.
	TeamChangeDissolved TeamChangeKind = "dissolved"
	// TeamChangeMemberRemoved: the captain removed a member.
	TeamChangeMemberRemoved TeamChangeKind = "member_removed"
	// TeamChangeCaptainAssigned: the captain made another member the captain.
	TeamChangeCaptainAssigned TeamChangeKind = "captain_assigned"
)

// TeamChange is a change of a team made by one of its participants.
type TeamChange struct {
	Kind         TeamChangeKind
	TournamentID int64
	// TeamID is the team; for TeamChangeDissolved it is the old ID and only information,
	// because the team does not exist anymore.
	TeamID   int64
	TeamName string
	// AffectedUserIDs are the accounts that are told: all other members when dissolved,
	// the removed member, or the new captain. Never the acting person.
	AffectedUserIDs []int64
	ActorUserID     int64
	// ChangedAt is the moment of the change, taken under the lock of the tournament. The receivers run after the
	// commit, so of two changes right after each other the later one may arrive first.
	ChangedAt time.Time
}
