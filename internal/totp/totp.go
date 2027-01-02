// Package totp computes and checks the six-digit codes of authenticator apps (RFC 6238 with SHA-1, 30 seconds and six digits, which every
// app understands). Pure functions without database or clock of their own: internal/secondfactor keeps the secrets and remembers which
// code was used last.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	// SecretBytes is the length of a secret: the 160 bits RFC 4226 recommends, the size of a SHA-1 hash.
	SecretBytes = 20
	// CodeLength is the number of digits of a code.
	CodeLength = 6
	// StepLength is how long a code is shown.
	StepLength = 30 * time.Second

	// MaxTypedLength is how many bytes of a typed code are looked at: far more than any code needs, with spaces and hyphens.
	MaxTypedLength = 64
	// toleratedSteps is how many steps before and after the current one are valid as well: for a phone whose clock is up to
	// half a minute off and for the time it takes to type.
	toleratedSteps = 1
	// codeModulus cuts the number of RFC 4226 to CodeLength digits.
	codeModulus = 1_000_000
)

// secretEncoding is how apps expect the secret: base32 without padding.
var secretEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret creates the random secret that app and server share.
func NewSecret() []byte {
	secret := make([]byte, SecretBytes)
	rand.Read(secret) // never fails (crypto/rand)
	return secret
}

// EncodeSecret returns the secret as somebody types it into an app that cannot scan.
func EncodeSecret(secret []byte) string { return secretEncoding.EncodeToString(secret) }

// StepAt returns the number of the 30-second step of a moment, counted from 1970.
func StepAt(moment time.Time) int64 { return moment.Unix() / int64(StepLength/time.Second) }

// CodeAt computes the code of one step (RFC 4226, section 5.3).
func CodeAt(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	// The last four bits say at which byte the 31-bit number starts
	offset := sum[len(sum)-1] & 0x0f
	number := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", CodeLength, number%codeModulus)
}

// separators removes what people type between the digits.
var separators = strings.NewReplacer(" ", "", "-", "")

// ReadTyped returns the ASCII digits of a typed code without spaces and hyphens, "" if there is anything else in it or it is far too long. The
// caller decides how many digits it takes: Respawn itself always CodeLength, Keycloak six or eight.
func ReadTyped(typed string) string {
	if len(typed) > MaxTypedLength {
		return ""
	}
	digits := separators.Replace(typed)
	if strings.ContainsFunc(digits, func(character rune) bool { return character < '0' || character > '9' }) {
		return ""
	}
	return digits
}

// Verify compares a typed code with those of the previous, the current and the next step and returns the step it belongs to. Only steps
// after lastUsedStep count: a code is valid once, and so is every older one. All three steps are computed in any case and compared in
// constant time, so the duration does not tell which one matched. If the same code belongs to two of them, the later one is returned:
// remembered as used, it ends the other as well.
func Verify(secret []byte, code string, now time.Time, lastUsedStep int64) (step int64, isCorrect bool) {
	currentStep := StepAt(now)
	for candidate := currentStep - toleratedSteps; candidate <= currentStep+toleratedSteps; candidate++ {
		isMatch := subtle.ConstantTimeCompare([]byte(CodeAt(secret, candidate)), []byte(code)) == 1
		if isMatch && candidate > lastUsedStep {
			step, isCorrect = candidate, true
		}
	}
	return step, isCorrect
}

// SetupURI returns the content of the QR code an app scans: otpauth://totp/<title>:<account>?secret=…&issuer=<title>. Without a title only
// the account is named. A colon separates title and account, also percent-encoded, so the title must not contain one; it becomes a space.
func SetupURI(title, account string, secret []byte) string {
	title = strings.Join(strings.Fields(strings.ReplaceAll(title, ":", " ")), " ")
	uri := "otpauth://totp/"
	if title != "" {
		uri += escape(title) + ":"
	}
	uri += escape(account) + "?secret=" + EncodeSecret(secret)
	if title != "" {
		uri += "&issuer=" + escape(title)
	}
	return uri
}

// escape percent-encodes everything except letters, digits and "-_.~". A space becomes %20: apps show the "+" of a query as it is.
func escape(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }
