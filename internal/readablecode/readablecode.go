// Package readablecode creates random codes that people read, write down and type, such as "K7QF-M2XH-6RTB-4WNC", and undoes what
// happens to them on the way. Used by the setup code of a new installation (internal/account) and the recovery codes of the two-factor
// login (internal/secondfactor). The package neither stores nor compares codes: how a code is protected depends on what it opens.
package readablecode

import (
	"crypto/rand"
	"regexp"
	"strings"
)

const (
	// length is the number of characters without the hyphens. With 32 different ones that is 80 bits: nobody guesses such a code, and a
	// plain hash of it is enough to store it.
	length = 16
	// groupLength is after how many characters a hyphen follows.
	groupLength = 4
)

// spelling undoes what happens to a code that is copied by hand: spaces, missing or additional hyphens, and the digits 0 and 1, which
// the alphabet (base32: A–Z, 2–7) lacks, for the letters O and I.
var spelling = strings.NewReplacer(" ", "", "\t", "", "-", "", "0", "O", "1", "I")

// normalizedForm is what Normalize makes of every code New can create.
var normalizedForm = regexp.MustCompile(`^[A-Z2-7]{16}$`)

// New creates a random code of four groups of four characters.
func New() string {
	return Group(rand.Text()[:length])
}

// Group puts a hyphen after every four characters, so that a long text can be read and typed.
func Group(characters string) string {
	var groups []string
	for start := 0; start < len(characters); start += groupLength {
		groups = append(groups, characters[start:min(start+groupLength, len(characters))])
	}
	return strings.Join(groups, "-")
}

// Normalize returns the bare characters of a typed code in upper case. Two spellings of one code are equal afterwards.
func Normalize(typed string) string {
	return spelling.Replace(strings.ToUpper(typed))
}

// HasForm reports whether a typed text has the form of a code, however it is spelled. It says nothing about whether the code is valid.
func HasForm(typed string) bool {
	return normalizedForm.MatchString(Normalize(typed))
}
