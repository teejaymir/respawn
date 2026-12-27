package paypal

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// ---------- Settings ----------

// validInput is a complete form that passes Validate.
func validInput() SettingsInput {
	return SettingsInput{IsEnabled: true, Mode: ModeSandbox, ClientID: "AbC-123_xyz", ClientSecret: "EF-secret_456"}
}

// TestValidate checks the field errors of the settings form.
func TestValidate(t *testing.T) {
	cases := []struct {
		name      string
		change    func(*SettingsInput)
		hasStored bool
		wantField string // "" = valid
	}{
		{"valid", func(*SettingsInput) {}, false, ""},
		{"live mode", func(input *SettingsInput) { input.Mode = ModeLive }, false, ""},
		{"unknown mode", func(input *SettingsInput) { input.Mode = "production" }, false, "mode"},
		{"empty mode", func(input *SettingsInput) { input.Mode = "" }, false, "mode"},
		{"client id required when enabled", func(input *SettingsInput) { input.ClientID = "" }, false, "client_id"},
		{"client id empty when disabled", func(input *SettingsInput) {
			input.IsEnabled = false
			input.ClientID = ""
			input.ClientSecret = ""
		}, false, ""},
		{"client id too long", func(input *SettingsInput) { input.ClientID = strings.Repeat("a", 201) }, false, "client_id"},
		{"client id with space", func(input *SettingsInput) { input.ClientID = "abc def" }, false, "client_id"},
		{"client id with line break", func(input *SettingsInput) { input.ClientID = "abc\r\nX-Evil: 1" }, false, "client_id"},
		{"secret required when enabled", func(input *SettingsInput) { input.ClientSecret = "" }, false, "client_secret"},
		{"stored secret is enough", func(input *SettingsInput) { input.ClientSecret = "" }, true, ""},
		{"removing the stored secret while enabled", func(input *SettingsInput) {
			input.ClientSecret = ""
			input.ShouldRemoveClientSecret = true
		}, true, "client_secret"},
		{"secret too long", func(input *SettingsInput) { input.ClientSecret = strings.Repeat("s", 501) }, false, "client_secret"},
		{"secret with control character", func(input *SettingsInput) { input.ClientSecret = "abc\x00def" }, false, "client_secret"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			input := validInput()
			testCase.change(&input)
			fieldErrors := input.Validate(testCase.hasStored)
			if testCase.wantField == "" {
				if len(fieldErrors) > 0 {
					t.Fatalf("expected no errors, got %v", fieldErrors)
				}
				return
			}
			if fieldErrors[testCase.wantField] == "" {
				t.Fatalf("expected an error for %q, got %v", testCase.wantField, fieldErrors)
			}
		})
	}
}

// TestNormalize checks that spaces around client ID and secret are removed.
func TestNormalize(t *testing.T) {
	input := SettingsInput{Mode: " live ", ClientID: "  abc\n", ClientSecret: "\tsecret "}
	input.Normalize()
	if input.Mode != ModeLive || input.ClientID != "abc" || input.ClientSecret != "secret" {
		t.Fatalf("unexpected normalized input %+v", input)
	}
}

// TestSettingsStates checks HasCredentials, IsUsable and Mode.
func TestSettingsStates(t *testing.T) {
	settings := Settings{IsSandbox: true, ClientID: "id"}
	if settings.HasCredentials() || settings.IsUsable() || settings.Mode() != ModeSandbox {
		t.Fatalf("without secret: unexpected state")
	}
	settings.ClientSecret = "secret"
	if !settings.HasCredentials() || settings.IsUsable() {
		t.Fatalf("switched off: unexpected state")
	}
	settings.IsEnabled, settings.IsSandbox = true, false
	if !settings.IsUsable() || settings.Mode() != ModeLive {
		t.Fatalf("switched on live: unexpected state")
	}
}

// ---------- Amounts ----------

// TestFormatAmount checks the amount format PayPal expects (dot, two decimals).
func TestFormatAmount(t *testing.T) {
	for cents, want := range map[int]string{1: "0.01", 99: "0.99", 100: "1.00", 2500: "25.00", 2550: "25.50", 100000: "1000.00"} {
		if got := FormatAmount(cents); got != want {
			t.Errorf("FormatAmount(%d) = %q, want %q", cents, got, want)
		}
	}
}

