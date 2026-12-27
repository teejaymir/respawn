package notifications

import (
	"strings"
	"testing"
	"time"

	"respawn/internal/discord"
	"respawn/internal/tournaments"
)

// TestKindOfTeamChange checks the mapping of reported changes to kinds and that every such
// kind is a team change kind of the topic "tournaments", while an unknown change maps to none.
func TestKindOfTeamChange(t *testing.T) {
	cases := map[tournaments.TeamChangeKind]string{
		tournaments.TeamChangeDissolved:       kindTournamentTeamDissolved,
		tournaments.TeamChangeMemberRemoved:   kindTournamentMemberRemoved,
		tournaments.TeamChangeCaptainAssigned: kindTournamentCaptainAssigned,
	}
	for changeKind, wantKind := range cases {
		kind, isKnown := kindOfTeamChange(changeKind)
		if !isKnown || kind != wantKind || !isTeamChangeKind(kind) || topicOf(kind) != TopicTournaments {
			t.Errorf("%s: got %q (known %v)", changeKind, kind, isKnown)
		}
	}
	if _, isKnown := kindOfTeamChange("unknown"); isKnown {
		t.Error("an unknown change must map to no kind")
	}
	if isTeamChangeKind(kindNextMatch) {
		t.Error("next_match is no team change")
	}
}

// TestNewTeamChangeMessage checks the rules of the database check constraint: a dissolved team
// has a (cut) name and no team, a removal the name and the team while it exists, a new captain only the team; the
// subject is the tournament and the row carries the moment of the change.
func TestNewTeamChangeMessage(t *testing.T) {
	changedAt := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	change := tournaments.TeamChange{TournamentID: 7, TeamID: 9, TeamName: strings.Repeat("Ä", 60), ChangedAt: changedAt}

	dissolved := newTeamChangeMessage(ChannelEmail, kindTournamentTeamDissolved, 5, change)
	if dissolved.TeamID != nil || dissolved.TeamName == nil || len([]rune(*dissolved.TeamName)) != maxTeamNameLength ||
		dissolved.TournamentID == nil || *dissolved.TournamentID != 7 || dissolved.RecipientUserID == nil || *dissolved.RecipientUserID != 5 {
		t.Errorf("dissolved: %+v", dissolved)
	}
	removed := newTeamChangeMessage(ChannelPush, kindTournamentMemberRemoved, 5, change)
	if removed.TeamName == nil || len([]rune(*removed.TeamName)) != maxTeamNameLength || removed.TeamID == nil || *removed.TeamID != 9 {
		t.Errorf("removed: %+v", removed)
	}
	captain := newTeamChangeMessage(ChannelPush, kindTournamentCaptainAssigned, 5, change)
	if captain.TeamName != nil || captain.TeamID == nil || *captain.TeamID != 9 {
		t.Errorf("captain: %+v", captain)
	}
	for _, message := range []newMessage{removed, captain} {
		if !message.CreatedAt.Equal(changedAt) || !message.ExpiresAt.Equal(changedAt.Add(24*time.Hour)) {
			t.Errorf("%s created at %v, expires at %v", message.Kind, message.CreatedAt, message.ExpiresAt)
		}
	}

	change.TeamID = 0 // dissolved before the message was queued
	if removed := newTeamChangeMessage(ChannelEmail, kindTournamentMemberRemoved, 5, change); removed.TeamID != nil || removed.TeamName == nil {
		t.Errorf("removed from a team that is gone: %+v", removed)
	}
}

// TestComposeTeamChange checks the Discord texts: the team and tournament names are masked so
// they can neither format the message nor fake a link, and the link is the tournament page.
func TestComposeTeamChange(t *testing.T) {
	subject := teamChangeSubject{TournamentID: 2, EventID: 1, TournamentName: "Pokal [x](http://evil)", TeamName: "**Rot** @everyone"}
	for _, kind := range []string{kindTournamentTeamDissolved, kindTournamentMemberRemoved, kindTournamentCaptainAssigned} {
		text := composeTeamChange(kind, subject, testPublicURL)
		if !strings.Contains(text, `\*\*Rot\*\*`) || !strings.Contains(text, `Pokal \[x\]\(http`) || strings.Contains(text, "[x](") {
			t.Errorf("%s: names not masked: %q", kind, text)
		}
		if !strings.Contains(text, testPublicURL+"/events/1/tournaments/2") || len(text) > discord.MaxMessageLength {
			t.Errorf("%s: link or length: %q", kind, text)
		}
	}
}
