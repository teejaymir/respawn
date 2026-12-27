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
	return NewService(nil, keycloak.New(nil, nil, settings, log), nil, nil, log), fake
}

// logInUnknown logs in with an address no account has.
func logInUnknown(ctx context.Context, service *Service) error {
	_, err := service.authenticateUnknownEmail(ctx, "nobody@example.org", "passwort123", service.keycloak.Current(), true)
	return err
}

// TestCancelledLoginIsNoOutage checks that a visitor who gives up while Keycloak is being asked does not look like an
// outage: the login would remember it for everybody (account.loginGuard).
func TestCancelledLoginIsNoOutage(t *testing.T) {
	// The answer to a password never comes. Several times, because hashing afterwards may or may not notice the end
	service, fake := newKeycloakTestService(t)
	for range 10 {
		ctx, cancel := context.WithCancel(context.Background())
		fake.AnswerTokenRequests(func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			<-r.Context().Done()
		})
		if err := logInUnknown(ctx, service); err != ErrBusy {
			t.Errorf("cancelled while the password was checked: %v, want ErrBusy", err)
		}
	}

	// Already over before the connection to Keycloak is set up. The next visitor must not suffer from it
	service, _ = newKeycloakTestService(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := logInUnknown(cancelled, service); err != ErrBusy {
		t.Errorf("cancelled during the discovery: %v, want ErrBusy", err)
	}
	if err := logInUnknown(context.Background(), service); err != ErrInvalidCredentials {
		t.Errorf("next login: %v, want ErrInvalidCredentials", err)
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
// are about what was typed. authenticateThroughKeycloak itself reports both as ErrUnavailable; its callers tell them apart.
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
		_, err := service.authenticateThroughKeycloak(context.Background(), "team@example.org", "passwort123", service.keycloak.Current())
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s, team member: %v, want ErrUnavailable", testCase.name, err)
		}
	}
}

// TestRefusedInputLooksLikeWrongPassword checks team members whose password only Keycloak knows: input Keycloak
// refuses must get the same answer as at an unknown address, or an endless password would tell who is in the team. A real
// outage stays one. That the time is the same as well is checked in test/e2e (testRefusedLoginInput).
func TestRefusedInputLooksLikeWrongPassword(t *testing.T) {
	service, fake := newKeycloakTestService(t)
	ctx, settings := context.Background(), service.keycloak.Current()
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
		if _, err := service.authenticateLinked(ctx, linked, "team@example.org", "passwort123", settings); !errors.Is(err, testCase.want) {
			t.Errorf("%s, linked account without copy: %v, want %v", testCase.name, err, testCase.want)
		}
		if _, err := service.authenticateLocalAccount(ctx, unlinked, "team@example.org", "passwort123", settings); !errors.Is(err, testCase.want) {
			t.Errorf("%s, unlinked team member: %v, want %v", testCase.name, err, testCase.want)
		}
	}
}
