// Tests of the block "Setzliste" (admin_seeding.go): ranks, selection and preview –
// without database.

package tournaments

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"respawn/internal/tournaments/competition"
)

// seedingTestTeams returns six teams A–F: B and C seeded (C first), D seeded but
// incomplete, E seeded but disqualified, A and F not seeded.
func seedingTestTeams() []Team {
	return []Team{
		{ID: 1, Name: "A", IsComplete: true},
		{ID: 2, Name: "B", IsComplete: true, SeedingPosition: 2},
		{ID: 3, Name: "C", IsComplete: true, SeedingPosition: 1},
		{ID: 4, Name: "D", SeedingPosition: 3},
		{ID: 5, Name: "E", IsComplete: true, IsDisqualified: true, SeedingPosition: 5},
		{ID: 6, Name: "F", IsComplete: true},
	}
}

// seedingTestTournament returns a tournament in the registration phase in the mode format.
func seedingTestTournament(format string) Tournament {
	return Tournament{ID: 7, EventID: 3, Name: "Cup", Status: StatusRegistration, MaxTeams: 8,
		StartsAt: time.Date(2030, 8, 10, 14, 0, 0, 0, time.UTC), Version: versionOf(format)}
}

// TestNewSeedingData checks the list with ranks (teams that do not take part get rank 0, the
// others move up), the selection and the preview of a knockout bracket.
func TestNewSeedingData(t *testing.T) {
	data := newSeedingData(seedingTestTournament(competition.FormatSingleElimination), seedingTestTeams(), nil, time.UTC)
	if data == nil {
		t.Fatal("no seeding data in the registration phase")
	}
	var entries []string
	for _, entry := range data.Entries {
		entries = append(entries, fmt.Sprintf("%s%d", entry.Team.Name, entry.Rank))
	}
	if !slices.Equal(entries, []string{"C1", "B2", "D0", "E0"}) || data.SeededCount != 2 {
		t.Errorf("entries %v (%d seeded), want [C1 B2 D0 E0] (2)", entries, data.SeededCount)
	}
	var candidates []string
	for _, team := range data.Candidates {
		candidates = append(candidates, team.Name)
	}
	if !slices.Equal(candidates, []string{"A", "F"}) {
		t.Errorf("candidates %v, want [A F]", candidates)
	}

	// 4 teams take part (A, B, C, F): #1 C meets a drawn team, #2 B the other one
	if data.Preview == nil || data.Preview.Bracket == nil || data.PreviewError != "" {
		t.Fatalf("preview %+v, error %q", data.Preview, data.PreviewError)
	}
	firstRound := data.Preview.Bracket.Sections[0].Rounds[0]
	var pairings []string
	for _, match := range firstRound.Matches {
		pairings = append(pairings, match.Team1.Label+" – "+match.Team2.Label)
	}
	if !slices.Equal(pairings, []string{"#1 C – gelost", "#2 B – gelost"}) {
		t.Errorf("first round %v", pairings)
	}
	if firstRound.StartsAtLabel == "" || data.Preview.Bracket.IsAdmin {
		t.Errorf("round start %q, IsAdmin %v – want a start and no actions", firstRound.StartsAtLabel, data.Preview.Bracket.IsAdmin)
	}
}

// TestNewSeedingDataPerMode checks the other modes and the cases without a preview.
func TestNewSeedingDataPerMode(t *testing.T) {
	t.Run("Gruppen", func(t *testing.T) {
		tournament := seedingTestTournament(competition.FormatGroups)
		tournament.Version.GroupSize, tournament.Version.AdvancingPerGroup = 3, 1
		data := newSeedingData(tournament, seedingTestTeams(), nil, time.UTC)
		if data.Preview == nil || len(data.Preview.Groups) != 2 {
			t.Fatalf("preview %+v, error %q", data.Preview, data.PreviewError)
		}
		for groupIndex, wantFirst := range []string{"#1 C", "#2 B"} {
			group := data.Preview.Groups[groupIndex]
			if group.Teams[0].Label != wantFirst || group.Teams[0].IsDrawn || !group.Teams[1].IsDrawn {
				t.Errorf("group %s: %+v, want %s first and drawn places behind", group.Letter, group.Teams, wantFirst)
			}
		}
	})
	t.Run("Double Elimination", func(t *testing.T) {
		data := newSeedingData(seedingTestTournament(competition.FormatDoubleElimination), seedingTestTeams(), nil, time.UTC)
		if data.Preview == nil || data.Preview.Bracket == nil || len(data.Preview.Bracket.Sections) != 3 {
			t.Fatalf("preview %+v, error %q", data.Preview, data.PreviewError)
		}
	})
	t.Run("Schweizer System", func(t *testing.T) {
		data := newSeedingData(seedingTestTournament(competition.FormatSwiss), seedingTestTeams(), nil, time.UTC)
		if data.Preview == nil || data.Preview.Bracket == nil || data.Preview.Bracket.SwissStage == nil ||
			len(data.Preview.Bracket.SwissStage.Rounds) != 1 {
			t.Fatalf("preview %+v, error %q", data.Preview, data.PreviewError)
		}
		for _, match := range data.Preview.Bracket.SwissStage.Rounds[0].Matches {
			if match.Team1.Label != "gelost" && match.Team2.Label != "gelost" {
				t.Errorf("seeded teams meet in round 1: %s – %s", match.Team1.Label, match.Team2.Label)
			}
		}
	})
	t.Run("zu wenige Teams", func(t *testing.T) {
		teams := []Team{{ID: 1, Name: "A", IsComplete: true, SeedingPosition: 1}, {ID: 2, Name: "B"}}
		data := newSeedingData(seedingTestTournament(competition.FormatSingleElimination), teams, nil, time.UTC)
		if data.Preview != nil || data.PreviewError == "" {
			t.Errorf("preview %+v, error %q – want the start error instead", data.Preview, data.PreviewError)
		}
	})
	t.Run("ohne Gesetzte", func(t *testing.T) {
		teams := []Team{{ID: 1, Name: "A", IsComplete: true}, {ID: 2, Name: "B", IsComplete: true}}
		data := newSeedingData(seedingTestTournament(competition.FormatSingleElimination), teams, nil, time.UTC)
		if data.Preview != nil || data.PreviewError != "" || len(data.Candidates) != 2 {
			t.Errorf("preview %+v, error %q, candidates %d", data.Preview, data.PreviewError, len(data.Candidates))
		}
	})
	t.Run("Highscore und gestartet", func(t *testing.T) {
		if newSeedingData(seedingTestTournament(competition.FormatHighscore), seedingTestTeams(), nil, time.UTC) != nil {
			t.Error("seeding list in highscore mode")
		}
		started := seedingTestTournament(competition.FormatSingleElimination)
		started.Status = StatusRunning
		if newSeedingData(started, seedingTestTeams(), nil, time.UTC) != nil {
			t.Error("seeding list after the start")
		}
	})
}
