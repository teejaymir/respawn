// Tests of the start planning (start_plan.go) and the helpers of the seeding list
// (store_seeding.go) – without database.

package tournaments

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"respawn/internal/tournaments/competition"
)

// reverseTeamIDs is a deterministic "shuffle" for tests.
func reverseTeamIDs(teamIDs []int64) {
	slices.Reverse(teamIDs)
}

// teamIDsFromOne returns the team IDs 1…count.
func teamIDsFromOne(count int) []int64 {
	teamIDs := make([]int64, count)
	for i := range teamIDs {
		teamIDs[i] = int64(i + 1)
	}
	return teamIDs
}

// versionOf returns a template version of the mode with the defaults of the database.
func versionOf(format string) TemplateVersion {
	version := TemplateVersion{FormatSettings: DefaultFormatSettings(), TeamSize: 1, RoundMinutes: 30}
	version.Format = format
	return version
}

// TestCheckStartTeamCount checks the minimum number of teams per mode.
func TestCheckStartTeamCount(t *testing.T) {
	swissWithPlayoff := versionOf(competition.FormatSwiss)
	swissWithPlayoff.PlayoffTeamCount = 8
	cases := []struct {
		name      string
		version   TemplateVersion
		teamCount int
		wantErr   error
	}{
		{"K.-o. mit 1 Team", versionOf(competition.FormatSingleElimination), 1, ErrNotEnoughTeams},
		{"K.-o. mit 2 Teams", versionOf(competition.FormatSingleElimination), 2, nil},
		{"Double Elimination mit 2 Teams", versionOf(competition.FormatDoubleElimination), 2, ErrNotEnoughTeamsForDoubleElimination},
		{"Double Elimination mit 3 Teams", versionOf(competition.FormatDoubleElimination), 3, nil},
		{"Gruppen mit 2 Teams", versionOf(competition.FormatGroups), 2, ErrNotEnoughTeamsForGroups},
		{"Gruppen mit 6 Teams", versionOf(competition.FormatGroups), 6, nil},
		{"Schweizer System mit 3 Teams", versionOf(competition.FormatSwiss), 3, ErrNotEnoughTeamsForSwiss},
		{"Schweizer System, K.-o. zu groß", swissWithPlayoff, 6, ErrNotEnoughTeamsForPlayoff},
		{"Schweizer System mit 4 Teams", versionOf(competition.FormatSwiss), 4, nil},
	}
	for _, testCase := range cases {
		if err := checkStartTeamCount(testCase.version, testCase.teamCount); !errors.Is(err, testCase.wantErr) {
			t.Errorf("%s: %v, want %v", testCase.name, err, testCase.wantErr)
		}
	}
}

// TestPlanStartWithoutSeeding checks that the start without a seeding list gives exactly
// what the generators gave before the seeding list existed (same shuffle).
func TestPlanStartWithoutSeeding(t *testing.T) {
	teamIDs := teamIDsFromOne(7)
	reversedTeamIDs := append([]int64(nil), teamIDs...)
	reverseTeamIDs(reversedTeamIDs)

	singleElimination := planStart(versionOf(competition.FormatSingleElimination), teamIDs, nil, reverseTeamIDs)
	if want := competition.BuildSingleEliminationPlan(teamIDs, reverseTeamIDs, false); !reflect.DeepEqual(singleElimination.Matches, want) {
		t.Error("single elimination differs from BuildSingleEliminationPlan")
	}
	doubleElimination := planStart(versionOf(competition.FormatDoubleElimination), teamIDs, nil, reverseTeamIDs)
	if want := competition.BuildDoubleEliminationPlan(teamIDs, reverseTeamIDs); !reflect.DeepEqual(doubleElimination.Matches, want) {
		t.Error("double elimination differs from BuildDoubleEliminationPlan")
	}
	groups := planStart(versionOf(competition.FormatGroups), teamIDs, nil, reverseTeamIDs)
	if want := competition.AssignGroups(teamIDs, 4, reverseTeamIDs); !reflect.DeepEqual(groups.Groups, want) {
		t.Errorf("groups %v, want %v", groups.Groups, want)
	}
	swiss := planStart(versionOf(competition.FormatSwiss), teamIDs, nil, reverseTeamIDs)
	pairs, byeTeamID := competition.PairSwissFirstRound(reversedTeamIDs)
	if want := competition.BuildSwissRoundPlan(pairs, byeTeamID, 1); !reflect.DeepEqual(swiss.Matches, want) {
		t.Error("Swiss round 1 differs from PairSwissFirstRound")
	}
	if !slices.Equal(swiss.RankedTeamIDs, reversedTeamIDs) || swiss.SeededCount != 0 || swiss.SwissRoundCount == 0 {
		t.Errorf("Swiss ranking %v (%d seeded, %d rounds)", swiss.RankedTeamIDs, swiss.SeededCount, swiss.SwissRoundCount)
	}
}

