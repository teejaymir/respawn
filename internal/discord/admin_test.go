package discord

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"respawn/internal/secrets"
	"respawn/web"
)

// TestStepErrorTranslation checks how the admin routes answer errors: Discord's sentinel
// errors become messages with fitting status codes (never a 500), a refused role request and
// a restricted administrative role get their own messages, user errors and field errors pass
// unchanged, and unknown errors stay unknown (500).
func TestStepErrorTranslation(t *testing.T) {
	handler := &Handler{log: slog.New(slog.DiscardHandler)}
	for _, test := range []struct {
		name       string
		err        error
		wantStatus int // 0 = not a *web.UserError
	}{
		{"unavailable", fmt.Errorf("%w: dial", ErrUnavailable), http.StatusServiceUnavailable},
		{"rate limited", &SessionStartLimitError{}, http.StatusServiceUnavailable},
		{"token rejected", ErrInvalidToken, http.StatusConflict},
		{"not configured", ErrNotConfigured, http.StatusConflict},
		{"not found", ErrNotFound, http.StatusConflict},
		{"no secret key", secrets.ErrNoKey, http.StatusConflict},
		{"role request refused", ErrForbidden, http.StatusConflict},
		{"administrative role", ErrAdministrativeRoleRestricted, http.StatusForbidden},
		{"user error passes", &web.UserError{Status: http.StatusTeapot, Message: "x"}, http.StatusTeapot},
		{"unknown error", errors.New("database down"), 0},
	} {
		translated := handler.userFacingError(handler.roleStepError(test.err))
		var userError *web.UserError
		isUserError := errors.As(translated, &userError)
		switch {
		case test.wantStatus == 0 && isUserError:
			t.Errorf("%s: became a user error %d, want it unchanged", test.name, userError.Status)
		case test.wantStatus != 0 && !isUserError:
			t.Errorf("%s: %v is no user error", test.name, translated)
		case test.wantStatus != 0 && (userError.Status != test.wantStatus || userError.Message == ""):
			t.Errorf("%s: status %d message %q, want status %d", test.name, userError.Status, userError.Message, test.wantStatus)
		}
	}
	fieldErrors := web.FieldErrors{"guild_id": "x"}
	var passed web.FieldErrors
	if !errors.As(handler.roleStepError(fieldErrors), &passed) {
		t.Error("field errors did not pass roleStepError")
	}
}

// TestReadRoleMappingForm checks which fields count as the choice for a Respawn role: only the exact name
// the page uses. "+2" and "02" are the same number as "2"; if they counted, the order of the map would
// decide which of two values is saved.
func TestReadRoleMappingForm(t *testing.T) {
	form := url.Values{RoleFieldName(2): {"22"}, RoleFieldName(3): {""}, "discord_role_id_+2": {"1"}, "discord_role_id_02": {"1"},
		"2": {"1"}, "discord_role_id_": {"1"}, "discord_role_id_abc": {"1"}, "other_field": {"1"}}
	request := httptest.NewRequest(http.MethodPost, adminURL+"/roles", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	input, err := readRoleMappingForm(request)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]string{2: "22", 3: ""}; !maps.Equal(input.DiscordRoleIDs, want) {
		t.Errorf("read %v, want %v", input.DiscordRoleIDs, want)
	}
}
