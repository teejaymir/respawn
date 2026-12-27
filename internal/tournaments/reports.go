// The rules for reporting a result as a team, without database and HTTP: the input from the reporter's point of view and
// who may report which match. The store applies them under the lock (store_reports.go), the pages to show the form.

package tournaments

import "respawn/internal/tournaments/competition"

// maxReportChanges is how often one account may change the reported result of one match. Each change is an entry in the
// log of the orga, so without a limit two captains who disagree (or one with a script) could fill it.
const maxReportChanges = 10

// ReportInput is the result a captain reports, from their point of view.
type ReportInput struct {
	OwnScore, OpponentScore *int
}

// Validate returns error messages per form field (own_score, opponent_score) by the rules of ScoreInput.Validate;
// empty means valid.
func (input ReportInput) Validate(allowsDraw bool) map[string]string {
	fieldErrors := map[string]string{}
	scoreErrors := ScoreInput{Score1: input.OwnScore, Score2: input.OpponentScore}.Validate(allowsDraw)
	for scoreField, reportField := range map[string]string{"score1": "own_score", "score2": "opponent_score"} {
		if message, hasError := scoreErrors[scoreField]; hasError {
			fieldErrors[reportField] = message
		}
	}
	return fieldErrors
}

// scoreOfMatch assigns the points to the teams of the match; isTeam1 reports whether the reporter plays as team 1.
func (input ReportInput) scoreOfMatch(isTeam1 bool) ScoreInput {
	if isTeam1 {
		return ScoreInput{Score1: input.OwnScore, Score2: input.OpponentScore}
	}
	return ScoreInput{Score1: input.OpponentScore, Score2: input.OwnScore}
}

// isReportChanged reports whether the score replaces a reported result with a different one; a first report changes nothing.
func isReportChanged(match storedMatch, score ScoreInput) bool {
	return match.status == competition.MatchReported && match.score1 != nil && match.score2 != nil &&
		(*match.score1 != *score.Score1 || *match.score2 != *score.Score2)
}

// reportError decides whether the team teamID (0 = the user is no captain) may report a result for the match; nil =
// yes. Errors in this order: ErrNotInMatch, competition.ErrMatchClosed (tournament not running, no opponent yet,
// already confirmed or walkover), competition.ErrTeamDisqualified (it cannot win, so it cannot report either).
func reportError(match storedMatch, teamID int64, isDisqualified, isRunning bool) error {
	isInMatch := teamID != 0 && ((match.team1ID != nil && *match.team1ID == teamID) || (match.team2ID != nil && *match.team2ID == teamID))
	isOpen := match.team1ID != nil && match.team2ID != nil &&
		(match.status == competition.MatchPending || match.status == competition.MatchReported)
	switch {
	case !isInMatch:
		return ErrNotInMatch
	case !isRunning || !isOpen:
		return competition.ErrMatchClosed
	case isDisqualified:
		return competition.ErrTeamDisqualified
	}
	return nil
}

// canReportMatch reports whether the team teamID may report a result for a match of a running tournament
// (reportError). The public bracket shows the form "Ergebnis melden" exactly then.
func canReportMatch(match Match, teamID int64) bool {
	stored := storedMatch{status: match.Status}
	isDisqualified := false
	if match.Team1 != nil {
		stored.team1ID = &match.Team1.ID
		isDisqualified = isDisqualified || (match.Team1.ID == teamID && match.Team1.IsDisqualified)
	}
	if match.Team2 != nil {
		stored.team2ID = &match.Team2.ID
		isDisqualified = isDisqualified || (match.Team2.ID == teamID && match.Team2.IsDisqualified)
	}
	return reportError(stored, teamID, isDisqualified, true) == nil
}
