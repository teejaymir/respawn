package notifications

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"respawn/internal/discord"
	"respawn/internal/discord/discordtest"
	"respawn/internal/support"
	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// IDs of the fake Discord in these tests.
const (
	testGuildID   = "200000000000000002"
	testChannelID = "400000000000000004"
	testMemberID  = "600000000000000006"
	testRoleID    = "700000000000000007"
	testPublicURL = "https://lan.example.org"
)

// testLocation is the time zone of the texts (Fr 13.11.2026 18:00 there).
var testLocation = mustLoadLocation("Europe/Berlin")

// mustLoadLocation loads a time zone or panics (only for the test setup).
func mustLoadLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return location
}

// testMatch is a playable match between Red (team 1) and a team with a dangerous name.
func testMatch() tournaments.PlayableMatch {
	return tournaments.PlayableMatch{
		MatchID: 7, TournamentID: 3, EventID: 2, TournamentName: "CS2 5on5", Label: "Halbfinale · Spiel 1",
		TimeSlotStartsAt: time.Date(2026, 11, 13, 18, 0, 0, 0, testLocation), Note: "Server 10.0.0.5",
		Team1: tournaments.AnnouncedTeam{TeamID: 1, Label: "Team Red", MemberUserIDs: []int64{11}},
		Team2: tournaments.AnnouncedTeam{TeamID: 2, Label: "@everyone **Blue**", MemberUserIDs: []int64{21}},
	}
}

// testTournament is a started single elimination tournament with both teams of testMatch.
func testTournament() tournaments.StartedTournament {
	match := testMatch()
	return tournaments.StartedTournament{
		TournamentID: 3, EventID: 2, StartLogEntryID: 99, Name: "CS2 [5on5]", EventName: "LAN_2026",
		Format: competition.FormatSingleElimination, TeamCount: 2,
		FirstTimeSlotStartsAt: match.TimeSlotStartsAt, Teams: []tournaments.AnnouncedTeam{match.Team1, match.Team2},
	}
}

// ---------- Texts ----------

// TestComposeTournamentStarted checks the start message with and without a first match, the
// highscore variant and the masking of every user value.
func TestComposeTournamentStarted(t *testing.T) {
	tournament := testTournament()
	match := testMatch()
	startsAt := web.FormatWeekdayTime(match.TimeSlotStartsAt, testLocation)
	link := testPublicURL + "/events/2/tournaments/3"

	withMatch := composeTournamentStarted(newTournamentStartedSubject(tournament, &match, 1, testLocation), testPublicURL)
	want := `**CS2 \[5on5\]** hat begonnen! Dein erstes Spiel: **Team Red** gegen **@everyone \*\*Blue\*\*** ` +
		`(Halbfinale · Spiel 1), ab ` + startsAt + `. Hinweis der Orga: Server 10.0.0.5 – ` + link
	if withMatch != want {
		t.Errorf("with match:\n got %q\nwant %q", withMatch, want)
	}
	if !strings.Contains(startsAt, "13.11.") {
		t.Errorf("start of the time slot %q in the wrong time zone", startsAt)
	}

	// From the other team's view the opponent is Red
	if fromBlue := composeTournamentStarted(newTournamentStartedSubject(tournament, &match, 2, testLocation), testPublicURL); !strings.Contains(fromBlue,
		`**@everyone \*\*Blue\*\*** gegen **Team Red**`) {
		t.Errorf("from the view of team 2: %q", fromBlue)
	}

	withoutMatch := composeTournamentStarted(newTournamentStartedSubject(tournament, nil, 1, testLocation), testPublicURL)
	if withoutMatch != `**CS2 \[5on5\]** hat begonnen! Dein erstes Spiel steht noch nicht fest. – `+link {
		t.Errorf("without match: %q", withoutMatch)
	}

	submissionsEndAt := time.Date(2026, 11, 14, 12, 0, 0, 0, testLocation)
	highscore := tournament
	highscore.Format, highscore.SubmissionsEndAt = competition.FormatHighscore, &submissionsEndAt
	if text := composeTournamentStarted(newTournamentStartedSubject(highscore, nil, 1, testLocation), testPublicURL); text !=
		`**CS2 \[5on5\]** läuft! Werte einreichen bis `+web.FormatWeekdayTime(submissionsEndAt, testLocation)+` – `+link {
		t.Errorf("highscore: %q", text)
	}
}

