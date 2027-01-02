// The service of the user and role administration: every use case, the rules about the acting account and
// what Keycloak and Discord have to know afterwards. The acting account is always a parameter.

package admin

import (
	"log/slog"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/discordsync"
	"respawn/internal/emailconfirm"
	"respawn/internal/keycloaksync"
	"respawn/internal/secondfactor"
	"respawn/internal/userdeletion"
)

// Dependencies is what the service is built from.
type Dependencies struct {
	Accounts     *auth.Store
	Credentials  *credentials.Service  // the only way to change passwords, addresses and accounts
	KeycloakSync *keycloaksync.Service // nil-safe; gets role changes
	DiscordSync  *discordsync.Service  // nil-safe; takes the Discord role of a deleted role from its members
	Discord      *discord.Service      // nil-safe; knows the Discord link of an account and the role mapping
	Confirmation *emailconfirm.Service // marks addresses as confirmed by hand
	SecondFactor *secondfactor.Service // removes the one-time code of somebody who has lost it
	UserDeletion *userdeletion.Service // the shared deletion sequence
	Log          *slog.Logger
}

// Service manages accounts and roles for the admin area.
type Service struct {
	accounts     *auth.Store
	credentials  *credentials.Service
	keycloakSync *keycloaksync.Service
	discordSync  *discordsync.Service
	discord      *discord.Service
	confirmation *emailconfirm.Service
	secondFactor *secondfactor.Service
	userDeletion *userdeletion.Service
	log          *slog.Logger
}

// NewService creates the service of the user and role administration.
func NewService(dependencies Dependencies) *Service {
	return &Service{
		accounts:     dependencies.Accounts,
		credentials:  dependencies.Credentials,
		keycloakSync: dependencies.KeycloakSync,
		discordSync:  dependencies.DiscordSync,
		discord:      dependencies.Discord,
		confirmation: dependencies.Confirmation,
		secondFactor: dependencies.SecondFactor,
		userDeletion: dependencies.UserDeletion,
		log:          dependencies.Log,
	}
}
