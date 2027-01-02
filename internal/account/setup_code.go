// The setup code: proof that whoever creates the first administrator has access to the server.

package account

import (
	"crypto/subtle"

	"respawn/internal/readablecode"
)

// isSetupCodeCorrect compares the entered code with the one of this process, however it is spelled (readablecode.Normalize). An empty
// setupCode never matches. The comparison in constant time does not reveal how many characters are right.
//
// Wrong codes need no limit: with 80 random bits nobody guesses one. A limit could lock out the operator behind the same address as an
// attacker, and without any account nobody could lift the block.
func isSetupCodeCorrect(setupCode, enteredCode string) bool {
	if setupCode == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(readablecode.Normalize(setupCode)), []byte(readablecode.Normalize(enteredCode))) == 1
}
