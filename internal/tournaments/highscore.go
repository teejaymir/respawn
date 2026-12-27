// Highscore tournament mode in the package tournaments: the submission as the store and
// display know it (with names, note and check), the translation into the
// inputs of competition's highscore list, and the rules for who may submit
// a value and until when. Reading and displaying values, as well as the highscore
// list itself, are in competition/highscore.go.

package tournaments

import (
	"time"

	"respawn/internal/tournaments/competition"
)

// ---------- Data model ----------

// HighscoreEntry is a submission of a team (one attempt).
type HighscoreEntry struct {
	ID                  int64
	TeamID              int64
	SubmittedByNickname string // empty if the account has been deleted
	Value               int64  // points or milliseconds
	Note                string // team's note, e.g. a link to the proof
	Status              string // competition.HighscoreSubmitted, …Confirmed, …Rejected
	SubmittedAt         time.Time
	ReviewedByNickname  string     // organizer who confirmed or rejected it
	ReviewedAt          *time.Time // nil as long as nobody has checked it
	ReviewReason        string     // reason for a rejection
}

// ---------- Highscore list ----------

// buildHighscoreRanking builds the highscore list (competition.BuildHighscoreRanking)
// from the submissions, as the store reads them, and the teams: the submission
// passes on only team, value, status and time.
func buildHighscoreRanking(entries []HighscoreEntry, teams []competition.HighscoreTeam, kind string) []competition.HighscoreRow {
	attempts := make([]competition.HighscoreAttempt, len(entries))
	for i, entry := range entries {
		attempts[i] = competition.HighscoreAttempt{TeamID: entry.TeamID, Value: entry.Value,
			Status: entry.Status, SubmittedAt: entry.SubmittedAt}
	}
	return competition.BuildHighscoreRanking(attempts, teams, kind)
}

// rankingTeamsOf turns the teams of the tournament page into the teams of the
// highscore list: ID, label (Team.Label) and disqualification.
func rankingTeamsOf(teams []Team) []competition.HighscoreTeam {
	rankingTeams := make([]competition.HighscoreTeam, len(teams))
	for i, team := range teams {
		rankingTeams[i] = competition.HighscoreTeam{ID: team.ID, Label: team.Label(), IsDisqualified: team.IsDisqualified}
	}
	return rankingTeams
}

// ---------- Who may submit? ----------

// highscoreSubmitter is what the rule for submitting needs to know about the user in this tournament.
type highscoreSubmitter struct {
	isEntered      bool // in a team of the tournament
	isCaptain      bool // of this team
	isDisqualified bool // the team
}

// highscoreSubmitError decides whether the user may submit a value for their team right now; nil = yes. The store asks it
// under the lock, the public page to show the form "Wert einreichen". Errors in this order: ErrNotHighscore,
// ErrTournamentCancelled, ErrSubmissionsClosed (not running or end time reached), ErrNotEntered, ErrNotCaptain,
// competition.ErrTeamDisqualified.
func highscoreSubmitError(tournament Tournament, submitter highscoreSubmitter, now time.Time) error {
	switch {
	case tournament.Version.Format != competition.FormatHighscore:
		return ErrNotHighscore
	case tournament.IsCancelled():
		return ErrTournamentCancelled
	case !isHighscoreSubmissionOpen(tournament, now):
		return ErrSubmissionsClosed
	case !submitter.isEntered:
		return ErrNotEntered
	case !submitter.isCaptain:
		return ErrNotCaptain
	case submitter.isDisqualified:
		return competition.ErrTeamDisqualified
	}
	return nil
}

// isHighscoreSubmissionOpen reports whether submitting is allowed in the tournament right now:
// highscore mode, status "läuft" and the end time not yet reached.
// The time is checked, not only the status – the ticker only sets the
// tournament to "beendet" up to a minute after the end time.
func isHighscoreSubmissionOpen(tournament Tournament, now time.Time) bool {
	return tournament.Version.Format == competition.FormatHighscore && tournament.Status == StatusRunning &&
		tournament.SubmissionsEndAt != nil && now.Before(*tournament.SubmissionsEndAt)
}
