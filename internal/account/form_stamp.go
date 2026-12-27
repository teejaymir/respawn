package account

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// formStampResult tells what a submitted registration stamp is worth.
type formStampResult int

const (
	// formStampValid: genuine, old enough and not expired.
	formStampValid formStampResult = iota
	// formStampTooFast: genuine, but submitted sooner than a human could fill in the form.
	formStampTooFast
	// formStampMissing: the form was sent without a stamp, e.g. by a script that never loaded it.
	formStampMissing
	// formStampExpired: genuine, but the form was open for longer than registrationStampMaxAge.
	formStampExpired
	// formStampInvalid: malformed, forged or from the future.
	formStampInvalid
)

// refusalReason is the reason of a refused stamp for the log and Admin → Sicherheit (never shown
// to the person registering).
func (result formStampResult) refusalReason() string {
	switch result {
	case formStampTooFast:
		return RefusalTooFast
	case formStampMissing:
		return RefusalStampMissing
	case formStampExpired:
		return RefusalStampExpired
	}
	return RefusalStampInvalid
}

// signFormStamp returns the signature part of a stamp for the given unix seconds.
func signFormStamp(key []byte, issuedAtSeconds string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(issuedAtSeconds))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// newFormStamp creates a stamp "<unix seconds>.<signature>" for a form shown at now. The
// signature stops bots from inventing an old stamp to skip the minimum fill time; the server
// stores nothing per form.
func newFormStamp(key []byte, now time.Time) string {
	issuedAtSeconds := strconv.FormatInt(now.Unix(), 10)
	return issuedAtSeconds + "." + signFormStamp(key, issuedAtSeconds)
}

// checkFormStamp verifies a submitted stamp: the signature must match (compared in constant
// time), the stamp must not come from the future or be older than registrationStampMaxAge,
// and at least minimumFillTime must have passed since the form was shown.
func checkFormStamp(key []byte, stamp string, now time.Time, minimumFillTime time.Duration) formStampResult {
	if stamp == "" {
		return formStampMissing
	}
	issuedAtSeconds, signature, hasSeparator := strings.Cut(stamp, ".")
	if !hasSeparator {
		return formStampInvalid
	}
	if !hmac.Equal([]byte(signature), []byte(signFormStamp(key, issuedAtSeconds))) {
		return formStampInvalid
	}
	issuedAtUnix, err := strconv.ParseInt(issuedAtSeconds, 10, 64)
	if err != nil {
		return formStampInvalid
	}
	age := now.Sub(time.Unix(issuedAtUnix, 0))
	switch {
	case age < 0:
		return formStampInvalid
	case age > registrationStampMaxAge:
		return formStampExpired
	case age < minimumFillTime:
		return formStampTooFast
	}
	return formStampValid
}
