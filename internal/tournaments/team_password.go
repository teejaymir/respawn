// Team password: generating and constant-time comparison of the password, with
// which persons join a team (registration in store_registration.go).

package tournaments

import (
	"crypto/rand"
	"crypto/subtle"
	"math/big"
	"strings"
)

// ---------- Team password ----------

// teamPasswordLength is the length of a team password in characters.
const teamPasswordLength = 8

// teamPasswordAlphabet are letters and digits without easily confused
// characters (0, O, 1, l, I), so the password can also be copied down or read out.
// 56 characters – with 8 positions 56^8 (about 10^14) possibilities, so no
// separate rate limit when joining.
const teamPasswordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789"

// GenerateTeamPassword generates a random team password from
// teamPasswordAlphabet with crypto/rand. rand.Int is uniformly distributed (unlike
// a byte modulo 56, which would favor some characters).
func GenerateTeamPassword() (string, error) {
	alphabetSize := big.NewInt(int64(len(teamPasswordAlphabet)))
	password := make([]byte, teamPasswordLength)
	for i := range password {
		index, err := rand.Int(rand.Reader, alphabetSize)
		if err != nil {
			return "", err
		}
		password[i] = teamPasswordAlphabet[index.Int64()]
	}
	return string(password), nil
}

// isTeamPasswordCorrect compares the input with the stored
// team password: leading and trailing spaces are ignored, letter case counts.
// An empty stored password (team size 1) never matches. The comparison in
// constant time does not reveal via response time how many characters match.
func isTeamPasswordCorrect(storedPassword, enteredPassword string) bool {
	enteredPassword = strings.TrimSpace(enteredPassword)
	if storedPassword == "" || enteredPassword == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(storedPassword), []byte(enteredPassword)) == 1
}
