package account

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/internal/secondfactor"
	"respawn/internal/secrets"
)

// TestLoginStep checks that the second step brings back exactly the address and the password of the first one, and nothing else of it.
func TestLoginStep(t *testing.T) {
	key := secrets.DeriveKey([]byte("secret of the test"), "login code step")
	service := &Service{loginStepSeal: newLoginStepSeal(key)}
	first := loginSubmission{Email: "Lisa@example.org", Password: "pass\xffwört", Code: "111111", ClientIP: "192.0.2.1", KnownDevices: "first device"}
	sealedStep, err := service.SealLoginStep(first)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealedStep, "Lisa") || strings.Contains(sealedStep, "pass") {
		t.Errorf("the field shows what was typed: %s", sealedStep)
	}
	typed := loginSubmission{Email: "other@example.org", Password: "other", Code: "222222", ClientIP: "192.0.2.2", KnownDevices: "second device"}
	want := loginSubmission{Email: first.Email, Password: first.Password, Code: "222222", ClientIP: "192.0.2.2", KnownDevices: "second device"}
	if opened, err := service.OpenLoginStep(sealedStep, typed); err != nil || opened != want {
		t.Errorf("OpenLoginStep = %+v, %v, want %+v", opened, err, want)
	}

	// After a restart the step is still good with the same key, but not with a random one
	restarted := &Service{loginStepSeal: newLoginStepSeal(key)}
	if opened, err := restarted.OpenLoginStep(sealedStep, typed); err != nil || opened != want {
		t.Errorf("after a restart: %+v, %v, want %+v", opened, err, want)
	}
	withoutKey := &Service{loginStepSeal: newLoginStepSeal(nil)}
	if opened, err := withoutKey.OpenLoginStep(sealedStep, typed); !errors.Is(err, secrets.ErrInvalid) || opened != (loginSubmission{}) {
		t.Errorf("with another key: %+v, %v, want %v", opened, err, secrets.ErrInvalid)
	}
	ownStep, err := withoutKey.SealLoginStep(first)
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := withoutKey.OpenLoginStep(ownStep, typed); err != nil || opened != want {
		t.Errorf("without APP_SECRET_KEY: %+v, %v, want %+v", opened, err, want)
	}
}

// TestDescribeLoginError checks status, message and page of every error of a login: only what follows the right password leads to the second step,
// and only what says nothing against it leaves somebody there.
func TestDescribeLoginError(t *testing.T) {
	const (
		firstPage  = "first page"
		secondStep = "second step"
		samePage   = "same page"
	)
	wrongPassword := messages.TextWith("account.invalid_credentials", false)
	wrongCode := messages.Text("account.login_code_wrong")
	for _, testCase := range []struct {
		err     error
		status  int
		message string
		page    string
	}{
		{secondfactor.ErrCodeMissing, http.StatusOK, "", secondStep},
		{credentials.ErrCodeMissingAfterRefusal, http.StatusOK, "", secondStep},
		{secondfactor.ErrWrongCode, http.StatusUnauthorized, wrongCode, secondStep},
		{auth.ErrSecondFactorChanged, http.StatusUnauthorized, wrongCode, secondStep},
		{credentials.ErrInvalidCredentials, http.StatusUnauthorized, wrongPassword, firstPage},
		{credentials.ErrUnknownDuringOutage, http.StatusUnauthorized, wrongPassword, firstPage},
		{auth.ErrPasswordChanged, http.StatusUnauthorized, wrongPassword, firstPage},
		{auth.ErrNotFound, http.StatusUnauthorized, wrongPassword, firstPage},
		{credentials.ErrUserInactive, http.StatusUnauthorized, messages.Text("account.user_inactive"), firstPage},
		{credentials.ErrEmailNotConfirmed, http.StatusForbidden, messages.Text("account.email_not_confirmed"), firstPage},
		{credentials.ErrAccountNotReady, http.StatusForbidden, messages.Text("account.not_ready"), firstPage},
		{credentials.ErrChangedAfterCode, http.StatusConflict, messages.Text("account.changed_after_code"), samePage},
		{credentials.ErrUnavailable, http.StatusServiceUnavailable, messages.Text("account.login_unavailable"), samePage},
		{credentials.ErrBusy, http.StatusServiceUnavailable, credentials.ErrBusy.Message, samePage},
		{ratelimit.ErrTooManyAttempts, http.StatusTooManyRequests, messages.Text("account.too_many_attempts"), samePage},
		{ratelimit.ErrTooManyRunning, http.StatusTooManyRequests, messages.Text("account.login_crowded"), samePage},
		{ratelimit.ErrTooManyBusy, http.StatusTooManyRequests, messages.Text("account.too_many_busy_attempts"), samePage},
		{errors.New("database gone"), 0, "", firstPage},
	} {
		refusal := describeLoginError(testCase.err, false)
		page := firstPage
		switch {
		case refusal.asksCode:
			page = secondStep
		case refusal.keepsStep:
			page = samePage
		}
		if refusal.status != testCase.status || refusal.message != testCase.message || page != testCase.page {
			t.Errorf("%v: %d, %q, %s, want %d, %q, %s", testCase.err, refusal.status, refusal.message, page, testCase.status, testCase.message, testCase.page)
		}
	}
	// Only with Keycloak a refusal can mean that its code is missing
	if withKeycloak := describeLoginError(credentials.ErrInvalidCredentials, true).message; withKeycloak == wrongPassword || !strings.Contains(withKeycloak, "Code") || strings.Contains(wrongPassword, "Code") {
		t.Errorf("wrong password: %q with Keycloak, %q without", withKeycloak, wrongPassword)
	}
}
