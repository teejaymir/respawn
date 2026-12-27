// E-mail addresses: which ones an account may have, and when two of them are the same mailbox. Shared by everything that asks for
// an address or compares two (accounts, sponsors, links in mails, Keycloak).

package auth

import (
	"errors"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// maxEmailBytes is the longest address (limit from RFC 5321).
const maxEmailBytes = 254

// longS (U+017F) is an old way to write a small s. It is in lower case already, but its upper case is S.
const longS = '\u017F'

// ValidateEmail checks an email address (required) – part of Validate and
// also used on its own when changing the email under "Mein Konto". Only the plain address is
// allowed – mail.ParseAddress accepts "Name <address>", but it is
// rejected here. So is a letter that would turn into another one (isLookalike). Addresses that come from Keycloak
// do not pass through here: refusing one would lock its owner out.
func ValidateEmail(email string) error {
	if email == "" {
		return errors.New(messages.Text("auth.email_required"))
	}
	if !textcheck.IsLine(email) {
		return errors.New(messages.Text("common.invalid_characters"))
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > maxEmailBytes {
		return errors.New(messages.Text("auth.email_invalid"))
	}
	if position := strings.IndexFunc(email, isLookalike); position >= 0 {
		letter, _ := utf8.DecodeRuneInString(email[position:])
		return errors.New(messages.TextWith("auth.email_letter_refused", string(letter)))
	}
	return nil
}

// isLookalike reports whether a letter is taken for another one somewhere, although it makes another mailbox. The Kelvin sign
// (U+212A) becomes a k in lower case, and so do the addresses in the unique index of users and in Keycloak: whoever has proven
// the one would be the owner of the other. The way back tells them apart, the upper case of k is K. The long s only counts
// as s where both cases are compared. Umlauts and capitals are not affected.
func isLookalike(letter rune) bool {
	return letter == longS || !hasOwnLowerCase(letter)
}

// hasOwnLowerCase reports whether the lower case of a letter belongs to it alone: it is its own, or its upper case is the letter again.
func hasOwnLowerCase(letter rune) bool {
	lower := unicode.ToLower(letter)
	return lower == letter || unicode.ToUpper(lower) == letter
}

// IsSameEmail reports whether two addresses are the same mailbox: upper and lower case make no difference, a letter that is
// only alike does (isLookalike). Such addresses are refused today, but older accounts may have one, and one from Keycloak
// may hold a long s. Ask this wherever a proof for the one address would count for the other. strings.EqualFold and lower() in SQL
// find accounts, they do not prove anything.
func IsSameEmail(first, second string) bool {
	return lowerPairs(first) == lowerPairs(second)
}

// lowerPairs puts every letter into lower case that has its own (hasOwnLowerCase), such as A or the U with diaeresis (U+00DC),
// and leaves the rest as it is.
func lowerPairs(text string) string {
	return strings.Map(func(letter rune) rune {
		if hasOwnLowerCase(letter) {
			return unicode.ToLower(letter)
		}
		return letter
	}, text)
}
