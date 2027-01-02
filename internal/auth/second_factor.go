// How the second factor of a login was proven: what a session remembers about it, and what uses up the code.

package auth

import (
	"crypto/sha256"
	"errors"
)

// Values of sessions.second_factor, i.e. SecondFactorProof.kind.
const (
	factorKindAppCode      = "app_code"
	factorKindRecoveryCode = "recovery_code"
	factorKindKeycloak     = "keycloak"
)

// ErrSecondFactorExists: the account has set up a code already, e.g. in another tab. Nothing was written.
var ErrSecondFactorExists = errors.New("second factor already set up")

// ErrNoSecondFactor: the account has no code of its own (any more), so there is nothing to change or remove.
var ErrNoSecondFactor = errors.New("no second factor set up")

// ErrSecondFactorChanged: since the code was checked it was used by somebody else, or the app was set up, set up anew or removed. Nothing was
// written.
var ErrSecondFactorChanged = errors.New("second factor changed since the code was checked")

// SecondFactorProof says how somebody has proven a second factor. Like PasswordProof it can only come from whoever has
// checked it; when a code of Keycloak counts, says KeycloakSecondFactorProof. What a code permits uses it up in the same transaction
// (consumeSecondFactorInTx), and a login stores the kind with the session (Store.CreateSession). The zero value: nothing was proven.
type SecondFactorProof struct {
	kind string // the value of sessions.second_factor, "" = none
	// factorID is the app the code was checked against: another one by now makes the proof worthless.
	factorID int64
	step     int64             // of a code from the app
	codeHash [sha256.Size]byte // of a recovery code
}

// IsEmpty reports whether nothing was proven.
func (proof SecondFactorProof) IsEmpty() bool { return proof.kind == "" }

// IsRecoveryCode reports whether it was one of the recovery codes, of which there is one less afterwards.
func (proof SecondFactorProof) IsRecoveryCode() bool { return proof.kind == factorKindRecoveryCode }

// KeycloakSecondFactorProof is for a login that meets three conditions: it sent a one-time code, Keycloak says that it has checked it
// (both keycloak.Identity.HasProvenCode), and the account has a code set up there (keycloak.LoginMethods.HasCode). It takes all of them: Keycloak
// ignores a code if none is set up there, so being let in proves nothing, and with wrong reference values it names a code at every login.
func KeycloakSecondFactorProof() SecondFactorProof {
	return SecondFactorProof{kind: factorKindKeycloak}
}

// AppCodeProof is for a code of the app with the ID factorID; step is the 30-second step it belongs to (totp.Verify).
func AppCodeProof(factorID, step int64) SecondFactorProof {
	return SecondFactorProof{kind: factorKindAppCode, factorID: factorID, step: step}
}

// RecoveryCodeProof is for a recovery code that belongs to the app with the ID factorID.
func RecoveryCodeProof(factorID int64, codeHash [sha256.Size]byte) SecondFactorProof {
	return SecondFactorProof{kind: factorKindRecoveryCode, factorID: factorID, codeHash: codeHash}
}
