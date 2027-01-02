// The one-time code somebody types for a login: which one goes to Keycloak, when Respawn checks it itself, and what follows from it for
// the login. Nothing tells whose code was typed: the page asks for the own one in a second step and for the one of Keycloak after a refusal, but one
// field carries both.
//
// Measured with Keycloak 26.8.1: a code is valid once. A missing, a wrong and a used one get the answer of a wrong password and count there as a
// failed login, and two of those within a second lock the account there for a minute, for every app. So a login
// asks with the same code at most once. A missing code costs one failed login there, and another one only if the account changes at that very
// moment: a login without a code is checked once more then (account.Service.LogIn).

package credentials

import (
	"context"
	"errors"
	"fmt"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
	"respawn/internal/secondfactor"
	"respawn/internal/totp"
)

// LoginAttempt is what somebody has typed to log in.
type LoginAttempt struct {
	Email    string
	Password string
	Code     string // one-time code as typed, "" = none; of Keycloak or of Respawn, or a recovery code
	// IsKnownDevice: the account has logged in there before, so it has attempts of its own (secondfactor.Service.CheckAtLogin).
	IsKnownDevice bool
	// isCodeSent: Keycloak has got the code (sendCode), so it is used up.
	isCodeSent bool
	// ownCodeUserID is the account whose own code requireOwnCode has let pass, 0 = none yet; ownCode is the proof, empty for an account
	// without a code of its own.
	ownCodeUserID int64
	ownCode       auth.SecondFactorProof
}

// CurrentPassword is what somebody who is logged in has typed to change the own password or e-mail address.
type CurrentPassword struct {
	Password string
	Code     string // one-time code as typed, "" = none
}

// keycloakCode returns the typed code as Keycloak gets it: six or eight ASCII digits. Anything else is "", as if nothing was typed: it cannot be
// a code of an app, so Keycloak never sees it.
func keycloakCode(typed string) string {
	code := totp.ReadTyped(typed)
	if len(code) != 6 && len(code) != 8 {
		return ""
	}
	return code
}

// hasCode reports whether a code was typed that Keycloak could get.
func (attempt *LoginAttempt) hasCode() bool { return keycloakCode(attempt.Code) != "" }

// sendCode returns the code for a question to Keycloak and notes that it is used up by that; "" without one.
func (attempt *LoginAttempt) sendCode() string {
	code := keycloakCode(attempt.Code)
	attempt.isCodeSent = attempt.isCodeSent || code != ""
	return code
}

// ErrChangedAfterCode: the password was right, but the account got another local hash or address or was locked before the login was
// finished, and the one-time code has gone to Keycloak already. Checking once more would only be a failed login there, so
// it takes a new login with the next code. It is an ErrInvalidCredentials and counts like one: the password may be an old one by now.
var ErrChangedAfterCode = fmt.Errorf("account changed after its one-time code was used: %w", auth.ErrInvalidCredentials)

// end turns err, with which the login rule has refused the attempt, into a final one if the caller would check the login once more
// although the code is used up. A deleted account is refused like an unknown address: its password may not have been checked yet.
func (attempt *LoginAttempt) end(err error) error {
	switch {
	case !attempt.isCodeSent:
		return err
	case errors.Is(err, auth.ErrPasswordChanged):
		return ErrChangedAfterCode
	case errors.Is(err, auth.ErrNotFound):
		return ErrInvalidCredentials
	}
	return err
}

// ErrCodeMissingAfterRefusal is a secondfactor.ErrCodeMissing of a login that Keycloak has refused before the password turned out to be right
// here (moveLocalPasswordToKeycloak). It counts as a failed login here as well: there it is one, and whoever could repeat it without a limit
// could keep the account locked for every app.
var ErrCodeMissingAfterRefusal = fmt.Errorf("refused by keycloak before: %w", secondfactor.ErrCodeMissing)

// requireOwnCode is for an account whose password has just turned out to be right: if it has set up a code in Respawn, the typed one has to be
// right as well. The proof is empty for an account without such a code. Nothing is used up here, that happens with the session
// (auth.Store.CreateSession). Errors: secondfactor.ErrCodeMissing and secondfactor.ErrWrongCode. The login page answers both with the second step,
// which tells that the password is right, so this must never be asked for one that is not checked yet or may be outdated (checkAfterRefusal).
//
// A login asks once and remembers the proof, so a second check on the way does not count a code twice.
func (s *Service) requireOwnCode(ctx context.Context, user auth.User, attempt *LoginAttempt) (auth.SecondFactorProof, error) {
	if attempt.ownCodeUserID == user.ID {
		return attempt.ownCode, nil
	}
	proof, err := s.secondFactor.CheckAtLogin(ctx, user.ID, attempt.Code, attempt.IsKnownDevice)
	if err != nil {
		return auth.SecondFactorProof{}, err
	}
	attempt.ownCodeUserID, attempt.ownCode = user.ID, proof
	return proof, nil
}

// requireCodeUnlessProven is requireOwnCode after a yes from Keycloak. If Keycloak has checked a code of its own, that is enough: the typed one
// was that one, so the own code is neither checked nor used up. provenThere is what proofFromKeycloak says about this login.
func (s *Service) requireCodeUnlessProven(ctx context.Context, user auth.User, attempt *LoginAttempt, provenThere auth.SecondFactorProof) (auth.SecondFactorProof, error) {
	if !provenThere.IsEmpty() {
		return provenThere, nil
	}
	return s.requireOwnCode(ctx, user, attempt)
}

// proofFromKeycloak returns what a login through Keycloak has proven besides the password. If Keycloak names a code, it is asked whether the
// account has one there (secondFactorOf). Without an answer nothing is proven, and that is not an error for the visitor: only the right password
// gets this far, so an answer of its own would tell. The question does not end with the visitor either, or hanging up would turn a right code into a wrong one.
func (s *Service) proofFromKeycloak(ctx context.Context, client *keycloak.Client, identity keycloak.Identity) auth.SecondFactorProof {
	if !identity.HasProvenCode {
		return auth.SecondFactorProof{}
	}
	questionContext, cancel := detach.FromRequest(ctx, keycloakQuestionTimeout)
	defer cancel()
	methods, err := client.LoginMethods(questionContext, identity.Subject)
	if err != nil {
		s.log.Warn("keycloak: checking for a one-time code failed, the login does not count as proven", "subject", identity.Subject, "error", err)
		return auth.SecondFactorProof{}
	}
	return s.secondFactorOf(identity, methods.HasCode)
}

// secondFactorOf is the rule of proofFromKeycloak for whoever knows already whether a one-time code is set up in Keycloak (hasCodeThere). With the
// reference values at the wrong steps of the flow Keycloak names a code at every login, and any six digits would replace the own code.
func (s *Service) secondFactorOf(identity keycloak.Identity, hasCodeThere bool) auth.SecondFactorProof {
	switch {
	case !identity.HasProvenCode:
		return auth.SecondFactorProof{}
	case !hasCodeThere:
		s.log.Warn("keycloak names a one-time code for an account without one, check the reference values of the login flow", "subject", identity.Subject)
		return auth.SecondFactorProof{}
	}
	return auth.KeycloakSecondFactorProof()
}
