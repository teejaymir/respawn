// The second step of the login: whoever has set up a one-time code in Respawn is asked for it after the right password. What was typed in the
// first step travels to the browser and back, encrypted, so that the server has to remember nothing.

package account

import (
	"time"

	"respawn/internal/secrets"
)

const (
	// loginStepLifetime is how long the second step can be sent. Somebody may have to look for the phone; a wrong code does not extend it.
	loginStepLifetime = 10 * time.Minute
	// loginStepPurpose keeps the field of another form from being used as a login step.
	loginStepPurpose = "login-code-step"
)

// loginStep is what the second step needs of the first one. Network and known devices are not part of it: they count as they are when the code
// comes, or a step taken elsewhere would use the attempts of the browser it was shown in.
type loginStep struct {
	Email string `json:"email"`
	// Password is a []byte, because JSON would change one that is no valid UTF-8.
	Password []byte `json:"password"`
}

// newLoginStepSeal creates the seal of the login steps with key, derived from APP_SECRET_KEY; without one it is a random key, and a step shown
// before a restart expires with it.
func newLoginStepSeal(key []byte) secrets.FormSeal {
	box, err := secrets.New(secrets.KeyOrRandom(key))
	if err != nil {
		panic("account: key of the login steps: " + err.Error()) // only for a key of the wrong length, which is a programming error
	}
	return secrets.NewFormSeal(box, loginStepPurpose, loginStepLifetime)
}

// SealLoginStep returns the field that carries address and password of submission to the second step.
func (s *Service) SealLoginStep(submission loginSubmission) (string, error) {
	return s.loginStepSeal.Seal(time.Now(), loginStep{Email: submission.Email, Password: []byte(submission.Password)})
}

// OpenLoginStep returns submission with the address and the password of the field. Errors: secrets.ErrInvalid if it has expired or was changed.
func (s *Service) OpenLoginStep(sealedStep string, submission loginSubmission) (loginSubmission, error) {
	var step loginStep
	if err := s.loginStepSeal.Open(time.Now(), sealedStep, &step); err != nil {
		return loginSubmission{}, err
	}
	submission.Email, submission.Password = step.Email, string(step.Password)
	return submission, nil
}
