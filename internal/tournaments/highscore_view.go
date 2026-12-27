// Display of the highscore tournament mode: highscore list with end time and winner
// (public and in the admin, as part of the bracket), the viewer's own
// submissions with the form "Wert einreichen" (public), and all
// submissions with confirm/reject/take back, as well as "Wert eintragen"
// (admin). The data come from store_highscores.go, the ranking from
// highscore.go (buildHighscoreRanking → competition).

package tournaments

import (
	"net/http"
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Data for the templates ----------

// HighscoreStage feeds the fragment tournament_highscores (highscore list) and
// in the admin additionally admin_tournament_highscores (all submissions,
// "Wert eintragen").
type HighscoreStage struct {
	ScoreKind           string
	IsSinglePlayer      bool // team size 1: column "Spieler" instead of "Team"
	Rows                []HighscoreRowView
	IsSubmissionOpen    bool            // running and end time not reached (isHighscoreSubmissionOpen)
	IsSubmissionOver    bool            // started (running or over) and end time reached
	SubmissionsEndLabel string          // "So 11.08., 14:00"
	Placements          []PlacementView // after the end: ranks 1 to 3 of the highscore list, otherwise empty
	shownAt             time.Time       // the moment IsSubmissionOpen is about; the rest of the page uses the same

	// Only in the admin
	Entries           []HighscoreEntryView // open first, then all others; each newest first
	EntriesShownLimit int                  // > 0: there are more submissions, only this many are shown
	EnterForm         highscoreEnterForm
	RejectForm        highscoreRejectForm // error on the form "Ablehnen"/"Zurücknehmen" of a submission
}

// highscoreRejectForm keeps, after an error, the input and message on the
// reason field of exactly one submission (EntryID 0 = no error).
type highscoreRejectForm struct {
	EntryID int64
	Reason  string
	Error   string
}

// RejectError returns the error on the reject form of the submission entryID (empty = none).
func (stage HighscoreStage) RejectError(entryID int64) string {
	if stage.RejectForm.EntryID == entryID {
		return stage.RejectForm.Error
	}
	return ""
}

// RejectReason returns the last entered reason for the submission entryID.
func (stage HighscoreStage) RejectReason(entryID int64) string {
	if stage.RejectForm.EntryID == entryID {
		return stage.RejectForm.Reason
	}
	return ""
}

// HighscoreRowView is a row of the highscore list with finished texts.
type HighscoreRowView struct {
	competition.HighscoreRow
	BestValueLabel   string // "1:23,456" or "12.500"
	SubmittedAtLabel string // "So 11.08., 13:05"
}

// HighscoreEntryView is a submission with finished texts.
type HighscoreEntryView struct {
	HighscoreEntry
	TeamLabel        string
	ValueLabel       string
	SubmittedAtLabel string
	StatusLabel      string // "eingereicht", "bestätigt", "abgelehnt"
	ReviewedAtLabel  string // empty as long as nobody has checked it
}

// highscoreEnterForm is the form "Wert eintragen" of the organizers: choice of the
// teams (without disqualified ones) and, after an error, the input and messages
// (fields team_id, score, note).
type highscoreEnterForm struct {
	Teams  []Team
	Values highscoreFormValues
	Errors map[string]string
}

// highscoreFormValues are the fields of "Wert einreichen" resp. "Wert eintragen" as entered.
type highscoreFormValues struct {
	TeamID, Score, Note string
}

// ScorePlaceholder returns the input hint in the field "Wert" per scoring kind.
func (stage HighscoreStage) ScorePlaceholder() string {
	return scorePlaceholder(stage.ScoreKind, web.CurrentSeparators())
}

// IsTime reports whether the scoring is a time (explanation below the highscore list).
func (stage HighscoreStage) IsTime() bool { return stage.ScoreKind == competition.ScoreKindTime }

// ownHighscoreView feeds, in the public area, the part "Deine Werte":
// the form "Wert einreichen" (only the captain, as long as submitting
// is allowed) and the submissions of the own team with status.
type ownHighscoreView struct {
	TeamLabel         string
	ScoreKind         string
	CanSubmit         bool // captain, team not disqualified, submitting open
	IsCaptain         bool
	IsDisqualified    bool
	IsSubmissionOpen  bool
	Entries           []HighscoreEntryView
	EntriesShownLimit int // > 0: there are more submissions, only this many (the newest) are shown

	// form after an error
	Values highscoreFormValues
	Errors map[string]string
}

// ScorePlaceholder returns the input hint in the field "Wert" per scoring kind.
func (view ownHighscoreView) ScorePlaceholder() string {
	return scorePlaceholder(view.ScoreKind, web.CurrentSeparators())
}

// IsTime reports whether the scoring is a time (hint text below the field).
func (view ownHighscoreView) IsTime() bool { return view.ScoreKind == competition.ScoreKindTime }

// highscoreEntryList feeds the fragment tournament_highscore_entry_list: the
// submissions of one team, public ("Deine Werte") or on the team page of the
// orga, which additionally shows who checked them and when.
type highscoreEntryList struct {
	Entries       []HighscoreEntryView
	IsReviewShown bool // orga: time and person of the check, reason also for withdrawn values
}

// withoutReviewDetails removes from the team's own submissions what only the orga sees: who
// checked a value and when, and the reason unless the value was rejected (then the team
// needs it). Templates get only what the viewer may see – hiding it in the template would
// not keep it from a changed one.
func withoutReviewDetails(views []HighscoreEntryView) []HighscoreEntryView {
	for i := range views {
		views[i].ReviewedByNickname, views[i].ReviewedAt, views[i].ReviewedAtLabel = "", nil, ""
		if views[i].Status != competition.HighscoreRejected {
			views[i].ReviewReason = ""
		}
	}
	return views
}

// EntryList returns the own submissions for the fragment tournament_highscore_entry_list.
func (view ownHighscoreView) EntryList() highscoreEntryList {
	return highscoreEntryList{Entries: view.Entries}
}

// scorePlaceholder is the example in the field "Wert": a time or points, written
// with the separators of the display setting (Admin → Darstellung) like the hint
// below the field and the highscore list.
func scorePlaceholder(kind string, separators web.NumberSeparators) string {
	if kind == competition.ScoreKindTime {
		return "1:23" + separators.Decimal + "456"
	}
	return "12" + separators.Thousands + "500"
}

// highscoreStatusLabel describes the status of a submission.
func highscoreStatusLabel(status string) string {
	switch status {
	case competition.HighscoreConfirmed:
		return messages.Text("tournaments.highscore_status_confirmed")
	case competition.HighscoreRejected:
		return messages.Text("tournaments.highscore_status_rejected")
	}
	return messages.Text("tournaments.highscore_status_submitted")
}

// ---------- Building ----------

// newHighscoreStage builds the highscore list of a started highscore tournament
// at the time now: ranks (buildHighscoreRanking), end time and – as soon as the
// end time is reached – the placement (rank 1 to 3). Cancelled tournaments have no end and
// no placement (the note "abgebrochen" is already on the page).
func newHighscoreStage(tournament Tournament, entries []HighscoreEntry, teams []Team, now time.Time,
	location *time.Location) *HighscoreStage {
	kind := tournament.Version.ScoreKind
	stage := &HighscoreStage{ScoreKind: kind, IsSinglePlayer: tournament.Version.TeamSize == 1,
		IsSubmissionOpen: isHighscoreSubmissionOpen(tournament, now), shownAt: now}
	stage.SubmissionsEndLabel = submissionsEndLabel(tournament, location)
	isStarted := tournament.Status == StatusRunning || tournament.Status == StatusFinished
	stage.IsSubmissionOver = isStarted && !stage.IsSubmissionOpen
	for _, row := range buildHighscoreRanking(entries, rankingTeamsOf(teams), kind) {
		stage.Rows = append(stage.Rows, HighscoreRowView{HighscoreRow: row,
			BestValueLabel: competition.FormatScoreValue(kind, row.BestValue, web.DecimalSeparator()), SubmittedAtLabel: web.FormatWeekdayTime(row.BestSubmittedAt, location)})
	}
	if stage.IsSubmissionOver {
		for _, row := range stage.Rows[:min(len(stage.Rows), maxPlacementRank)] {
			stage.Placements = append(stage.Placements, PlacementView{Rank: row.Rank, Label: row.Label})
		}
	}
	return stage
}

// newOwnHighscoreView builds the part "Deine Werte" for a member of the team, without the submissions: whether they may
// submit, or what the page says instead. Both are about the moment of the stage.
func newOwnHighscoreView(tournament Tournament, team Team, stage *HighscoreStage, userID int64) *ownHighscoreView {
	view := &ownHighscoreView{TeamLabel: team.Label(), ScoreKind: tournament.Version.ScoreKind,
		IsCaptain: team.CaptainUserID == userID, IsDisqualified: team.IsDisqualified, IsSubmissionOpen: stage.IsSubmissionOpen}
	submitter := highscoreSubmitter{isEntered: true, isCaptain: view.IsCaptain, isDisqualified: view.IsDisqualified}
	view.CanSubmit = highscoreSubmitError(tournament, submitter, stage.shownAt) == nil
	return view
}

// submissionsEndLabel returns the end of submitting of a highscore tournament
// ("So 11.08., 14:00"); empty before the start and for other modes. Shared by
// the tournament page, its control and the highscore list.
func submissionsEndLabel(tournament Tournament, location *time.Location) string {
	if tournament.SubmissionsEndAt == nil {
		return ""
	}
	return web.FormatWeekdayTime(*tournament.SubmissionsEndAt, location)
}

// newHighscoreEntryViews presents submissions with team names, value, time and
// status; teamLabels come from the teams of the tournament.
func newHighscoreEntryViews(entries []HighscoreEntry, teams []Team, kind string, location *time.Location) []HighscoreEntryView {
	teamLabels := map[int64]string{}
	for _, team := range teams {
		teamLabels[team.ID] = team.Label()
	}
	views := make([]HighscoreEntryView, 0, len(entries))
	for _, entry := range entries {
		view := HighscoreEntryView{HighscoreEntry: entry, TeamLabel: teamLabels[entry.TeamID],
			ValueLabel: competition.FormatScoreValue(kind, entry.Value, web.DecimalSeparator()), SubmittedAtLabel: web.FormatWeekdayTime(entry.SubmittedAt, location),
			StatusLabel: highscoreStatusLabel(entry.Status)}
		if entry.ReviewedAt != nil {
			view.ReviewedAtLabel = web.FormatWeekdayTime(*entry.ReviewedAt, location)
		}
		views = append(views, view)
	}
	return views
}

// loadHighscoreStage loads the submissions and builds the highscore list (teams as
// loaded); with isAdmin additionally all submissions and the choice
// for "Wert eintragen". For other modes nil.
func (h *Handler) loadHighscoreStage(r *http.Request, tournament Tournament, teams []Team, isAdmin bool) (*HighscoreStage, error) {
	if tournament.Version.Format != competition.FormatHighscore {
		return nil, nil
	}
	confirmedEntries, err := h.service.ListConfirmedHighscoreEntries(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	stage := newHighscoreStage(tournament, confirmedEntries, teams, time.Now(), h.location)
	if !isAdmin {
		return stage, nil
	}
	// Open first – they wait for the organizers –, then the others, each
	// newest first (order of the store, capped at maxListedEntries)
	entries, hasMore, err := h.service.ListHighscoreEntries(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	stage.Entries = newHighscoreEntryViews(entries, teams, tournament.Version.ScoreKind, h.location)
	stage.EntriesShownLimit = shownLimitOf(hasMore)
	for _, team := range teams {
		if !team.IsDisqualified {
			stage.EnterForm.Teams = append(stage.EnterForm.Teams, team)
		}
	}
	return stage, nil
}

// HighscoreAdmin feeds the fragment admin_tournament_highscores: the
// highscore list with the addresses of the tournament – Go templates can only
// pass one value to a fragment.
type HighscoreAdmin struct {
	EventID      int64
	TournamentID int64
	Stage        *HighscoreStage
}

// HighscoreAdmin wraps the highscore list for the fragment admin_tournament_highscores.
func (bracket Bracket) HighscoreAdmin() HighscoreAdmin {
	return HighscoreAdmin{EventID: bracket.EventID, TournamentID: bracket.TournamentID, Stage: bracket.Highscore}
}
