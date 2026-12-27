package discord

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/discord/discordtest"
)

// impersonatedActor is an account somebody else has taken over.
var impersonatedActor = auth.NewCurrentUser(auth.User{ID: 1}, &auth.User{ID: 2}, "")

// newLinkingService returns a service with the connection switched on and complete, and what it logs.
func newLinkingService(t *testing.T, fake *discordtest.Server) (*Service, *bytes.Buffer) {
	t.Helper()
	application := fake.Application()
	application.RedirectURIs = []string{testLinkSettings().RedirectURL()}
	fake.SetApplication(application)
	service := newFakeService(t, fake)
	service.settings.IsEnabled = true
	service.settings.ClientSecret = discordtest.DefaultClientSecret
	service.publicURL = func() string { return testLinkSettings().PublicURL }
	var log bytes.Buffer
	service.log = slog.New(slog.NewTextHandler(&log, nil))
	return service, &log
}

// TestStartLinking checks that the state for the cookie belongs to the account and is the one in the address.
func TestStartLinking(t *testing.T) {
	service, _ := newLinkingService(t, newTestFake(t))
	stateCookieValue, authorizeURL, err := service.StartLinking(testActor)
	if err != nil {
		t.Fatal(err)
	}
	userID, state, _ := strings.Cut(stateCookieValue, ".")
	if userID != "1" || state == "" || authorizeURL != service.Current().AuthorizeURL(state) {
		t.Errorf("StartLinking = %q, %q", stateCookieValue, authorizeURL)
	}
}

// TestLinkingRefusedBeforeDiscord checks who may link at all: nobody during an impersonation, whether the
// connection is on or off, and nobody while it is off. Discord is not asked.
func TestLinkingRefusedBeforeDiscord(t *testing.T) {
	cases := []struct {
		name      string
		actor     *auth.CurrentUser
		isEnabled bool
		want      error
	}{
		{"impersonation", impersonatedActor, true, errLinkingLocked},
		{"impersonation, connection off", impersonatedActor, false, errLinkingLocked},
		{"connection off", testActor, false, errLinkingOff},
	}
	for _, testCase := range cases {
		fake := newTestFake(t)
		service, _ := newLinkingService(t, fake)
		service.settings.IsEnabled = testCase.isEnabled
		code := fake.AuthorizeUser(discordtest.OAuthUser{ID: testMemberID, Username: "anna"})

		stateCookieValue, authorizeURL, err := service.StartLinking(testCase.actor)
		if !errors.Is(err, testCase.want) || stateCookieValue+authorizeURL != "" {
			t.Errorf("%s: StartLinking = %q, %q, %v; want %v", testCase.name, stateCookieValue, authorizeURL, err, testCase.want)
		}
		if _, err := service.LinkAccount(context.Background(), testCase.actor, code); !errors.Is(err, testCase.want) {
			t.Errorf("%s: LinkAccount = %v, want %v", testCase.name, err, testCase.want)
		}
		if requests := fake.Requests(); len(requests) != 0 {
			t.Errorf("%s: discord was asked: %+v", testCase.name, requests)
		}
	}
	// Unlinking is locked the same way (the service has no database: going on would panic)
	service, _ := newLinkingService(t, newTestFake(t))
	if err := service.UnlinkOwn(context.Background(), impersonatedActor); !errors.Is(err, errLinkingLocked) {
		t.Errorf("UnlinkOwn during an impersonation = %v, want %v", err, errLinkingLocked)
	}
}

// TestLinkAccountRefusedByDiscord checks what a failed exchange of the code answers and logs – never the code
// or the access token.
func TestLinkAccountRefusedByDiscord(t *testing.T) {
	cases := []struct {
		name           string
		failingRequest string
		changeCode     func(code string) string
		want           error
		wantLog        string
	}{
		{"code not accepted", "", func(string) string { return "expired-code" }, errLinkCode, "discord rejected the authorization code"},
		{"token exchange fails", requestToken, nil, errLinkDiscord, "discord token exchange failed"},
		{"user not readable", requestBotUser, nil, errLinkDiscord, "reading the discord user failed"},
	}
	for _, testCase := range cases {
		fake := newTestFake(t)
		service, log := newLinkingService(t, fake)
		service.baseURL = newFailingDiscord(t, fake, testCase.failingRequest).url
		code := fake.AuthorizeUser(discordtest.OAuthUser{ID: testMemberID, Username: "anna"})
		if testCase.changeCode != nil {
			code = testCase.changeCode(code)
		}

		isGuildMember, err := service.LinkAccount(context.Background(), testActor, code)
		if isGuildMember || !errors.Is(err, testCase.want) {
			t.Errorf("%s: LinkAccount = %v, %v; want %v", testCase.name, isGuildMember, err, testCase.want)
		}
		if !strings.Contains(log.String(), testCase.wantLog) || strings.Contains(log.String(), code) || strings.Contains(log.String(), "fake-access-token") {
			t.Errorf("%s: log = %s", testCase.name, log)
		}
	}
}

// TestLinkChangedHook checks that the receiver hears about links with both IDs.
func TestLinkChangedHook(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	var changes []LinkChange
	service.LinkChanged.Add(func(_ context.Context, change LinkChange) error {
		changes = append(changes, change)
		return nil
	})
	service.NotifyLinked(context.Background(), 7, "", "600000000000000001")
	service.NotifyLinked(context.Background(), 7, "600000000000000001", "600000000000000002")
	if len(changes) != 2 || changes[1] != (LinkChange{UserID: 7, PreviousDiscordUserID: "600000000000000001",
		CurrentDiscordUserID: "600000000000000002"}) {
		t.Errorf("changes = %+v", changes)
	}
}
