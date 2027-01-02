package credentials

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/keycloak/keycloaktest"
)

// newKeycloakTestService returns a service that asks a fake Keycloak and has no database: enough for a login
// that ends without an account.
func newKeycloakTestService(t *testing.T) (*Service, *keycloaktest.Server) {
	t.Helper()
	fake := keycloaktest.NewServer()
	t.Cleanup(fake.Close)
	log := slog.New(slog.DiscardHandler)
	settings := keycloak.Settings{IsEnabled: true, IssuerURL: fake.IssuerURL(), ClientID: "respawn", ClientSecret: "respawn-secret"}
	return NewService(nil, nil, keycloak.New(nil, nil, settings, log), nil, nil, log), fake
}

// logInUnknown logs in with an address no account has, without looking it up in the database.
func logInUnknown(ctx context.Context, service *Service) error {
	const password = "passwort123"
	_, err := service.authenticateUnknownEmail(ctx, &LoginAttempt{Email: "nobody@example.org", Password: password}, service.keycloak.Current(), true)
	return finishRefusal(ctx, password, err)
}

// TestCancelledLoginIsAnswered checks that a visitor who gives up while Keycloak is being asked gets the same result as one who waits:
// neither does the attempt go uncounted, nor does it look like an outage, which the login would remember for everybody (account.loginGuard).
func TestCancelledLoginIsAnswered(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		answer http.HandlerFunc
		want   error
	}{
		{"wrong password", answerWith(http.StatusBadRequest, `{"error":"invalid_grant"}`), ErrInvalidCredentials},
		{"password too long", answerWith(http.StatusRequestEntityTooLarge, ""), ErrInvalidCredentials},
		{"outage", answerWith(http.StatusBadGateway, ""), ErrUnknownDuringOutage},
	} {
		// 1. The visitor leaves while the password is being checked
		service, fake := newKeycloakTestService(t)
		ctx, cancel := context.WithCancel(context.Background())
		fake.AnswerTokenRequests(func(w http.ResponseWriter, r *http.Request) {
			cancel()
			testCase.answer(w, r)
		})
		if err := logInUnknown(ctx, service); err != testCase.want {
			t.Errorf("%s, cancelled while the password was checked: %v, want %v", testCase.name, err, testCase.want)
		}

		// 2. The visitor is gone before the connection to Keycloak is set up. The next one must not suffer from it
		service, fake = newKeycloakTestService(t)
		fake.AnswerTokenRequests(testCase.answer)
		for _, name := range []string{"cancelled before the discovery", "cancelled, with a connection"} {
			if err := logInUnknown(ctx, service); err != testCase.want {
				t.Errorf("%s, %s: %v, want %v", testCase.name, name, err, testCase.want)
			}
		}
	}
}

// answerWith answers every request with this status and JSON body.
func answerWith(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

// TestAuthenticateUnknownEmailAnswers checks which answers of Keycloak are an outage for an unknown address and which
// are about what was typed, and that authenticateThroughKeycloak tells its callers the same.
func TestAuthenticateUnknownEmailAnswers(t *testing.T) {
	service, fake := newKeycloakTestService(t)
	for _, testCase := range []struct {
		name   string
		answer http.HandlerFunc
		want   error
	}{
		{"password too long", answerWith(http.StatusRequestEntityTooLarge, ""), ErrInvalidCredentials},
		{"unreadable request", answerWith(http.StatusBadRequest, ""), ErrInvalidCredentials},
		{"invalid_request", answerWith(http.StatusBadRequest, `{"error":"invalid_request"}`), ErrInvalidCredentials},
		{"wrong client secret", answerWith(http.StatusUnauthorized, `{"error":"invalid_client"}`), ErrUnknownDuringOutage},
		{"direct grants off", answerWith(http.StatusBadRequest, `{"error":"unauthorized_client"}`), ErrUnknownDuringOutage},
		{"scope missing", answerWith(http.StatusBadRequest, `{"error":"invalid_scope"}`), ErrUnknownDuringOutage},
		{"wrong password", answerWith(http.StatusBadRequest, `{"error":"invalid_grant"}`), ErrInvalidCredentials},
		{"401 of a proxy", answerWith(http.StatusUnauthorized, ""), ErrUnknownDuringOutage},
		{"403 of a proxy", answerWith(http.StatusForbidden, ""), ErrUnknownDuringOutage},
		{"realm gone", answerWith(http.StatusNotFound, ""), ErrUnknownDuringOutage},
		{"bad gateway", answerWith(http.StatusBadGateway, ""), ErrUnknownDuringOutage},
		{"connection cut", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, ErrUnknownDuringOutage},
	} {
		fake.AnswerTokenRequests(testCase.answer)
		if err := logInUnknown(context.Background(), service); err != testCase.want {
			t.Errorf("%s, unknown address: %v, want %v", testCase.name, err, testCase.want)
		}
		_, err := service.authenticateThroughKeycloak(context.Background(), nil, &LoginAttempt{Email: "team@example.org", Password: "passwort123"}, service.keycloak.Current())
		wantFromKeycloak := errNoAnswer
		if testCase.want == ErrInvalidCredentials {
			wantFromKeycloak = errRefusedUnhashed
		}
		if err != wantFromKeycloak {
			t.Errorf("%s, team member: %v, want %v", testCase.name, err, wantFromKeycloak)
		}
	}
}

// TestRefusedInputLooksLikeWrongPassword checks team members whose password only Keycloak knows: input Keycloak
// refuses must get the same answer as at an unknown address, or an endless password would tell who is in the team. A real
// outage stays one. That it takes a place for hashing as well is checked in test/e2e (testRefusedLoginInput).
func TestRefusedInputLooksLikeWrongPassword(t *testing.T) {
	service, fake := newKeycloakTestService(t)
	ctx, settings := context.Background(), service.keycloak.Current()
	attempt := &LoginAttempt{Email: "team@example.org", Password: "passwort123"}
	teamRoles := []auth.Role{{ID: 1, Name: "Team", IsTeam: true}}
	linked, unlinked := auth.User{ID: 1, KeycloakSubject: "subject", IsActive: true}, auth.User{ID: 2, IsActive: true}
	linked.Roles, unlinked.Roles = teamRoles, teamRoles

	for _, testCase := range []struct {
		name   string
		answer http.HandlerFunc
		want   error
	}{
		{"password too long", answerWith(http.StatusRequestEntityTooLarge, ""), ErrInvalidCredentials},
		{"unreadable request", answerWith(http.StatusBadRequest, ""), ErrInvalidCredentials},
		{"invalid_request", answerWith(http.StatusBadRequest, `{"error":"invalid_request"}`), ErrInvalidCredentials},
		{"realm gone", answerWith(http.StatusNotFound, ""), ErrUnavailable},
		{"bad gateway", answerWith(http.StatusBadGateway, ""), ErrUnavailable},
	} {
		fake.AnswerTokenRequests(testCase.answer)
		if _, err := service.authenticateLinked(ctx, linked, attempt, settings); !errors.Is(err, testCase.want) {
			t.Errorf("%s, linked account without copy: %v, want %v", testCase.name, err, testCase.want)
		}
		if _, err := service.authenticateLocalAccount(ctx, unlinked, attempt, settings); !errors.Is(err, testCase.want) {
			t.Errorf("%s, unlinked team member: %v, want %v", testCase.name, err, testCase.want)
		}
	}
}
