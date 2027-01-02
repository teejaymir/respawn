// Checking the current password before somebody sets up, replaces or removes a one-time code of Respawn itself (internal/secondfactor).

package credentials

import (
	"context"
	"errors"
	"fmt"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// Errors of VerifyForSetUp.
var (
	// ErrPossiblyCodeInKeycloak: Keycloak has refused the password of an account that has a one-time code there. It does not tell whether the password was
	// wrong or only the code was missing, and with a code in both places the login could never get past Keycloak. It is an ErrInvalidCredentials
	// and counts like one.
	ErrPossiblyCodeInKeycloak = fmt.Errorf("refused by keycloak, where a one-time code is set up: %w", ErrInvalidCredentials)
	// ErrRefusalUnexplained: Keycloak has refused the password but does not say what the account has set up there. It is an ErrUnavailable, because the
	// password may be right. It has to count as a wrong one all the same: as long as the Admin API is down, passwords could be guessed without
	// a limit.
	ErrRefusalUnexplained = fmt.Errorf("refused by keycloak, login methods unknown: %w", ErrUnavailable)
)

// SaveProven saves what a checked password permits, for user as loaded. auth.ErrLinkChanged lets the password be checked once more.
type SaveProven func(user auth.User, proof auth.PasswordProof) error

// VerifyForSetUp checks the current password of user before a one-time code is set up in Respawn and then calls save. For a linked account
// a yes from Keycloak counts, given without a code: it proves that Keycloak asks for no code of its own. The local password counts in two cases:
// the account has neither a password nor a code in Keycloak, or the connection to Keycloak is switched off. While Keycloak only does not answer,
// nothing counts.
// Errors: those of save, ErrInvalidCredentials, ErrPossiblyCodeInKeycloak, ErrRefusalUnexplained, ErrNoPassword, ErrAccountNotReady, ErrUnavailable, ErrBusy.
func (s *Service) VerifyForSetUp(ctx context.Context, user auth.User, password string, save SaveProven) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		proof, err := s.requirePasswordForSetUp(ctx, user, password)
		if err != nil {
			return err
		}
		return save(user, proof)
	})
}

// VerifyBeforeChange checks the current password of user like every change under "Mein Konto" and then calls save: before new recovery codes and
// before a one-time code is removed. The local copy of the password is good enough here, because save asks for the code as well. Errors: those
// of save, ErrInvalidCredentials, ErrNoPassword, ErrAccountNotReady, ErrUnavailable, ErrBusy.
func (s *Service) VerifyBeforeChange(ctx context.Context, user auth.User, current CurrentPassword, save SaveProven) error {
	return s.withCurrentLink(ctx, user, func(user auth.User) error {
		proof, err := s.requirePassword(ctx, user, current)
		if err != nil {
			return err
		}
		return save(user, proof)
	})
}

// requirePasswordForSetUp is the check of VerifyForSetUp for user as loaded. Without a link, and while Keycloak is off, the local password
// decides as everywhere else.
func (s *Service) requirePasswordForSetUp(ctx context.Context, user auth.User, password string) (auth.PasswordProof, error) {
	if !s.usesKeycloak(user) {
		return s.requirePassword(ctx, user, CurrentPassword{Password: password})
	}
	proof, err := s.askKeycloakForSetUp(ctx, user, password)
	if err != nil {
		return auth.PasswordProof{}, err
	}
	if ctx.Err() != nil {
		// The visitor is gone and would never see the recovery codes
		return auth.PasswordProof{}, ErrBusy
	}
	return proof, nil
}

// askKeycloakForSetUp asks Keycloak for the password of a linked account, without a code. The question does not end with the visitor: hanging up
// must not save the failed attempt.
func (s *Service) askKeycloakForSetUp(ctx context.Context, user auth.User, password string) (auth.PasswordProof, error) {
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	client, err := s.keycloakClient(questionContext)
	if err != nil {
		return auth.PasswordProof{}, err
	}
	proof, err := s.loadCopyProof(questionContext, user)
	if err != nil {
		return auth.PasswordProof{}, err
	}
	identity, err := client.Authenticate(questionContext, user.Email, password, "")
	switch {
	case err == nil && identity.Subject == user.KeycloakSubject:
		return proof, nil
	case err == nil: // the address belongs to another account there, as at the login
		return auth.PasswordProof{}, ErrInvalidCredentials
	case errors.Is(err, keycloak.ErrInvalidCredentials):
		return s.explainRefusalForSetUp(ctx, client, user, password)
	case errors.Is(err, keycloak.ErrAccountDisabled):
		if err := s.refuseWhileReleased(questionContext, user); err != nil {
			return auth.PasswordProof{}, err
		}
		return auth.PasswordProof{}, ErrInvalidCredentials
	case errors.Is(err, keycloak.ErrAccountNotReady):
		return auth.PasswordProof{}, ErrAccountNotReady
	}
	s.log.Warn("keycloak: verifying the password before setting up a one-time code failed", "user_id", user.ID, "error", err)
	return auth.PasswordProof{}, ErrUnavailable
}

// explainRefusalForSetUp decides what a no from Keycloak means, by what the account has set up there. Only an account with neither a password nor a code
// there falls back to the local password, because the next login moves that one to Keycloak.
func (s *Service) explainRefusalForSetUp(ctx context.Context, client *keycloak.Client, user auth.User, password string) (auth.PasswordProof, error) {
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	methods, err := client.LoginMethods(questionContext, user.KeycloakSubject)
	switch {
	case err != nil:
		s.log.Warn("keycloak: checking for a one-time code failed", "user_id", user.ID, "error", err)
		return auth.PasswordProof{}, ErrRefusalUnexplained
	case methods.HasCode:
		return auth.PasswordProof{}, ErrPossiblyCodeInKeycloak
	case methods.HasPassword:
		return auth.PasswordProof{}, ErrInvalidCredentials
	}
	proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, password)
	if err != nil {
		return auth.PasswordProof{}, refuseIfAborted(ctx, err)
	}
	if !isCorrect {
		return auth.PasswordProof{}, ErrInvalidCredentials
	}
	return proof, nil
}
