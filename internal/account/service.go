// The Service of the own account: login, setup and registration (service_login.go, service_registration.go),
// "Mein Konto" (service_account.go) and its notifications (service_notifications.go).

package account

import (
	"context"
	"log/slog"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/emailconfirm"
	"respawn/internal/hooks"
	"respawn/internal/keycloaksync"
	"respawn/internal/notifications"
	"respawn/internal/ratelimit"
	"respawn/internal/webpush"
)

// Service holds the rules for everything around the own account. Passwords and addresses change only through
// credentials; sessions belong to the handler, because they are cookies.
type Service struct {
	users         *auth.Store // profile, colour mode and sessions
	credentials   *credentials.Service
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
	passwordAttempts   *ratelimit.AttemptLimiter // see attemptOwnPassword

	// BotRejected fires after a registration was refused by the traps against bots.
	BotRejected *hooks.Hook[BotRejection]
}

// Dependencies are what the service is built from.
type Dependencies struct {
	Users         *auth.Store
	Credentials   *credentials.Service
	KeycloakSync  *keycloaksync.Service
	DiscordSync   *discordsync.Service
	Discord       *discord.Service
	Notifications *notifications.Service
	Push          *webpush.Service
	Confirmation  *emailconfirm.Service
	Registration  RegistrationOptions
	Log           *slog.Logger
}

// NewService creates the service. The counters against password guessing (see loginGuard and
// attemptOwnPassword) and against mass registrations start empty.
func NewService(dependencies Dependencies) *Service {
	return &Service{
		users:              dependencies.Users,
		credentials:        dependencies.Credentials,
		keycloakSync:       dependencies.KeycloakSync,
		discordSync:        dependencies.DiscordSync,
		discord:            dependencies.Discord,
		notifications:      dependencies.Notifications,
		push:               dependencies.Push,
		confirmation:       dependencies.Confirmation,
		log:                dependencies.Log,
		isRegistrationOpen: dependencies.Registration.IsOpen,
		registration:       newRegistrationProtection(dependencies.Registration),
		loginGuard:         newLoginGuard(dependencies.Log),
		passwordAttempts:   ratelimit.NewAttemptLimiter(maxOwnPasswordFailures, ownPasswordFailureWindow),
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
		s.loginGuard.attempts.NetworkLimiter(ratelimit.LimiterLoginPerNetwork),
		// For the admin the same block: too many failed logins from one network
		{Name: ratelimit.LimiterLoginPerNetwork, Window: s.loginGuard.outageLogins, Describe: ratelimit.DescribeClientNetwork,
			IsInForce: s.loginGuard.isOutage},
		s.passwordAttempts.AccountLimiter(ratelimit.LimiterAccountPassword, ratelimit.DescribeUser),
		{Name: ratelimit.LimiterRegistration, Window: s.registration.accountsPerNetwork, Describe: ratelimit.DescribeClientNetwork},
	}
}
