package tournaments

import (
	"slices"
	"testing"
)

// TestGroupAnnouncedTeams checks that one row per member becomes teams per tournament, in
// the order of the rows, with members, empty teams and the label of a deleted account.
func TestGroupAnnouncedTeams(t *testing.T) {
	memberID := func(id int64) *int64 { return &id }
	teamsByTournament := groupAnnouncedTeams([]announcedTeamRow{
		{TournamentID: 1, TeamID: 10, Label: "Red", MemberUserID: memberID(100)},
		{TournamentID: 1, TeamID: 10, Label: "Red", MemberUserID: memberID(101)},
		{TournamentID: 1, TeamID: 11, Label: "", MemberUserID: memberID(102)},
		{TournamentID: 2, TeamID: 20, Label: "Solo"},
	})

	first := teamsByTournament[1]
	if len(first) != 2 || first[0].TeamID != 10 || first[0].Label != "Red" || !slices.Equal(first[0].MemberUserIDs, []int64{100, 101}) {
		t.Fatalf("tournament 1 = %+v", first)
	}
	if first[1].Label != deletedAccountLabel() || !slices.Equal(first[1].MemberUserIDs, []int64{102}) {
		t.Errorf("team of a deleted account = %+v", first[1])
	}
	if second := teamsByTournament[2]; len(second) != 1 || second[0].Label != "Solo" || len(second[0].MemberUserIDs) != 0 {
		t.Errorf("tournament 2 = %+v", second)
	}
}

// TestPlayableMatchTeams checks the team lookups of matches and started tournaments.
func TestPlayableMatchTeams(t *testing.T) {
	match := PlayableMatch{Team1: AnnouncedTeam{TeamID: 1, Label: "Red"}, Team2: AnnouncedTeam{TeamID: 2, Label: "Blue"}}
	if team, opponent, isPlaying := match.TeamAndOpponent(2); !isPlaying || team.Label != "Blue" || opponent.Label != "Red" {
		t.Errorf("team 2: %+v against %+v, playing %v", team, opponent, isPlaying)
	}
	if _, _, isPlaying := match.TeamAndOpponent(3); isPlaying || match.HasTeam(3) || !match.HasTeam(1) {
		t.Error("team 3 must not play, team 1 must")
	}

	tournament := StartedTournament{Teams: []AnnouncedTeam{{TeamID: 5, Label: "Green"}}}
	if team, isFound := tournament.TeamByID(5); !isFound || team.Label != "Green" {
		t.Errorf("team 5: %+v, %v", team, isFound)
	}
	if _, isFound := tournament.TeamByID(6); isFound {
		t.Error("team 6 must be missing")
	}
}
