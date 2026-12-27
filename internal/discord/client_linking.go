// The calls for linking a member's Discord account (OAuth2): the address the browser is sent to, code → access
// token → Discord user, and joining the server with that token.

package discord

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"golang.org/x/oauth2"
)

// authorizeURL is where "Mit Discord verknüpfen" sends the member's browser. Always the
// real Discord: the browser opens it, so the configurable base URL (fake Discord in tests)
// does not apply – only the token exchange and the API calls go to the base URL.
const authorizeURL = "https://discord.com/oauth2/authorize"

// linkScopes are the OAuth2 scopes for linking: identify (who is it) and guilds.join (the
// bot may add the member to the server with the member's access token).
var linkScopes = []string{"identify", "guilds.join"}

// oauthConfig builds the OAuth2 configuration for linking a member's account. tokenURL is
// the token endpoint (empty when only the authorize URL is needed). The client ID is the
// application ID; the redirect address comes from the stored Respawn address, never from
// the request.
func (settings Settings) oauthConfig(tokenURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     settings.ApplicationID,
		ClientSecret: settings.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: authorizeURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInHeader},
		RedirectURL:  settings.RedirectURL(),
		Scopes:       linkScopes,
	}
}

// AuthorizeURL is the address on Discord where the member confirms the link; Discord
// sends the browser back to RedirectURL with a code and the given state.
func (settings Settings) AuthorizeURL(state string) string {
	return settings.oauthConfig("").AuthCodeURL(state)
}

// ExchangeCode trades the authorization code from the callback for the member's access
// token (POST /oauth2/token with client ID and secret). The token is only returned to the
// caller, never stored or logged. A code Discord does not accept (expired, used twice,
// wrong redirect address): ErrInvalidGrant; wrong client secret: ErrInvalidToken;
// anything else: ErrUnavailable.
func (c *Client) ExchangeCode(ctx context.Context, settings Settings, code string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	// The oauth2 package takes its HTTP client from the context
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.httpClient)
	token, err := settings.oauthConfig(c.apiBaseURL+"/oauth2/token").Exchange(ctx, code)
	if err != nil {
		var retrieveError *oauth2.RetrieveError
		if !errors.As(err, &retrieveError) {
			return "", fmt.Errorf("%w: token request: %w", ErrUnavailable, unwrapURLError(err))
		}
		apiError := &APIError{Status: retrieveError.Response.StatusCode, Message: retrieveError.ErrorCode, kind: ErrUnavailable}
		switch retrieveError.ErrorCode {
		case "invalid_grant":
			apiError.kind = ErrInvalidGrant
		case "invalid_client", "unauthorized_client":
			apiError.kind = ErrInvalidToken
		}
		return "", apiError
	}
	if token.AccessToken == "" {
		return "", fmt.Errorf("%w: token answer without access token", ErrUnavailable)
	}
	return token.AccessToken, nil
}

// CurrentUserWithAccessToken returns the member who owns an OAuth2 access token
// (GET /users/@me with "Authorization: Bearer …").
func (c *Client) CurrentUserWithAccessToken(ctx context.Context, accessToken string) (User, error) {
	var user User
	if _, err := c.callWithAuthorization(ctx, "Bearer "+accessToken, http.MethodGet, "/users/@me", nil, &user); err != nil {
		return User{}, err
	}
	if !IsSnowflake(user.ID) {
		return User{}, fmt.Errorf("%w: /users/@me without a valid id", ErrUnavailable)
	}
	return user, nil
}

// AddGuildMember puts a member on the server with the member's access token (scope
// guilds.join; PUT /guilds/{guild}/members/{user}, sent with the bot token – the bot needs
// the permission to create invites). wasAdded is true when Discord added the member (201)
// and false when the member was already there (204). A banned member: ErrForbidden.
func (c *Client) AddGuildMember(ctx context.Context, guildID, discordUserID, accessToken string) (bool, error) {
	status, err := c.callWithAuthorization(ctx, "Bot "+c.botToken, http.MethodPut,
		"/guilds/"+url.PathEscape(guildID)+"/members/"+url.PathEscape(discordUserID),
		map[string]string{"access_token": accessToken}, nil)
	if err != nil {
		return false, err
	}
	return status == http.StatusCreated, nil
}
