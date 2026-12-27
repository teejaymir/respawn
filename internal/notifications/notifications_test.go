package notifications

import (
	"context"
	"errors"
	"testing"
)

// TestPreferencesIsEnabled checks that a stored choice wins and a missing entry means the
// default of the cell.
func TestPreferencesIsEnabled(t *testing.T) {
	preferences := Preferences{{Topic: TopicSupport, Channel: ChannelDiscord}: false,
		{Topic: TopicTournaments, Channel: ChannelEmail}: true}
	cases := []struct {
		topic, channel string
		want           bool
	}{
		{TopicSupport, ChannelDiscord, false},    // stored off
		{TopicTournaments, ChannelEmail, true},   // stored on against the default
		{TopicTournaments, ChannelDiscord, true}, // default
		{TopicSupport, ChannelEmail, true},       // default
		{TopicSupportTeam, ChannelEmail, false},  // default
	}
	for _, testCase := range cases {
		if got := preferences.IsEnabled(testCase.topic, testCase.channel); got != testCase.want {
			t.Errorf("IsEnabled(%q, %q) = %v, want %v", testCase.topic, testCase.channel, got, testCase.want)
		}
	}
	if !(Preferences(nil)).IsEnabled(TopicSupport, ChannelDiscord) || (Preferences(nil)).IsEnabled(TopicTournaments, ChannelEmail) {
		t.Error("nil preferences must mean the defaults")
	}
}

// TestIsEnabledByDefault checks the defaults per topic and channel: Discord and push all on,
// e-mail support, events and circulars on, tournaments and support_team off.
func TestIsEnabledByDefault(t *testing.T) {
	want := map[Preference]bool{
		{TopicTournaments, ChannelDiscord}: true,
		{TopicSupport, ChannelDiscord}:     true,
		{TopicSupportTeam, ChannelDiscord}: true,
		{TopicEvents, ChannelDiscord}:      true,
		{TopicTournaments, ChannelEmail}:   false,
		{TopicSupport, ChannelEmail}:       true,
		{TopicSupportTeam, ChannelEmail}:   false,
		{TopicEvents, ChannelEmail}:        true,
		{TopicTournaments, ChannelPush}:    true,
		{TopicSupport, ChannelPush}:        true,
		{TopicSupportTeam, ChannelPush}:    true,
		{TopicEvents, ChannelPush}:         true,
		{TopicCirculars, ChannelDiscord}:   true,
		{TopicCirculars, ChannelEmail}:     true,
		{TopicCirculars, ChannelPush}:      true,
		{TopicNews, ChannelPush}:           true,
	}
	for preference, wantEnabled := range want {
		if got := IsEnabledByDefault(preference.Topic, preference.Channel); got != wantEnabled {
			t.Errorf("IsEnabledByDefault(%q, %q) = %v, want %v", preference.Topic, preference.Channel, got, wantEnabled)
		}
	}
}

// TestCells checks which pairs exist (Discord: tournaments and support; e-mail: all topics;
// push: all but circulars; news: push only) and that support_team is only offered to accounts with support.manage.
func TestCells(t *testing.T) {
	wantCells := map[Preference]bool{
		{TopicTournaments, ChannelDiscord}: true,
		{TopicSupport, ChannelDiscord}:     true,
		{TopicSupportTeam, ChannelDiscord}: false,
		{TopicEvents, ChannelDiscord}:      false,
		{TopicTournaments, ChannelEmail}:   true,
		{TopicSupport, ChannelEmail}:       true,
		{TopicSupportTeam, ChannelEmail}:   true,
		{TopicEvents, ChannelEmail}:        true,
		{TopicTournaments, ChannelPush}:    true,
		{TopicSupport, ChannelPush}:        true,
		{TopicSupportTeam, ChannelPush}:    true,
		{TopicEvents, ChannelPush}:         true,
		{TopicCirculars, ChannelEmail}:     true,
		{TopicNews, ChannelPush}:           true, // news have push only: no mail, no Discord switch per account
	}
	for _, topic := range Topics {
		for _, channel := range Channels {
			preference := Preference{Topic: topic, Channel: channel}
			if got := HasCell(topic, channel); got != wantCells[preference] {
				t.Errorf("HasCell(%q, %q) = %v", topic, channel, got)
			}
			if got := IsCellOffered(topic, channel, true); got != wantCells[preference] {
				t.Errorf("IsCellOffered(%q, %q, staff) = %v", topic, channel, got)
			}
			wantForMember := wantCells[preference] && topic != TopicSupportTeam
			if got := IsCellOffered(topic, channel, false); got != wantForMember {
				t.Errorf("IsCellOffered(%q, %q, member) = %v", topic, channel, got)
			}
		}
	}
	if HasCell(TopicNews, ChannelEmail) || HasCell(TopicNews, ChannelDiscord) || HasCell(TopicSupport, "sms") {
		t.Error("unknown topic or channel has a cell")
	}
}

// TestSavePreferencesRejectsUnknownCells checks that a switch for news on e-mail or Discord is
// refused before the database is touched (a posted form field cannot create such a preference), also next to valid ones.
func TestSavePreferencesRejectsUnknownCells(t *testing.T) {
	service := &Service{}
	for _, channel := range []string{ChannelEmail, ChannelDiscord} {
		choices := Preferences{{Topic: TopicEvents, Channel: ChannelEmail}: false, {Topic: TopicNews, Channel: channel}: true}
		if err := service.SavePreferences(context.Background(), 1, choices); !errors.Is(err, ErrUnknownPreference) {
			t.Errorf("SavePreferences(news, %s) = %v, want ErrUnknownPreference", channel, err)
		}
	}
}