// TestComposeNextMatch checks the next-match message without a note.
func TestComposeNextMatch(t *testing.T) {
	match := testMatch()
	match.Note = ""
	text := composeNextMatch(newNextMatchSubject(match, 2, testLocation), testPublicURL)
	want := `Dein nächstes Spiel in **CS2 5on5**: **@everyone \*\*Blue\*\*** gegen **Team Red** (Halbfinale · Spiel 1), ab ` +
		web.FormatWeekdayTime(match.TimeSlotStartsAt, testLocation) + `. – ` + testPublicURL + `/events/2/tournaments/3`
	if text != want {
		t.Errorf("next match:\n got %q\nwant %q", text, want)
	}
}

// TestComposeChannelPost checks the channel post for teams and single players.
func TestComposeChannelPost(t *testing.T) {
	tournament := testTournament()
	text := composeChannelPost(tournament, testPublicURL, testLocation)
	if want := `Turnier **CS2 \[5on5\]** (LAN\_2026) hat begonnen – 2 Teams. Turnierbaum: ` + testPublicURL +
		`/events/2/tournaments/3`; text != want {
		t.Errorf("channel post:\n got %q\nwant %q", text, want)
	}
	tournament.IsSinglePlayer = true
	if text := composeChannelPost(tournament, testPublicURL, testLocation); !strings.Contains(text, "2 Teilnehmer.") {
		t.Errorf("single players: %q", text)
	}
}

// TestComposeCutsLongMessages checks that a very long note cannot break Discord's limit.
func TestComposeCutsLongMessages(t *testing.T) {
	match := testMatch()
	match.Note = strings.Repeat("ä", 3000)
	text := composeNextMatch(newNextMatchSubject(match, 1, testLocation), testPublicURL)
	if utf8.RuneCountInString(text) != discord.MaxMessageLength || !strings.HasSuffix(text, "…") {
		t.Errorf("long message: %d characters", utf8.RuneCountInString(text))
	}
}

// ---------- Decisions ----------

// TestRetryDelay checks the backoff schedule 1, 2, 5, 10, 10 … minutes.
func TestRetryDelay(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for index, wantDelay := range want {
		if got := retryDelay(index + 1); got != wantDelay {
			t.Errorf("after %d failures: %v, want %v", index+1, got, wantDelay)
		}
	}
}

// TestRecipientRules checks who gets a message queued and why one is dropped when sending.
func TestRecipientRules(t *testing.T) {
	ready := discord.NotificationRecipient{IsAccountActive: true, IsGuildMember: true}
	cases := []struct {
		name                  string
		recipient             discord.NotificationRecipient
		isLinked              bool
		isNotificationEnabled bool
		wantQueued            bool
		wantDrop              string
	}{
		{name: "ready", recipient: ready, isLinked: true, isNotificationEnabled: true, wantQueued: true},
		{name: "not linked", recipient: ready, isNotificationEnabled: true, wantDrop: DropReasonNotLinked},
		{name: "account locked", recipient: discord.NotificationRecipient{IsGuildMember: true},
			isLinked: true, isNotificationEnabled: true, wantDrop: DropReasonNotLinked},
		{name: "preference off", recipient: ready, isLinked: true, wantDrop: DropReasonNotificationsOff},
		{name: "not on the server: queued, dropped when sending",
			recipient: discord.NotificationRecipient{IsAccountActive: true},
			isLinked:  true, isNotificationEnabled: true, wantQueued: true, wantDrop: DropReasonNotInGuild},
	}
	for _, testCase := range cases {
		if got := isWantedRecipient(testCase.recipient, testCase.isLinked, testCase.isNotificationEnabled); got != testCase.wantQueued {
			t.Errorf("%s: queued %v, want %v", testCase.name, got, testCase.wantQueued)
		}
		if got := recipientDropReason(testCase.recipient, testCase.isLinked, testCase.isNotificationEnabled); got != testCase.wantDrop {
			t.Errorf("%s: drop %q, want %q", testCase.name, got, testCase.wantDrop)
		}
	}
}

