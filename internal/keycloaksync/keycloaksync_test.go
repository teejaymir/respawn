package keycloaksync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
)

// TestDiffMembers checks the add and remove sets, including duplicates and empty input.
func TestDiffMembers(t *testing.T) {
	toAdd, toRemove := diffMembers([]string{"a", "b", "b", "c"}, []string{"b", "x", "x", "c", "y"})
	if !slices.Equal(toAdd, []string{"a"}) || !slices.Equal(toRemove, []string{"x", "y"}) {
		t.Fatalf("got add=%v remove=%v", toAdd, toRemove)
	}
	toAdd, toRemove = diffMembers(nil, nil)
	if len(toAdd) != 0 || len(toRemove) != 0 {
		t.Fatalf("empty input: add=%v remove=%v", toAdd, toRemove)
	}
}

// TestPlanGroups checks matching by ID, adoption by name and deletion of strays.
func TestPlanGroups(t *testing.T) {
	roles := []auth.Role{
		{ID: 1, Name: "Orga", KeycloakGroupID: "g1"},   // matched by ID, name differs
		{ID: 2, Name: "Team"},                          // adopted by name
		{ID: 3, Name: "Gast", KeycloakGroupID: "gone"}, // stale ID, no group by that name
		{ID: 4, Name: "Alt", KeycloakGroupID: "g9"},    // matched by ID
	}
	children := []keycloak.Group{
		{ID: "g1", Name: "Orga-alt"}, {ID: "g2", Name: "Team"}, {ID: "g9", Name: "Alt"}, {ID: "g5", Name: "Fremd"},
	}
	plan := planGroups(roles, children)
	if plan.matches[1].ID != "g1" || plan.matches[2].ID != "g2" || plan.matches[4].ID != "g9" {
		t.Fatalf("matches: %+v", plan.matches)
	}
	if _, hasMatch := plan.matches[3]; hasMatch {
		t.Fatalf("role with stale ID must have no match: %+v", plan.matches)
	}
	if len(plan.groupsToDelete) != 1 || plan.groupsToDelete[0].ID != "g5" {
		t.Fatalf("groups to delete: %+v", plan.groupsToDelete)
	}
}

// TestAccountDiffers checks that the e-mail comparison ignores case and the rest does not.
func TestAccountDiffers(t *testing.T) {
	user := auth.User{IsActive: true, Profile: auth.Profile{Email: "A@x.org", FirstName: "Ann", LastName: "Lee"}}
	same := keycloak.AdminUser{Email: "a@x.org", FirstName: "Ann", LastName: "Lee", IsEnabled: true}
	if accountDiffers(user, same) {
		t.Fatal("same values must not differ")
	}
	different := same
	different.IsEnabled = false
	if !accountDiffers(user, different) {
		t.Fatal("enabled flag must differ")
	}

	// Keycloak stores the Kelvin sign as k and leaves the long s
	kelvin, longS := user, user
	kelvin.Email, longS.Email = "\u212A@x.org", "\u017F@x.org"
	withK, withS := same, same
	withK.Email, withS.Email = "k@x.org", "s@x.org"
	if accountDiffers(kelvin, withK) || !accountDiffers(longS, withS) {
		t.Fatal("only an address that Keycloak would store differently must differ")
	}

	// A self-registration waiting for its confirmation stays disabled in Keycloak
	awaiting := user
	awaiting.RequiresEmailConfirmation = true
	if !accountDiffers(awaiting, same) || accountDiffers(awaiting, different) {
		t.Fatal("an unconfirmed self-registration must be disabled in Keycloak")
	}
	if changes := changesFor(awaiting); *changes.IsEnabled || changes.IsEmailVerified != nil {
		t.Fatalf("changes for an unconfirmed account: %+v", changes)
	}

	// A confirmed address is pushed as verified, never taken back
	confirmedAt := time.Now()
	confirmed := awaiting
	confirmed.EmailConfirmedAt = &confirmedAt
	verified := same
	verified.IsEmailVerified = true
	if !accountDiffers(confirmed, same) || accountDiffers(confirmed, verified) || accountDiffers(user, verified) {
		t.Fatal("emailVerified must follow a confirmed address only")
	}
	if changes := changesFor(confirmed); !*changes.IsEnabled || changes.IsEmailVerified == nil || !*changes.IsEmailVerified {
		t.Fatalf("changes for a confirmed account: %+v", changes)
	}
}

