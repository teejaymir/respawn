// The REST calls about the bot itself: its user, its application with the privileged intents and the OAuth2
// redirects, the check of the client secret, and the address of the gateway.

package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// User is a Discord user as Respawn reads it.
type User struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"` // display name; may be empty
	IsBot      bool   `json:"bot"`
}

// CurrentUser returns the bot's own user (GET /users/@me) – the check that a token works.
func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	var user User
	if err := c.call(ctx, http.MethodGet, "/users/@me", nil, &user); err != nil {
		return User{}, err
	}
	if !IsSnowflake(user.ID) {
		return User{}, fmt.Errorf("%w: /users/@me without a valid id", ErrUnavailable)
	}
	return user, nil
}

// Application is the part of the bot's application that Respawn reads.
type Application struct {
	ID    string
	Name  string
	Flags uint64 // public flags; see HasGuildMembersIntent
	// RedirectURIs are the OAuth2 redirects entered in the developer portal. HasRedirectURIs
	// tells whether Discord sent the field at all – without it the setup cannot check them.
	RedirectURIs    []string
	HasRedirectURIs bool
}

// CurrentApplication returns the application of the bot token (GET /applications/@me).
func (c *Client) CurrentApplication(ctx context.Context) (Application, error) {
	var answer struct {
		ID           string    `json:"id"`
		Name         string    `json:"name"`
		Flags        uint64    `json:"flags"`
		RedirectURIs *[]string `json:"redirect_uris"`
	}
	if err := c.call(ctx, http.MethodGet, "/applications/@me", nil, &answer); err != nil {
		return Application{}, err
	}
	if !IsSnowflake(answer.ID) {
		return Application{}, fmt.Errorf("%w: /applications/@me without a valid id", ErrUnavailable)
	}
	application := Application{ID: answer.ID, Name: answer.Name, Flags: answer.Flags}
	if answer.RedirectURIs != nil {
		application.RedirectURIs, application.HasRedirectURIs = *answer.RedirectURIs, true
	}
	return application, nil
}

// Application flags of the privileged gateway intents (Discord's documentation). The
// "limited" kinds are what an unverified application (fewer than 100 servers) switches on
// itself; only those can be changed through the API.
const (
	ApplicationFlagGatewayPresenceLimited       uint64 = 1 << 13
	ApplicationFlagGatewayGuildMembers          uint64 = 1 << 14
	ApplicationFlagGatewayGuildMembersLimited   uint64 = 1 << 15
	ApplicationFlagGatewayMessageContentLimited uint64 = 1 << 19
)

// editableApplicationFlags are the flags PATCH /applications/@me accepts.
const editableApplicationFlags = ApplicationFlagGatewayPresenceLimited | ApplicationFlagGatewayGuildMembersLimited |
	ApplicationFlagGatewayMessageContentLimited

// HasGuildMembersIntent reports whether the Server Members Intent is on – either the
// verified kind (set by Discord) or the limited kind (set in the portal or by Respawn).
func HasGuildMembersIntent(flags uint64) bool {
	return flags&(ApplicationFlagGatewayGuildMembers|ApplicationFlagGatewayGuildMembersLimited) != 0
}

// EnableGuildMembersIntent switches the Server Members Intent on (PATCH /applications/@me).
// Discord replaces the editable flags as a whole, so the other limited intents that are on
// stay on; flags outside the editable ones must not be sent at all.
func (c *Client) EnableGuildMembersIntent(ctx context.Context) error {
	application, err := c.CurrentApplication(ctx)
	if err != nil {
		return err
	}
	flags := application.Flags&editableApplicationFlags | ApplicationFlagGatewayGuildMembersLimited
	return c.call(ctx, http.MethodPatch, "/applications/@me", map[string]uint64{"flags": flags}, nil)
}

// VerifyClientSecret checks application ID and client secret with a client-credentials
// request at the token endpoint (the token itself is thrown away). Wrong credentials:
// ErrInvalidToken. The bot token is not involved.
func (c *Client) VerifyClientSecret(ctx context.Context, applicationID, clientSecret string) error {
	form := url.Values{"grant_type": {"client_credentials"}, "scope": {"identify"}}.Encode()
	status, body, err := c.send(ctx, func(ctx context.Context) (*http.Request, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/oauth2/token", strings.NewReader(form))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.SetBasicAuth(applicationID, clientSecret)
		return request, nil
	})
	if err != nil {
		return err
	}
	if status == http.StatusOK {
		return nil
	}
	// OAuth2 errors look like {"error": "invalid_client"}; Discord answers 401 for a wrong
	// secret and 400 for an unknown client ID
	var oauthError struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &oauthError)
	if status == http.StatusUnauthorized || oauthError.Error == "invalid_client" {
		return &APIError{Status: status, Message: oauthError.Error, kind: ErrInvalidToken}
	}
	return newAPIError(status, body)
}

// ---------- Gateway ----------

// SessionStartLimitError: Discord allows only so many new gateway sessions per day, and none
// are left. The gateway waits ResetAfter instead of asking again and again (it reads the wait
// through RetryAfter). It wraps ErrRateLimited.
type SessionStartLimitError struct {
	ResetAfter time.Duration
}

// Error names the wait.
func (err *SessionStartLimitError) Error() string {
	return fmt.Sprintf("discord: gateway session start limit reached, resets in %s", err.ResetAfter)
}

// Unwrap returns ErrRateLimited.
func (err *SessionStartLimitError) Unwrap() error {
	return ErrRateLimited
}

// RetryAfter is the wait until new sessions are allowed again (used by internal/discord/gateway).
func (err *SessionStartLimitError) RetryAfter() time.Duration {
	return err.ResetAfter
}

// GatewayURL returns the address of the gateway for the bot (GET /gateway/bot): a ws:// or
// wss:// URL without query. No new sessions left today: *SessionStartLimitError; an address
// that is no websocket URL: ErrUnavailable.
func (c *Client) GatewayURL(ctx context.Context) (string, error) {
	var answer struct {
		URL               string `json:"url"`
		SessionStartLimit *struct {
			Remaining  int   `json:"remaining"`
			ResetAfter int64 `json:"reset_after"` // milliseconds
		} `json:"session_start_limit"`
	}
	if err := c.call(ctx, http.MethodGet, "/gateway/bot", nil, &answer); err != nil {
		return "", err
	}
	if limit := answer.SessionStartLimit; limit != nil && limit.Remaining <= 0 {
		return "", &SessionStartLimitError{ResetAfter: time.Duration(max(limit.ResetAfter, 0)) * time.Millisecond}
	}
	parsed, err := url.Parse(answer.URL)
	if err != nil || (parsed.Scheme != "wss" && parsed.Scheme != "ws") || parsed.Host == "" {
		return "", fmt.Errorf("%w: /gateway/bot without a websocket url", ErrUnavailable)
	}
	return answer.URL, nil
}
