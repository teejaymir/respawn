// Package passwordreset lets users set a new password when they forgot theirs ("Passwort
// vergessen?" on the login page): a mail with a single-use link, then a new password per POST.
//
// How a link works: Service.RequestReset looks for the account in the background (so the
// response time tells nothing), creates a random token through internal/linktoken, stores only
// its SHA-256 hash in password_reset_tokens (1 h, bound to the account and its current
// address) and sends the mail directly through internal/mail – never through the notification
// queue, because the link is a secret that must not be stored. GET /account/reset-password
// shows the form only, POST redeems the token (Service.Redeem). Limits per address are counted
// in password_reset_sends, apart from the confirmation mails of internal/emailconfirm.
//
// Who gets a mail: active Respawn accounts except the first administrator, and Keycloak users
// without Respawn account (credentials.FindKeycloakUserForReset) – their account is only
// created when the link is redeemed, and unless they are team members it stays unlinked: the
// password is set locally and Keycloak is not changed. Unknown addresses get nothing, and the page answers the
// same in every case.
//
// Dependencies point from here to internal/auth (accounts), internal/mail (sending),
// internal/credentials (setting the password locally and in Keycloak), internal/emailconfirm
// (a reset confirms an unconfirmed address) and internal/linktoken (tokens of the links); none
// of them imports this package. Only internal/app and internal/server use it.
package passwordreset

import (
	"errors"
	"time"

	"respawn/internal/credentials"
)

// Lifetimes and limits of the links and of sending reset mails.
const (
	// tokenLifetime is how long a link in a reset mail stays valid.
	tokenLifetime = time.Hour
	// resendInterval is the shortest time between two reset mails to one address.
	resendInterval = 5 * time.Minute
	// maxSendsPerAddressPerDay counts the reset mails to one address in the last 24 hours.
	maxSendsPerAddressPerDay = 5
)

// resetPath is the page that a link in a reset mail opens.
const resetPath = "/account/reset-password"

// ---------- Errors ----------

// Errors that the handlers translate into messages for the user.
var (
	// ErrTokenUnknown: no link with this token exists (mistyped, made up or deleted).
	ErrTokenUnknown = errors.New("passwordreset: unknown token")
	// ErrTokenUsed: the link was used already (or another link of the account was).
	ErrTokenUsed = errors.New("passwordreset: token already used")
	// ErrTokenExpired: the link is older than one hour.
	ErrTokenExpired = errors.New("passwordreset: token expired")
	// ErrAddressChanged: the account has a different address now than the link was sent to.
	ErrAddressChanged = errors.New("passwordreset: address changed since the link was sent")
	// ErrAccountNotEligible: the account was locked meanwhile, is the first administrator, or
	// the Keycloak user is gone or changed – the password stays as it is.
	ErrAccountNotEligible = errors.New("passwordreset: account may not reset its password")
	// ErrPasswordRejected: the password policy of Keycloak refuses the new password. The link
	// stays usable, so the user can try another password.
	ErrPasswordRejected = credentials.ErrPasswordRejected
	// ErrUnavailable: Keycloak could not be reached. The link is used up anyway, because
	// Keycloak may have taken the password already; the user requests a new one.
	ErrUnavailable = credentials.ErrUnavailable

	// errTooSoon: the last reset mail to the address is less than 5 minutes old.
	errTooSoon = errors.New("passwordreset: last reset mail too recent")
	// errDailyLimit: 5 reset mails a day to the address are reached.
	errDailyLimit = errors.New("passwordreset: daily limit of reset mails reached")
)

// ---------- Limits ----------

// sendHistory is what the limits look at: the reset mails to one address in the last 24 hours.
type sendHistory struct {
	// addressSendCount counts the mails to the address.
	addressSendCount int
	// sinceLastAddressSend is the age of the newest mail to the address; negative = none.
	sinceLastAddressSend time.Duration
}

// checkSendLimits returns errTooSoon or errDailyLimit when another reset mail to the address
// is not allowed now, nil otherwise. The limits protect the owner of an address from a flood
// of mails requested by strangers.
func checkSendLimits(history sendHistory) error {
	switch {
	case history.addressSendCount >= maxSendsPerAddressPerDay:
		return errDailyLimit
	case history.sinceLastAddressSend >= 0 && history.sinceLastAddressSend < resendInterval:
		return errTooSoon
	}
	return nil
}
