package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"respawn/internal/discord/discordtest"
)

// The requests RunChecks can send, as "METHOD path" below /api/v10.
const (
	requestBotUser     = "GET /users/@me"
	requestApplication = "GET /applications/@me"
	requestGuild       = "GET /guilds/" + testGuildID
	requestBotMember   = "GET /guilds/" + testGuildID + "/members/" + discordtest.DefaultApplicationID
	requestToken       = "POST /oauth2/token"
	requestChannels    = "GET /guilds/" + testGuildID + "/channels"
)

// testMentionedRoleID is a mentionable role of the server of newCompleteSetup.
const testMentionedRoleID = "500000000000000009"

// failingDiscord stands in front of the fake Discord: it answers one request with 500 and remembers
// the order of all of them.
type failingDiscord struct {
	failingRequest string // "METHOD path", "" = none
	url            string
	next           http.Handler

	mutex    sync.Mutex
	requests []string
}

// ServeHTTP records the request and answers it with 500 or passes it on.
func (failing *failingDiscord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	request := r.Method + " " + strings.TrimPrefix(r.URL.Path, apiPathPrefix)
	failing.mutex.Lock()
	failing.requests = append(failing.requests, request)
	failing.mutex.Unlock()
	if request == failing.failingRequest {
		http.Error(w, "{}", http.StatusInternalServerError)
		return
	}
	failing.next.ServeHTTP(w, r)
}

// newFailingDiscord starts a failingDiscord in front of fake.
func newFailingDiscord(t *testing.T, fake *discordtest.Server, failingRequest string) *failingDiscord {
	t.Helper()
	fakeURL, err := url.Parse(fake.URL())
	if err != nil {
		t.Fatal(err)
	}
	failing := &failingDiscord{failingRequest: failingRequest, next: httputil.NewSingleHostReverseProxy(fakeURL)}
	server := httptest.NewServer(failing)
	t.Cleanup(server.Close)
	failing.url = server.URL
	return failing
}

// newCompleteSetup returns a service in which every item of the checklist but the gateway is asked for and
// works, and the Discord it asks.
func newCompleteSetup(t *testing.T, failingRequest string) (*Service, *failingDiscord) {
	t.Helper()
	// 1. The fake with an application and a server that lack nothing
	fake := newTestFake(t)
	application := fake.Application()
	application.Flags = ApplicationFlagGatewayGuildMembersLimited
	application.RedirectURIs = []string{"https://lan.example.org/account/discord/callback"}
	fake.SetApplication(application)
	fake.AddGuild(discordtest.Guild{
		ID: testGuildID, Name: "LAN", OwnerID: testOwnerID,
		Roles: []discordtest.Role{
			{ID: testGuildID, Name: "@everyone", Permissions: uint64(PermissionViewChannel)},
			{ID: testMentionedRoleID, Name: "Orga", Position: 1, IsMentionable: true},
			{ID: testRoleID, Name: "Bot", Position: 3, Permissions: uint64(RequiredPermissions)},
		},
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{testRoleID}},
		},
		Channels: []discordtest.Channel{{ID: testChannelID, Name: "announcements", Type: ChannelTypeGuildText}},
	})

	// 2. In front of it what fails and counts
	failing := newFailingDiscord(t, fake, failingRequest)

	// 3. The service with everything chosen
	service := newTestService(t, failing.url, newTestBox(t))
	service.publicURL = func() string { return "https://lan.example.org" }
	service.settings = Settings{BotToken: discordtest.DefaultBotToken, ApplicationID: discordtest.DefaultApplicationID,
		ClientSecret: discordtest.DefaultClientSecret, GuildID: testGuildID,
		AnnouncementChannelID: testChannelID, TicketChannelID: testChannelID, NewsChannelID: testChannelID,
		TicketMentionRoleID: testMentionedRoleID, NewsMentionRoleID: testMentionedRoleID,
		IsServerCardEnabled: true, InviteChannelID: testChannelID}
	return service, failing
}

