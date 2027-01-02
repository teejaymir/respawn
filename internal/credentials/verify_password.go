// Checking the current password of somebody who is logged in, before "Mein Konto" changes password or e-mail address.

package credentials

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// requirePassword is verifyPassword for a change that needs the current password: a wrong one is
// ErrInvalidCredentials, also if only the one-time code is missing, and ErrBusy ends a change whose visitor is gone by then. The change is written with the proof.
func (s *Service) requirePassword(ctx context.Context, user auth.User, current CurrentPassword) (auth.PasswordProof, error) {
	proof, isCorrect, err := s.verifyPassword(ctx, user, current)
	switch {
	case err != nil:
		return proof, err
	case !isCorrect:
		return auth.PasswordProof{}, ErrInvalidCredentials
	case ctx.Err() != nil:
		// The visitor has hung up, perhaps to send the form again: a change nobody hears of would make the second one fail
		return auth.PasswordProof{}, ErrBusy
	}
	return proof, nil
}

// verifyPassword checks the password of an account the same way the login does (rule steps 2 and 3):
// locally, or for a linked account in Keycloak with the local password as the fallback when Keycloak has none yet or
// cannot be reached. Keycloak gets the one-time code with it. Errors: ErrAccountNotReady, ErrUnavailable if neither can answer, ErrNoPassword for an account without a password and without a link,
// and auth.ErrLinkChanged if the local password of user as loaded is gone – only a login that links the account and moves the password
// to Keycloak removes it – or if Keycloak calls an account disabled that is being released.
func (s *Service) verifyPassword(ctx context.Context, user auth.User, current CurrentPassword) (auth.PasswordProof, bool, error) {
	if !s.usesKeycloak(user) {
		proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, current.Password)
		switch {
		case err != nil || proof.HasLocalPassword():
			return proof, isCorrect, err
		case user.HasLocalPassword:
			return proof, false, auth.ErrLinkChanged
		case user.KeycloakSubject == "":
			return proof, false, ErrNoPassword
		}
		return proof, false, nil // linked, but Keycloak is switched off
	}
	// Like the login, Keycloak answers even if the visitor is gone: hanging up is no outage. Otherwise the local copy would decide, which
	// may be outdated
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	client, err := s.keycloakClient(questionContext)
	if err != nil {
		return s.verifyCopyIfPresent(ctx, user, current.Password, err)
	}
	proof, err := s.loadCopyProof(questionContext, user)
	if err != nil {
		return auth.PasswordProof{}, false, err
	}
	identity, err := client.Authenticate(questionContext, user.Email, current.Password, keycloakCode(current.Code))
	switch {
	case err == nil:
		// Same subject check as at the login
		return proof, identity.Subject == user.KeycloakSubject, nil
	case errors.Is(err, keycloak.ErrInvalidCredentials) && user.HasLocalPassword:
		return s.verifyAfterRefusal(ctx, client, user, current.Password)
	case errors.Is(err, keycloak.ErrInvalidCredentials):
		return auth.PasswordProof{}, false, nil
	case errors.Is(err, keycloak.ErrAccountDisabled):
		return auth.PasswordProof{}, false, s.refuseWhileReleased(ctx, user)
	case errors.Is(err, keycloak.ErrAccountNotReady):
		return auth.PasswordProof{}, false, ErrAccountNotReady
	}
	s.log.Warn("keycloak: verifying the password failed", "user_id", user.ID, "error", err)
	return s.verifyCopyIfPresent(ctx, user, current.Password, ErrUnavailable)
}

// refuseWhileReleased returns auth.ErrLinkChanged if user, as loaded, has been released from Keycloak meanwhile or is about to be. Its
// Keycloak account is disabled for that, which says nothing against the password. Nil if somebody has disabled it there by hand.
func (s *Service) refuseWhileReleased(ctx context.Context, user auth.User) error {
	current, err := s.users.GetUser(ctx, user.ID)
	if err != nil {
		return err
	}
	if current.KeycloakSubject != user.KeycloakSubject || !current.BelongsInKeycloak() {
		return auth.ErrLinkChanged
	}
	return nil
}

// verifyAfterRefusal is verifyPassword after a no from Keycloak while there is a local password (see checkAfterRefusal). The
// password stays where it is: the caller changes it anyway, or the next login moves it.
func (s *Service) verifyAfterRefusal(ctx context.Context, client *keycloak.Client, user auth.User, password string) (auth.PasswordProof, bool, error) {
	// Not the own one-time code: that belongs to the login, and the changes that need it check it themselves
	proof, identity, _, err := s.checkAfterRefusal(ctx, client, user, password, func() error { return nil })
	err = refuseIfAborted(ctx, err)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		return auth.PasswordProof{}, false, nil
	case err != nil:
		return auth.PasswordProof{}, false, err
	}
	return proof, identity == nil || identity.Subject == user.KeycloakSubject, nil
}

// verifyCopyIfPresent checks the local copy of the password if there is one; without a
// copy it returns fallbackError. Keycloak has been asked by then, so hanging up does not save the attempt.
func (s *Service) verifyCopyIfPresent(ctx context.Context, user auth.User, password string, fallbackError error) (auth.PasswordProof, bool, error) {
	if !user.HasLocalPassword {
		return auth.PasswordProof{}, false, fallbackError
	}
	proof, isCorrect, err := s.verifyLocalPassword(ctx, user.ID, password)
	if err = refuseIfAborted(ctx, err); errors.Is(err, ErrInvalidCredentials) {
		return auth.PasswordProof{}, false, nil
	}
	return proof, isCorrect, err
}
