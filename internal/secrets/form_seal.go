// A value that travels to the browser and back in a hidden field of a form, so that the server has to remember nothing in between.

package secrets

import (
	"encoding/json"
	"errors"
	"time"
)

// maxSealedLength limits what Open decrypts and what Seal creates. A seal of today is at most a few hundred characters long; a password
// that only Keycloak checks may be longer.
const maxSealedLength = 16 << 10

// errTooLongToSeal: the content does not fit into a form field that Open would take back.
var errTooLongToSeal = errors.New("secrets: too much content for a form field")

// FormSeal encrypts values for the forms of one purpose and takes them back for a limited time. Whoever has the form can neither read nor
// change them, but can send them as often as they like until they expire: what may happen only once has to be checked elsewhere.
type FormSeal struct {
	box      *Box
	purpose  string
	lifetime time.Duration
}

// sealedForm is what a sealed field contains.
type sealedForm struct {
	// Purpose keeps other values that are encrypted with the same key from being used here.
	Purpose   string          `json:"purpose"`
	ExpiresAt time.Time       `json:"expires_at"`
	Content   json.RawMessage `json:"content"`
}

// NewFormSeal creates a seal. Without a key (nil box) it seals nothing and opens nothing.
func NewFormSeal(box *Box, purpose string, lifetime time.Duration) FormSeal {
	return FormSeal{box: box, purpose: purpose, lifetime: lifetime}
}

// Seal returns content, which goes through JSON, as the value of a hidden field; it can be opened for the lifetime of the seal. ErrNoKey
// without a key. A string has to be valid UTF-8, other text belongs into a []byte: JSON would change it.
func (seal FormSeal) Seal(now time.Time, content any) (string, error) {
	encodedContent, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	form, err := json.Marshal(sealedForm{Purpose: seal.purpose, ExpiresAt: now.Add(seal.lifetime), Content: encodedContent})
	if err != nil {
		return "", err
	}
	sealed, err := seal.box.Encrypt(string(form))
	if err == nil && len(sealed) > maxSealedLength {
		return "", errTooLongToSeal
	}
	return sealed, err
}

// Open reads a field that Seal has created into content, a pointer. Everything else is ErrInvalid: changed, expired, sealed for another
// purpose or with another key.
func (seal FormSeal) Open(now time.Time, sealed string, content any) error {
	if len(sealed) > maxSealedLength {
		return ErrInvalid
	}
	decrypted, err := seal.box.Decrypt(sealed)
	if err != nil {
		return ErrInvalid
	}
	var form sealedForm
	if err := json.Unmarshal([]byte(decrypted), &form); err != nil || form.Purpose != seal.purpose || !now.Before(form.ExpiresAt) {
		return ErrInvalid
	}
	if err := json.Unmarshal(form.Content, content); err != nil {
		return ErrInvalid
	}
	return nil
}
