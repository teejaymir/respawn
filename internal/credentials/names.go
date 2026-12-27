// Names of accounts created for a Keycloak user: cleaned, and with a nickname nobody has yet.

package credentials

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"respawn/internal/keycloak"
	"respawn/internal/textcheck"
	"respawn/web"
)

// maxNicknameLength is the longest nickname (same limit as auth.Profile.Validate).
const maxNicknameLength = 64

// deriveNickname proposes a nickname for a new account: the preferred user name of
// Keycloak if it is not an e-mail address and short enough, otherwise the part of the
// e-mail address before the "@". Both are cleaned (cleanNickname).
func deriveNickname(identity keycloak.Identity, email string) string {
	preferred := strings.TrimSpace(identity.PreferredUsername)
	if !strings.Contains(preferred, "@") && utf8.RuneCountInString(preferred) <= maxNicknameLength {
		if nickname := cleanNickname(preferred); nickname != "" {
			return nickname
		}
	}
	localPart, _, _ := strings.Cut(email, "@")
	if nickname := cleanNickname(web.TruncateRunes(strings.TrimSpace(localPart), maxNicknameLength)); nickname != "" {
		return nickname
	}
	return "user"
}

// cleanLine makes a name from Keycloak fit for the profile (textcheck.IsLine). Keycloak allows characters
// PostgreSQL refuses or that break the line, and nobody is there to correct a field: the login or the
// import would fail. What cannot be stored is dropped, a line break, tab or special space becomes an ordinary space.
func cleanLine(name string) string {
	cleaned := strings.Map(func(character rune) rune {
		if !textcheck.IsLine(string(character)) {
			return ' '
		}
		return character
	}, textcheck.MakeStorable(name))
	return strings.Join(strings.Fields(cleaned), " ")
}

// cleanNickname is cleanLine for a nickname, which must not contain invisible characters either
// (textcheck.IsName): they are dropped.
func cleanNickname(name string) string {
	return strings.TrimSpace(textcheck.MakeName(cleanLine(name)))
}

// numberedNickname returns the base nickname for attempt 1, "base-2", "base-3" … up to
// maxNicknameAttempts, after that the base with a random suffix. The base is shortened so
// that the result stays within the nickname limit.
func numberedNickname(base string, attempt int) string {
	if attempt <= 1 {
		return base
	}
	suffix := fmt.Sprintf("-%d", attempt)
	if attempt > maxNicknameAttempts {
		randomBytes := make([]byte, 3)
		if _, err := rand.Read(randomBytes); err != nil {
			panic("credentials: no randomness: " + err.Error())
		}
		suffix = "-" + hex.EncodeToString(randomBytes)
	}
	return textcheck.MakeName(web.TruncateRunes(base, maxNicknameLength-utf8.RuneCountInString(suffix))) + suffix
}
