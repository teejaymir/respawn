// Package keycloak connects Respawn to a Keycloak server (optional). Users never notice
// it: the normal login form stays, Respawn checks e-mail and password in the background
// against Keycloak's token endpoint (Direct Access Grant, grant_type=password) and manages
// the accounts through Keycloak's Admin REST API with a service account.
//
// The settings are maintained under Admin → Keycloak (admin.go); the client secret
// is stored encrypted in the database (internal/secrets, key APP_SECRET_KEY) and only
// lives in memory in plain text. Service is the entry point for the rest of the app –
// auth, account and admin call its Client; the Client itself (client*.go) talks to Keycloak.
// Accounts are never deleted in Keycloak: Respawn creates them, sets passwords, changes
// e-mail addresses and (through internal/keycloaksync) disables them; it only deletes the
// groups it created itself.
//
// Terminology: "issuer URL" is the public realm URL (https://id.example.org/realms/respawn),
// "internal URL" the optional backchannel URL of the same realm reachable from the
// container network, "subject" is Keycloak's user ID (the sub claim).
package keycloak

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// PermManage allows setting up and testing the connection to Keycloak (Admin → Keycloak).
// No role gets it by migration – administrators have every permission anyway.
var PermManage = auth.Define("keycloak.manage", messages.Text("keycloak.permission_group"),
	messages.Text("keycloak.permission_manage_label"), messages.Text("keycloak.permission_manage_description"))

// ---------- Errors ----------

// Errors that the callers translate into messages for the user.
var (
	// ErrNotConfigured: the connection is disabled or incomplete.
	ErrNotConfigured = errors.New("keycloak: not configured")
	// ErrUnavailable: Keycloak is not reachable, answered unexpectedly or is misconfigured.
	// The cause is wrapped (%w) so the log shows it.
	ErrUnavailable = errors.New("keycloak: unavailable")
	// ErrRequestRefused: Keycloak or a proxy in front of it refused a login because of what was typed (a password
	// too long for it, say). It is an ErrUnavailable, because nobody knows whether the password is right.
	ErrRequestRefused = fmt.Errorf("%w: login request refused", ErrUnavailable)
	// ErrAccountRefused: Keycloak works but does not take the values of an account (400 that names a field), for example a
	// name with a bracket, then as a *NameRefusedError. Nothing was changed. It is an ErrUnavailable, because most callers
	// cannot do anything else about it.
	ErrAccountRefused = fmt.Errorf("%w: account change refused", ErrUnavailable)
	// ErrInvalidCredentials: wrong e-mail or password.
	ErrInvalidCredentials = errors.New("keycloak: invalid credentials")
	// ErrAccountDisabled: the account is disabled in Keycloak.
	ErrAccountDisabled = errors.New("keycloak: account disabled")
	// ErrAccountNotReady: Keycloak says "Account is not fully set up" (required actions pending).
	ErrAccountNotReady = errors.New("keycloak: account not fully set up")
	// ErrEmailTaken: Keycloak already has a user with this e-mail address.
	ErrEmailTaken = errors.New("keycloak: e-mail address is taken")
	// ErrForbidden: the service account lacks view-users/manage-users.
	ErrForbidden = errors.New("keycloak: service account lacks permissions")
	// ErrNotFound: Keycloak itself does not know the group or user (Client.confirmNotFound); a 404 of a proxy in front
	// of it is ErrUnavailable.
	ErrNotFound = errors.New("keycloak: not found")
	// ErrGroupNameTaken: a group with this name already exists on the same level.
	ErrGroupNameTaken = errors.New("keycloak: group name is taken")
	// ErrSecretUnreadable: the stored client secret cannot be decrypted (APP_SECRET_KEY changed).
	ErrSecretUnreadable = errors.New("keycloak: stored client secret cannot be decrypted")
)

// PasswordPolicyError carries Keycloak's own message when a password is refused
// (HTTP 400 when creating a user or resetting a password).
type PasswordPolicyError struct {
	Message string
}

// Error returns Keycloak's message.
func (err *PasswordPolicyError) Error() string {
	return err.Message
}

// ---------- Settings ----------

// Maximum lengths of the settings in characters.
const (
	maxURLLength             = 500
	maxClientIDLength        = 255
	maxClientSecretLength    = 1024
	maxGroupParentNameLength = 100
)

// Settings is the connection as the app uses it. ClientSecret is the decrypted value
// and lives only in memory – never in templates, never in logs.
type Settings struct {
	IsEnabled           bool
	IssuerURL           string
	InternalURL         string
	ClientID            string
	ClientSecret        string
	AllowsNewUsers      bool // unknown Keycloak users may log in and get an account
	KeepsLocalPasswords bool // keep a local bcrypt copy (for leaving Keycloak later)
	// IsAccountSyncEnabled: Respawn controls groups, account status and names in Keycloak.
	IsAccountSyncEnabled bool
	// GroupParentName is the name of the top-level group that holds one subgroup per role.
	GroupParentName string
	// GroupParentID is the Keycloak ID of that group once created; empty = not yet.
	// Only the sync writes it (Service.SetGroupParentID), never the settings form.
	GroupParentID string
}

