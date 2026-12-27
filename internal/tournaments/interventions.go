// Interventions of the orga in a match, without database and HTTP: what the page showed when the orga decided, and
// whether that still holds. The store compares it under the lock (store_matches.go), the forms carry it along as hidden
// fields (match_tools.go). The shown pairing also counts for the report of a captain (store_reports.go).

package tournaments

import (
	"slices"

	"respawn/internal/tournaments/competition"
)

// MatchIntervention is a change to a match by the orga: which match, what its page showed, why and who acts.
type MatchIntervention struct {
	TournamentID, MatchID int64
	ExpectedTeams         ExpectedTeams
	// ConfirmedResetMatchIDs are the follow-up matches the prompt named (FollowUpResetError) and whose results the orga
	// gives up. Not a plain "yes": another follow-up match may have been decided while the prompt was open.
	ConfirmedResetMatchIDs []int64
	Reason                 string // optional, as entered; goes into the log
	ActorUserID            int64
}

// isEveryResetConfirmed reports whether the orga has agreed to each of these resets (also if there are none).
func (intervention MatchIntervention) isEveryResetConfirmed(resetMatches []*competition.Match) bool {
	return !slices.ContainsFunc(resetMatches, func(match *competition.Match) bool {
		return !slices.Contains(intervention.ConfirmedResetMatchIDs, match.ID)
	})
}

// ExpectedTeams is the pairing the page showed. A correction in an earlier match can put other teams into a match while
// its page is open; the points would then count for the wrong ones.
type ExpectedTeams struct {
	Team1ID, Team2ID *int64 // nil = the slot was still empty
	IsGiven          bool   // false if the form did not send both; then nothing matches
}

// isPairingOf reports whether these are still the teams of the match (its two slots, nil = empty), in this order.
func (expected ExpectedTeams) isPairingOf(team1ID, team2ID *int64) bool {
	isSameTeam := func(expectedID, currentID *int64) bool {
		if expectedID == nil || currentID == nil {
			return expectedID == currentID
		}
		return *expectedID == *currentID
	}
	return expected.IsGiven && isSameTeam(expected.Team1ID, team1ID) && isSameTeam(expected.Team2ID, team2ID)
}

// isReportedScoreOf reports whether the match (with a report) has exactly these points.
func (input ScoreInput) isReportedScoreOf(match *competition.Match) bool {
	return input.Score1 != nil && input.Score2 != nil && *input.Score1 == *match.Score1 && *input.Score2 == *match.Score2
}
