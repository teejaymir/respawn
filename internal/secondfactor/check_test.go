package secondfactor

import (
	"strings"
	"testing"
)

// TestReadCode checks which input is a code of the app, which a recovery code and which neither: only the first two are compared
// and count as a guess.
func TestReadCode(t *testing.T) {
	const recoveryCode = "ABCD-EFGH-JKMN-PQRS"
	for _, testCase := range []struct{ typed, wantApp, wantRecovery string }{
		{"123456", "123456", ""},
		{" 123 456 ", "123456", ""},
		{recoveryCode, "", recoveryCode},
		{"abcd efgh jkmn pqrs", "", "abcd efgh jkmn pqrs"},
		{"", "", ""},
		{"   ", "", ""},
		{"12345", "", ""},
		{"12345678", "", ""},
		{"abcdef", "", ""},
		{"١٢٣٤٥٦", "", ""},
		{recoveryCode[:14], "", ""},
		{recoveryCode + strings.Repeat(" ", 100), "", ""},
		{strings.Repeat("1", 1<<20), "", ""},
	} {
		if app, recovery := readCode(testCase.typed); app != testCase.wantApp || recovery != testCase.wantRecovery {
			t.Errorf("readCode(%.30q) = %q, %q, want %q, %q", testCase.typed, app, recovery, testCase.wantApp, testCase.wantRecovery)
		}
	}
}
