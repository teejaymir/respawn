// Tests of the input checks, texts and the status derivation of the tournaments
// (without database). The tournament logic itself is tested by the package
// competition.

package tournaments

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// pointer returns a pointer to value (for optional input fields).
func pointer[T any](value T) *T {
	return &value
}

// TestTemplateInputValidate checks the inputs of a template.
func TestTemplateInputValidate(t *testing.T) {
	valid := TemplateInput{Name: "CS2 5on5", Rules: "Fair spielen.", TeamSize: pointer(5), RoundMinutes: pointer(60),
		Format: competition.FormatSingleElimination}
	groups := func(size, advancing int) func(*TemplateInput) {
		return func(input *TemplateInput) {
			input.Format, input.GroupSize, input.AdvancingPerGroup = competition.FormatGroups, pointer(size), pointer(advancing)
		}
	}
	swiss := func(rounds, playoff int) func(*TemplateInput) {
		return func(input *TemplateInput) {
			input.Format, input.SwissRoundCount, input.PlayoffTeamCount = competition.FormatSwiss, pointer(rounds), pointer(playoff)
		}
	}
	long := string(make([]rune, 101))
	highscore := func(kind string, minutes int) func(*TemplateInput) {
		return func(input *TemplateInput) {
			input.Format, input.ScoreKind, input.SubmissionMinutes = competition.FormatHighscore, kind, pointer(minutes)
		}
	}
	cases := []struct {
		name      string
		change    func(*TemplateInput)
		wantField string
	}{
		{"gültig", func(*TemplateInput) {}, ""},
		{"Grenzen gültig", func(input *TemplateInput) { input.TeamSize, input.RoundMinutes = pointer(10), pointer(5) }, ""},
		{"Name leer", func(input *TemplateInput) { input.Name = " " }, "name"},
		{"Name zu lang", func(input *TemplateInput) { input.Name = long }, "name"},
		{"Regeln leer", func(input *TemplateInput) { input.Rules = "" }, "rules"},
		{"Regeln zu lang", func(input *TemplateInput) { input.Rules = strings.Repeat("ä", maxRulesLength+1) }, "rules"},
		{"Regeln zu aufwendig", func(input *TemplateInput) { input.Rules = strings.Repeat(">", 101) }, "rules"}, // beyond the limits of internal/markdown
		{"Regeln genau an der Grenze", func(input *TemplateInput) { input.Rules = strings.Repeat("ä", maxRulesLength) }, ""},
		{"Teamgröße fehlt", func(input *TemplateInput) { input.TeamSize = nil }, "team_size"},
		{"Teamgröße 0", func(input *TemplateInput) { input.TeamSize = pointer(0) }, "team_size"},
		{"Teamgröße 11", func(input *TemplateInput) { input.TeamSize = pointer(11) }, "team_size"},
		{"Name mit NUL", func(input *TemplateInput) { input.Name = "Cup\x00" }, "name"},
		{"Name mit Zeilenumbruch", func(input *TemplateInput) { input.Name = "Cup\nZwei" }, "name"},
		{"Regeln mit NUL", func(input *TemplateInput) { input.Rules = "fair\x00" }, "rules"},
		{"Regeln kaputtes UTF-8", func(input *TemplateInput) { input.Rules = "fair\xff" }, "rules"},
		{"Regeln mehrzeilig", func(input *TemplateInput) { input.Rules = "fair\n\tund ehrlich" }, ""},
		{"Rundenzeit fehlt", func(input *TemplateInput) { input.RoundMinutes = nil }, "round_minutes"},
		{"Rundenzeit 4", func(input *TemplateInput) { input.RoundMinutes = pointer(4) }, "round_minutes"},
		{"Rundenzeit 601", func(input *TemplateInput) { input.RoundMinutes = pointer(601) }, "round_minutes"},
		{"Modus fehlt", func(input *TemplateInput) { input.Format = "" }, "format"},
		{"Modus unbekannt", func(input *TemplateInput) { input.Format = "quatsch" }, "format"},
		{"Double Elimination", func(input *TemplateInput) { input.Format = competition.FormatDoubleElimination }, ""},
		{"Gruppen gültig", groups(4, 2), ""},
		{"Gruppen Grenzen", groups(8, 4), ""},
		{"Gruppe 3, 2 weiter", groups(3, 2), ""},
		{"Gruppe 2", groups(2, 1), "group_size"},
		{"Gruppe 9", groups(9, 2), "group_size"},
		{"Gruppengröße fehlt", func(input *TemplateInput) {
			input.Format = competition.FormatGroups
			input.AdvancingPerGroup = pointer(1)
		}, "group_size"},
		{"alle weiter", groups(4, 4), "advancing_per_group"},
		{"0 weiter", groups(4, 0), "advancing_per_group"},
		{"5 weiter", groups(8, 5), "advancing_per_group"},
		{"Schweizer gültig", swiss(0, 0), ""},
		{"Schweizer Grenzen", swiss(10, 64), ""},
		{"Schweizer Top 2", swiss(3, 2), ""},
		{"Runden 11", swiss(11, 0), "swiss_round_count"},
		{"Runden negativ", swiss(-1, 0), "swiss_round_count"},
		{"K.-o. 1", swiss(5, 1), "playoff_team_count"},
		{"K.-o. 65", swiss(5, 65), "playoff_team_count"},
		{"Runden fehlt", func(input *TemplateInput) { input.Format, input.PlayoffTeamCount = competition.FormatSwiss, pointer(0) }, "swiss_round_count"},
		{"Highscore Punkte", highscore(competition.ScoreKindPoints, 60), ""},
		{"Highscore Zeit Grenzen", highscore(competition.ScoreKindTime, 4320), ""},
		{"Highscore 5 Minuten", highscore(competition.ScoreKindTime, 5), ""},
		{"Highscore 4 Minuten", highscore(competition.ScoreKindPoints, 4), "submission_minutes"},
		{"Highscore 4321 Minuten", highscore(competition.ScoreKindPoints, 4321), "submission_minutes"},
		{"Highscore Wertung fehlt", highscore("", 60), "score_kind"},
		{"Highscore Wertung unbekannt", highscore("quatsch", 60), "score_kind"},
		{"Highscore Dauer fehlt", func(input *TemplateInput) {
			input.Format, input.ScoreKind = competition.FormatHighscore, competition.ScoreKindTime
		}, "submission_minutes"},
	}
	for _, testCase := range cases {
		input := valid
		testCase.change(&input)
		checkFieldErrors(t, testCase.name, input.Validate(), testCase.wantField)
	}
}