// HasClientSecret reports whether a client secret is set.
func (settings Settings) HasClientSecret() bool {
	return settings.ClientSecret != ""
}

// IsUsable reports whether the connection is enabled and complete.
func (settings Settings) IsUsable() bool {
	return settings.IsEnabled && settings.IssuerURL != "" && settings.ClientID != "" && settings.HasClientSecret()
}

// SettingsInput is the form of the settings. An empty ClientSecret keeps the stored one.
type SettingsInput struct {
	IsEnabled           bool
	IssuerURL           string
	InternalURL         string
	ClientID            string
	ClientSecret        string
	AllowsNewUsers      bool
	KeepsLocalPasswords bool
	// IsAccountSyncEnabled and GroupParentName: see Settings.
	IsAccountSyncEnabled bool
	GroupParentName      string
}

// Normalize trims spaces and removes trailing slashes from the URLs (the discovery
// address and the issuer comparison need the exact form without them). The secret is
// not trimmed: spaces could belong to it.
func (input *SettingsInput) Normalize() {
	input.IssuerURL = strings.TrimRight(strings.TrimSpace(input.IssuerURL), "/")
	input.InternalURL = strings.TrimRight(strings.TrimSpace(input.InternalURL), "/")
	input.ClientID = strings.TrimSpace(input.ClientID)
	input.GroupParentName = strings.TrimSpace(input.GroupParentName)
}

// Validate checks the (normalized) input and returns messages per form field
// (issuer_url, internal_url, client_id, client_secret, group_parent_name); empty means valid.
// hasStoredSecret tells whether a secret is already stored, so that enabling
// the connection without entering one again is fine.
func (input SettingsInput) Validate(hasStoredSecret bool) map[string]string {
	fieldErrors := map[string]string{}

	switch {
	case input.IssuerURL == "":
		if input.IsEnabled {
			fieldErrors["issuer_url"] = messages.Text("keycloak.issuer_url_required")
		}
	default:
		if message := validateURL(input.IssuerURL); message != "" {
			fieldErrors["issuer_url"] = message
		}
	}
	if input.InternalURL != "" {
		if message := validateURL(input.InternalURL); message != "" {
			fieldErrors["internal_url"] = message
		}
	}

	switch {
	case input.ClientID == "":
		if input.IsEnabled {
			fieldErrors["client_id"] = messages.Text("keycloak.client_id_required")
		}
	case utf8.RuneCountInString(input.ClientID) > maxClientIDLength:
		fieldErrors["client_id"] = messages.TextWith("keycloak.too_long", maxClientIDLength)
	case !textcheck.IsLine(input.ClientID):
		fieldErrors["client_id"] = messages.Text("common.invalid_characters")
	}

	switch {
	case utf8.RuneCountInString(input.ClientSecret) > maxClientSecretLength:
		fieldErrors["client_secret"] = messages.TextWith("keycloak.too_long", maxClientSecretLength)
	case !textcheck.IsLine(input.ClientSecret):
		fieldErrors["client_secret"] = messages.Text("common.invalid_characters")
	case input.IsEnabled && input.ClientSecret == "" && !hasStoredSecret:
		fieldErrors["client_secret"] = messages.Text("keycloak.client_secret_required")
	}

	// The group name becomes part of Keycloak group paths, where "/" separates levels
	switch {
	case input.GroupParentName == "":
		if input.IsAccountSyncEnabled {
			fieldErrors["group_parent_name"] = messages.Text("keycloak.group_parent_name_required")
		}
	case utf8.RuneCountInString(input.GroupParentName) > maxGroupParentNameLength:
		fieldErrors["group_parent_name"] = messages.TextWith("keycloak.too_long", maxGroupParentNameLength)
	case !textcheck.IsLine(input.GroupParentName):
		fieldErrors["group_parent_name"] = messages.Text("common.invalid_characters")
	case strings.Contains(input.GroupParentName, "/"):
		fieldErrors["group_parent_name"] = messages.Text("keycloak.group_parent_name_invalid")
	}
	return fieldErrors
}

// validateURL checks a realm URL: absolute http or https URL with host, without query
// and fragment, at most maxURLLength characters and none of them invisible. It returns a message or "".
func validateURL(rawURL string) string {
	if utf8.RuneCountInString(rawURL) > maxURLLength {
		return messages.TextWith("keycloak.too_long", maxURLLength)
	}
	if !textcheck.IsLine(rawURL) {
		return messages.Text("common.invalid_characters")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.User != nil {
		return messages.Text("keycloak.url_invalid")
	}
	return ""
}
