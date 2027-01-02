// The use cases of the own one-time code under "Mein Konto": setting up an app, new recovery codes and removing it. What a code is and
// which ones are valid knows internal/secondfactor, the password belongs to internal/credentials.

package account

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/web"
)

var (
	// errSecondFactorNotOffered: only accounts that get into the admin or the management area can set up a code.
	errSecondFactorNotOffered = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("account.second_factor_not_offered")}
	// errSecondFactorExists: somebody was faster, e.g. in another tab.
	errSecondFactorExists = &web.UserError{Status: http.StatusConflict, Message: messages.Text("account.second_factor_exists")}
	// errNoSecondFactor: there is no code (any more) that could be removed or used.
	errNoSecondFactor = &web.UserError{Status: http.StatusConflict, Message: messages.Text("account.second_factor_missing")}
	// errSecondFactorChanged: another request has used the typed code, or the app was set up anew meanwhile.
	errSecondFactorChanged = &web.UserError{Status: http.StatusConflict, Message: messages.Text("account.second_factor_changed")}
)

// canSetUpSecondFactor reports whether a one-time code is offered to currentUser: with access to the admin or the management area.
func canSetUpSecondFactor(currentUser *auth.CurrentUser) bool {
	return currentUser.CanAny(auth.PermAdminAccess, auth.PermManagementAccess)
}

// LoadSecondFactor returns the status of the one-time code of currentUser, nil if none is set up. Errors: errLockedDuringImpersonation, and
// errSecondFactorNotOffered for an account that has none and cannot set one up either.
func (s *Service) LoadSecondFactor(ctx context.Context, currentUser *auth.CurrentUser) (*secondfactor.Status, error) {
	if currentUser.IsImpersonating() {
		return nil, errLockedDuringImpersonation
	}
	status, err := s.secondFactor.LoadStatus(ctx, currentUser.ID)
	if err == nil && status == nil && !canSetUpSecondFactor(currentUser) {
		return nil, errSecondFactorNotOffered
	}
	return status, err
}