// TestPlanStartKeepsSeededPlaces checks per mode: the seeded teams are on the same
// places whatever the draw – so the preview (without shuffling) shows the places of the
// real start. Seeding list 5, 3 with a team 9 that does not take part.
func TestPlanStartKeepsSeededPlaces(t *testing.T) {
	teamIDs := teamIDsFromOne(7)
	seededTeamIDs := []int64{5, 9, 3}
	for _, format := range []string{competition.FormatSingleElimination, competition.FormatDoubleElimination,
		competition.FormatGroups, competition.FormatSwiss} {
		t.Run(format, func(t *testing.T) {
			preview := planStart(versionOf(format), teamIDs, seededTeamIDs, nil)
			start := planStart(versionOf(format), teamIDs, seededTeamIDs, reverseTeamIDs)
			if !slices.Equal(start.SeededTeamIDs(), []int64{5, 3}) || preview.SeededCount != 2 {
				t.Errorf("seeded %v (%d in the preview), want [5 3]", start.SeededTeamIDs(), preview.SeededCount)
			}
			for _, teamID := range []int64{5, 3} {
				if got, want := placesOfTeam(start, teamID), placesOfTeam(preview, teamID); !slices.Equal(got, want) {
					t.Errorf("team %d: places %v at the start, %v in the preview", teamID, got, want)
				}
			}
		})
	}
}

// placesOfTeam lists where the team stands in the plan: "stage/round/position/slot" of its
// matches and its group – for comparing two plans.
func placesOfTeam(plan startPlan, teamID int64) []string {
	var places []string
	for _, match := range plan.Matches {
		for slot, slotTeamID := range []*int64{match.Team1ID, match.Team2ID} {
			if slotTeamID != nil && *slotTeamID == teamID {
				places = append(places, fmt.Sprintf("%s/%d/%d/%d", match.Stage, match.Round, match.Position, slot+1))
			}
		}
	}
	for groupIndex, groupTeamIDs := range plan.Groups {
		if slices.Contains(groupTeamIDs, teamID) {
			places = append(places, fmt.Sprintf("group %d", groupIndex+1))
		}
	}
	return places
}

// TestMergeSeedingOrder checks the order after drag & drop: named seeded teams first,
// unknown and unseeded IDs ignored, missing seeded teams behind in their old order.
func TestMergeSeedingOrder(t *testing.T) {
	cases := []struct {
		name               string
		seeded, requested  []int64
		wantSeedingTeamIDs []int64
	}{
		{"umsortiert", []int64{1, 2, 3}, []int64{3, 1, 2}, []int64{3, 1, 2}},
		{"fremde und doppelte IDs", []int64{1, 2, 3}, []int64{2, 99, 2, 1}, []int64{2, 1, 3}},
		{"leere Anfrage", []int64{1, 2}, nil, []int64{1, 2}},
		{"nichts gesetzt", nil, []int64{4, 5}, []int64{}},
	}
	for _, testCase := range cases {
		if got := mergeSeedingOrder(testCase.seeded, testCase.requested); !slices.Equal(got, testCase.wantSeedingTeamIDs) {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.wantSeedingTeamIDs)
		}
	}
}

// TestMoveSeededTeamID checks the buttons ↑/↓, the edges and unknown teams.
func TestMoveSeededTeamID(t *testing.T) {
	seededTeamIDs := []int64{1, 2, 3}
	cases := []struct {
		name   string
		teamID int64
		isUp   bool
		want   []int64
	}{
		{"nach oben", 2, true, []int64{2, 1, 3}},
		{"nach unten", 2, false, []int64{1, 3, 2}},
		{"oben am Rand", 1, true, []int64{1, 2, 3}},
		{"unten am Rand", 3, false, []int64{1, 2, 3}},
		{"nicht gesetzt", 9, true, []int64{1, 2, 3}},
	}
	for _, testCase := range cases {
		if got := moveSeededTeamID(seededTeamIDs, testCase.teamID, testCase.isUp); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: %v, want %v", testCase.name, got, testCase.want)
		}
	}
	if !slices.Equal(seededTeamIDs, []int64{1, 2, 3}) {
		t.Errorf("input changed: %v", seededTeamIDs)
	}
}
