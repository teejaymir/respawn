package totp

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// rfcSecret is the secret of the test values in RFC 6238, appendix B (SHA-1).
var rfcSecret = []byte("12345678901234567890")

// TestCodeAt checks all SHA-1 values of RFC 6238, appendix B, cut from eight to six digits.
func TestCodeAt(t *testing.T) {
	for _, testCase := range []struct {
		unixTime int64
		want     string // the last six of the eight digits
	}{
		{59, "287082"},          // 94287082
		{1111111109, "081804"},  // 07081804
		{1111111111, "050471"},  // 14050471
		{1234567890, "005924"},  // 89005924
		{2000000000, "279037"},  // 69279037
		{20000000000, "353130"}, // 65353130
	} {
		if got := CodeAt(rfcSecret, StepAt(time.Unix(testCase.unixTime, 0))); got != testCase.want {
			t.Errorf("code at %d = %q, want %q", testCase.unixTime, got, testCase.want)
		}
	}
}

// TestVerifyWindow checks both edges of the window, at the first and at the last second of a step.
func TestVerifyWindow(t *testing.T) {
	const step = int64(41152263) // 2009-02-13
	for _, second := range []int64{0, 29} {
		now := time.Unix(step*30+second, 0)
		for offset, want := range map[int64]bool{-2: false, -1: true, 0: true, 1: true, 2: false} {
			gotStep, isCorrect := Verify(rfcSecret, CodeAt(rfcSecret, step+offset), now, 0)
			if isCorrect != want {
				t.Errorf("second %d, code of step %+d: correct = %t, want %t", second, offset, isCorrect, want)
			}
			if isCorrect && gotStep != step+offset {
				t.Errorf("second %d, code of step %+d: step = %+d", second, offset, gotStep-step)
			}
		}
	}
}

// TestVerifyUsedStep checks that a used code and all older ones are refused, and the next one is not.
func TestVerifyUsedStep(t *testing.T) {
	const step = int64(41152263)
	now := time.Unix(step*30, 0)
	for _, testCase := range []struct {
		name               string
		codeStep, lastUsed int64
		want               bool
	}{
		{"used itself", step, step, false},
		{"older than the used one", step - 1, step, false},
		{"after the used one", step + 1, step, true},
		{"current after the previous", step, step - 1, true},
		{"next one used", step, step + 1, false},
	} {
		if _, isCorrect := Verify(rfcSecret, CodeAt(rfcSecret, testCase.codeStep), now, testCase.lastUsed); isCorrect != testCase.want {
			t.Errorf("%s: correct = %t, want %t", testCase.name, isCorrect, testCase.want)
		}
	}
}

// TestVerifyRefusesOtherTexts checks texts that are no code at all.
func TestVerifyRefusesOtherTexts(t *testing.T) {
	now := time.Unix(1234567890, 0)
	for _, code := range []string{"", "5924", "005924 ", "0059240", "abcdef", strings.Repeat("0", 1000)} {
		if _, isCorrect := Verify(rfcSecret, code, now, 0); isCorrect {
			t.Errorf("Verify accepts %q", code)
		}
	}
}

// TestReadTyped checks what people type between the digits, and what is no code.
func TestReadTyped(t *testing.T) {
	for typed, want := range map[string]string{
		"123456": "123456", " 123 456 ": "123456", "123-456": "123456", "1234 5678": "12345678", "": "", " - ": "",
		"12345a": "", "１２３４５６": "", "123456\n": "", "123456\x00": "",
		"123456" + strings.Repeat(" ", 58): "123456", "123456" + strings.Repeat(" ", 59): "",
	} {
		if got := ReadTyped(typed); got != want {
			t.Errorf("ReadTyped(%q) = %q, want %q", typed, got, want)
		}
	}
}

// TestVerifyPrefersLaterStep uses a secret and a moment at which two valid steps have the same code: the later one is
// remembered, otherwise the code would be valid a second time.
func TestVerifyPrefersLaterStep(t *testing.T) {
	step := int64(1)
	for CodeAt(rfcSecret, step-1) != CodeAt(rfcSecret, step+1) {
		step++
	}
	gotStep, isCorrect := Verify(rfcSecret, CodeAt(rfcSecret, step-1), time.Unix(step*30, 0), 0)
	if !isCorrect || gotStep != step+1 {
		t.Errorf("step %d: got %d (%t), want the later one", step, gotStep, isCorrect)
	}
}

// TestNewSecret checks length, spelling and that every call gives another secret.
func TestNewSecret(t *testing.T) {
	first, second := NewSecret(), NewSecret()
	if len(first) != SecretBytes || string(first) == string(second) {
		t.Errorf("NewSecret() = %d bytes, repeated: %t", len(first), string(first) == string(second))
	}
	if got := EncodeSecret(rfcSecret); got != "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" {
		t.Errorf("EncodeSecret = %q", got)
	}
}

// TestSetupURI checks the exact text and that an app reads title and account back out of it.
func TestSetupURI(t *testing.T) {
	const query = "?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, testCase := range []struct {
		name, title, account string
		want, wantTitle      string
	}{
		{"plain", "Respawn", "admin@example.org", "Respawn:admin%40example.org" + query + "&issuer=Respawn", "Respawn"},
		{"space", "LAN im Dorf", "a@example.org", "LAN%20im%20Dorf:a%40example.org" + query + "&issuer=LAN%20im%20Dorf", "LAN im Dorf"},
		{"colon", "LAN: Dorf", "a@example.org", "LAN%20Dorf:a%40example.org" + query + "&issuer=LAN%20Dorf", "LAN Dorf"},
		{"umlaut", "Zöcker", "a@example.org", "Z%C3%B6cker:a%40example.org" + query + "&issuer=Z%C3%B6cker", "Zöcker"},
		{"ampersand and percent", "R&D 100%", "a+b@example.org", "R%26D%20100%25:a%2Bb%40example.org" + query + "&issuer=R%26D%20100%25", "R&D 100%"},
		{"slash and question mark", "a/b?c#d", "a@example.org", "a%2Fb%3Fc%23d:a%40example.org" + query + "&issuer=a%2Fb%3Fc%23d", "a/b?c#d"},
		{"no title", "", "a@example.org", "a%40example.org" + query, ""},
		{"only a colon", " : ", "a@example.org", "a%40example.org" + query, ""},
	} {
		got := SetupURI(testCase.title, testCase.account, rfcSecret)
		if got != "otpauth://totp/"+testCase.want {
			t.Errorf("%s: SetupURI = %q", testCase.name, got)
			continue
		}
		parsed, err := url.Parse(got)
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		title, account, hasTitle := strings.Cut(strings.TrimPrefix(parsed.Path, "/"), ":")
		if !hasTitle {
			title, account = "", title
		}
		if title != testCase.wantTitle || account != testCase.account || parsed.Query().Get("issuer") != testCase.wantTitle {
			t.Errorf("%s: an app reads %q, %q and issuer %q", testCase.name, title, account, parsed.Query().Get("issuer"))
		}
	}
}
