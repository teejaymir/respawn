package discord

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
)

// testLinkSettings are complete settings pointing at the redirect address the fake knows.
func testLinkSettings() Settings {
	return Settings{ApplicationID: discordtest.DefaultApplicationID, ClientSecret: discordtest.DefaultClientSecret,
		PublicURL: "https://lan.example.org"}
}

// TestAuthorizeURL checks the address the browser is sent to.
func TestAuthorizeURL(t *testing.T) {
	authorizeAddress, err := url.Parse(testLinkSettings().AuthorizeURL("the-state"))
	if err != nil {
		t.Fatal(err)
	}
	query := authorizeAddress.Query()
	if authorizeAddress.Scheme+"://"+authorizeAddress.Host+authorizeAddress.Path != authorizeURL ||
		query.Get("response_type") != "code" || query.Get("client_id") != discordtest.DefaultApplicationID ||
		query.Get("redirect_uri") != "https://lan.example.org/account/discord/callback" ||
		query.Get("scope") != "identify guilds.join" || query.Get("state") != "the-state" {
		t.Errorf("authorize URL = %s", authorizeAddress)
	}
	if strings.Contains(authorizeAddress.String(), discordtest.DefaultClientSecret) {
		t.Error("authorize URL contains the client secret")
	}
}

// TestClientLinking runs the linking calls against the fake: code exchange, the member
// behind the token, joining the server (new, again, banned) and rejected codes.
func TestClientLinking(t *testing.T) {
	fake := newTestFake(t)
	application := fake.Application()
	application.RedirectURIs = []string{testLinkSettings().RedirectURL()}
	fake.SetApplication(application)
	client := newFakeClient(fake, discordtest.DefaultBotToken)
	ctx := context.Background()
	const memberID = "600000000000000099"

	// 1. Code → token → user
	code := fake.AuthorizeUser(discordtest.OAuthUser{ID: memberID, Username: "bert", GlobalName: "Bert"})
	accessToken, err := client.ExchangeCode(ctx, testLinkSettings(), code)
	if err != nil {
		t.Fatalf("ExchangeCode: %v", err)
	}
	user, err := client.CurrentUserWithAccessToken(ctx, accessToken)
	if err != nil || user.ID != memberID || user.Username != "bert" || user.GlobalName != "Bert" {
		t.Fatalf("CurrentUserWithAccessToken = %+v, %v", user, err)
	}

	// 2. The same code again, an unknown code and a wrong redirect address are rejected
	if _, err := client.ExchangeCode(ctx, testLinkSettings(), code); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("code used twice: %v", err)
	}
	otherSettings := testLinkSettings()
	otherSettings.PublicURL = "https://other.example.org"
	if _, err := client.ExchangeCode(ctx, otherSettings, fake.AuthorizeUser(discordtest.OAuthUser{ID: memberID})); !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("wrong redirect address: %v", err)
	}
	wrongSecret := testLinkSettings()
	wrongSecret.ClientSecret = "wrong"
	if _, err := client.ExchangeCode(ctx, wrongSecret, fake.AuthorizeUser(discordtest.OAuthUser{ID: memberID})); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong client secret: %v", err)
	}
	if _, err := client.CurrentUserWithAccessToken(ctx, "unknown-token"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("unknown access token: %v", err)
	}

	// 3. Joining: new (201), again (204), banned (403)
	if wasAdded, err := client.AddGuildMember(ctx, testGuildID, memberID, accessToken); err != nil || !wasAdded {
		t.Errorf("AddGuildMember = %v, %v", wasAdded, err)
	}
	if _, isMember := fake.GuildMember(testGuildID, memberID); !isMember {
		t.Error("member not on the guild")
	}
	if wasAdded, err := client.AddGuildMember(ctx, testGuildID, memberID, accessToken); err != nil || wasAdded {
		t.Errorf("AddGuildMember again = %v, %v", wasAdded, err)
	}
	const bannedID = "600000000000000098"
	fake.BanUser(testGuildID, bannedID)
	bannedToken, err := client.ExchangeCode(ctx, testLinkSettings(), fake.AuthorizeUser(discordtest.OAuthUser{ID: bannedID, Username: "banned"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.AddGuildMember(ctx, testGuildID, bannedID, bannedToken)
	var apiError *APIError
	if !errors.Is(err, ErrForbidden) || !errors.As(err, &apiError) || apiError.Code != 40007 {
		t.Errorf("banned member: %v", err)
	}
	// Another member's token does not work
	if _, err := client.AddGuildMember(ctx, testGuildID, bannedID, accessToken); !errors.Is(err, ErrForbidden) {
		t.Errorf("foreign token: %v", err)
	}
}
