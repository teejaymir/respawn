// Tests of the view of a team on the public tournament page: everybody gets only what they may see.

package tournaments

import (
	"reflect"
	"testing"
)

// TestNewParticipationTeamData checks the whole view of a guest and of the captain: seeding, draw
// number, group and paid tokens are not part of it.
func TestNewParticipationTeamData(t *testing.T) {
	team := Team{ID: 1, Name: "Alpha", CaptainUserID: 10, JoinPassword: "Abcdefgh", IsComplete: true, IsDisqualified: true,
		Seed: 3, GroupNumber: 2, SeedingPosition: 7,
		Members: []Member{{UserID: 10, Nickname: "Ada", TokensPaid: 4}, {UserID: 11, Nickname: "Ben", TokensPaid: 4}}}
	members := []participationMember{{UserID: 10, Nickname: "Ada"}, {UserID: 11, Nickname: "Ben"}}

	guestView := participationTeam{ID: 1, Label: "Alpha", CaptainUserID: 10, Members: members, IsComplete: true, IsDisqualified: true}
	if got := newParticipationTeam(team, 0, true); !reflect.DeepEqual(got, guestView) {
		t.Errorf("guest: got %+v, want %+v", got, guestView)
	}

	captainView := guestView
	captainView.JoinPassword, captainView.IsPasswordVisible, captainView.IsViewerTeam = "Abcdefgh", true, true
	captainView.CanRemoveMembers, captainView.CanRegeneratePassword, captainView.CanHandOverCaptain = true, true, true
	if got := newParticipationTeam(team, 10, true); !reflect.DeepEqual(got, captainView) {
		t.Errorf("captain: got %+v, want %+v", got, captainView)
	}

	// Team size 1: named like the participant, nobody to hand over to
	single := newParticipationTeam(Team{ID: 2, CaptainUserID: 10, Members: []Member{{UserID: 10, Nickname: "Ada"}}}, 10, true)
	if single.Label != "Ada" || single.IsPasswordVisible || single.CanHandOverCaptain {
		t.Errorf("team size 1: %+v", single)
	}
}

// TestNewParticipationTeamPassword checks that the team password reaches the
// template data only for the captain: members, other participants and guests get
// an empty JoinPassword, so that no template – including a changed one – can print it.
func TestNewParticipationTeamPassword(t *testing.T) {
	const captainID, memberID, outsiderID = 10, 11, 12
	team := Team{ID: 1, Name: "Alpha", CaptainUserID: captainID, JoinPassword: "Abcdefgh",
		Members: []Member{{UserID: captainID}, {UserID: memberID}}}
	testCases := []struct {
		name                  string
		viewerID              int64
		isRegistrationOpen    bool
		wantPassword          string
		wantCanRegenerate     bool
		wantIsViewerTeam      bool
		wantIsPasswordVisible bool
	}{
		{"captain, registration open", captainID, true, "Abcdefgh", true, true, true},
		{"captain, registration closed", captainID, false, "Abcdefgh", false, true, true},
		{"member", memberID, true, "", false, true, false},
		{"outsider", outsiderID, true, "", false, false, false},
		{"guest", 0, true, "", false, false, false},
	}
	for _, testCase := range testCases {
		view := newParticipationTeam(team, testCase.viewerID, testCase.isRegistrationOpen)
		if view.JoinPassword != testCase.wantPassword {
			t.Errorf("%s: JoinPassword = %q, want %q", testCase.name, view.JoinPassword, testCase.wantPassword)
		}
		if view.IsPasswordVisible != testCase.wantIsPasswordVisible {
			t.Errorf("%s: IsPasswordVisible = %v, want %v", testCase.name, view.IsPasswordVisible, testCase.wantIsPasswordVisible)
		}
		if view.CanRegeneratePassword != testCase.wantCanRegenerate {
			t.Errorf("%s: CanRegeneratePassword = %v, want %v", testCase.name, view.CanRegeneratePassword, testCase.wantCanRegenerate)
		}
		if view.IsViewerTeam != testCase.wantIsViewerTeam {
			t.Errorf("%s: IsViewerTeam = %v, want %v", testCase.name, view.IsViewerTeam, testCase.wantIsViewerTeam)
		}
	}
	if team.JoinPassword != "Abcdefgh" {
		t.Error("newParticipationTeam changed the team it was given")
	}
}
