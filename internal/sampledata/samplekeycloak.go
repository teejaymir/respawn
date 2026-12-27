// Keycloak part of the sample data: the connection settings and the orga accounts that are
// linked to Keycloak users (only team members belong there). The realm those users live in is
// deploy/keycloak/realm-dev.json; TestRealmFileMatchesSampleData keeps both in sync.

package sampledata

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/keycloak"
	"respawn/internal/secrets"
)

// Values shared with deploy/keycloak/realm-dev.json.
const (
	SampleKeycloakClientID     = "respawn"
	SampleKeycloakClientSecret = "respawn-dev-secret"
	// keycloakAdminConsoleURL is the admin console from compose.dev.yaml (admin / admin).
	keycloakAdminConsoleURL = "http://localhost:8180"
)

// KeycloakSample is the Keycloak configuration for the sample data. An empty IssuerURL
// means: no Keycloak, all accounts stay local.
type KeycloakSample struct {
	IssuerURL   string
	InternalURL string
	SecretBox   *secrets.Box
}

// linkedOrgaMembers are the orga accounts linked to a Keycloak user: e-mail address and
// Keycloak user ID (the "id" in the realm file). They hold the role Orga, which is a team
// role – a linked participant would be released by the first full run.
var linkedOrgaMembers = []struct{ Email, Subject string }{
	{sampleEmail("orga06"), "6b1e5b3e-0000-4000-8000-000000000006"},
	{sampleEmail("orga07"), "6b1e5b3e-0000-4000-8000-000000000007"},
	{sampleEmail("orga08"), "6b1e5b3e-0000-4000-8000-000000000008"},
	{sampleEmail("orga09"), "6b1e5b3e-0000-4000-8000-000000000009"},
	{sampleEmail("orga10"), "6b1e5b3e-0000-4000-8000-000000000010"},
}

// keycloakOnlyMailboxes are the mailboxes that exist only in Keycloak (no Respawn account
// until the first login); keycloak05 has an unverified e-mail address.
var keycloakOnlyMailboxes = []string{"keycloak01", "keycloak02", "keycloak03", "keycloak04", "keycloak05"}

// isConfigured reports whether the sample data should set up Keycloak.
func (sample KeycloakSample) isConfigured() bool {
	return sample.IssuerURL != ""
}

// subjectFor returns the Keycloak user ID linked to the e-mail address, or "".
func subjectFor(email string) string {
	for _, linked := range linkedOrgaMembers {
		if linked.Email == email {
			return linked.Subject
		}
	}
	return ""
}

// saveKeycloakSettings enables the connection with the sample client. Without a secret box
// (no APP_SECRET_KEY) the secret cannot be stored: a warning is logged and false returned,
// so the accounts stay local.
func saveKeycloakSettings(ctx context.Context, db *pgxpool.Pool, sample KeycloakSample, log *slog.Logger) (bool, error) {
	if !sample.isConfigured() {
		return false, nil
	}
	if sample.SecretBox == nil {
		log.Warn("sample Keycloak skipped – APP_SECRET_KEY is not set")
		return false, nil
	}
	settings := keycloak.Settings{
		IsEnabled: true, IssuerURL: sample.IssuerURL, InternalURL: sample.InternalURL,
		ClientID: SampleKeycloakClientID, ClientSecret: SampleKeycloakClientSecret,
		AllowsNewUsers: true, GroupParentName: "Respawn",
		// The groups are created by the first full run of keycloaksync. Its ticker starts one
		// minute after the app, because Keycloak starts together with the app and is usually
		// not ready earlier.
		IsAccountSyncEnabled: true,
	}
	if err := keycloak.NewStore(db).Save(ctx, settings, sample.SecretBox, true); err != nil {
		return false, err
	}
	return true, nil
}