// TestTournamentInputValidate checks the inputs of a tournament.
func TestTournamentInputValidate(t *testing.T) {
	valid := TournamentInput{TemplateVersionID: 1, Name: "Cup", StartsAt: pointer(time.Now()), MaxTeams: pointer(16), TokenCost: pointer(2)}
	cases := []struct {
		name      string
		change    func(*TournamentInput)
		wantField string
	}{
		{"gültig", func(*TournamentInput) {}, ""},
		{"Grenzen gültig", func(input *TournamentInput) { input.MaxTeams, input.TokenCost = pointer(256), pointer(0) }, ""},
		{"Kosten 100", func(input *TournamentInput) { input.MaxTeams, input.TokenCost = pointer(2), pointer(100) }, ""},
		{"Vorlage fehlt", func(input *TournamentInput) { input.TemplateVersionID = 0 }, "template_version_id"},
		{"Name leer", func(input *TournamentInput) { input.Name = "" }, "name"},
		{"Name mit NUL", func(input *TournamentInput) { input.Name = "Cup\x00" }, "name"},
		{"Start fehlt", func(input *TournamentInput) { input.StartsAt = nil }, "starts_at"},
		{"Teams fehlt", func(input *TournamentInput) { input.MaxTeams = nil }, "max_teams"},
		{"Teams 1", func(input *TournamentInput) { input.MaxTeams = pointer(1) }, "max_teams"},
		{"Teams 257", func(input *TournamentInput) { input.MaxTeams = pointer(257) }, "max_teams"},
		{"Kosten fehlt", func(input *TournamentInput) { input.TokenCost = nil }, "token_cost"},
		{"Kosten negativ", func(input *TournamentInput) { input.TokenCost = pointer(-1) }, "token_cost"},
		{"Kosten 101", func(input *TournamentInput) { input.TokenCost = pointer(101) }, "token_cost"},
	}
	for _, testCase := range cases {
		input := valid
		testCase.change(&input)
		checkFieldErrors(t, testCase.name, input.Validate(), testCase.wantField)
	}
}