// loggedChecks returns the items the log names as not completed, in order.
func loggedChecks(t *testing.T, log string) []string {
	t.Helper()
	var keys []string
	for line := range strings.Lines(log) {
		var entry struct{ Msg, Check string }
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry.Msg != "discord check could not be completed" {
			t.Fatalf("unexpected log line %q (%v)", line, err)
		}
		keys = append(keys, entry.Check)
	}
	return keys
}

// TestRunChecksStates checks every item in every state another item can put it in: which precondition
// makes it skipped or unknown, which requests are sent, in which order, and what the log names.
func TestRunChecksStates(t *testing.T) {
	cases := []struct {
		name           string
		failingRequest string
		change         func(settings *Settings)
		hasNoAddress   bool   // Respawn's own address is not set
		want           string // "key=state" of all items
		wantRequests   []string
		wantLogged     []string
	}{
		{name: "everything works",
			want: "bot_token=ok intent=ok guild=ok permissions=ok role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=ok ticket_channel=ok news_channel=ok invite_channel=ok ticket_mention=ok news_mention=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels}},
		{name: "bot not readable", failingRequest: requestBotUser,
			want: "bot_token=unknown intent=unknown guild=unknown permissions=unknown role_hierarchy=skipped client_secret=ok redirect_uri=unknown " +
				"channel=unknown ticket_channel=unknown news_channel=unknown invite_channel=unknown ticket_mention=unknown news_mention=unknown gateway=skipped",
			wantRequests: []string{requestBotUser, requestToken}, wantLogged: []string{CheckBotToken}},
		{name: "bot not readable, no server chosen", failingRequest: requestBotUser, change: func(settings *Settings) { settings.GuildID = "" },
			want: "bot_token=unknown intent=unknown guild=skipped permissions=skipped role_hierarchy=skipped client_secret=ok redirect_uri=unknown " +
				"channel=skipped ticket_channel=skipped news_channel=skipped invite_channel=skipped ticket_mention=skipped news_mention=skipped gateway=skipped",
			wantRequests: []string{requestBotUser, requestToken}, wantLogged: []string{CheckBotToken}},
		{name: "token rejected", change: func(settings *Settings) { settings.BotToken = "revoked-token" },
			want: "bot_token=failed intent=skipped guild=skipped permissions=skipped role_hierarchy=skipped client_secret=ok redirect_uri=skipped " +
				"channel=skipped ticket_channel=skipped news_channel=skipped invite_channel=skipped ticket_mention=skipped news_mention=skipped gateway=skipped",
			wantRequests: []string{requestBotUser, requestToken}},
		{name: "no token", change: func(settings *Settings) { settings.BotToken = "" },
			want: "bot_token=skipped intent=skipped guild=skipped permissions=skipped role_hierarchy=skipped client_secret=ok redirect_uri=skipped " +
				"channel=skipped ticket_channel=skipped news_channel=skipped invite_channel=skipped ticket_mention=skipped news_mention=skipped gateway=skipped",
			wantRequests: []string{requestToken}},
		{name: "application not readable", failingRequest: requestApplication,
			want: "bot_token=ok intent=unknown guild=ok permissions=ok role_hierarchy=skipped client_secret=ok redirect_uri=unknown " +
				"channel=ok ticket_channel=ok news_channel=ok invite_channel=ok ticket_mention=ok news_mention=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels},
			wantLogged:   []string{CheckIntent}},
		{name: "application not readable, no address of Respawn", failingRequest: requestApplication, hasNoAddress: true,
			change: func(settings *Settings) { settings.AnnouncementChannelID = "" },
			want: "bot_token=ok intent=unknown guild=ok permissions=ok role_hierarchy=skipped client_secret=ok redirect_uri=skipped " +
				"ticket_channel=ok news_channel=ok invite_channel=ok ticket_mention=ok news_mention=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels},
			wantLogged:   []string{CheckIntent}},
		{name: "no server chosen", change: func(settings *Settings) { settings.GuildID = "" },
			want: "bot_token=ok intent=ok guild=skipped permissions=skipped role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=skipped ticket_channel=skipped news_channel=skipped invite_channel=skipped ticket_mention=skipped news_mention=skipped gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestToken}},
		{name: "server not readable", failingRequest: requestGuild,
			want: "bot_token=ok intent=ok guild=unknown permissions=unknown role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=unknown ticket_channel=unknown news_channel=unknown invite_channel=unknown ticket_mention=unknown news_mention=unknown gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestToken}, wantLogged: []string{CheckGuild}},
		{name: "bot's member data not readable", failingRequest: requestBotMember,
			want: "bot_token=ok intent=ok guild=ok permissions=unknown role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=unknown ticket_channel=unknown news_channel=unknown invite_channel=unknown ticket_mention=unknown news_mention=unknown gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken}, wantLogged: []string{CheckPermissions}},
		{name: "client secret not checkable", failingRequest: requestToken,
			want: "bot_token=ok intent=ok guild=ok permissions=ok role_hierarchy=skipped client_secret=unknown redirect_uri=ok " +
				"channel=ok ticket_channel=ok news_channel=ok invite_channel=ok ticket_mention=ok news_mention=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels},
			wantLogged:   []string{CheckClientSecret}},
		{name: "channels not readable", failingRequest: requestChannels,
			want: "bot_token=ok intent=ok guild=ok permissions=ok role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=unknown ticket_channel=unknown news_channel=unknown invite_channel=unknown ticket_mention=ok news_mention=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels},
			wantLogged:   []string{CheckChannel, CheckTicketChannel, CheckNewsChannel, CheckInviteChannel}},
		{name: "nothing chosen but the server", change: func(settings *Settings) {
			*settings = Settings{BotToken: settings.BotToken, GuildID: settings.GuildID, IsServerCardEnabled: true}
		},
			want:         "bot_token=ok intent=ok guild=ok permissions=ok role_hierarchy=skipped client_secret=skipped redirect_uri=ok gateway=skipped",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember}},
		{name: "secret without application", change: func(settings *Settings) {
			*settings = Settings{ClientSecret: settings.ClientSecret, NewsChannelID: testChannelID, TicketMentionRoleID: testMentionedRoleID, IsEnabled: true}
		},
			want: "bot_token=skipped intent=skipped guild=skipped permissions=skipped role_hierarchy=skipped client_secret=skipped redirect_uri=skipped " +
				"news_channel=skipped ticket_mention=skipped gateway=skipped"},
		{name: "switched on, no session yet", change: func(settings *Settings) {
			settings.TicketChannelID, settings.TicketMentionRoleID, settings.InviteChannelID, settings.IsEnabled = "499999999999999999", testRoleID, "", true
		},
			want: "bot_token=ok intent=ok guild=ok permissions=ok role_hierarchy=skipped client_secret=ok redirect_uri=ok " +
				"channel=ok ticket_channel=failed news_channel=ok ticket_mention=warning news_mention=ok gateway=unknown",
			wantRequests: []string{requestBotUser, requestApplication, requestGuild, requestBotMember, requestToken, requestChannels}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service, discord := newCompleteSetup(t, testCase.failingRequest)
			var log bytes.Buffer
			service.log = slog.New(slog.NewJSONHandler(&log, nil))
			if testCase.change != nil {
				testCase.change(&service.settings)
			}
			if testCase.hasNoAddress {
				service.publicURL = nil
			}

			if got := strings.Join(checkStates(service.RunChecks(context.Background())), " "); got != testCase.want {
				t.Errorf("checks\n got %s\nwant %s", got, testCase.want)
			}
			if !slices.Equal(discord.requests, testCase.wantRequests) {
				t.Errorf("requests\n got %v\nwant %v", discord.requests, testCase.wantRequests)
			}
			if got := loggedChecks(t, log.String()); !slices.Equal(got, testCase.wantLogged) {
				t.Errorf("logged checks = %v, want %v", got, testCase.wantLogged)
			}
		})
	}
}