// TestQueueDropReason checks expiry, switched-off kinds (core) and a missing channel (Discord).
func TestQueueDropReason(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	// combinedDropReason joins the decision of the core (queueDropReason) and the one of the
	// Discord deliverer (discordDropReason), in the order deliverQueuedMessage and deliver apply them
	combinedDropReason := func(message queuedMessage, settings discord.Settings, now time.Time) string {
		if reason := queueDropReason(message, isDiscordKindSwitchedOn(message.Kind, settings), now); reason != "" {
			return reason
		}
		return discordDropReason(message, settings)
	}
	settings := discord.Settings{NotifiesTournamentStart: true, NotifiesNextMatch: true, AnnouncementChannelID: testChannelID}
	fresh := queuedMessage{Kind: kindNextMatch, ExpiresAt: now.Add(time.Hour)}
	if reason := combinedDropReason(fresh, settings, now); reason != "" {
		t.Errorf("fresh message dropped: %q", reason)
	}
	if reason := combinedDropReason(queuedMessage{Kind: kindNextMatch, ExpiresAt: now}, settings, now); reason != DropReasonExpired {
		t.Errorf("expired message: %q", reason)
	}
	withoutNextMatch := settings
	withoutNextMatch.NotifiesNextMatch = false
	if reason := combinedDropReason(fresh, withoutNextMatch, now); reason != DropReasonSwitchedOff {
		t.Errorf("next match switched off: %q", reason)
	}
	channelPost := queuedMessage{Kind: kindChannelTournamentStarted, ExpiresAt: now.Add(time.Hour)}
	withoutStart := settings
	withoutStart.NotifiesTournamentStart = false
	if reason := combinedDropReason(channelPost, withoutStart, now); reason != DropReasonSwitchedOff {
		t.Errorf("tournament start switched off: %q", reason)
	}
	withoutChannel := settings
	withoutChannel.AnnouncementChannelID = ""
	if reason := combinedDropReason(channelPost, withoutChannel, now); reason != DropReasonChannelMissing {
		t.Errorf("channel removed: %q", reason)
	}

	// Ticket kinds: each switch gates its own kinds, ticket posts need the ticket channel
	ticketSettings := discord.Settings{TicketChannelID: testChannelID, NotifiesTicketCreated: true,
		NotifiesTicketUserReply: true, NotifiesTicketDirectMessages: true}
	switchedOff := map[string]func(settings *discord.Settings){
		kindChannelTicketCreated:   func(settings *discord.Settings) { settings.NotifiesTicketCreated = false },
		kindChannelTicketUserReply: func(settings *discord.Settings) { settings.NotifiesTicketUserReply = false },
		kindTicketAssigned:         func(settings *discord.Settings) { settings.NotifiesTicketDirectMessages = false },
		kindTicketUserReply:        func(settings *discord.Settings) { settings.NotifiesTicketDirectMessages = false },
		kindTicketStaffReply:       func(settings *discord.Settings) { settings.NotifiesTicketDirectMessages = false },
	}
	for kind, switchOff := range switchedOff {
		message := queuedMessage{Kind: kind, ExpiresAt: now.Add(time.Hour)}
		if reason := combinedDropReason(message, ticketSettings, now); reason != "" {
			t.Errorf("%s: dropped with everything on: %q", kind, reason)
		}
		changed := ticketSettings
		switchOff(&changed)
		if reason := combinedDropReason(message, changed, now); reason != DropReasonSwitchedOff {
			t.Errorf("%s: switched off: %q", kind, reason)
		}
		if reason := combinedDropReason(message, settings, now); reason != DropReasonSwitchedOff {
			t.Errorf("%s: tournament switches must not let ticket messages through: %q", kind, reason)
		}
	}
	withoutTicketChannel := ticketSettings
	withoutTicketChannel.TicketChannelID = ""
	ticketPost := queuedMessage{Kind: kindChannelTicketCreated, ExpiresAt: now.Add(time.Hour)}
	if reason := combinedDropReason(ticketPost, withoutTicketChannel, now); reason != DropReasonChannelMissing {
		t.Errorf("ticket channel removed: %q", reason)
	}
	if mentionRoleOf(kindChannelTournamentStarted, discord.Settings{TicketMentionRoleID: testRoleID}) != "" ||
		mentionRoleOf(kindChannelTicketCreated, discord.Settings{TicketMentionRoleID: testRoleID}) != testRoleID {
		t.Error("only ticket posts mention the role")
	}
}

