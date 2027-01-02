// The Service of the own account: login, setup and registration (service_login.go, service_registration.go),
// "Mein Konto" (service_account.go) and its notifications (service_notifications.go).

package account

import (
	"context"
	"log/slog"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/emailconfirm"
	"respawn/internal/hooks"
	"respawn/internal/keycloaksync"
	"respawn/internal/notifications"
	"respawn/internal/ratelimit"
	"respawn/internal/readablecode"
	"respawn/internal/secondfactor"
	"respawn/internal/secrets"
	"respawn/internal/webpush"
)

// Service holds the rules for everything around the own account. Passwords and addresses change only through
// credentials; sessions belong to the handler, because they are cookies.
type Service struct {
	users         *auth.Store // profile, colour mode and sessions
	credentials   *credentials.Service
	secondFactor  *secondfactor.Service
	keycloakSync  *keycloaksync.Service // nil-safe; pushes name changes to Keycloak
	discordSync   *discordsync.Service  // nil-safe; pushes the nickname to Discord
	discord       *discord.Service      // nil-safe; the Discord section of the account page
	notifications *notifications.Service
	push          *webpush.Service      // nil-safe; the devices of the push messages
	confirmation  *emailconfirm.Service // nil-safe; confirmation mails (registration, Mein Konto)
	log           *slog.Logger

	isRegistrationOpen bool
	registration       registrationProtection
	loginGuard         *loginGuard
	loginStepSeal      secrets.FormSeal          // see SealLoginStep
	knownDeviceKey     []byte                    // see deviceMark
	passwordAttempts   *ratelimit.AttemptLimiter // see attemptOwnPassword
	addressLookups     *ratelimit.Window         // see attemptAddressLookup
	// setupCode is what CreateFirstAdmin asks for (AnnounceSetup); without a meaning once there is an account.
	setupCode string

	// BotRejected fires after a registration was refused by the traps against bots.
	BotRejected *hooks.Hook[BotRejection]
}

// Dependencies are what the service is built from.
type Dependencies struct {
	Users         *auth.Store
	Credentials   *credentials.Service
	SecondFactor  *secondfactor.Service // one-time codes set up in Respawn itself
	KeycloakSync  *keycloaksync.Service
	DiscordSync   *discordsync.Service
	Discord       *discord.Service
	Notifications *notifications.Service
	Push          *webpush.Service
	Confirmation  *emailconfirm.Service
	Registration  RegistrationOptions
	// LoginStepKey encrypts the second step of the login, derived from APP_SECRET_KEY. Empty = a random key per process.
	LoginStepKey []byte
	// KnownDeviceKey signs the marks of known devices (auth.Store.LoadKnownDeviceKey).
	KnownDeviceKey []byte
	// LoginAnswerStepOverride replaces loginAnswerStep when not nil; only the integration tests set it (config.Config).
	LoginAnswerStepOverride *time.Duration
	Log                     *slog.Logger
}

// NewService creates the service. The counters against password guessing (see loginGuard and
// attemptOwnPassword), against mass registrations and against asking for taken addresses (attemptAddressLookup)
// start empty, and the setup code is a new one.
func NewService(dependencies Dependencies) *Service {
	answerStep := loginAnswerStep
	if dependencies.LoginAnswerStepOverride != nil {
		answerStep = *dependencies.LoginAnswerStepOverride
	}
	return &Service{
		users:              dependencies.Users,
		credentials:        dependencies.Credentials,
		secondFactor:       dependencies.SecondFactor,
		keycloakSync:       dependencies.KeycloakSync,
		discordSync:        dependencies.DiscordSync,
		discord:            dependencies.Discord,
		notifications:      dependencies.Notifications,
		push:               dependencies.Push,
		confirmation:       dependencies.Confirmation,
		log:                dependencies.Log,
		isRegistrationOpen: dependencies.Registration.IsOpen,
		registration:       newRegistrationProtection(dependencies.Registration),
		loginGuard:         newLoginGuard(answerStep, dependencies.Log),
		loginStepSeal:      newLoginStepSeal(dependencies.LoginStepKey),
		knownDeviceKey:     dependencies.KnownDeviceKey,
		passwordAttempts:   newOwnPasswordAttempts(),
		addressLookups:     ratelimit.NewWindow(maxAddressLookupsPerNetwork, addressLookupWindow),
		setupCode:          readablecode.New(),
		BotRejected:        hooks.New[BotRejection]("registration refused as automated", dependencies.Log),
	}
}

// HasAccounts reports whether there is any account; without one only the initial setup makes sense.
func (s *Service) HasAccounts(ctx context.Context) (bool, error) {
	userCount, err := s.users.CountUsers(ctx)
	return userCount > 0, err
}

// Limiters returns the counters of this package that turn visitors away, for the registry behind
// Admin → Sicherheit.
func (s *Service) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{
		s.loginGuard.attempts.AccountLimiter(ratelimit.LimiterLoginPerAccount, describeAccountKey),
		s.loginGuard.attempts.BusyLimiter(ratelimit.LimiterLoginBusy, describeAccountKey),
		s.loginGuard.attempts.NetworkLimiter(ratelimit.LimiterLoginPerNetwork),
		// For the admin the same block: too many failed logins from one network
		{Name: ratelimit.LimiterLoginPerNetwork, Window: s.loginGuard.outageLogins, Describe: ratelimit.DescribeClientNetwork,
			IsInForce: s.loginGuard.isOutage},
		s.passwordAttempts.AccountLimiter(ratelimit.LimiterAccountPassword, ratelimit.DescribeUser),
		s.passwordAttempts.BusyLimiter(ratelimit.LimiterAccountPasswordBusy, ratelimit.DescribeUser),
		{Name: ratelimit.LimiterRegistration, Window: s.registration.accountsPerNetwork, Describe: ratelimit.DescribeClientNetwork},
		{Name: ratelimit.LimiterAddressLookup, Window: s.addressLookups, Describe: ratelimit.DescribeClientNetwork},
	}
}
