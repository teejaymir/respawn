package app

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/keycloak"
	"respawn/internal/sampledata"
	"respawn/internal/security"
)

// checkKnownCredentials lets the security service look for published credentials and logs those in use now. Production only: the
// development system is full of them on purpose.
func checkKnownCredentials(ctx context.Context, securityService *security.Service, keycloakService *keycloak.Service, db *pgxpool.Pool) {
	securityService.CheckKnownCredentials(security.KnownCredentialCheck{
		SampleEmailDomain:       sampledata.EmailDomain,
		IsDatabasePasswordKnown: isPublishedDatabasePassword(db.Config().ConnConfig.Password),
		// Also while the connection is switched off: what the secret opens is the client in Keycloak
		IsKeycloakSecretKnown: func() bool {
			return keycloakService.Current().ClientSecret == sampledata.SampleKeycloakClientSecret
		},
	})
	securityService.ReportKnownCredentials(ctx)
}

// isPublishedDatabasePassword reports whether the password of the database is one of the published ones.
func isPublishedDatabasePassword(password string) bool {
	return slices.Contains(sampledata.PublishedDatabasePasswords(), password)
}
