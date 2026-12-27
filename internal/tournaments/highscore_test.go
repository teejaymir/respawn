// Tests of the highscore mode in the package tournaments: input check, whether
// submitting is allowed, and the highscore list for display.

package tournaments

import (
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// TestHighscoreInputFieldErrors checks the field errors of "Wert einreichen" per scoring kind.
func TestHighscoreInputFieldErrors(t *testing.T) {
	longNote := strings.Repeat("ä", 301)
	testCases := []struct {
		name, kind   string
		input        HighscoreInput
		wantedFields []string
	}{
		{"Zeit gültig", competition.ScoreKindTime, HighscoreInput{Score: "1:23,456"}, nil},
		{"Punkte gültig mit Hinweis", competition.ScoreKindPoints, HighscoreInput{Score: "12.500", Note: "https://example.org/beweis.png"}, nil},
		{"Zeit falsch", competition.ScoreKindTime, HighscoreInput{Score: "1:2:3:4"}, []string{"score"}},
		{"Punkte als Zeit", competition.ScoreKindPoints, HighscoreInput{Score: "1:23"}, []string{"score"}},
		{"leer", competition.ScoreKindPoints, HighscoreInput{Score: "  "}, []string{"score"}},
		{"Hinweis zu lang", competition.ScoreKindPoints, HighscoreInput{Score: "5", Note: longNote}, []string{"note"}},
		{"Hinweis mit NUL", competition.ScoreKindPoints, HighscoreInput{Score: "5", Note: "Beweis\x00"}, []string{"note"}},
		{"Hinweis genau 300 Zeichen", competition.ScoreKindPoints, HighscoreInput{Score: "5", Note: strings.Repeat("ä", 300)}, nil},
		{"beides falsch", competition.ScoreKindTime, HighscoreInput{Score: "abc", Note: longNote}, []string{"note", "score"}},
	}
	for _, testCase := range testCases {
		_, _, fieldErrors := testCase.input.parse(testCase.kind)
		var fields []string
		for field := range fieldErrors {
			fields = append(fields, field)
		}
		slices.Sort(fields)
		if !slices.Equal(fields, testCase.wantedFields) {
			t.Errorf("%s: fields %v, want %v", testCase.name, fields, testCase.wantedFields)
		}
	}
}

// TestHighscoreInputParse checks the value and the trimmed note, and that a missing team is reported next to the other errors.
func TestHighscoreInputParse(t *testing.T) {
	input := HighscoreInput{Score: " 1:23,456 ", Note: "  Beweis \n"}
	if value, note, fieldErrors := input.parse(competition.ScoreKindTime); value != 83456 || note != "Beweis" || len(fieldErrors) > 0 {
		t.Errorf("parse = %d, %q, %v, want 83456, \"Beweis\", no errors", value, note, fieldErrors)
	}
	if value, note, fieldErrors := input.parseForTeam(competition.ScoreKindTime, 7); value != 83456 || note != "Beweis" || len(fieldErrors) > 0 {
		t.Errorf("parseForTeam = %d, %q, %v, want 83456, \"Beweis\", no errors", value, note, fieldErrors)
	}
	teamRequired := messages.Text("tournaments.team_required")
	if _, _, fieldErrors := input.parseForTeam(competition.ScoreKindTime, 0); len(fieldErrors) != 1 || fieldErrors["team_id"] != teamRequired {
		t.Errorf("without a team: %v, want only team_id", fieldErrors)
	}
	_, _, fieldErrors := HighscoreInput{Score: "quatsch"}.parseForTeam(competition.ScoreKindTime, 0)
	if len(fieldErrors) != 2 || fieldErrors["team_id"] != teamRequired || fieldErrors["score"] == "" {
		t.Errorf("without a team and with a wrong value: %v, want team_id and score", fieldErrors)
	}
}

// TestIsHighscoreSubmissionOpen checks that submitting depends on the status and the
// time: only "läuft" and before the end time (the end time itself already counts
// as over).
func TestIsHighscoreSubmissionOpen(t *testing.T) {
	end := time.Date(2030, 8, 11, 14, 0, 0, 0, time.UTC)
	tournamentWith := func(format, status string, submissionsEndAt *time.Time) Tournament {
		return Tournament{Status: status, SubmissionsEndAt: submissionsEndAt, Version: TemplateVersion{FormatSettings: FormatSettings{Format: format}}}
	}
	testCases := []struct {
		name       string
		tournament Tournament
		now        time.Time
		want       bool
	}{
		{"läuft, vor dem Ende", tournamentWith(competition.FormatHighscore, StatusRunning, &end), end.Add(-time.Second), true},
		{"läuft, genau am Ende", tournamentWith(competition.FormatHighscore, StatusRunning, &end), end, false},
		{"läuft, nach dem Ende (Ticker noch nicht gelaufen)", tournamentWith(competition.FormatHighscore, StatusRunning, &end), end.Add(time.Minute), false},
		{"Anmeldephase", tournamentWith(competition.FormatHighscore, StatusRegistration, nil), end.Add(-time.Hour), false},
		{"beendet", tournamentWith(competition.FormatHighscore, StatusFinished, &end), end.Add(-time.Hour), false},
		{"abgebrochen", tournamentWith(competition.FormatHighscore, StatusCancelled, &end), end.Add(-time.Hour), false},
		{"läuft ohne Endzeit", tournamentWith(competition.FormatHighscore, StatusRunning, nil), end, false},
		{"anderer Modus", tournamentWith(competition.FormatSingleElimination, StatusRunning, &end), end.Add(-time.Hour), false},
	}
	for _, testCase := range testCases {
		if got := isHighscoreSubmissionOpen(testCase.tournament, testCase.now); got != testCase.want {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestHighscoreSubmitError checks who may submit a value and which reason is named first when several apply.
func TestHighscoreSubmitError(t *testing.T) {
	end := time.Date(2030, 8, 11, 14, 0, 0, 0, time.UTC)
	tournamentWith := func(format, status string) Tournament {
		return Tournament{Status: status, SubmissionsEndAt: &end, Version: TemplateVersion{FormatSettings: FormatSettings{Format: format}}}
	}
	running := tournamentWith(competition.FormatHighscore, StatusRunning)
	beforeEnd, afterEnd := end.Add(-time.Hour), end.Add(time.Minute)
	captain := highscoreSubmitter{isEntered: true, isCaptain: true}
	testCases := []struct {
		name       string
		tournament Tournament
		submitter  highscoreSubmitter
		now        time.Time
		want       error
	}{
		{"captain", running, captain, beforeEnd, nil},
		{"other mode, cancelled", tournamentWith(competition.FormatGroups, StatusCancelled), highscoreSubmitter{}, afterEnd, ErrNotHighscore},
		{"cancelled, end passed, not entered", tournamentWith(competition.FormatHighscore, StatusCancelled), highscoreSubmitter{}, afterEnd, ErrTournamentCancelled},
		{"end passed, not entered", running, highscoreSubmitter{}, afterEnd, ErrSubmissionsClosed},
		{"registration phase, captain", tournamentWith(competition.FormatHighscore, StatusRegistration), captain, beforeEnd, ErrSubmissionsClosed},
		{"not entered", running, highscoreSubmitter{}, beforeEnd, ErrNotEntered},
		{"member of a disqualified team", running, highscoreSubmitter{isEntered: true, isDisqualified: true}, beforeEnd, ErrNotCaptain},
		{"captain of a disqualified team", running, highscoreSubmitter{isEntered: true, isCaptain: true, isDisqualified: true}, beforeEnd,
			competition.ErrTeamDisqualified},
	}
	for _, testCase := range testCases {
		if got := highscoreSubmitError(testCase.tournament, testCase.submitter, testCase.now); got != testCase.want {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestNewOwnHighscoreView checks that form and hint follow the same moment as the highscore list: if the end time passes
// while the page is built, the captain would otherwise see neither the form nor "Einreichen beendet".
func TestNewOwnHighscoreView(t *testing.T) {
	end := time.Date(2020, 8, 11, 14, 0, 0, 0, time.UTC) // long over for the real clock
	tournament := Tournament{Status: StatusRunning, SubmissionsEndAt: &end,
		Version: TemplateVersion{FormatSettings: FormatSettings{Format: competition.FormatHighscore, ScoreKind: competition.ScoreKindPoints}, TeamSize: 1}}
	team := Team{ID: 1, Name: "Alpha", CaptainUserID: 7}
	for _, testCase := range []struct {
		name     string
		now      time.Time
		userID   int64
		wantOpen bool
		wantForm bool
	}{
		{"captain just before the end", end.Add(-time.Second), 7, true, true},
		{"member just before the end", end.Add(-time.Second), 8, true, false},
		{"captain at the end", end, 7, false, false},
	} {
		view := newOwnHighscoreView(tournament, team, newHighscoreStage(tournament, nil, []Team{team}, testCase.now, time.UTC), testCase.userID)
		if view.IsSubmissionOpen != testCase.wantOpen || view.CanSubmit != testCase.wantForm {
			t.Errorf("%s: open %v, form %v, want %v, %v", testCase.name, view.IsSubmissionOpen, view.CanSubmit, testCase.wantOpen, testCase.wantForm)
		}
	}
}

// TestNewHighscoreStage checks the end time display and the winner: before the end no
// winner, afterwards rank 1; without confirmed values no winner even after the end.
func TestNewHighscoreStage(t *testing.T) {
	end := time.Date(2030, 8, 11, 14, 0, 0, 0, time.UTC)
	tournament := Tournament{Status: StatusRunning, SubmissionsEndAt: &end,
		Version: TemplateVersion{FormatSettings: FormatSettings{Format: competition.FormatHighscore, ScoreKind: competition.ScoreKindTime}, TeamSize: 1}}
	teams := []Team{{ID: 1, Name: "Alpha"}, {ID: 2, Name: "Beta"}}
	entries := []HighscoreEntry{
		{TeamID: 1, Value: 90_000, Status: competition.HighscoreConfirmed, SubmittedAt: end.Add(-time.Hour)},
		{TeamID: 2, Value: 83_456, Status: competition.HighscoreConfirmed, SubmittedAt: end.Add(-time.Hour)},
		{TeamID: 1, Value: 10_000, Status: competition.HighscoreSubmitted, SubmittedAt: end.Add(-time.Minute)},
	}

	open := newHighscoreStage(tournament, entries, teams, end.Add(-time.Minute), time.UTC)
	if !open.IsSubmissionOpen || open.IsSubmissionOver || len(open.Placements) != 0 || open.SubmissionsEndLabel != "So 11.08., 14:00" {
		t.Errorf("open: %+v", open)
	}
	if len(open.Rows) != 2 || open.Rows[0].Label != "Beta" || open.Rows[0].BestValueLabel != "1:23,456" || !open.IsSinglePlayer {
		t.Errorf("leaderboard: %+v", open.Rows)
	}

	over := newHighscoreStage(tournament, entries, teams, end, time.UTC)
	if over.IsSubmissionOpen || !over.IsSubmissionOver || len(over.Placements) == 0 || over.Placements[0].Label != "Beta" {
		t.Errorf("finished: %+v", over)
	}

	empty := newHighscoreStage(tournament, nil, teams, end, time.UTC)
	if len(empty.Placements) != 0 || len(empty.Rows) != 0 {
		t.Errorf("without values: %+v", empty)
	}
}

// TestScorePlaceholder checks that the example in the field "Wert" follows the
// separators of the display setting.
func TestScorePlaceholder(t *testing.T) {
	comma := web.NumberSeparators{Decimal: ",", Thousands: "."}
	point := web.NumberSeparators{Decimal: ".", Thousands: ","}
	testCases := []struct {
		kind       string
		separators web.NumberSeparators
		want       string
	}{
		{competition.ScoreKindTime, comma, "1:23,456"},
		{competition.ScoreKindPoints, comma, "12.500"},
		{competition.ScoreKindTime, point, "1:23.456"},
		{competition.ScoreKindPoints, point, "12,500"},
	}
	for _, testCase := range testCases {
		if got := scorePlaceholder(testCase.kind, testCase.separators); got != testCase.want {
			t.Errorf("scorePlaceholder(%q, %+v) = %q, want %q", testCase.kind, testCase.separators, got, testCase.want)
		}
	}
}

// TestWithoutReviewDetails checks that the team's own submissions keep only the reason of a
// rejected value and nothing about who checked them and when.
func TestWithoutReviewDetails(t *testing.T) {
	reviewedAt := time.Date(2026, 8, 11, 13, 5, 0, 0, time.UTC)
	views := withoutReviewDetails([]HighscoreEntryView{
		{HighscoreEntry: HighscoreEntry{Status: competition.HighscoreRejected, ReviewedByNickname: "Orga", ReviewedAt: &reviewedAt, ReviewReason: "No proof"}, ReviewedAtLabel: "So 11.08."},
		{HighscoreEntry: HighscoreEntry{Status: competition.HighscoreConfirmed, ReviewedByNickname: "Orga", ReviewedAt: &reviewedAt, ReviewReason: "Old reason"}, ReviewedAtLabel: "So 11.08."},
	})
	for i, view := range views {
		if view.ReviewedByNickname != "" || view.ReviewedAt != nil || view.ReviewedAtLabel != "" {
			t.Errorf("entry %d keeps review details: %+v", i, view)
		}
	}
	if views[0].ReviewReason != "No proof" || views[1].ReviewReason != "" {
		t.Errorf("reasons = %q, %q; want only the one of the rejected value", views[0].ReviewReason, views[1].ReviewReason)
	}
}
