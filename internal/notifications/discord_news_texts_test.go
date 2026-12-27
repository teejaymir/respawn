// Unit tests of the news post in the Discord news channel: the kind helpers (switch, channel,
// role) and the text (masking, excerpt, link, mention, length).

package notifications

import (
	"strings"
	"testing"
	"unicode/utf8"

	"respawn/internal/discord"
	"respawn/internal/news"
)

// TestNewsKindHelpers checks switch, channel and role of the news kind and that tickets and
// tournaments keep theirs.
func TestNewsKindHelpers(t *testing.T) {
	settings := discord.Settings{
		AnnouncementChannelID: "1", TicketChannelID: "2", NewsChannelID: "3",
		TicketMentionRoleID: "20", NewsMentionRoleID: "30",
	}
	if isDiscordKindSwitchedOn(kindChannelNewsPublished, settings) {
		t.Error("the news switch is off by default")
	}
	settings.NotifiesNewsPublished = true
	if !isDiscordKindSwitchedOn(kindChannelNewsPublished, settings) {
		t.Error("the news switch is on")
	}
	if channelOf(kindChannelNewsPublished, settings) != "3" || channelOf(kindChannelTicketCreated, settings) != "2" ||
		channelOf(kindChannelTournamentStarted, settings) != "1" {
		t.Error("channelOf")
	}
	if channelOf(kindChannelNewsPublished, discord.Settings{AnnouncementChannelID: "1", TicketChannelID: "2"}) != "" {
		t.Error("a news post without a news channel must not slip into another channel")
	}
	if mentionRoleOf(kindChannelNewsPublished, settings) != "30" || mentionRoleOf(kindChannelTicketUserReply, settings) != "20" ||
		mentionRoleOf(kindChannelTournamentStarted, settings) != "" {
		t.Error("mentionRoleOf")
	}
	if reason := discordDropReason(queuedMessage{Kind: kindChannelNewsPublished}, discord.Settings{AnnouncementChannelID: "1"}); reason != DropReasonChannelMissing {
		t.Errorf("drop reason = %q", reason)
	}
}

// TestNewsChannelPostText checks the post: masked title and excerpt, one-line quote, absolute
// link, a mention only with a role, and a length below Discord's limit in the worst case.
func TestNewsChannelPostText(t *testing.T) {
	post := news.Post{ID: 7, Title: "**LAN** @everyone <@&123> [x](https://evil.example)", Body: "Erste Zeile\n\n*Zweite* Zeile"}

	// 1. With a role: mention first, masked title, the excerpt as one line after the title, the link last
	text := composeNewsChannelPost(post, discord.Settings{NewsMentionRoleID: testRoleID}, testPublicURL)
	if !strings.HasPrefix(text, "<@&"+testRoleID+"> ") {
		t.Errorf("the mention comes first: %q", text)
	}
	for _, want := range []string{`\*\*LAN\*\*`, `\<@&123\>`, `\[x\]\(https`, " – Erste Zeile Zweite Zeile https://", " " + testPublicURL + "/news/7"} {
		if !strings.Contains(text, want) {
			t.Errorf("post %q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "<@&123>") || strings.Contains(text, "**LAN**") {
		t.Errorf("the title must be masked: %q", text)
	}

	// 2. Without a role: no mention; without text: no dash
	text = composeNewsChannelPost(news.Post{ID: 8, Title: "Nur Titel"}, discord.Settings{}, testPublicURL)
	if strings.Contains(text, "<@&") || strings.Contains(text, " – ") || !strings.HasSuffix(text, testPublicURL+"/news/8") {
		t.Errorf("post without role and text: %q", text)
	}

	// 3. Worst case: every character masked and cut – still within Discord's limit
	worst := news.Post{ID: 9, Title: strings.Repeat("*", 200), Body: strings.Repeat("*a ", 400)}
	text = composeNewsChannelPost(worst, discord.Settings{NewsMentionRoleID: testRoleID}, testPublicURL)
	if length := utf8.RuneCountInString(text); length > discord.MaxMessageLength {
		t.Errorf("post has %d characters", length)
	}
}
