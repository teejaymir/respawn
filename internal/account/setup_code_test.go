package account

import (
	"strings"
	"testing"
)

// TestIsSetupCodeCorrect checks which spellings of the code are accepted and that nothing else is.
func TestIsSetupCodeCorrect(t *testing.T) {
	const setupCode = "K7OF-M2XI-6RTB-4WNC"
	for _, testCase := range []struct {
		name, enteredCode string
		want              bool
	}{
		{"as in the log", setupCode, true},
		{"lower case", strings.ToLower(setupCode), true},
		{"without hyphens", "K7OFM2XI6RTB4WNC", true},
		{"spaces around and between", " K7OF M2XI 6RTB 4WNC\t", true},
		{"digits 0 and 1 for O and I", "K70F-M2X1-6RTB-4WNC", true},
		{"empty", "", false},
		{"only hyphens", "----", false},
		{"one character missing", "K7OF-M2XI-6RTB-4WN", false},
		{"one character more", setupCode + "A", false},
		{"one character different", "K7OF-M2XI-6RTB-4WND", false},
		{"only the first group", "K7OF", false},
	} {
		if got := isSetupCodeCorrect(setupCode, testCase.enteredCode); got != testCase.want {
			t.Errorf("%s: isSetupCodeCorrect(%q) = %t, want %t", testCase.name, testCase.enteredCode, got, testCase.want)
		}
	}
	if isSetupCodeCorrect("", "") {
		t.Error("an empty setup code must never match")
	}
}
