// Tests of the comparison between what a page showed and the match as it is now.

package tournaments

import (
	"testing"

	"respawn/internal/tournaments/competition"
)

// TestIsPairingOf checks the comparison of the pairing: order, empty slots and fields the form did not send.
func TestIsPairingOf(t *testing.T) {
	red, blue := int64(1), int64(2)
	alsoRed, alsoBlue := red, blue // other addresses: the IDs count, not the pointers
	testCases := []struct {
		name     string
		expected ExpectedTeams
		match    competition.Match
		want     bool
	}{
		{"same teams", ExpectedTeams{&alsoRed, &alsoBlue, true}, competition.Match{Team1ID: &red, Team2ID: &blue}, true},
		{"swapped", ExpectedTeams{&blue, &red, true}, competition.Match{Team1ID: &red, Team2ID: &blue}, false},
		{"both slots empty", ExpectedTeams{nil, nil, true}, competition.Match{}, true},
		{"one slot empty", ExpectedTeams{&alsoRed, nil, true}, competition.Match{Team1ID: &red}, true},
		{"slot filled meanwhile", ExpectedTeams{&red, nil, true}, competition.Match{Team1ID: &red, Team2ID: &blue}, false},
		{"slot emptied meanwhile", ExpectedTeams{&red, &blue, true}, competition.Match{Team1ID: &red}, false},
		{"fields missing", ExpectedTeams{}, competition.Match{}, false},
	}
	for _, testCase := range testCases {
		if got := testCase.expected.isPairingOf(testCase.match.Team1ID, testCase.match.Team2ID); got != testCase.want {
			t.Errorf("%s: isPairingOf = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestIsReportedScoreOf checks the comparison of the points; missing ones never match, not even 0.
func TestIsReportedScoreOf(t *testing.T) {
	zero, three := 0, 3
	reported := &competition.Match{Score1: &three, Score2: &zero}
	testCases := []struct {
		name  string
		score ScoreInput
		want  bool
	}{
		{"same", ScoreInput{&three, &zero}, true},
		{"turned around", ScoreInput{&zero, &three}, false},
		{"second missing", ScoreInput{&three, nil}, false},
		{"both missing", ScoreInput{}, false},
	}
	for _, testCase := range testCases {
		if got := testCase.score.isReportedScoreOf(reported); got != testCase.want {
			t.Errorf("%s: isReportedScoreOf = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}

// TestIsEveryResetConfirmed checks the comparison with the matches the prompt named: more than named asks again.
func TestIsEveryResetConfirmed(t *testing.T) {
	semiFinal, final := &competition.Match{ID: 5}, &competition.Match{ID: 7}
	testCases := []struct {
		name         string
		confirmedIDs []int64
		resetMatches []*competition.Match
		want         bool
	}{
		{"nothing to reset", nil, nil, true},
		{"not asked yet", nil, []*competition.Match{final}, false},
		{"all named", []int64{7, 5}, []*competition.Match{semiFinal, final}, true},
		{"one more than named", []int64{5}, []*competition.Match{semiFinal, final}, false},
		{"one less than named", []int64{5, 7}, []*competition.Match{final}, true},
		{"another one named", []int64{6}, []*competition.Match{final}, false},
	}
	for _, testCase := range testCases {
		intervention := MatchIntervention{ConfirmedResetMatchIDs: testCase.confirmedIDs}
		if got := intervention.isEveryResetConfirmed(testCase.resetMatches); got != testCase.want {
			t.Errorf("%s: isEveryResetConfirmed = %v, want %v", testCase.name, got, testCase.want)
		}
	}
}
