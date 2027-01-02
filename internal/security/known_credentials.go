// Published credentials: the sample accounts, the client secret of the sample realm and the database password of the example files
// are in the published source code, so everybody can read them. This file finds out whether an instance in production uses one of
// them; the log says so at every start, Admin → Sicherheit and the card on Admin → Übersicht as long as it is true. (The published
// APP_SECRET_KEY is refused by config.Load.)

package security

import (
	"context"

	"respawn/internal/auth"
)

// knownCredentialsGuide is where the log sends the operator.
const knownCredentialsGuide = "docs/betrieb/fehlersuche.md"

// KnownCredentials says which published credentials this instance uses.
type KnownCredentials struct {
	// ActiveSampleAccounts are the accounts that can log in with an address of the sample data. Whether they still have the published
	// password is not checked: that would take seconds for each of them, and only Keycloak knows the password of a linked one.
	ActiveSampleAccounts    int
	IsKeycloakSecretKnown   bool
	IsDatabasePasswordKnown bool
}

// IsAny reports whether there is anything to warn of.
func (known KnownCredentials) IsAny() bool {
	return known.IsUsableFromOutside() || known.IsDatabasePasswordKnown
}

// IsUsableFromOutside reports whether a visitor could use one of them: an account at the login, the client secret wherever Keycloak
// can be reached. The database is reachable only from the network of the containers.
func (known KnownCredentials) IsUsableFromOutside() bool {
	return known.ActiveSampleAccounts > 0 || known.IsKeycloakSecretKnown
}

// KnownCredentialCheck is what internal/app knows of the published credentials. It hands over answers and no secrets, and this
// package needs neither the sample data nor Keycloak.
type KnownCredentialCheck struct {
	SampleEmailDomain       string // domain of the addresses of the sample accounts
	IsDatabasePasswordKnown bool   // fixed since the start
	// IsKeycloakSecretKnown is asked every time: administrators replace the secret while the app runs.
	IsKeycloakSecretKnown func() bool
}

// CheckKnownCredentials switches the check on. internal/app calls it in production only, before the first request; without it
// nothing is ever found, because the development system uses all of them on purpose.
func (s *Service) CheckKnownCredentials(check KnownCredentialCheck) {
	s.knownCredentialCheck = &check
}

// KnownCredentials returns what administrators are warned of. For everybody else it is always empty: security.manage alone would
// otherwise show the way to the account of an administrator, and only administrators can do something about it.
func (s *Service) KnownCredentials(ctx context.Context, viewer *auth.CurrentUser) (KnownCredentials, error) {
	if !viewer.IsSuperuser() {
		return KnownCredentials{}, nil
	}
	return s.findKnownCredentials(ctx)
}

// findKnownCredentials looks at the accounts and settings as they are now, so a warning is gone as soon as its cause is.
func (s *Service) findKnownCredentials(ctx context.Context) (KnownCredentials, error) {
	if s.knownCredentialCheck == nil {
		return KnownCredentials{}, nil
	}
	activeSampleAccounts, err := s.store.countActiveAccountsOfDomain(ctx, s.knownCredentialCheck.SampleEmailDomain)
	if err != nil {
		return KnownCredentials{}, err
	}
	return KnownCredentials{ActiveSampleAccounts: activeSampleAccounts,
		IsKeycloakSecretKnown:   s.knownCredentialCheck.IsKeycloakSecretKnown(),
		IsDatabasePasswordKnown: s.knownCredentialCheck.IsDatabasePasswordKnown}, nil
}

// ReportKnownCredentials logs a warning for each published credential in use, never the value itself. It does not stop the start: an
// update in the middle of a LAN party must not take the site down. A failed look is only logged for the same reason.
func (s *Service) ReportKnownCredentials(ctx context.Context) {
	known, err := s.findKnownCredentials(ctx)
	if err != nil {
		s.log.Warn("checking for published credentials failed", "error", err)
		return
	}
	if known.ActiveSampleAccounts > 0 {
		s.log.Warn("accounts of the sample data are active – their password is in the published source code",
			"count", known.ActiveSampleAccounts, "see", knownCredentialsGuide)
	}
	if known.IsKeycloakSecretKnown {
		s.log.Warn("the keycloak client secret is the one from the published source code", "see", knownCredentialsGuide)
	}
	if known.IsDatabasePasswordKnown {
		s.log.Warn("the database password is one from the published source code", "see", knownCredentialsGuide)
	}
}
