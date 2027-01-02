// Package security shows the administrators whom Respawn turns away and lets them help: the page
// Admin → Sicherheit lists the active blocks of the rate limiters with a button to lift them and
// the recent security incidents (blocks, refused automated registrations, violations of the
// Content Security Policy, lifted blocks).
//
// The blocks live in memory, per instance (package internal/ratelimit); this package reads them
// through the ratelimit.Registry, in which internal/server registers the limiters of the other
// packages. The incidents are rows of security_incidents. The packages that report
// something (account, emailconfirm, passwordreset, payments, secondfactor, tournaments) do not import this package and are
// not imported by it: blocks arrive through the registry, refused registrations through a hook
// wired in internal/app/services.go, violation reports through a function internal/server passes to their route.
//
// Files: admission.go decides which incidents are stored, service.go records and lists them,
// service_blocks.go shows and lifts the blocks, store.go holds the SQL, handler.go the page.
package security

import (
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// PermManage allows seeing blocks and incidents and lifting blocks (Admin → Sicherheit). No role
// gets it by migration: the page shows client addresses and typed e-mail addresses, and lifting a
// block lets somebody try passwords again.
var PermManage = auth.Define("security.manage", messages.Text("security.permission_group"),
	messages.Text("security.permission_manage_label"), messages.Text("security.permission_manage_description"))

// Why a block is not lifted, as the page says it.
var (
	// errBlockNotFound: there is no active block with this ID (any more).
	errBlockNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("security.block_not_found")}
	// errLockedDuringImpersonation: nobody lifts a block in the name of another account.
	errLockedDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("security.locked_during_impersonation")}
)

// ---------- Kinds ----------

// Kind is what happened in an incident (column security_incidents.kind).
type Kind string

// The kinds of incidents. The words for them are in partials/security_admin.html.
const (
	KindLoginBlocked             Kind = "login_blocked"              // detail: the limiter
	KindRegistrationBlocked      Kind = "registration_blocked"       // detail: the limiter
	KindRegistrationBotRejected  Kind = "registration_bot_rejected"  // detail: account.Refusal…
	KindEmailConfirmationBlocked Kind = "email_confirmation_blocked" // detail: the limiter
	KindPasswordResetBlocked     Kind = "password_reset_blocked"     // detail: the limiter
	KindPaymentLookupBlocked     Kind = "payment_lookup_blocked"     // detail: the limiter
	KindAccountPasswordBlocked   Kind = "account_password_blocked"   // detail: the limiter
	KindTeamChangesBlocked       Kind = "team_changes_blocked"       // detail: the limiter
	KindSecondFactorBlocked      Kind = "second_factor_blocked"      // detail: the limiter
	KindCSPViolation             Kind = "csp_violation"              // detail: directive and blocked address
	KindUnblocked                Kind = "unblocked"                  // detail: the limiter
	// KindSuppressed stands for incidents beyond the hourly limit of a kind (detail: that kind).
	KindSuppressed Kind = "suppressed"
)

// filterKinds are the kinds the page can filter by, in the order of the selection. Suppressed
// incidents appear together with the kind they belong to.
var filterKinds = []Kind{KindLoginBlocked, KindRegistrationBlocked, KindRegistrationBotRejected,
	KindEmailConfirmationBlocked, KindPasswordResetBlocked, KindPaymentLookupBlocked, KindAccountPasswordBlocked,
	KindTeamChangesBlocked, KindSecondFactorBlocked, KindCSPViolation, KindUnblocked}

// blockKinds are the kinds that are blocks of a limiter: the page tells whether such a block is still
// active, and the card on Admin → Übersicht adds them up.
var blockKinds = []Kind{KindLoginBlocked, KindRegistrationBlocked, KindEmailConfirmationBlocked, KindPasswordResetBlocked,
	KindPaymentLookupBlocked, KindAccountPasswordBlocked, KindTeamChangesBlocked, KindSecondFactorBlocked}

// isBlockKind reports whether incidents of the kind are blocks of a limiter.
func isBlockKind(kind Kind) bool {
	return slices.Contains(blockKinds, kind)
}

// kindOfLimiter returns the kind of incident a block of the limiter is.
func kindOfLimiter(name ratelimit.LimiterName) (kind Kind, isKnown bool) {
	switch name {
	case ratelimit.LimiterLoginPerAccount, ratelimit.LimiterLoginPerNetwork, ratelimit.LimiterLoginBusy:
		return KindLoginBlocked, true
	case ratelimit.LimiterRegistration, ratelimit.LimiterAddressLookup:
		return KindRegistrationBlocked, true
	case ratelimit.LimiterEmailConfirmation:
		return KindEmailConfirmationBlocked, true
	case ratelimit.LimiterPasswordReset:
		return KindPasswordResetBlocked, true
	case ratelimit.LimiterPaymentLookup:
		return KindPaymentLookupBlocked, true
	case ratelimit.LimiterAccountPassword, ratelimit.LimiterAccountPasswordBusy:
		return KindAccountPasswordBlocked, true
	case ratelimit.LimiterTeamChanges:
		return KindTeamChangesBlocked, true
	case ratelimit.LimiterSecondFactor, ratelimit.LimiterSecondFactorKnownDevice:
		return KindSecondFactorBlocked, true
	}
	return "", false
}

// ---------- Incidents ----------

// Longest values of the text columns (CHECKs of security_incidents), in characters.
const (
	maxClientNetworkLength = 64
	maxSubjectLength       = 254
	maxDetailLength        = 500
)

// newIncident is an incident to be stored. The texts come from requests and are cleaned by
// Store.insertIncident.
type newIncident struct {
	OccurredAt        time.Time
	Kind              Kind
	ClientNetwork     string
	UserID            int64  // account concerned, 0 = look it up by Subject where that is an address
	UnblockedByUserID int64  // 0 = not a lifted block
	Subject           string // typed e-mail address or page of a CSP violation
	Detail            string // see the kinds
	SuppressedCount   int    // KindSuppressed only
}

// isSubjectEmail reports whether Subject is a typed e-mail address, by which the account can be
// found. The page of a CSP violation is not: a forged report could otherwise name any account.
func (incident newIncident) isSubjectEmail() bool {
	return incident.Kind != KindCSPViolation
}

// CSPViolation is a violation of the Content Security Policy reported by a browser – or made up by
// anybody, because the route is anonymous.
type CSPViolation struct {
	ClientNetwork string
	Document      string // page without query string
	Directive     string
	BlockedURI    string
}

// cleanText makes untrusted text fit for the database and the page: PostgreSQL refuses NUL and
// invalid UTF-8 (a typed "\x00" would otherwise keep the incident out of the list), control and
// invisible formatting characters could disguise what is shown, and the columns have a limit.
func cleanText(text string, maxLength int) string {
	text = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) || unicode.Is(unicode.Cf, character) {
			return ' '
		}
		return character
	}, strings.ToValidUTF8(text, "\uFFFD"))
	return web.TruncateRunes(strings.TrimSpace(text), maxLength)
}