// TestTicketTexts checks the ticket messages: channel posts without the ticket text and
// with the role mention, masked subject and names, the excerpt limit and the links.
func TestTicketTexts(t *testing.T) {
	ticket := support.Ticket{ID: 42, Subject: "**Netz** @everyone [x](https://evil.example)", AuthorNickname: "_anna_",
		CategoryName: "Technik", EventName: "LAN 2026"}
	settings := discord.Settings{TicketMentionRoleID: testRoleID}

	// 1. Channel post: mention, number, masked subject, category, event, author, orga link
	post := composeTicketChannelPost(kindChannelTicketCreated, ticket, settings, testPublicURL)
	for _, want := range []string{"<@&" + testRoleID + ">", "#42", `\*\*Netz\*\*`, `\[x\]\(https`, "Technik", "LAN 2026",
		`\_anna\_`, testPublicURL + "/management/support/42"} {
		if !strings.Contains(post, want) {
			t.Errorf("channel post %q lacks %q", post, want)
		}
	}
	settings.TicketMentionRoleID = ""
	if reply := composeTicketChannelPost(kindChannelTicketUserReply, ticket, settings, testPublicURL); strings.Contains(reply, "<@&") ||
		!strings.Contains(reply, "Antwort") {
		t.Errorf("reply post without mention: %q", reply)
	}

	// 2. Direct messages: excerpt cut to maxExcerptLength, links to the orga or member page
	longBody := strings.Repeat("a", 400) + "\nZweite Zeile"
	toAssignee := composeTicketDirectMessage(kindTicketUserReply, ticket, support.Post{Body: longBody, AuthorNickname: "anna"}, testPublicURL)
	if !strings.Contains(toAssignee, strings.Repeat("a", maxExcerptLength-1)+"…") || strings.Contains(toAssignee, strings.Repeat("a", maxExcerptLength)) ||
		strings.Contains(toAssignee, "Zweite Zeile") || !strings.Contains(toAssignee, testPublicURL+"/management/support/42") {
		t.Errorf("direct message to the assignee: %q", toAssignee)
	}
	toAuthor := composeTicketDirectMessage(kindTicketStaffReply, ticket, support.Post{Body: "Hallo\n\n*Welt*", AuthorNickname: "orga01"}, testPublicURL)
	if !strings.Contains(toAuthor, `Hallo \*Welt\*`) || !strings.Contains(toAuthor, testPublicURL+"/support/42") ||
		strings.Contains(toAuthor, "/admin/") {
		t.Errorf("direct message to the author: %q", toAuthor)
	}
	if excerpt := excerptOf(strings.Repeat("ä", maxExcerptLength)); utf8.RuneCountInString(excerpt) != maxExcerptLength {
		t.Errorf("an excerpt of exactly the limit must stay whole: %d", utf8.RuneCountInString(excerpt))
	}
}

// TestKindHelpers checks which kinds are channel posts, ticket kinds and which topic decides.
func TestKindHelpers(t *testing.T) {
	if !isChannelPostKind(kindChannelTicketUserReply) || isChannelPostKind(kindTicketUserReply) {
		t.Error("isChannelPostKind")
	}
	if isTicketKind(kindNextMatch) || !isTicketKind(kindTicketAssigned) {
		t.Error("isTicketKind")
	}
	if topicOf(kindTicketStaffReply) != TopicSupport || topicOf(kindTournamentStarted) != TopicTournaments {
		t.Error("topicOf")
	}
	settings := discord.Settings{AnnouncementChannelID: "1", TicketChannelID: "2"}
	if channelOf(kindChannelTournamentStarted, settings) != "1" || channelOf(kindChannelTicketCreated, settings) != "2" {
		t.Error("channelOf")
	}
}

// TestRunReport checks the counts and when a run is worth logging.
func TestRunReport(t *testing.T) {
	var report RunReport
	if report.HasActivity() || report.DroppedCount() != 0 {
		t.Error("an empty report has activity")
	}
	report.addDropped(DropReasonExpired)
	report.addDropped(DropReasonExpired)
	report.addDropped(DropReasonOutdated)
	if !report.HasActivity() || report.DroppedCount() != 3 || report.DroppedByReason[DropReasonExpired] != 2 {
		t.Errorf("report = %+v", report)
	}
}

// TestRunOnceSwitchedOff checks that a run without an active channel does nothing (it would
// fail on the missing database otherwise).
func TestRunOnceSwitchedOff(t *testing.T) {
	service := NewService(Dependencies{TimeZone: testLocation, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	report, err := service.RunOnce(context.Background())
	if err != nil || report.HasActivity() {
		t.Errorf("switched off: %+v, %v", report, err)
	}
}

// ---------- Sending against the fake Discord ----------

// newTestFake starts a fake Discord with one guild: the bot, one member and a text channel.
func newTestFake(t *testing.T) *discordtest.Server {
	t.Helper()
	fake := discordtest.NewServer()
	t.Cleanup(fake.Close)
	fake.AddGuild(discordtest.Guild{
		ID: testGuildID, Name: "LAN",
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true},
			{UserID: testMemberID, Username: "anna"},
		},
		Channels: []discordtest.Channel{{ID: testChannelID, Name: "announcements", Type: discord.ChannelTypeGuildText}},
	})
	return fake
}

