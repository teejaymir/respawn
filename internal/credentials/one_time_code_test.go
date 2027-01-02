package credentials

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/totp"
)

// TestKeycloakCode checks which typed codes go to Keycloak: six or eight digits, however they are spaced, and nothing else.
func TestKeycloakCode(t *testing.T) {
	for typed, want := range map[string]string{
		"123456":                "123456",
		"12345678":              "12345678",
		" 123 456 ":             "123456",
		"123-456":               "123456",
		"1 2 3 4-5 6 7 8":       "12345678",
		"000000":                "000000",
		"":                      "",
		"   ":                   "",
		"12345":                 "",
		"1234567":               "",
		"123456789":             "",
		"abcdef":                "",
		"12345a":                "",
		"+12345":                "",
		"١٢٣٤٥٦":                "", // Arabic digits, six of them
		"١٢٣":                   "", // … six bytes
		"123\t456":              "",
		"123456\n":              "",
		"123456\x00":            "",
		"12345\xff":             "",
		"123456&totp=1":         "",
		strings.Repeat("1", 64): "",
		strings.Repeat(" ", totp.MaxTypedLength-6) + "123456": "123456",
		strings.Repeat(" ", totp.MaxTypedLength-5) + "123456": "",
		strings.Repeat("1", 1<<20):                            "",
	} {
		attempt := LoginAttempt{Code: typed}
		if got := attempt.sendCode(); got != want || attempt.hasCode() != (want != "") || attempt.isCodeSent != (want != "") {
			t.Errorf("%.80q goes to Keycloak as %q, want %q (has %t, sent %t)", typed, got, want, attempt.hasCode(), attempt.isCodeSent)
		}
	}
}

// TestEndAfterCode checks that after a code has gone to Keycloak no error makes the caller check the login again, and that
// without one all stay as they are.
func TestEndAfterCode(t *testing.T) {
	internal := errors.New("database gone")
	for _, testCase := range []struct {
		err, wantAtLogin, wantAtSession error
	}{
		{nil, nil, nil},
		{auth.ErrPasswordChanged, ErrChangedAfterCode, ErrChangedAfterCode},
		{auth.ErrNotFound, ErrInvalidCredentials, ErrChangedAfterCode},
		{auth.ErrSecondFactorChanged, auth.ErrSecondFactorChanged, ErrChangedAfterCode}, // the first cannot happen: only the session uses a code up
		{ErrInvalidCredentials, ErrInvalidCredentials, ErrInvalidCredentials},
		{ErrUnavailable, ErrUnavailable, ErrUnavailable},
		{internal, internal, internal},
	} {
		if atLogin, atSession := (&LoginAttempt{}).end(testCase.err), (Login{}).SessionError(testCase.err); atLogin != testCase.err || atSession != testCase.err {
			t.Errorf("no code sent, %v: %v at the login, %v at the session", testCase.err, atLogin, atSession)
		}
		if got := (&LoginAttempt{isCodeSent: true}).end(testCase.err); got != testCase.wantAtLogin {
			t.Errorf("code sent, %v at the login: %v, want %v", testCase.err, got, testCase.wantAtLogin)
		}
		if got := (Login{isCodeSent: true}).SessionError(testCase.err); got != testCase.wantAtSession {
			t.Errorf("code sent, %v at the session: %v, want %v", testCase.err, got, testCase.wantAtSession)
		}
	}
	if !errors.Is(ErrChangedAfterCode, ErrInvalidCredentials) || errors.Is(ErrChangedAfterCode, auth.ErrPasswordChanged) {
		t.Error("ErrChangedAfterCode must count as a wrong password and not be checked again")
	}
}

// TestSecondFactorOf checks that a code proves something only if Keycloak names it and the account has one there.
func TestSecondFactorOf(t *testing.T) {
	service := &Service{log: slog.New(slog.DiscardHandler)}
	for _, isNamed := range []bool{false, true} {
		for _, hasCodeThere := range []bool{false, true} {
			proof := service.secondFactorOf(keycloak.Identity{HasProvenCode: isNamed}, hasCodeThere)
			if isProven := proof == auth.KeycloakSecondFactorProof(); isProven != (isNamed && hasCodeThere) || !isProven && !proof.IsEmpty() {
				t.Errorf("named %t, set up there %t: %+v", isNamed, hasCodeThere, proof)
			}
		}
	}
}