// loadSecondFactorCard returns what the card on "Mein Konto" shows, nil if the account has no code and none is offered. During an
// impersonation it only says that it is locked.
func (s *Service) loadSecondFactorCard(ctx context.Context, currentUser *auth.CurrentUser) (*secondFactorCard, error) {
	status, err := s.LoadSecondFactor(ctx, currentUser)
	switch {
	case errors.Is(err, errSecondFactorNotOffered):
		return nil, nil
	case errors.Is(err, errLockedDuringImpersonation) && canSetUpSecondFactor(currentUser):
		return &secondFactorCard{IsLocked: true}, nil
	case errors.Is(err, errLockedDuringImpersonation):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &secondFactorCard{Status: status}, nil
}

// BeginSecondFactor returns a new QR code for currentUser, nil without APP_SECRET_KEY. Nothing is stored.
func (s *Service) BeginSecondFactor(currentUser *auth.CurrentUser) (*secondfactor.Setup, error) {
	setup, err := s.secondFactor.Begin(currentUser.User)
	if errors.Is(err, secondfactor.ErrNotAvailable) {
		return nil, nil
	}
	return setup, err
}

// ResumeSecondFactor shows the QR code of token once more after a wrong code or password. If it does not count any more, it is a new one.
func (s *Service) ResumeSecondFactor(currentUser *auth.CurrentUser, token string) (*secondfactor.Setup, error) {
	setup, err := s.secondFactor.Resume(currentUser.User, token)
	if errors.Is(err, secondfactor.ErrInvalidSetup) {
		return s.BeginSecondFactor(currentUser)
	}
	return setup, err
}

// secondFactorSetup is the form that sets up an app.
type secondFactorSetup struct {
	Token    string // secondfactor.Setup.Token
	NewCode  string // the first code of the app
	Password string // the current password
}

// SetUpSecondFactor sets up the app of currentUser, logs out all other devices and returns the recovery codes, which nobody can read again.
// The code comes before the password: it is no secret here, and a typo in it must not cost an attempt. Errors: errLockedDuringImpersonation,
// errSecondFactorNotOffered, errSecondFactorExists, secondfactor.ErrInvalidSetup, secondfactor.ErrWrongCode, those of attemptOwnPassword and of
// credentials.VerifyForSetUp that are wrong passwords, and other web.UserError.
func (s *Service) SetUpSecondFactor(ctx context.Context, currentUser *auth.CurrentUser, input secondFactorSetup) ([]string, error) {
	// 1. Who, and is there none yet?
	status, err := s.LoadSecondFactor(ctx, currentUser)
	switch {
	case err != nil:
		return nil, err
	case !canSetUpSecondFactor(currentUser):
		return nil, errSecondFactorNotOffered // a code from the time before they lost the access
	case status != nil:
		return nil, errSecondFactorExists
	}

	// 2. The app
	setup, err := s.secondFactor.VerifySetup(currentUser.User, input.Token, input.NewCode)
	if err != nil {
		return nil, err
	}

	// 3. The password, and save
	var recoveryCodes []string
	err = s.attemptOwnPassword(ctx, currentUser, func() error {
		return s.credentials.VerifyForSetUp(ctx, currentUser.User, input.Password, func(user auth.User, proof auth.PasswordProof) error {
			var err error
			recoveryCodes, err = s.secondFactor.SetUp(ctx, user, proof, setup, currentUser.SessionHash())
			return err
		})
	})
	return recoveryCodes, translateSecondFactorError(err)
}

// secondFactorChange is what somebody types to get new recovery codes or to remove the app.
type secondFactorChange struct {
	Current credentials.CurrentPassword
	Code    string // of the app, or a recovery code
}

// ReplaceRecoveryCodes returns new recovery codes for currentUser; the old ones are void. Errors: errLockedDuringImpersonation, errNoSecondFactor,
// errSecondFactorChanged, those of attemptOwnPassword, credentials.ErrInvalidCredentials, secondfactor.ErrWrongCode, credentials.ErrNoPassword
// and other web.UserError.
func (s *Service) ReplaceRecoveryCodes(ctx context.Context, currentUser *auth.CurrentUser, change secondFactorChange) ([]string, error) {
	var recoveryCodes []string
	err := s.changeSecondFactor(ctx, currentUser, change, func(user auth.User, proof auth.PasswordProof, code auth.SecondFactorProof) error {
		var err error
		recoveryCodes, err = s.secondFactor.ReplaceRecoveryCodes(ctx, user, proof, code)
		return err
	})
	return recoveryCodes, err
}

// RemoveSecondFactor removes the app of currentUser and logs out all other devices. Also for somebody who has lost the access since. Errors as with
// ReplaceRecoveryCodes.
func (s *Service) RemoveSecondFactor(ctx context.Context, currentUser *auth.CurrentUser, change secondFactorChange) error {
	return s.changeSecondFactor(ctx, currentUser, change, func(user auth.User, proof auth.PasswordProof, code auth.SecondFactorProof) error {
		return s.secondFactor.Remove(ctx, user, proof, code, currentUser.SessionHash())
	})
}

// changeSecondFactor checks the password and then the code of currentUser and calls save with both proofs. With a wrong password the code is not
// looked at. A wrong code counts as a failed attempt like a wrong password: the answer does not tell which one it was.
func (s *Service) changeSecondFactor(ctx context.Context, currentUser *auth.CurrentUser, change secondFactorChange,
	save func(user auth.User, proof auth.PasswordProof, code auth.SecondFactorProof) error) error {
	if currentUser.IsImpersonating() {
		return errLockedDuringImpersonation
	}
	status, err := s.secondFactor.LoadStatus(ctx, currentUser.ID)
	if err != nil {
		return err
	}
	if status == nil {
		return errNoSecondFactor
	}
	err = s.attemptOwnPassword(ctx, currentUser, func() error {
		return s.credentials.VerifyBeforeChange(ctx, currentUser.User, change.Current, func(user auth.User, proof auth.PasswordProof) error {
			code, err := s.secondFactor.Check(ctx, user.ID, change.Code, true)
			if err != nil {
				return err
			}
			return save(user, proof, code)
		})
	})
	return translateSecondFactorError(err)
}

// translateSecondFactorError turns what the change of a one-time code ran into into messages for the user; wrong passwords and codes and also
// nil stay as they are.
func translateSecondFactorError(err error) error {
	switch {
	case errors.Is(err, auth.ErrSecondFactorExists):
		return errSecondFactorExists
	case errors.Is(err, auth.ErrNoSecondFactor):
		return errNoSecondFactor
	case errors.Is(err, auth.ErrSecondFactorChanged):
		return errSecondFactorChanged
	}
	return translateChangeError(err)
}
