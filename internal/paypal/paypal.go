// Package paypal connects Respawn to PayPal (optional). It holds the settings of the
// connection (maintained under Admin → PayPal, admin.go; the client secret is stored
// encrypted with internal/secrets, key APP_SECRET_KEY, and only lives in memory in plain
// text), the Service that keeps them cached for the rest of the app (service.go) and the
// REST client for the Orders API v2, captures and refunds (client*.go, standard library only,
// with an access token cached in memory).
//
// The payments of entry fees (package internal/payments) build on it: they create an order,
// send the payer to PayPal, capture after the return and refund from the admin. This package
// knows nothing about events or registrations and imports none of those packages.
//
// Respawn only talks to PayPal outwards – no webhooks, so the site never has to be reachable
// from the internet (LAN). Tests never talk to the real PayPal: internal/paypal/paypaltest is
// a fake PayPal in the process, and config.PayPalBaseURL points the client at it.
package paypal

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/messages"
)

// PermManage allows setting up the PayPal connection and testing it (Admin → PayPal). No
// role gets it by migration – money goes to the account entered here, so only
// administrators (who have every permission) do.
var PermManage = auth.Define("paypal.manage", messages.Text("paypal.permission_group"),
	messages.Text("paypal.permission_manage_label"), messages.Text("paypal.permission_manage_description"))

// ---------- Errors ----------

// Errors the callers translate into messages for the user. Errors of the client wrap them
// (%w, mostly inside an *APIError), so errors.Is works and the log still shows the cause.
var (
	// ErrNotConfigured: PayPal is switched off or lacks client ID or secret.
	ErrNotConfigured = errors.New("paypal: not configured")
	// ErrSecretUnreadable: the stored client secret cannot be decrypted (APP_SECRET_KEY changed).
	ErrSecretUnreadable = errors.New("paypal: stored client secret cannot be decrypted")
	// ErrAuthentication: PayPal refused client ID or secret (401 of the token endpoint, or a
	// fresh token that is refused as well).
	ErrAuthentication = errors.New("paypal: authentication failed")
	// ErrUnavailable: PayPal cannot be reached or answered with 5xx/429, a timeout or
	// something unreadable, or its token endpoint refused with anything but 401 (newTokenError).
	// Retrying later is safe (requests carry a PayPal-Request-Id).
	ErrUnavailable = errors.New("paypal: unavailable")
	// ErrDeclined: PayPal refused the payment itself (422 INSTRUMENT_DECLINED,
	// PAYER_ACTION_REQUIRED, TRANSACTION_REFUSED …).
	ErrDeclined = errors.New("paypal: payment declined")
	// ErrOrderNotApproved: the payer has not approved the order yet (422 ORDER_NOT_APPROVED).
	ErrOrderNotApproved = errors.New("paypal: order not approved")
	// ErrAlreadyCaptured: the order was captured before (422 ORDER_ALREADY_CAPTURED).
	ErrAlreadyCaptured = errors.New("paypal: order already captured")
	// ErrNotFound: PayPal does not know the order or capture (404 RESOURCE_NOT_FOUND).
	ErrNotFound = errors.New("paypal: resource not found")
	// ErrRejected: any other refused request (4xx); the APIError carries issue and debug ID.
	ErrRejected = errors.New("paypal: request rejected")
	// ErrInvalidID: an order or capture ID does not look like one of PayPal (^[A-Z0-9-]{1,50}$),
	// or a request key is no UUID. Refused before any request is made.
	ErrInvalidID = errors.New("paypal: invalid id")
	// ErrUntrustedLink: the approval link of a new order points somewhere else than PayPal's
	// checkout host. The payer is never redirected there.
	ErrUntrustedLink = errors.New("paypal: approval link points to an unexpected host")
)

// ---------- Settings ----------

// Modes of the connection (form field "mode").
const (
	// ModeSandbox uses PayPal's test system: payments are not real.
	ModeSandbox = "sandbox"
	// ModeLive takes real money.
	ModeLive = "live"
)

