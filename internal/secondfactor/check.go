// Checking a typed code against the app of an account, at the login and under "Mein Konto", and what a right one permits there and in the user
// administration.

package secondfactor

import (
	"context"
	"errors"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/ratelimit"
	"respawn/internal/readablecode"
	"respawn/internal/totp"
)

// checkTimeout limits the questions to the database for one code: single rows that no save holds back from a reader.
const checkTimeout = 10 * time.Second

// Status is what "Mein Konto" and the user administration show about the app of an account.
type Status struct {
	SetUpAt           time.Time
	RecoveryCodeCount int
}

// LoadStatus returns the status of an account, nil if no app is set up.
func (s *Service) LoadStatus(ctx context.Context, userID int64) (*Status, error) {
	factor, err := s.accounts.LoadSecondFactor(ctx, userID)
	if factor == nil || err != nil {
		return nil, err
	}
	return &Status{SetUpAt: factor.CreatedAt, RecoveryCodeCount: factor.RecoveryCodeCount}, nil
}

// CheckAtLogin is Check for a login whose password was right. Without an app set up it returns the empty proof, whatever was typed: the code may
// belong to Keycloak. A missing code and one without the form of a code count for no limit here, because nobody has guessed.
// Errors: ErrCodeMissing, ErrWrongCode.
func (s *Service) CheckAtLogin(ctx context.Context, userID int64, typed string, isKnownDevice bool) (auth.SecondFactorProof, error) {
	// Before the limit, which would refuse an account whose app was removed after ten wrong codes. Also if the visitor is gone, see compare
	loadContext, cancel := detach.FromRequest(ctx, checkTimeout)
	defer cancel()
	factor, err := s.accounts.LoadSecondFactor(loadContext, userID)
	if factor == nil || err != nil {
		return auth.SecondFactorProof{}, err
	}
	if strings.TrimSpace(typed) == "" {
		return auth.SecondFactorProof{}, ErrCodeMissing
	}
	if appCode, recoveryCode := readCode(typed); appCode == "" && recoveryCode == "" {
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	proof, err := s.Check(ctx, userID, typed, isKnownDevice)
	if errors.Is(err, auth.ErrNoSecondFactor) {
		return auth.SecondFactorProof{}, nil // removed at this moment
	}
	return proof, err
}

// readCode tells which kind of code somebody has typed: six digits of the app, or a recovery code as typed. Both are "" for anything else.
func readCode(typed string) (appCode, recoveryCode string) {
	if code := totp.ReadTyped(typed); len(code) == totp.CodeLength {
		return code, ""
	}
	if len(typed) <= totp.MaxTypedLength && readablecode.HasForm(typed) {
		return "", typed
	}
	return "", ""
}

// Check compares a typed code with the app of an account: six digits are a code of the app, the form of readablecode is a recovery code. It
// uses nothing up; that happens together with what the code permits, which gets the proof. Whoever is logged in counts as a known device.
//
// Once ten wrong codes were typed within an hour, or while that many are being checked, every code is wrong, also the right one: the
// answer must not tell which it was. A right code does not clear the wrong ones: whoever guesses would get ten more with every login of the
// owner.
// Errors: ErrWrongCode, auth.ErrNoSecondFactor.
func (s *Service) Check(ctx context.Context, userID int64, typed string, isKnownDevice bool) (auth.SecondFactorProof, error) {
	attempts := s.attempts
	if isKnownDevice {
		attempts = s.knownDeviceAttempts
	}
	var proof auth.SecondFactorProof
	err := attempts.Attempt(ratelimit.AttemptKeys{Account: ratelimit.UserKey(userID)}, func() (ratelimit.AttemptOutcome, error) {
		var err error
		if proof, err = s.compare(ctx, userID, typed); errors.Is(err, ErrWrongCode) {
			return ratelimit.AttemptFailed, err
		}
		return ratelimit.AttemptNotCounted, err
	})
	if errors.Is(err, ratelimit.ErrTooManyAttempts) { // also ErrTooManyRunning, which wraps it
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	return proof, err
}

// compare is Check without the limit. It does not end with the visitor: whoever hangs up must not get out of the attempt being counted.
func (s *Service) compare(ctx context.Context, userID int64, typed string) (auth.SecondFactorProof, error) {
	ctx, cancel := detach.FromRequest(ctx, checkTimeout)
	defer cancel()
	factor, err := s.accounts.LoadSecondFactor(ctx, userID)
	if err != nil {
		return auth.SecondFactorProof{}, err
	}
	if factor == nil {
		return auth.SecondFactorProof{}, auth.ErrNoSecondFactor
	}
	appCode, recoveryCode := readCode(typed)
	switch {
	case appCode != "":
		return s.compareAppCode(userID, *factor, appCode)
	case recoveryCode == "":
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	codeHash := hashRecoveryCode(recoveryCode)
	isValid, err := s.accounts.HasRecoveryCode(ctx, factor.ID, codeHash)
	if err != nil {
		return auth.SecondFactorProof{}, err
	}
	if !isValid {
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	return auth.RecoveryCodeProof(factor.ID, codeHash), nil
}

// compareAppCode compares six digits with the app. If its secret cannot be decrypted, because APP_SECRET_KEY is another one or missing, no
// code of the app is right any more. The recovery codes still are: only their hashes are stored.
func (s *Service) compareAppCode(userID int64, factor auth.SecondFactor, code string) (auth.SecondFactorProof, error) {
	secret, err := s.box.Decrypt(factor.SecretCiphertext)
	if err != nil {
		s.log.Warn("the secret of a one-time code cannot be decrypted, only recovery codes are valid (was APP_SECRET_KEY changed?)",
			"user_id", userID, "error", err)
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	step, isCorrect := totp.Verify([]byte(secret), code, s.now(), factor.LastUsedStep)
	if !isCorrect {
		return auth.SecondFactorProof{}, ErrWrongCode
	}
	return auth.AppCodeProof(factor.ID, step), nil
}

// ReplaceRecoveryCodes returns new recovery codes for user, as loaded; the old ones are void. code is used up. There is no mail: the way in
// stays as strong as it was. Errors: auth.ErrNoSecondFactor, auth.ErrSecondFactorChanged, auth.ErrLinkChanged, auth.ErrPasswordChanged,
// auth.ErrNotFound.
func (s *Service) ReplaceRecoveryCodes(ctx context.Context, user auth.User, proof auth.PasswordProof, code auth.SecondFactorProof) ([]string, error) {
	recoveryCodes, codeHashes := newRecoveryCodes()
	if err := s.accounts.ReplaceRecoveryCodes(ctx, user, proof, code, codeHashes); err != nil {
		return nil, err
	}
	s.log.Info("recovery codes replaced", "user_id", user.ID)
	return recoveryCodes, nil
}

// Remove removes the app of user, as loaded, and ends all other sessions. A mail tells the owner. Errors as with ReplaceRecoveryCodes.
func (s *Service) Remove(ctx context.Context, user auth.User, proof auth.PasswordProof, code auth.SecondFactorProof, ownSession string) error {
	if err := s.accounts.RemoveSecondFactor(ctx, user, proof, code, ownSession); err != nil {
		return err
	}
	s.log.Info("one-time code removed", "user_id", user.ID)
	s.notify(ctx, user, changeNotice{})
	return nil
}

// RemoveForAccount removes the app of somebody who has lost it, for the user administration, and ends all sessions of the account. The caller
// checks who may do that and logs it. A mail tells the owner. Errors: auth.ErrNoSecondFactor, auth.ErrNotFound.
func (s *Service) RemoveForAccount(ctx context.Context, user auth.User) error {
	if err := s.accounts.RemoveSecondFactorForAccount(ctx, user.ID); err != nil {
		return err
	}
	s.notify(ctx, user, changeNotice{IsByOrga: true})
	return nil
}
