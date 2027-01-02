// Package emailconfirm confirms e-mail addresses with single-use links: at the
// self-registration (when Admin → E-Mail requires it, the login stays locked until the
// click), for notification mails (double opt-in – Mein Konto asks for it through
// Service.RequestNotificationsConfirmation), by hand under Admin →
// Nutzer („Als bestätigt markieren“), and before a new address replaces the old one (Mein Konto, with the same switch).
//
// The last one is different: the link carries an address the account does not have yet. Until the click it is only noted
// (Service.RequestAddressChange), and the click changes the address in Keycloak and here (service_change.go).
//
// How a link works: Service.SendConfirmation creates a random token through
// internal/linktoken (32 bytes from crypto/rand, URL-safe base64), stores only its SHA-256
// hash in email_confirmation_tokens (48 h, bound to the account and its current address) and
// sends the mail directly through internal/mail – never through the notification queue,
// because the link is a secret that must not be stored. GET /account/confirm-email shows a
// page with a button only (mail scanners that open links in advance confirm nothing), POST
// confirms. Limits per account and per address are counted in email_confirmation_sends.
//
// Dependencies point from here to internal/auth (accounts), internal/mail (sending),
// internal/linktoken (tokens of the links), the public address of internal/site (absolute
// links) and, only for its error values, internal/credentials, which changes the address (SetAddressChanger); none of them imports this package.
// internal/account (registration, login, Mein Konto) and internal/admin (user page) call it.
package emailconfirm

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Purposes of a confirmation (column email_confirmation_tokens.purpose). The first two confirm the
// address of the account and only choose the text of the mail.
const (
	// PurposeRegistration unlocks the login of a self-registered account.
	PurposeRegistration = "registration"
	// PurposeNotifications is the double opt-in for notification mails.
	PurposeNotifications = "notifications"
	// PurposeChange proves a new address, which then replaces the one of the account.
	PurposeChange = "change"
)

// Lifetimes and limits of the links and of sending confirmation mails.
const (
	// tokenLifetime is how long a link in a confirmation mail stays valid.
	tokenLifetime = 48 * time.Hour
	// resendInterval is the shortest time between two confirmation mails of one account to the same address.
	resendInterval = 5 * time.Minute
	// maxSendsPerAccountPerDay and maxSendsPerAddressPerDay count the mails of the last 24 hours.
	maxSendsPerAccountPerDay = 10
	maxSendsPerAddressPerDay = 10
)

// confirmPath is the page that a link in a confirmation mail opens.
const confirmPath = "/account/confirm-email"

// ---------- Errors ----------

// Errors that the handlers translate into messages for the user.
var (
	// ErrMailUnavailable: the mail server is switched off, so no confirmation mail can go out.
	ErrMailUnavailable = errors.New("emailconfirm: mail server not enabled")
	// ErrNoPublicURL: the public address under Admin → Darstellung is missing, so the mail
	// could not contain an absolute link. Nothing is sent.
	ErrNoPublicURL = errors.New("emailconfirm: public address not set")
	// ErrAlreadyConfirmed: the address of the account is confirmed already.
	ErrAlreadyConfirmed = errors.New("emailconfirm: address already confirmed")
	// ErrTooSoon: the last confirmation mail of the account to this address is less than 5 minutes old.
	ErrTooSoon = errors.New("emailconfirm: last confirmation mail too recent")
	// ErrDailyLimit: 10 confirmation mails a day per account or per address are reached.
	ErrDailyLimit = errors.New("emailconfirm: daily limit of confirmation mails reached")
	// ErrSendFailed wraps the error of internal/mail when the mail could not be delivered.
	ErrSendFailed = errors.New("emailconfirm: sending the confirmation mail failed")
	// ErrTokenUnknown: no link with this token exists (mistyped, made up or deleted).
	ErrTokenUnknown = errors.New("emailconfirm: unknown token")
	// ErrTokenUsed: the link was used already (or another link of the account was), or its new address was discarded.
	ErrTokenUsed = errors.New("emailconfirm: token already used")
	// ErrTokenExpired: the link is older than 48 hours.
	ErrTokenExpired = errors.New("emailconfirm: token expired")
	// ErrAddressChanged: the account has a different address now than the link was sent to or the administrator saw.
	ErrAddressChanged = errors.New("emailconfirm: address changed since the link was sent")
	// ErrNoAddressChange: no new address is noted for the account (any more).
	ErrNoAddressChange = errors.New("emailconfirm: no new address noted")
	// errAccountLocked: a locked account gets no new address. The link works again if it is unlocked in time.
	errAccountLocked = errors.New("emailconfirm: account locked")
	// errAddressTaken: another account has got the new address since it was noted.
	errAddressTaken = errors.New("emailconfirm: new address taken")
	// errAddressRefused: Keycloak does not take the new address.
	errAddressRefused = errors.New("emailconfirm: new address refused by keycloak")
	// errChangeUnavailable: Keycloak cannot be reached right now, the link stays valid.
	errChangeUnavailable = errors.New("emailconfirm: changing the address is not possible right now")
)

// ---------- Limits ----------

// sendHistory is what the limits look at: the confirmation mails of the last 24 hours.
type sendHistory struct {
	// accountSendCount and addressSendCount count the mails of the account and to the address.
	accountSendCount int
	addressSendCount int
	// sinceLastSend is the age of the newest mail of the account to this address; negative = none.
	sinceLastSend time.Duration
}

// checkSendLimits returns ErrTooSoon or ErrDailyLimit when another confirmation mail is not
// allowed now, nil otherwise. The address limit protects the owner of an address from mails
// requested by strangers.
func checkSendLimits(history sendHistory) error {
	switch {
	case history.accountSendCount >= maxSendsPerAccountPerDay, history.addressSendCount >= maxSendsPerAddressPerDay:
		return ErrDailyLimit
	case history.sinceLastSend >= 0 && history.sinceLastSend < resendInterval:
		return ErrTooSoon
	}
	return nil
}

// ---------- Display ----------

// MaskEmail shortens an address for pages that anyone with the link may open: the first
// character of the local part, then "***", then the domain ("a***@example.org"). It shows
// enough to recognise one's own address without revealing it to a stranger.
func MaskEmail(email string) string {
	localPart, domain, hasAt := strings.Cut(email, "@")
	if !hasAt || localPart == "" {
		return "***"
	}
	firstCharacter, _ := utf8.DecodeRuneInString(localPart)
	return string(firstCharacter) + "***@" + domain
}