// Maximum lengths of the settings in characters (the database checks the client ID too).
const (
	maxClientIDLength = 200
	// maxClientSecretLength keeps the ciphertext (base64 of nonce + text + tag) below the
	// 2000 characters of paypal_settings.client_secret_encrypted.
	maxClientSecretLength = 500
)

// Settings is the PayPal connection as the app uses it. ClientSecret is the decrypted value
// and lives only in memory – never in templates, never in logs.
type Settings struct {
	IsEnabled    bool
	IsSandbox    bool // true = PayPal's sandbox, false = live
	ClientID     string
	ClientSecret string
}

// HasClientSecret reports whether a client secret is stored.
func (settings Settings) HasClientSecret() bool {
	return settings.ClientSecret != ""
}

// HasCredentials reports whether client ID and secret are present, regardless of the switch
// – the connection test works before PayPal is switched on.
func (settings Settings) HasCredentials() bool {
	return settings.ClientID != "" && settings.ClientSecret != ""
}

// IsUsable reports whether PayPal is switched on and has its credentials.
func (settings Settings) IsUsable() bool {
	return settings.IsEnabled && settings.HasCredentials()
}

// Mode returns ModeSandbox or ModeLive.
func (settings Settings) Mode() string {
	if settings.IsSandbox {
		return ModeSandbox
	}
	return ModeLive
}

// SettingsInput is the form of the settings. An empty ClientSecret keeps the stored one
// unless ShouldRemoveClientSecret is set.
type SettingsInput struct {
	IsEnabled                bool
	Mode                     string // ModeSandbox or ModeLive
	ClientID                 string
	ClientSecret             string
	ShouldRemoveClientSecret bool
}

// Normalize trims spaces around client ID and secret – both are copied from PayPal's
// developer page, where a stray space is easy to pick up, and neither ever contains one.
func (input *SettingsInput) Normalize() {
	input.Mode = strings.TrimSpace(input.Mode)
	input.ClientID = strings.TrimSpace(input.ClientID)
	input.ClientSecret = strings.TrimSpace(input.ClientSecret)
}

// Validate checks the (normalized) input and returns messages per form field (mode,
// client_id, client_secret); empty means valid. hasStoredClientSecret tells whether a secret
// is already stored, so that keeping it with an empty field is fine. Switching PayPal on
// needs client ID and secret.
func (input SettingsInput) Validate(hasStoredClientSecret bool) map[string]string {
	fieldErrors := map[string]string{}

	switch input.Mode {
	case ModeSandbox, ModeLive:
	default:
		fieldErrors["mode"] = messages.Text("paypal.mode_invalid")
	}

	switch {
	case input.ClientID == "":
		if input.IsEnabled {
			fieldErrors["client_id"] = messages.Text("paypal.client_id_required")
		}
	case utf8.RuneCountInString(input.ClientID) > maxClientIDLength:
		fieldErrors["client_id"] = messages.TextWith("paypal.too_long", maxClientIDLength)
	case !isPrintableWithoutSpace(input.ClientID):
		fieldErrors["client_id"] = messages.Text("paypal.client_id_invalid")
	}

	willHaveClientSecret := input.ClientSecret != "" || (hasStoredClientSecret && !input.ShouldRemoveClientSecret)
	switch {
	case utf8.RuneCountInString(input.ClientSecret) > maxClientSecretLength:
		fieldErrors["client_secret"] = messages.TextWith("paypal.too_long", maxClientSecretLength)
	case input.ClientSecret != "" && !isPrintableWithoutSpace(input.ClientSecret):
		fieldErrors["client_secret"] = messages.Text("paypal.client_secret_invalid")
	case input.IsEnabled && !willHaveClientSecret:
		fieldErrors["client_secret"] = messages.Text("paypal.client_secret_required")
	}
	return fieldErrors
}

// isPrintableWithoutSpace reports whether text consists of printable characters without
// spaces. Client ID and secret go into the Basic auth header; control characters there
// would break the request (or smuggle in another header).
func isPrintableWithoutSpace(text string) bool {
	for _, character := range text {
		if unicode.IsSpace(character) || !unicode.IsPrint(character) {
			return false
		}
	}
	return true
}
