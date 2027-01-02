// Setting up an app: the secret travels to the browser and back in the form, so that opening the page stores nothing.

package secondfactor

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"respawn/internal/auth"
	"respawn/internal/readablecode"
	"respawn/internal/totp"
)

const (
	// setupLifetime is how long a QR code can be used. Somebody may have to install an app first.
	setupLifetime = 30 * time.Minute
	// setupPurpose keeps other values that are encrypted with the same key (the secrets of the settings) from being used as a setup token.
	setupPurpose = "second-factor-setup"
	// recoveryCodeCount is how many recovery codes somebody gets at a time.
	recoveryCodeCount = 10
)

var (
	// ErrNotAvailable: without APP_SECRET_KEY there is nothing to encrypt a secret with.
	ErrNotAvailable = errors.New("second factor: no APP_SECRET_KEY")
	// ErrInvalidSetup: the setup token is too old, changed, from another account or no setup token at all. It takes a new QR code.
	ErrInvalidSetup = errors.New("second factor: invalid setup token")
	// ErrWrongCode: the typed code is wrong, used up or older than the last one, or the limit against guessing is reached.
	ErrWrongCode = errors.New("second factor: wrong code")
	// ErrCodeMissing: the password of a login was right, and only the code is missing (CheckAtLogin).
	ErrCodeMissing = errors.New("second factor: code missing")
)

// Setup is what somebody needs to set up an app. Whatever contains the secret in plain text is a function: a template shows it with
// {{call …}}, but it appears neither in a dump of the template data ({{dump .}}) nor in a log line.
type Setup struct {
	QRCode func() QRCode
	// Key is the secret for typing, in groups of four characters.
	Key func() string
	// Token is the secret for the form, encrypted.
	Token string
}

// setupToken is the content of Setup.Token (secrets.FormSeal).
type setupToken struct {
	UserID int64  `json:"user_id"`
	Secret []byte `json:"secret"`
}

// ProvenSetup is a setup whose app has shown a right code (VerifySetup).
type ProvenSetup struct {
	secret []byte
	step   int64
}

// Begin creates a new secret for user. Nothing is stored. ErrNotAvailable without APP_SECRET_KEY.
func (s *Service) Begin(user auth.User) (*Setup, error) {
	if !s.IsAvailable() {
		return nil, ErrNotAvailable
	}
	token, err := s.setupSeal.Seal(s.now(), setupToken{UserID: user.ID, Secret: totp.NewSecret()})
	if err != nil {
		return nil, err
	}
	return s.Resume(user, token)
}

// Resume shows the setup of a token once more, after a wrong code or password: with a new secret the person would have to scan again.
// ErrInvalidSetup if the token does not count (any more).
func (s *Service) Resume(user auth.User, token string) (*Setup, error) {
	secret, err := s.openToken(user.ID, token)
	if err != nil {
		return nil, err
	}
	code, err := newQRCode(totp.SetupURI(s.siteTitle(), user.Email, secret))
	if err != nil {
		return nil, err
	}
	return &Setup{Token: token, QRCode: func() QRCode { return code },
		Key: func() string { return readablecode.Group(totp.EncodeSecret(secret)) }}, nil
}

// openToken returns the secret of a setup token, ErrInvalidSetup if it is not one for this account that is still valid.
func (s *Service) openToken(userID int64, token string) ([]byte, error) {
	var opened setupToken
	if err := s.setupSeal.Open(s.now(), token, &opened); err != nil || opened.UserID != userID {
		return nil, ErrInvalidSetup
	}
	return opened.Secret, nil
}

// VerifySetup checks the first code of a new app. It comes before the password and needs no limit: whoever has the form has the secret as
// well, so there is nothing to guess. Errors: ErrInvalidSetup, ErrWrongCode.
func (s *Service) VerifySetup(user auth.User, token, typed string) (ProvenSetup, error) {
	secret, err := s.openToken(user.ID, token)
	if err != nil {
		return ProvenSetup{}, err
	}
	step, isCorrect := totp.Verify(secret, totp.ReadTyped(typed), s.now(), 0)
	if !isCorrect {
		return ProvenSetup{}, ErrWrongCode
	}
	return ProvenSetup{secret: secret, step: step}, nil
}

// SetUp stores a proven app for user, as loaded, and returns the recovery codes, which nobody can read again later. All other sessions
// end. proof is that of the current password. A mail tells the owner. Errors: auth.ErrSecondFactorExists, auth.ErrLinkChanged,
// auth.ErrPasswordChanged, auth.ErrNotFound.
func (s *Service) SetUp(ctx context.Context, user auth.User, proof auth.PasswordProof, setup ProvenSetup, ownSession string) ([]string, error) {
	ciphertext, err := s.box.Encrypt(string(setup.secret))
	if err != nil {
		return nil, fmt.Errorf("encrypting the secret of an app: %w", err)
	}
	recoveryCodes, codeHashes := newRecoveryCodes()
	err = s.accounts.SetUpSecondFactor(ctx, user, proof,
		auth.NewSecondFactor{SecretCiphertext: ciphertext, UsedStep: setup.step, RecoveryCodeHashes: codeHashes}, ownSession)
	if err != nil {
		return nil, err
	}
	s.log.Info("one-time code set up", "user_id", user.ID)
	s.notify(ctx, user, changeNotice{IsSetUp: true})
	return recoveryCodes, nil
}

// newRecoveryCodes creates recovery codes and the hashes that are stored of them.
func newRecoveryCodes() (codes []string, hashes [][sha256.Size]byte) {
	for range recoveryCodeCount {
		code := readablecode.New()
		codes = append(codes, code)
		hashes = append(hashes, hashRecoveryCode(code))
	}
	return codes, hashes
}

// hashRecoveryCode returns what is stored of a recovery code, however it is spelled. It has 80 random bits, so a plain hash is enough.
func hashRecoveryCode(code string) [sha256.Size]byte {
	return sha256.Sum256([]byte(readablecode.Normalize(code)))
}