// TestNilService checks that a nil service does nothing.
func TestNilService(t *testing.T) {
	var missing *Service
	if missing.IsConnectionUsable() {
		t.Fatal("nil service must not be usable")
	}
	if missing.GroupPath("Orga") != "" {
		t.Fatal("nil service has no group path")
	}
}

// TestMembershipDue checks who is due to join or to leave Keycloak: unlinked team members that
// may log in join, linked accounts without team role leave, the first administrator never moves.
func TestMembershipDue(t *testing.T) {
	teamRoles := []auth.Role{{Name: "crew", IsTeam: true}}
	confirmedAt := time.Now()
	testCases := []struct {
		name                  string
		user                  auth.User
		wantsToJoin, mustExit bool
	}{
		{"unlinked team member", auth.User{IsActive: true, Roles: teamRoles}, true, false},
		{"locked unlinked team member", auth.User{Roles: teamRoles}, false, false},
		{"unconfirmed registration in the team", auth.User{IsActive: true, RequiresEmailConfirmation: true, Roles: teamRoles}, false, false},
		{"confirmed registration in the team", auth.User{IsActive: true, RequiresEmailConfirmation: true, EmailConfirmedAt: &confirmedAt, Roles: teamRoles}, true, false},
		{"linked team member", auth.User{IsActive: true, KeycloakSubject: "s", Roles: teamRoles}, false, false},
		{"locked linked team member", auth.User{KeycloakSubject: "s", Roles: teamRoles}, false, false},
		{"linked participant", auth.User{IsActive: true, KeycloakSubject: "s"}, false, true},
		{"unlinked participant", auth.User{IsActive: true}, false, false},
		{"linked first administrator", auth.User{IsActive: true, IsFirstAdmin: true, KeycloakSubject: "s"}, false, false},
	}
	for _, testCase := range testCases {
		if got := isDueToJoin(testCase.user); got != testCase.wantsToJoin {
			t.Errorf("%s: isDueToJoin = %v, want %v", testCase.name, got, testCase.wantsToJoin)
		}
		if got := isDueToLeave(testCase.user); got != testCase.mustExit {
			t.Errorf("%s: isDueToLeave = %v, want %v", testCase.name, got, testCase.mustExit)
		}
	}
}

// TestPrepareUserDeletionWithoutConnection checks deleting an account while Keycloak cannot be asked. Switched off on
// purpose, nothing stands in the way; switched on but unusable (the client secret cannot be decrypted), a linked
// account must stay, because nobody could disable it in Keycloak any more.
func TestPrepareUserDeletionWithoutConnection(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	withSettings := func(settings keycloak.Settings) *Service {
		return NewService(nil, keycloak.New(nil, nil, settings, log), log)
	}
	withoutSecret := keycloak.Settings{IsEnabled: true, IssuerURL: "http://127.0.0.1:9/realms/test", ClientID: "respawn"}
	switchedOff := withoutSecret
	switchedOff.IsEnabled = false
	linked := auth.User{ID: 7, KeycloakSubject: "subject"}

	for _, testCase := range []struct {
		name    string
		service *Service
		user    auth.User
		want    error
	}{
		{"no service", nil, linked, nil},
		{"service without keycloak", NewService(nil, nil, log), linked, nil},
		{"switched off", withSettings(switchedOff), linked, nil},
		{"secret unreadable", withSettings(withoutSecret), linked, ErrUnavailable},
		{"secret unreadable, not linked", withSettings(withoutSecret), auth.User{ID: 7}, nil},
		{"secret unreadable, first administrator", withSettings(withoutSecret), auth.User{ID: 7, KeycloakSubject: "subject", IsFirstAdmin: true}, nil},
	} {
		shouldEnableAgain, err := testCase.service.PrepareUserDeletion(context.Background(), testCase.user)
		if err != testCase.want || shouldEnableAgain {
			t.Errorf("%s: %v, %v, want false, %v", testCase.name, shouldEnableAgain, err, testCase.want)
		}
	}
}