// TestParseAmount checks reading PayPal's amounts and refusing broken ones.
func TestParseAmount(t *testing.T) {
	for value, want := range map[string]int{"25.00": 2500, "25.5": 2550, "25": 2500, "0.01": 1} {
		got, err := parseAmount(value)
		if err != nil || got != want {
			t.Errorf("parseAmount(%q) = %d, %v; want %d", value, got, err, want)
		}
	}
	for _, value := range []string{"", "25.", ".50", "25.001", "-1.00", "abc", "25,00", "1.-5"} {
		if _, err := parseAmount(value); !errors.Is(err, ErrUnavailable) {
			t.Errorf("parseAmount(%q): expected ErrUnavailable, got %v", value, err)
		}
	}
}

// ---------- Errors ----------

// TestNewAPIError checks how status and issue of PayPal's error bodies become sentinel errors.
func TestNewAPIError(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"token refused", http.StatusUnauthorized, `{"error":"invalid_client","error_description":"Client Authentication failed"}`, ErrAuthentication},
		{"server error", http.StatusInternalServerError, `{"name":"INTERNAL_SERVER_ERROR"}`, ErrUnavailable},
		{"rate limit", http.StatusTooManyRequests, `{"name":"RATE_LIMIT_REACHED"}`, ErrUnavailable},
		{"not found", http.StatusNotFound, `{"name":"RESOURCE_NOT_FOUND","details":[{"issue":"INVALID_RESOURCE_ID"}]}`, ErrNotFound},
		{"not approved", 422, `{"name":"UNPROCESSABLE_ENTITY","details":[{"issue":"ORDER_NOT_APPROVED"}]}`, ErrOrderNotApproved},
		{"already captured", 422, `{"name":"UNPROCESSABLE_ENTITY","details":[{"issue":"ORDER_ALREADY_CAPTURED"}]}`, ErrAlreadyCaptured},
		{"declined", 422, `{"name":"UNPROCESSABLE_ENTITY","details":[{"issue":"INSTRUMENT_DECLINED"}]}`, ErrDeclined},
		{"payer action", 422, `{"name":"UNPROCESSABLE_ENTITY","details":[{"issue":"PAYER_ACTION_REQUIRED"}]}`, ErrDeclined},
		{"other issue", 422, `{"name":"UNPROCESSABLE_ENTITY","details":[{"issue":"CAPTURE_FULLY_REFUNDED"}]}`, ErrRejected},
		{"bad request", http.StatusBadRequest, `{"name":"INVALID_REQUEST","details":[{"issue":"MISSING_REQUIRED_PARAMETER"}]}`, ErrRejected},
		{"no json", http.StatusBadRequest, `<html>`, ErrRejected},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			apiError := newAPIError(testCase.status, []byte(testCase.body))
			if !errors.Is(apiError, testCase.want) {
				t.Fatalf("expected %v, got %v", testCase.want, apiError)
			}
		})
	}

	// The text carries name, issue, debug ID and message for the log
	apiError := newAPIError(422, []byte(`{"name":"UNPROCESSABLE_ENTITY","message":"refused","debug_id":"abc123",`+
		`"details":[{"issue":"INSTRUMENT_DECLINED"}]}`))
	for _, part := range []string{"422", "UNPROCESSABLE_ENTITY", "INSTRUMENT_DECLINED", "abc123", "refused"} {
		if !strings.Contains(apiError.Error(), part) {
			t.Errorf("error text %q lacks %q", apiError.Error(), part)
		}
	}
	tokenError := newAPIError(http.StatusUnauthorized, []byte(`{"error":"invalid_client","error_description":"Client Authentication failed"}`))
	if tokenError.Name != "invalid_client" || tokenError.Message != "Client Authentication failed" {
		t.Errorf("token error not read: %+v", tokenError)
	}
}

// TestDescribeError checks that every sentinel gets its own sentence and wrapped errors are found.
func TestDescribeError(t *testing.T) {
	sentences := map[string]bool{}
	for _, sentinel := range []error{ErrNotConfigured, ErrSecretUnreadable, ErrAuthentication, ErrUnavailable,
		ErrDeclined, ErrOrderNotApproved, ErrAlreadyCaptured, ErrNotFound, ErrUntrustedLink, ErrRejected} {
		sentence := DescribeError(sentinel)
		if sentence == "" || sentences[sentence] {
			t.Errorf("%v: empty or duplicate sentence %q", sentinel, sentence)
		}
		sentences[sentence] = true
	}
	if DescribeError(newAPIError(http.StatusServiceUnavailable, nil)) != DescribeError(ErrUnavailable) {
		t.Errorf("wrapped ErrUnavailable not recognised")
	}
}