// TestScoreInputValidate checks points and the ban on draws.
func TestScoreInputValidate(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		allowsDraw bool
		wantField  string
	}{{"Unentschieden verboten", false, "score2"}, {"Unentschieden erlaubt", true, ""}} {
		checkFieldErrors(t, testCase.name, ScoreInput{pointer(2), pointer(2)}.Validate(testCase.allowsDraw), testCase.wantField)
	}
	cases := []struct {
		name      string
		input     ScoreInput
		wantField string
	}{
		{"gültig", ScoreInput{pointer(3), pointer(1)}, ""},
		{"Grenzen", ScoreInput{pointer(0), pointer(999)}, ""},
		{"Unentschieden", ScoreInput{pointer(2), pointer(2)}, "score2"},
		{"Score1 fehlt", ScoreInput{nil, pointer(1)}, "score1"},
		{"Score1 negativ", ScoreInput{pointer(-1), pointer(1)}, "score1"},
		{"Score2 1000", ScoreInput{pointer(1), pointer(1000)}, "score2"},
	}
	for _, testCase := range cases {
		checkFieldErrors(t, testCase.name, testCase.input.Validate(false), testCase.wantField)
	}
}

// TestNormalizeTeamName checks trimming and length of the team name.
func TestNormalizeTeamName(t *testing.T) {
	if name, err := normalizeTeamName("  Pixelpiraten "); err != nil || name != "Pixelpiraten" {
		t.Errorf("normalizeTeamName = %q, %v", name, err)
	}
	if _, err := normalizeTeamName("   "); err != ErrInvalidTeamName {
		t.Errorf("empty name: %v", err)
	}
	if _, err := normalizeTeamName(string(make([]rune, 41))); err != ErrInvalidTeamName {
		t.Errorf("41 characters: %v", err)
	}
	for _, name := range []string{"Pixel\x00piraten", "Pixel\xffpiraten", "Pixel\npiraten", "Pixel\u200bpiraten"} {
		if _, err := normalizeTeamName(name); err != ErrTeamNameCharacters {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := normalizeTeamName("Team 👨\u200D💻"); err != nil {
		t.Errorf("emoji of several characters: %v", err)
	}
}

// TestNormalizeReasonAndNote checks length and characters: a reason is one line, a note may have several.
func TestNormalizeReasonAndNote(t *testing.T) {
	testCases := []struct {
		name                    string
		text                    string
		wantReason, wantNoteErr error
	}{
		{"empty", "  ", nil, nil},
		{"longest", strings.Repeat("ä", 300), nil, nil},
		{"too long", strings.Repeat("ä", 301), ErrReasonTooLong, ErrNoteTooLong},
		{"two lines", "Server 1\nTisch 3", ErrReasonCharacters, nil},
		{"NUL", "Server\x001", ErrReasonCharacters, ErrNoteCharacters},
		{"broken UTF-8", "Server\xff1", ErrReasonCharacters, ErrNoteCharacters},
	}
	for _, testCase := range testCases {
		if _, err := normalizeReason(testCase.text); err != testCase.wantReason {
			t.Errorf("%s: normalizeReason: %v, want %v", testCase.name, err, testCase.wantReason)
		}
		if _, err := normalizeMatchNote(testCase.text); err != testCase.wantNoteErr {
			t.Errorf("%s: normalizeMatchNote: %v, want %v", testCase.name, err, testCase.wantNoteErr)
		}
	}
}

// checkFieldErrors checks that exactly wantField has an error (empty = none).
func checkFieldErrors(t *testing.T, caseName string, fieldErrors map[string]string, wantField string) {
	t.Helper()
	if wantField == "" {
		if len(fieldErrors) != 0 {
			t.Errorf("%s: no errors expected, got %v", caseName, fieldErrors)
		}
		return
	}
	if len(fieldErrors) != 1 || fieldErrors[wantField] == "" {
		t.Errorf("%s: exactly one error for %s expected, got %v", caseName, wantField, fieldErrors)
	}
}

// TestEntryBlockedReason checks the reasons on the tournament page – the same
// order as checkCanEnter in the store: first eligibility, then tokens.
func TestEntryBlockedReason(t *testing.T) {
	orgaPlays, freeEvent := attendance.Rules{CanOrgaJoinTournaments: true}, attendance.Rules{IsFree: true}
	cases := []struct {
		name           string
		attendeeStatus string
		rules          attendance.Rules
		freeTokens     int
		tokenCost      int
		want           string
	}{
		{"paid with enough tokens", "paid", attendance.Rules{}, 5, 2, ""},
		{"paid, exactly enough", "paid", attendance.Rules{}, 2, 2, ""},
		{"paid, too few", "paid", attendance.Rules{}, 1, 2, reasonNotEnoughTokens},
		{"negative budget, free tournament", "paid", attendance.Rules{}, -1, 0, reasonNotEnoughTokens},
		{"only registered", "registered", orgaPlays, 5, 0, reasonNotPaid},
		{"not in the event", "", orgaPlays, 5, 0, reasonNotPaid},
		{"orga without permission", "orga", attendance.Rules{}, 5, 0, reasonOrgaNotAllowed},
		{"orga with permission", "orga", orgaPlays, 5, 2, ""},
		{"free event, registered", "registered", freeEvent, 5, 2, ""},
		{"free event, registered, too few tokens", "registered", freeEvent, 1, 2, reasonNotEnoughTokens},
		{"free event, paid", "paid", freeEvent, 5, 2, ""},
		{"free event, not in the event", "", freeEvent, 5, 0, reasonNotRegistered},
		{"free event, orga without permission", "orga", freeEvent, 5, 0, reasonOrgaNotAllowed},
	}
	for _, testCase := range cases {
		got := entryBlockedReason(testCase.attendeeStatus, testCase.rules, testCase.freeTokens, testCase.tokenCost)
		if got != testCase.want {
			t.Errorf("%s: %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestGenerateTeamPassword checks length and character set of the team password and
// that two calls return different passwords.
func TestGenerateTeamPassword(t *testing.T) {
	first, err := GenerateTeamPassword()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateTeamPassword()
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{first, second} {
		if len(password) != teamPasswordLength {
			t.Errorf("%q has %d characters, want %d", password, len(password), teamPasswordLength)
		}
		for _, character := range password {
			if !strings.ContainsRune(teamPasswordAlphabet, character) {
				t.Errorf("%q contains %q outside the character set", password, character)
			}
		}
	}
	if first == second {
		t.Errorf("two calls return the same password %q", first)
	}
}

// TestIsTeamPasswordCorrect checks the comparison: edges ignored, case matters, empty never matches.
func TestIsTeamPasswordCorrect(t *testing.T) {
	cases := []struct {
		stored, entered string
		isCorrect       bool
	}{
		{"Ab3dEf7hJk9mNp", "Ab3dEf7hJk9mNp", true},
		{"Ab3dEf7hJk9mNp", "  Ab3dEf7hJk9mNp \t", true},
		{"Ab3dEf7hJk9mNp", "ab3def7hjk9mnp", false},
		{"Ab3dEf7hJk9mNp", "", false},
		{"", "", false},
	}
	for _, testCase := range cases {
		if got := isTeamPasswordCorrect(testCase.stored, testCase.entered); got != testCase.isCorrect {
			t.Errorf("isTeamPasswordCorrect(%q, %q) = %v", testCase.stored, testCase.entered, got)
		}
	}
}

// TestTemplateInputFormatSettings checks that unused parameters get the
// default values (comparable versions).
func TestTemplateInputFormatSettings(t *testing.T) {
	input := TemplateInput{Format: competition.FormatSingleElimination, AllowsDraws: true, IsThirdPlaceBeforeFinal: true, GroupSize: pointer(6),
		AdvancingPerGroup: pointer(3), SwissRoundCount: pointer(4), PlayoffTeamCount: pointer(8),
		ScoreKind: competition.ScoreKindTime, SubmissionMinutes: pointer(120)}
	wantSingleElimination := DefaultFormatSettings()
	wantSingleElimination.IsThirdPlaceBeforeFinal = true
	if got := input.FormatSettings(); got != wantSingleElimination {
		t.Errorf("Single Elimination: %+v, want %+v", got, wantSingleElimination)
	}
	input.Format = competition.FormatGroups
	want := FormatSettings{Format: competition.FormatGroups, AllowsDraws: true, IsThirdPlaceBeforeFinal: true, GroupSize: 6, AdvancingPerGroup: 3,
		ScoreKind: competition.ScoreKindPoints, SubmissionMinutes: 60}
	if got := input.FormatSettings(); got != want {
		t.Errorf("groups: %+v, want %+v", got, want)
	}
	input.Format = competition.FormatSwiss
	want = FormatSettings{Format: competition.FormatSwiss, AllowsDraws: true, IsThirdPlaceBeforeFinal: true, GroupSize: 4, AdvancingPerGroup: 2, SwissRoundCount: 4, PlayoffTeamCount: 8,
		ScoreKind: competition.ScoreKindPoints, SubmissionMinutes: 60}
	if got := input.FormatSettings(); got != want {
		t.Errorf("Swiss system: %+v, want %+v", got, want)
	}
	// Swiss system without knockout stage has no third-place match
	input.PlayoffTeamCount = pointer(0)
	if got := input.FormatSettings(); got.IsThirdPlaceBeforeFinal {
		t.Errorf("Swiss system without knockout: %+v, want without third-place setting", got)
	}
	input.Format = competition.FormatHighscore
	want = DefaultFormatSettings()
	want.Format, want.ScoreKind, want.SubmissionMinutes = competition.FormatHighscore, competition.ScoreKindTime, 120
	if got := input.FormatSettings(); got != want {
		t.Errorf("highscore: %+v, want %+v", got, want)
	}
}

// TestFormatLabels checks mode and parameters as text.
func TestFormatLabels(t *testing.T) {
	defaults := DefaultFormatSettings()
	cases := []struct {
		settings                FormatSettings
		wantFormat, wantDetails string
	}{
		{defaults, "Single Elimination (K.-o.)", "Wer verliert, scheidet aus. Spiel um Platz 3 gleichzeitig mit dem Finale."},
		{FormatSettings{Format: competition.FormatSingleElimination, IsThirdPlaceBeforeFinal: true}, "Single Elimination (K.-o.)",
			"Wer verliert, scheidet aus. Spiel um Platz 3 vor dem Finale."},
		{FormatSettings{Format: competition.FormatDoubleElimination, AllowsDraws: true}, "Double Elimination",
			"Gewinner- und Verliererbaum; ausgeschieden erst nach zwei Niederlagen. Großes Finale mit Rückspiel."},
		{FormatSettings{Format: competition.FormatGroups, GroupSize: 4, AdvancingPerGroup: 2, AllowsDraws: true}, "Gruppenmodus",
			"Gruppen à 4, die besten 2 kommen weiter, danach K.-o. Spiel um Platz 3 gleichzeitig mit dem Finale. Unentschieden erlaubt."},
		{FormatSettings{Format: competition.FormatSwiss}, "Schweizer System", "Runden automatisch (⌈log₂ Teams⌉), nur Endtabelle."},
		{FormatSettings{Format: competition.FormatSwiss, SwissRoundCount: 3, PlayoffTeamCount: 8}, "Schweizer System",
			"3 Runden, danach Top 8 im K.-o. Spiel um Platz 3 gleichzeitig mit dem Finale."},
		{FormatSettings{Format: competition.FormatSwiss, SwissRoundCount: 1}, "Schweizer System", "1 Runde, nur Endtabelle."},
		{FormatSettings{Format: competition.FormatHighscore, ScoreKind: competition.ScoreKindTime, SubmissionMinutes: 120}, "Highscore",
			"Highscore nach Zeit (kürzer ist besser), 120 Minuten Einreichzeit, bester bestätigter Wert zählt."},
		{FormatSettings{Format: competition.FormatHighscore, ScoreKind: competition.ScoreKindPoints, SubmissionMinutes: 60}, "Highscore",
			"Highscore nach Punkten (höher ist besser), 60 Minuten Einreichzeit, bester bestätigter Wert zählt."},
	}
	for _, testCase := range cases {
		if got := testCase.settings.FormatLabel(); got != testCase.wantFormat {
			t.Errorf("FormatLabel(%+v) = %q, want %q", testCase.settings, got, testCase.wantFormat)
		}
		if got := testCase.settings.FormatDetailsLabel(); got != testCase.wantDetails {
			t.Errorf("FormatDetailsLabel(%+v) = %q, want %q", testCase.settings, got, testCase.wantDetails)
		}
	}
}

// ---------- Status from the bracket ----------

// TestFinishedStatusOf checks the decision of syncFinishedStatus without a
// database: a decided final finishes, an open one keeps it running; the Swiss
// system without a knockout stage finishes with the last decided round and runs
// again after a reset of an earlier round; registration, cancelled and highscore
// keep their status.
func TestFinishedStatusOf(t *testing.T) {
	teamOne, teamTwo, teamThree, teamFour := pointer(int64(1)), pointer(int64(2)), pointer(int64(3)), pointer(int64(4))
	// final builds a single match 1:2 without follow-up (the final of a bracket)
	final := func(status string, winnerID *int64) *competition.State {
		return competition.NewState([]competition.Match{{ID: 1, Stage: competition.StageBracket, Round: 1, TimeSlot: 1,
			Team1ID: teamOne, Team2ID: teamTwo, WinnerID: winnerID, Status: status}}, nil, false)
	}
	// swissRounds builds two Swiss rounds with four teams; isFirstRoundOpen leaves match 1 open
	swissRounds := func(isFirstRoundOpen bool) *competition.State {
		firstStatus, firstWinner := competition.MatchConfirmed, teamOne
		if isFirstRoundOpen {
			firstStatus, firstWinner = competition.MatchPending, nil
		}
		return competition.NewState([]competition.Match{
			{ID: 1, Stage: competition.StageSwiss, Round: 1, TimeSlot: 1, Team1ID: teamOne, Team2ID: teamTwo, WinnerID: firstWinner, Status: firstStatus},
			{ID: 2, Stage: competition.StageSwiss, Round: 1, Position: 1, TimeSlot: 1, Team1ID: teamThree, Team2ID: teamFour, WinnerID: teamThree, Status: competition.MatchConfirmed},
			{ID: 3, Stage: competition.StageSwiss, Round: 2, TimeSlot: 2, Team1ID: teamOne, Team2ID: teamThree, WinnerID: teamOne, Status: competition.MatchConfirmed},
			{ID: 4, Stage: competition.StageSwiss, Round: 2, Position: 1, TimeSlot: 2, Team1ID: teamTwo, Team2ID: teamFour, WinnerID: teamTwo, Status: competition.MatchConfirmed},
		}, nil, false)
	}
	tournamentOf := func(format, status string, playoffTeamCount int) Tournament {
		return Tournament{Status: status, SwissRoundCount: 2,
			Version: TemplateVersion{FormatSettings: FormatSettings{Format: format, PlayoffTeamCount: playoffTeamCount}}}
	}
	cases := []struct {
		name       string
		tournament Tournament
		state      *competition.State
		want       string
	}{
		{"final decided → finished", tournamentOf(competition.FormatSingleElimination, StatusRunning, 0),
			final(competition.MatchConfirmed, teamOne), StatusFinished},
		{"final open → running", tournamentOf(competition.FormatSingleElimination, StatusRunning, 0),
			final(competition.MatchPending, nil), StatusRunning},
		{"final reset in a finished tournament → running again", tournamentOf(competition.FormatSingleElimination, StatusFinished, 0),
			final(competition.MatchPending, nil), StatusRunning},
		{"registration stays", tournamentOf(competition.FormatSingleElimination, StatusRegistration, 0),
			final(competition.MatchConfirmed, teamOne), StatusRegistration},
		{"cancelled stays", tournamentOf(competition.FormatSingleElimination, StatusCancelled, 0),
			final(competition.MatchConfirmed, teamOne), StatusCancelled},
		{"highscore running stays running", tournamentOf(competition.FormatHighscore, StatusRunning, 0),
			competition.NewState(nil, nil, false), StatusRunning},
		{"highscore finished stays finished", tournamentOf(competition.FormatHighscore, StatusFinished, 0),
			competition.NewState(nil, nil, false), StatusFinished},
		{"Swiss: all rounds decided → finished", tournamentOf(competition.FormatSwiss, StatusRunning, 0),
			swissRounds(false), StatusFinished},
		{"Swiss: match of round 1 reset → running", tournamentOf(competition.FormatSwiss, StatusFinished, 0),
			swissRounds(true), StatusRunning},
		{"Swiss with knockout stage: rounds decided, no final yet → running", tournamentOf(competition.FormatSwiss, StatusRunning, 4),
			swissRounds(false), StatusRunning},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := finishedStatusOf(testCase.tournament, testCase.state); got != testCase.want {
				t.Errorf("status %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestTranslateError checks the status of some store errors, that wrapped errors
// are found and that unknown errors stay unchanged (→ 500).
func TestTranslateError(t *testing.T) {
	testCases := []struct {
		err        error
		wantStatus int
	}{
		{ErrTournamentNotFound, http.StatusNotFound},
		{competition.ErrTeamNotInBracket, http.StatusNotFound},
		{fmt.Errorf("start: %w", ErrAlreadyStarted), http.StatusConflict},
		{ErrWrongTeamPassword, 0},
		{ErrHighscoreEntryNotFound, http.StatusNotFound},
		{ErrSeedingNotAvailable, http.StatusConflict},
	}
	for _, testCase := range testCases {
		var userError *web.UserError
		if !errors.As(translateError(testCase.err), &userError) || userError.Status != testCase.wantStatus {
			t.Errorf("translateError(%v) = %v, want status %d", testCase.err, translateError(testCase.err), testCase.wantStatus)
		}
	}
	unknownError := errors.New("connection lost")
	if translateError(unknownError) != unknownError {
		t.Error("translateError changed an unknown error")
	}
	if translateError(nil) != nil {
		t.Error("translateError(nil) is not nil")
	}
}

// TestScheduleShiftInputValidate checks the limits of "Zeitplan verschieben":
// a time slot from 1, a shift between −600 and 600 minutes but not 0.
func TestScheduleShiftInputValidate(t *testing.T) {
	testCases := []struct {
		name              string
		fromTimeSlot      *int
		shiftMinutes      *int
		wantedErrorFields []string
	}{
		{"valid later", pointer(1), pointer(30), nil},
		{"valid earlier at the limit", pointer(3), pointer(-600), nil},
		{"valid later at the limit", pointer(3), pointer(600), nil},
		{"zero minutes", pointer(1), pointer(0), []string{"shift_minutes"}},
		{"too far later", pointer(1), pointer(601), []string{"shift_minutes"}},
		{"too far earlier", pointer(1), pointer(-601), []string{"shift_minutes"}},
		{"missing", nil, nil, []string{"from_time_slot", "shift_minutes"}},
		{"time slot 0", pointer(0), pointer(10), []string{"from_time_slot"}},
	}
	for _, testCase := range testCases {
		fieldErrors := ScheduleShiftInput{FromTimeSlot: testCase.fromTimeSlot, ShiftMinutes: testCase.shiftMinutes}.Validate()
		if len(fieldErrors) != len(testCase.wantedErrorFields) {
			t.Errorf("%s: errors %v, want fields %v", testCase.name, fieldErrors, testCase.wantedErrorFields)
			continue
		}
		for _, field := range testCase.wantedErrorFields {
			if _, found := fieldErrors[field]; !found {
				t.Errorf("%s: no error for %s", testCase.name, field)
			}
		}
	}
}