// probeOfKeycloak is a keycloak.UserCounter with a fixed answer; it counts how often it was asked.
type probeOfKeycloak struct {
	err          error
	requestCount int
}

// CountUsers is the check whether Keycloak answers at all.
func (probe *probeOfKeycloak) CountUsers(context.Context) (int, error) {
	probe.requestCount++
	return 0, probe.err
}

// TestSkipFailedEntry checks when one failed entry is only reported and when it ends the run.
func TestSkipFailedEntry(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	overdue, release := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer release()
	refused := fmt.Errorf("%w: admin API answered 500", keycloak.ErrUnavailable)
	timedOut := fmt.Errorf("%w: PUT admin API: %w", keycloak.ErrUnavailable, context.DeadlineExceeded)
	for name, testCase := range map[string]struct {
		ctx        context.Context
		errs       []error // one failed entry after the other in the same run
		probeError error
		wantStop   error // of the last entry; nil = it is skipped
		// wantProblems, wantWarnings and wantProbes are the numbers after all entries
		wantProblems, wantWarnings, wantProbes int
	}{
		"keycloak answers":                       {context.Background(), []error{refused}, nil, nil, 1, 1, 1},
		"many refusals never end the run":        {context.Background(), []error{refused, refused, refused, refused}, nil, nil, 4, 4, 4},
		"keycloak does not answer either":        {context.Background(), []error{refused}, keycloak.ErrUnavailable, refused, 0, 1, 1},
		"two timeouts and a refusal":             {context.Background(), []error{timedOut, timedOut, refused}, nil, nil, 3, 3, 3},
		"third timeout, although the probe goes": {context.Background(), []error{timedOut, refused, timedOut, timedOut}, nil, context.DeadlineExceeded, 3, 4, 3},
		"server shuts down":                      {cancelled, []error{refused}, nil, context.Canceled, 0, 0, 0},
		"time limit of a single update":          {overdue, []error{timedOut}, nil, context.DeadlineExceeded, 0, 1, 0},
	} {
		var logged strings.Builder
		service := &Service{log: slog.New(slog.NewTextHandler(&logged, nil))}
		probe := &probeOfKeycloak{err: testCase.probeError}
		var report Report
		for index, err := range testCase.errs {
			got := service.skipFailedEntry(testCase.ctx, probe, &report, failedEntry{err: err, logMessage: "updating failed",
				logAttributes: []any{"user_id", 7}, describeProblem: func() string { return "problem" }})
			isLast := index == len(testCase.errs)-1
			switch {
			case !isLast || testCase.wantStop == nil:
				if got != nil {
					t.Errorf("%s, entry %d: err = %v, want nil", name, index, got)
				}
			case !errors.Is(got, ErrUnavailable) || !errors.Is(got, testCase.wantStop):
				t.Errorf("%s, entry %d: err = %v, want ErrUnavailable with %v", name, index, got, testCase.wantStop)
			}
		}
		warnings := strings.Count(logged.String(), "keycloak sync: updating failed")
		if report.ProblemCount != testCase.wantProblems || warnings != testCase.wantWarnings || probe.requestCount != testCase.wantProbes {
			t.Errorf("%s: %d problems, %d warnings, %d probes, want %d, %d, %d", name, report.ProblemCount, warnings, probe.requestCount,
				testCase.wantProblems, testCase.wantWarnings, testCase.wantProbes)
		}
	}
}
