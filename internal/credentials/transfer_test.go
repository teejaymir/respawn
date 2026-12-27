package credentials

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/auth"
)

// TestReasonText checks that every reason of a transfer report has its own text, so the
// report never names a wrong reason (e.g. a taken e-mail address as a linked subject).
func TestReasonText(t *testing.T) {
	reasons := []string{reasonUnverified, reasonUnconfirmed, reasonSubjectTaken, reasonEmailTaken, reasonSubjectDiffer, reasonLocked, reasonEmailChanged,
		reasonNameRefused, reasonFailed}
	seenTexts := map[string]string{}
	for _, reason := range reasons {
		text := reasonText(reason)
		if text == "" {
			t.Errorf("reason %q has no text", reason)
		}
		if otherReason, isSeen := seenTexts[text]; isSeen {
			t.Errorf("reasons %q and %q share the text %q", reason, otherReason, text)
		}
		seenTexts[text] = reason
	}
}

// TestSkipFailedAccount checks what one failed account means for a bulk action: it is skipped, Keycloak has failed, or the
// action was cancelled, before the question whether Keycloak answers or during it.
func TestSkipFailedAccount(t *testing.T) {
	refused := errors.New("admin API answered 500")
	member := auth.User{ID: 7, Profile: auth.Profile{Email: "member@example.org"}}
	for name, testCase := range map[string]struct {
		probeStatus                   int // 0 = Keycloak answers
		isCancelled, isCancelledLater bool
		want                          error
		wantFailed, wantWarnings      int
	}{
		"keycloak answers":                {want: nil, wantFailed: 1, wantWarnings: 1},
		"keycloak does not answer either": {probeStatus: http.StatusServiceUnavailable, want: ErrUnavailable, wantWarnings: 1},
		"cancelled before":                {isCancelled: true, want: context.Canceled},
		"cancelled during the question":   {probeStatus: http.StatusServiceUnavailable, isCancelledLater: true, want: context.Canceled},
	} {
		service, fake := newKeycloakTestService(t)
		var logged strings.Builder
		service.log = slog.New(slog.NewTextHandler(&logged, nil))
		client, err := service.keycloakClient(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		if testCase.isCancelled {
			cancel()
		}
		fake.FailAdminRequests(func(_, _ string) int {
			if testCase.isCancelledLater {
				cancel()
			}
			return testCase.probeStatus
		})
		var failures FailureList
		got := service.skipFailedAccount(ctx, &bulkRun{client: client}, &failures, member, refused, "linking failed")
		cancel()
		if got != testCase.want {
			t.Errorf("%s: err = %v, want %v", name, got, testCase.want)
		}
		warnings := strings.Count(logged.String(), "linking failed")
		if failures.Failed != testCase.wantFailed || len(failures.FailedAddresses) != testCase.wantFailed || warnings != testCase.wantWarnings {
			t.Errorf("%s: %d failed, %q, %d warnings, want %d and %d", name, failures.Failed, failures.FailedAddresses, warnings,
				testCase.wantFailed, testCase.wantWarnings)
		}
	}
}

// TestImportCancelledWhileListing checks that an import cancelled while Keycloak lists its users is no outage of Keycloak.
func TestImportCancelledWhileListing(t *testing.T) {
	service, fake := newKeycloakTestService(t)
	client, err := service.keycloakClient(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, testCase := range map[string]struct {
		isCancelled bool
		want        error
	}{
		"cancelled":     {true, context.Canceled},
		"keycloak down": {false, ErrUnavailable},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		fake.FailAdminRequests(func(_, _ string) int {
			if testCase.isCancelled {
				cancel()
			}
			return http.StatusServiceUnavailable
		})
		if got := service.importUsers(ctx, &bulkRun{client: client}, false, &TransferReport{}); got != testCase.want {
			t.Errorf("%s: err = %v, want %v", name, got, testCase.want)
		}
		cancel()
	}
}
