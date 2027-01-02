// Logging in through Keycloak: checks e-mail, password and one-time code at the token endpoint (Direct Access Grant).

package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// codeMethod is what the amr of an ID token says for a one-time code. The operator enters it in Keycloak as the reference value of the step
// that asks for the code (docs/betrieb/keycloak.md).
const codeMethod = "otp"

// Authenticate checks e-mail and password against Keycloak and returns the verified
// identity from the ID token. code is the one-time code the user has typed, "" = none. Keycloak takes each code only once, and
// ignores it if none is set up there. A wrong or missing one is ErrInvalidCredentials like a wrong password and counts there as a failed login.
// It asks exactly once. Errors: ErrInvalidCredentials, ErrAccountDisabled,
// ErrAccountNotReady, otherwise ErrUnavailable, also as ErrRequestRefused (never an unverified identity).
func (c *Client) Authenticate(ctx context.Context, email, password, code string) (Identity, error) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, c.httpClient), requestTimeout)
	defer cancel()

	// 1. Direct grant at the token endpoint. oauth2.Config cannot send the field for the code
	login := c.tokenConfig()
	login.Scopes = []string{oidc.ScopeOpenID, "email", "profile"}
	login.EndpointParams = url.Values{"grant_type": {"password"}, "username": {email}, "password": {password}}
	if code != "" {
		login.EndpointParams.Set("totp", code)
	}
	token, err := login.Token(ctx)
	if err != nil {
		return Identity{}, c.mapTokenError(err)
	}

	// 2. The ID token must be present and verified (signature, issuer, audience, expiry)
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return Identity{}, fmt.Errorf("%w: token response without id_token", ErrUnavailable)
	}
	idToken, err := c.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: verifying id_token: %w", ErrUnavailable, err)
	}
	var claims struct {
		Subject           string `json:"sub"`
		Email             string `json:"email"`
		IsEmailVerified   bool   `json:"email_verified"`
		PreferredUsername string `json:"preferred_username"`
		GivenName         string `json:"given_name"`
		FamilyName        string `json:"family_name"`
		// Read on its own: an unexpected form must not fail the login
		Methods json.RawMessage `json:"amr"`
	}
	if err := idToken.Claims(&claims); err != nil || claims.Subject == "" {
		return Identity{}, fmt.Errorf("%w: reading id_token claims", ErrUnavailable)
	}
	// Without a code sent there was none to check, whatever amr says: the reference values may stand at the wrong steps of the flow.
	// With one sent the caller finds that out by asking for the login methods
	return Identity{Subject: claims.Subject, Email: claims.Email, IsEmailVerified: claims.IsEmailVerified,
		PreferredUsername: claims.PreferredUsername, GivenName: claims.GivenName, FamilyName: claims.FamilyName,
		HasProvenCode: code != "" && hasCodeMethod(claims.Methods)}, nil
}

// hasCodeMethod reports whether the claim amr says that a one-time code was checked. Keycloak sends a list, and only with a mapper
// at the client. Some systems send a single text. Every other form proves nothing.
func hasCodeMethod(claim json.RawMessage) bool {
	var methods []string
	if json.Unmarshal(claim, &methods) == nil {
		return slices.Contains(methods, codeMethod)
	}
	var method string
	return json.Unmarshal(claim, &method) == nil && method == codeMethod
}

// mapTokenError translates an error of the token endpoint: invalid_grant is the user's
// fault (or a disabled/incomplete account), input that Keycloak cannot take is ErrRequestRefused, invalid
// client settings and everything else are ErrUnavailable. The log gets only a warning without the credentials.
func (c *Client) mapTokenError(err error) error {
	var retrieveError *oauth2.RetrieveError
	if !errors.As(err, &retrieveError) {
		return fmt.Errorf("%w: token request: %w", ErrUnavailable, unwrapURLError(err))
	}
	switch retrieveError.ErrorCode {
	case "invalid_grant":
		description := strings.ToLower(retrieveError.ErrorDescription)
		switch {
		case strings.Contains(description, "disabled"):
			return ErrAccountDisabled
		case strings.Contains(description, "not fully set up"):
			return ErrAccountNotReady
		}
		return ErrInvalidCredentials
	case "unauthorized_client", "invalid_client":
		c.log.Warn("keycloak rejects the client settings (client id, secret or direct access grants)",
			"error_code", retrieveError.ErrorCode, "description", retrieveError.ErrorDescription)
	}
	reason := ErrUnavailable
	if isInputRefusal(retrieveError.Response.StatusCode, retrieveError.ErrorCode) {
		reason = ErrRequestRefused
	}
	return fmt.Errorf("%w: token endpoint answered %d %s", reason,
		retrieveError.Response.StatusCode, retrieveError.ErrorCode)
}

// isInputRefusal reports whether the token endpoint refused a login because of what was typed. Any other refusal
// (401, 403, 404, 429, another OAuth error) is about the settings or the server and hits everybody.
func isInputRefusal(statusCode int, errorCode string) bool {
	return statusCode == http.StatusRequestEntityTooLarge ||
		statusCode == http.StatusBadRequest && (errorCode == "" || errorCode == "invalid_request")
}