// TestSendDirectMessage checks opening, reusing and reopening the direct message channel
// and how Discord's answers become outcomes.
func TestSendDirectMessage(t *testing.T) {
	fake := newTestFake(t)
	client := discord.NewClient(fake.URL(), discordtest.DefaultBotToken)
	ctx := context.Background()

	// 1. No channel yet: opened and used, without mentions
	channelID, err := sendDirectMessage(ctx, client, testMemberID, "", "**hi** @everyone")
	if outcome := classifySendError(err, false); !outcome.IsSent || channelID == "" {
		t.Fatalf("first message: %q, %v", channelID, err)
	}
	sentMessages := fake.SentMessages()
	if len(sentMessages) != 1 || sentMessages[0].RecipientUserID != testMemberID || !sentMessages[0].HasAllowedMentions ||
		sentMessages[0].AllowedMentionsParse == nil || len(sentMessages[0].AllowedMentionsParse) != 0 {
		t.Fatalf("sent messages = %+v", sentMessages)
	}

	// 2. The remembered channel is used as it is (no second POST /users/@me/channels)
	if reused, err := sendDirectMessage(ctx, client, testMemberID, channelID, "again"); err != nil || reused != channelID {
		t.Errorf("remembered channel: %q, %v", reused, err)
	}
	if count := countRequests(fake, http.MethodPost, "/api/v10/users/@me/channels"); count != 1 {
		t.Errorf("channel opened %d times, want 1", count)
	}

	// 3. Discord forgot the channel: opened once more, with a new ID
	fake.ForgetDirectMessageChannels()
	reopened, err := sendDirectMessage(ctx, client, testMemberID, channelID, "after forgetting")
	if err != nil || reopened == channelID || reopened == "" {
		t.Errorf("reopened channel: %q, %v", reopened, err)
	}

	// 4. Blocked direct messages, Discord down, a refused message, rate limited
	fake.FailNextMessages(1, http.StatusServiceUnavailable)
	if _, err := sendDirectMessage(ctx, client, testMemberID, reopened, "x"); !classifySendError(err, false).IsRetry {
		t.Errorf("Discord down: %v", err)
	}
	if _, err := sendDirectMessage(ctx, client, testMemberID, reopened, ""); classifySendError(err, false).DropReason != DropReasonRejected {
		t.Errorf("empty message: %v", err)
	}
	fake.RateLimitNextRequest(time.Minute)
	if _, err := sendDirectMessage(ctx, client, testMemberID, reopened, "x"); !classifySendError(err, false).IsRateLimited {
		t.Errorf("rate limited: %v", err)
	}
	fake.BlockDirectMessages(testMemberID)
	if _, err := sendDirectMessage(ctx, client, testMemberID, reopened, "x"); classifySendError(err, false).DropReason !=
		DropReasonDirectMessagesBlocked {
		t.Errorf("blocked: %v", err)
	}
}

// TestSendChannelPost checks the channel post and a channel that is gone.
func TestSendChannelPost(t *testing.T) {
	fake := newTestFake(t)
	client := discord.NewClient(fake.URL(), discordtest.DefaultBotToken)
	ctx := context.Background()

	if outcome := classifySendError(client.SendMessage(ctx, testChannelID, "post"), true); !outcome.IsSent {
		t.Errorf("channel post: %+v", outcome)
	}
	if sentMessages := fake.SentMessages(); len(sentMessages) != 1 || sentMessages[0].RecipientUserID != "" {
		t.Errorf("sent messages = %+v", sentMessages)
	}
	if outcome := classifySendError(client.SendMessage(ctx, "499999999999999999", "post"), true); outcome.DropReason != DropReasonChannelMissing {
		t.Errorf("missing channel: %+v", outcome)
	}
}

