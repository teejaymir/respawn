// Package secondfactor holds the rules for one-time codes that Respawn checks itself: setting up an app, recovery codes,
// checking a code with a limit against guessing, and removing it. Codes that are set up in Keycloak stay there; those only pass through
// internal/credentials.
//
// The rows belong to internal/auth (store_second_factors.go), because a code is used up in the same transaction that creates a session or
// changes the account. credentials, account and admin import this package, never the other way round.
package secondfactor

import (
	"log/slog"
	"time"

	"respawn/internal/auth"
	"respawn/internal/mail"
	"respawn/internal/ratelimit"
	"respawn/internal/secrets"
)

// Limits against guessing codes. One guess hits with 3 in 1,000,000 (three steps are valid at a time), so ten an hour are at most about
// 0.07 % a day, and only for somebody who knows the password.
const (
	maxWrongCodes   = 10
	wrongCodeWindow = time.Hour
)

// Service checks and manages the one-time codes of the accounts. All methods are safe for concurrent use.
type Service struct {
	accounts *auth.Store
	box      *secrets.Box // nil without APP_SECRET_KEY: nothing can be set up, and only recovery codes are valid
	mail     *mail.Service
	// setupSeal protects the secret of a new app on its way through the form.
	setupSeal secrets.FormSeal
	// siteTitle is what the app shows next to the code.
	siteTitle func() string
	log       *slog.Logger
	// requirement says which areas ask for a code; nil until LoadRequirement has run.
	requirement *Requirement

	// attempts and knownDeviceAttempts count wrong codes per account. A known device has attempts of its own, so whoever knows the
	// password cannot lock the owner out of the devices they use anyway.
	attempts            *ratelimit.AttemptLimiter
	knownDeviceAttempts *ratelimit.AttemptLimiter
	// notices sends the mails of notify.
	notices *mail.Notices

	// now returns the current time; tests replace it.
	now func() time.Time
}

// NewService creates the service; box is nil without APP_SECRET_KEY.
func NewService(accounts *auth.Store, box *secrets.Box, mailService *mail.Service, siteTitle func() string, log *slog.Logger) *Service {
	return &Service{accounts: accounts, box: box, mail: mailService, siteTitle: siteTitle, log: log,
		setupSeal:           secrets.NewFormSeal(box, setupPurpose, setupLifetime),
		attempts:            ratelimit.NewAttemptLimiter(maxWrongCodes, wrongCodeWindow),
		knownDeviceAttempts: ratelimit.NewAttemptLimiter(maxWrongCodes, wrongCodeWindow),
		notices:             mail.NewNotices(mailService, log, "a one-time code", maxNoticesPerAccount, maxNoticesPerAddress),
		now:                 time.Now}
}

// IsAvailable reports whether a code can be set up: only with APP_SECRET_KEY, which encrypts the secret of the app.
func (s *Service) IsAvailable() bool { return s.box.IsAvailable() }

// IsRequired reports whether area asks for a second factor right now (Requirement.IsRequired).
func (s *Service) IsRequired(area auth.Area) bool {
	return s.requirement != nil && s.requirement.IsRequired(area)
}

// Limiters returns the counters of wrong codes for the registry behind Admin → Sicherheit. Both turn somebody away, so both are shown. Their names
// differ: whether the codes were typed on a device of the owner or on another one is the first question about such a block.
func (s *Service) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{
		s.attempts.AccountLimiter(ratelimit.LimiterSecondFactor, ratelimit.DescribeUser),
		s.knownDeviceAttempts.AccountLimiter(ratelimit.LimiterSecondFactorKnownDevice, ratelimit.DescribeUser),
	}
}
