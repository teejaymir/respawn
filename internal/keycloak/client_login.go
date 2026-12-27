// Logging in through Keycloak: checks e-mail and password at the token endpoint (Direct Access Grant).

package keycloak

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Authenticate checks e-mail and password against Keycloak and returns the verified
// identity from the ID token. Errors: ErrInvalidCredentials, ErrAccountDisabled,
// ErrAccountNotReady, otherwise ErrUnavailable, also as ErrRequestRefused (never an unverified identity).
func (c *Client) Authenticate(ctx context.Context, email, password string) (Identity, error) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, c.httpClient), requestTimeout)
	defer cancel()

	// 1. Direct grant at the token endpoint
	token, err := c.oauthConfig.PasswordCredentialsToken(ctx, email, password)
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
	}
	if err := idToken.Claims(&claims); err != nil || claims.Subject == "" {
		return Identity{}, fmt.Errorf("%w: reading id_token claims", ErrUnavailable)
	}
	return Identity{Subject: claims.Subject, Email: claims.Email, IsEmailVerified: claims.IsEmailVerified,
		PreferredUsername: claims.PreferredUsername, GivenName: claims.GivenName, FamilyName: claims.FamilyName}, nil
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