// TestSendMessageMentioningRole checks that a ticket post lets Discord notify exactly the
// chosen role and nothing parsed from the text.
func TestSendMessageMentioningRole(t *testing.T) {
	fake := newTestFake(t)
	client := discord.NewClient(fake.URL(), discordtest.DefaultBotToken)
	err := client.SendMessageMentioningRole(context.Background(), testChannelID, "<@&"+testRoleID+"> @everyone", testRoleID)
	if outcome := classifySendError(err, true); !outcome.IsSent {
		t.Fatalf("post: %+v", outcome)
	}
	sentMessages := fake.SentMessages()
	if len(sentMessages) != 1 || !sentMessages[0].HasAllowedMentions || sentMessages[0].AllowedMentionsParse == nil ||
		len(sentMessages[0].AllowedMentionsParse) != 0 || len(sentMessages[0].AllowedMentionsRoles) != 1 ||
		sentMessages[0].AllowedMentionsRoles[0] != testRoleID {
		t.Errorf("sent messages = %+v", sentMessages)
	}
}

// TestWakeupsNeverBlock checks that signalling twice without a reader does not block and
// leaves exactly one signal.
func TestWakeupsNeverBlock(t *testing.T) {
	service := NewService(Dependencies{TimeZone: testLocation, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	service.signalQueued()
	service.signalQueued()
	select {
	case <-service.Wakeups():
	default:
		t.Fatal("no signal")
	}
	select {
	case <-service.Wakeups():
		t.Fatal("two signals")
	default:
	}
}

// countRequests counts the requests of the fake with method and path.
func countRequests(fake *discordtest.Server, method, path string) int {
	count := 0
	for _, request := range fake.Requests() {
		if request.Method == method && request.Path == path {
			count++
		}
	}
	return count
}

// TestClassifySendError checks how every answer of Discord is filed: sent, rate limited, retried
// (with the channel stopped when Discord did not answer at all), or dropped. A 4xx must never be retried (the queue would try for
// hours in vain), also when the client wraps it in ErrUnavailable.
func TestClassifySendError(t *testing.T) {
	retryChannel := deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}
	rejected := deliveryOutcome{DropReason: DropReasonRejected}
	badRequest := &discord.APIError{Status: http.StatusBadRequest, Code: 50035}
	cases := []struct {
		name          string
		err           error
		isChannelPost bool
		want          deliveryOutcome
	}{
		{"sent", nil, false, deliveryOutcome{IsSent: true}},
		{"rate limited", fmt.Errorf("send: %w", discord.ErrRateLimited), false, deliveryOutcome{IsRateLimited: true}},
		{"token refused", discord.ErrInvalidToken, false, retryChannel},
		{"direct messages blocked", discord.ErrCannotMessageUser, false, deliveryOutcome{DropReason: DropReasonDirectMessagesBlocked}},
		{"unknown channel of a post", discord.ErrNotFound, true, deliveryOutcome{DropReason: DropReasonChannelMissing}},
		{"not found for a direct message", discord.ErrNotFound, false, rejected},
		{"400 as APIError", badRequest, false, rejected},
		{"400 wrapped in ErrUnavailable", fmt.Errorf("%w: %w", discord.ErrUnavailable, badRequest), false, rejected},
		{"403", fmt.Errorf("%w: %w", discord.ErrForbidden, &discord.APIError{Status: http.StatusForbidden}), true, rejected},
		{"5xx", fmt.Errorf("%w: %w", discord.ErrUnavailable, &discord.APIError{Status: http.StatusBadGateway}), false,
			deliveryOutcome{IsRetry: true}},
		{"no network", fmt.Errorf("%w: dial tcp: refused", discord.ErrUnavailable), false, retryChannel},
		{"unknown error", errors.New("boom"), false, rejected},
	}
	for _, testCase := range cases {
		if got := classifySendError(testCase.err, testCase.isChannelPost); got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestShortenTicketText checks the excerpt: whitespace folded, at most maxExcerptLength
// characters counted in runes (umlauts are never cut in half), a cut one ends with "…".
func TestShortenTicketText(t *testing.T) {
	exactly := strings.Repeat("ä", maxExcerptLength)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"short", "WLAN geht nicht", "WLAN geht nicht"},
		{"line breaks and tabs", "  Zeile eins\r\n\n\tZeile   zwei  ", "Zeile eins Zeile zwei"},
		{"exactly at the limit", exactly, exactly},
		{"one umlaut too many", exactly + "ö", strings.Repeat("ä", maxExcerptLength-1) + "…"},
		{"empty", " \n ", ""},
	}
	for _, testCase := range cases {
		got := shortenTicketText(testCase.body)
		if got != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.name, got, testCase.want)
		}
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > maxExcerptLength {
			t.Errorf("%s: %d runes or invalid UTF-8", testCase.name, utf8.RuneCountInString(got))
		}
	}
}
