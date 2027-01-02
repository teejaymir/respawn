// Hashing and checking local passwords, with the answer for a server that has no processor left for it.

package credentials

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
)

// hashPassword hashes a password for the local database; an empty one gives an empty hash. Whoever also
// changes Keycloak calls it before that: afterwards ErrBusy would tell the user to try again although
// the new password is valid there already.
func hashPassword(ctx context.Context, password string) (auth.PasswordHash, error) {
	if password == "" {
		return auth.PasswordHash{}, nil
	}
	passwordHash, err := auth.HashPassword(ctx, password)
	return passwordHash, translateBusy(err)
}

// localCopy is what a new password in Keycloak leaves here (saveLocalCopy). It is decided before Keycloak changes, hash and setting
// together: a setting that is switched in between must not turn "no hash" into "nothing to remove".
type localCopy struct {
	// hash is that of the new password; empty if there is nothing to do here.
	hash auth.PasswordHash
	// isKept: copies are kept. Otherwise the hash is only for an account that loses its Keycloak link meanwhile.
	isKept bool
}

// hashLocalCopy hashes the new password of a linked account if copies are kept, or if user still has one from the time they were: that one
// has to go, but if the account is released in the same moment, the new password must take its place. Otherwise there is nothing to do.
func hashLocalCopy(ctx context.Context, password string, user auth.User, settings keycloak.Settings) (localCopy, error) {
	if !settings.KeepsLocalPasswords && !user.HasLocalPassword {
		return localCopy{}, nil
	}
	passwordHash, err := hashPassword(ctx, password)
	return localCopyOf(passwordHash, settings), err
}

// localCopyOf is hashLocalCopy for a password that is hashed already.
func localCopyOf(passwordHash auth.PasswordHash, settings keycloak.Settings) localCopy {
	return localCopy{hash: passwordHash, isKept: settings.KeepsLocalPasswords}
}

// saveLocalCopy keeps the local copy of a linked account's password in line with a new one in Keycloak: it is
// replaced, so it is never stale (needed for leaving Keycloak later), or removed if copies are not kept
// (auth.Store.FollowKeycloakPassword). A login refreshes the copy with refreshLocalCopyAtLogin.
func (s *Service) saveLocalCopy(ctx context.Context, user auth.User, newCopy localCopy) error {
	if newCopy.hash.IsEmpty() {
		return nil
	}
	return s.users.FollowKeycloakPassword(ctx, user, newCopy.hash, newCopy.isKept)
}

// dropLocalCopy removes the local copy of a password that Keycloak has, for a login; it returns the proof that holds afterwards. An
// account that has another Keycloak link by now keeps it, and the login does not fail for that.
func (s *Service) dropLocalCopy(ctx context.Context, user auth.User, proof auth.PasswordProof) (auth.PasswordProof, error) {
	remainingProof, err := s.users.ClearLocalPassword(ctx, user, proof)
	if errors.Is(err, auth.ErrLinkChanged) {
		return proof, nil
	}
	return remainingProof, err
}

// verifyLocalPassword compares a password with the local hash of the account (auth.Store.VerifyLocalPassword).
func (s *Service) verifyLocalPassword(ctx context.Context, userID int64, password string) (auth.PasswordProof, bool, error) {
	proof, isCorrect, err := s.users.VerifyLocalPassword(ctx, userID, password)
	return proof, isCorrect, translateBusy(err)
}

// loadCopyProof returns the proof for the password of a linked account that Keycloak is about to check. Load it before
// asking: everything that replaces a password in Keycloak replaces the local copy afterwards, so a "yes" that is
// outdated by now shows. Without a copy nothing shows it (docs/entwicklung/sicherheit.md, "Bewusst offen").
func (s *Service) loadCopyProof(ctx context.Context, user auth.User) (auth.PasswordProof, error) {
	if !user.HasLocalPassword {
		return auth.PasswordProof{}, nil
	}
	return s.users.LoadPasswordProof(ctx, user.ID)
}

// refuseLogin refuses a login for which nothing was hashed like one with a wrong local password: it takes a place for hashing as well, and
// without a free one it ends with the same ErrBusy. Otherwise it would tell under full load that this account is not checked here, or that
// there is none.
func refuseLogin(ctx context.Context, password string) error {
	if err := auth.SimulatePasswordCheck(ctx, password); err != nil {
		return translateBusy(err)
	}
	return ErrInvalidCredentials
}

// finishRefusal turns err, with which the login rule has refused a login, into the error for the caller.
func finishRefusal(ctx context.Context, password string, err error) error {
	// 1. Every refusal because of a wrong password or address takes exactly one place, whoever has decided about it
	if errors.Is(err, errRefusedUnhashed) {
		err = refuseIfAborted(ctx, refuseLogin(ctx, password))
	}
	// 2. The visitor is gone, and the database stopped with them: that is no error for the log
	if ctx.Err() != nil {
		return translateBusy(err)
	}
	return err
}

// refuseIfAborted turns ErrBusy into a wrong password if the visitor is gone. For a password after Keycloak has been asked: whoever leaves then
// must not get the attempt for free only because no place was free. Somebody could occupy the places in time and ask for any number of
// addresses. The other side: a right password can count as a failure, if only the local check could have shown that (checkAfterRefusal,
// fallBackToLocalCopy, verifyCopyIfPresent).
func refuseIfAborted(ctx context.Context, err error) error {
	if ctx.Err() != nil && errors.Is(err, ErrBusy) {
		return ErrInvalidCredentials
	}
	return err
}

// translateBusy turns the errors of hashing and checking a password without a place into ErrBusy and leaves
// everything else as it is. The end of the request while it waited (the browser is gone) counts as well: under
// full load that is ordinary and no error for the log. Only for errors of that work, and for a login whose visitor is gone
// (finishRefusal) – after another request to Keycloak was cut off, nobody knows what it changed.
func translateBusy(err error) error {
	if errors.Is(err, auth.ErrPasswordCheckBusy) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrBusy
	}
	return err
}
