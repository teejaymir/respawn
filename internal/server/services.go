// The services of the application, as internal/app hands them to New.

package server

import (
	"respawn/internal/account"
	"respawn/internal/admin"
	"respawn/internal/articles"
	"respawn/internal/circulars"
	"respawn/internal/credentials"
	"respawn/internal/dashboard"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/emailconfirm"
	"respawn/internal/events"
	"respawn/internal/gallery"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
	"respawn/internal/locations"
	"respawn/internal/mail"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/internal/notifications"
	"respawn/internal/overview"
	"respawn/internal/passwordreset"
	"respawn/internal/payments"
	"respawn/internal/paypal"
	"respawn/internal/revisions"
	"respawn/internal/seats"
	"respawn/internal/secondfactor"
	"respawn/internal/security"
	"respawn/internal/site"
	"respawn/internal/sponsors"
	"respawn/internal/support"
	"respawn/internal/team"
	"respawn/internal/teamplan"
	"respawn/internal/theme"
	"respawn/internal/tournaments"
	"respawn/internal/userdeletion"
	"respawn/internal/webpush"
)

// Services are all services of the application. Each exists once: internal/app builds and wires them
// (buildServices), New hands them to the handlers, and the background tasks of internal/app use the
// same ones. The type stands here and not in internal/app, because internal/app imports this package.
type Services struct {
	// Content and the caches the layout reads on every page
	Media     *media.Library
	Revisions *revisions.Service
	News      *news.Service
	Articles  *articles.Service
	Gallery   *gallery.Service
	Site      *site.Settings
	Sponsors  *sponsors.Service
	Team      *team.Service
	// Theme holds the theme folder (THEME_DIR) and the active theme; the renderer asks it for the
	// theme of every page.
	Theme *theme.Service

	// Connections to other systems, and what Respawn pushes to them
	Keycloak     *keycloak.Service
	KeycloakSync *keycloaksync.Service
	Discord      *discord.Service
	DiscordSync  *discordsync.Service
	Mail         *mail.Service
	Push         *webpush.Service
	PayPal       *paypal.Service

	// Accounts
	Credentials *credentials.Service
	// SecondFactor checks the one-time codes that are set up in Respawn itself.
	SecondFactor *secondfactor.Service
	// RequiredSecondFactor says which areas ask for a second factor.
	RequiredSecondFactor *secondfactor.Requirement
	EmailConfirmation    *emailconfirm.Service
	PasswordReset        *passwordreset.Service
	UserDeletion         *userdeletion.Service
	// Account is login, registration and "Mein Konto".
	Account *account.Service
	// Admin is the user and role administration.
	Admin *admin.Service

	// Around the event and the orga
	Locations     *locations.Service
	Seats         *seats.Service
	Teamplan      *teamplan.Service
	Tournaments   *tournaments.Service
	Payments      *payments.Service
	Events        *events.Service
	Support       *support.Service
	Circulars     *circulars.Service
	Notifications *notifications.Service
	// Dashboard puts the personal page "Meine LAN" together from the areas above.
	Dashboard *dashboard.Service
	// Security lists and lifts the blocks of the rate limiters and records incidents; areas.go registers
	// the limiters, because most of them belong to handlers built there.
	Security *security.Service
	Overview *overview.Service
}
