package secondfactor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/web"
)

// TestSummarizeArea checks every combination of codes: who has none for sure, for whom it is uncertain and why, and that locked accounts and those of the
// other area do not count.
func TestSummarizeArea(t *testing.T) {
	type counts struct{ withoutCode, unproven, unknown int }
	for _, testCase := range []struct {
		name       string
		hasOwnCode bool
		code       keycloakCode
		isProven   bool
		want       counts
	}{
		{"own code", true, keycloakCodeNone, false, counts{}},
		{"code in keycloak that has counted", false, keycloakCodeSetUp, true, counts{}},
		{"code in keycloak that has not counted", false, keycloakCodeSetUp, false, counts{unproven: 1}},
		{"both, counted", true, keycloakCodeSetUp, true, counts{}},
		{"both, not counted", true, keycloakCodeSetUp, false, counts{unproven: 1}},
		{"none", false, keycloakCodeNone, false, counts{withoutCode: 1}},
		{"none, the session proven by a code that is gone in keycloak", false, keycloakCodeNone, true, counts{withoutCode: 1}},
		{"keycloak silent", false, keycloakCodeUnknown, false, counts{unknown: 1}},
		{"own code, keycloak silent", true, keycloakCodeUnknown, false, counts{unknown: 1}},
	} {
		state := accountState{KeycloakCode: testCase.code, AreaAccount: auth.AreaAccount{IsActive: true, CanEnterAdmin: true, HasOwnCode: testCase.hasOwnCode, HasKeycloakProof: testCase.isProven}}
		locked := state
		locked.IsActive = false
		states := []accountState{state, locked}
		want := areaSummary{Area: auth.AreaAdmin, IsRequired: true, AccountCount: 1, WithoutCodeCount: testCase.want.withoutCode, UnprovenCount: testCase.want.unproven, UnknownCount: testCase.want.unknown}
		if got := summarizeArea(states, auth.AreaAdmin, true); got != want {
			t.Errorf("%s: %+v, want %+v", testCase.name, got, want)
		}
		if got := summarizeArea(states, auth.AreaManagement, false); got != (areaSummary{Area: auth.AreaManagement}) {
			t.Errorf("%s: counted in the other area: %+v", testCase.name, got)
		}
	}
}

// TestAccountNumbersWording checks the line of an area in singular and plural, before and after switching on, and when the reasons for uncertain accounts
// are explained.
func TestAccountNumbersWording(t *testing.T) {
	renderer, err := web.NewRenderer(slog.New(slog.DiscardHandler), web.Options{Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	const unproven, unknown = "Unsicher, weil ein Code noch nicht gezählt hat:", "Unsicher, weil Keycloak keine Auskunft gab:"
	for _, testCase := range []struct {
		summary  areaSummary
		want     string
		wantNext []string // the explanations below
	}{
		{areaSummary{AccountCount: 1}, "Das eine Konto hat einen Code.", nil},
		{areaSummary{AccountCount: 8}, "Alle 8 Konten haben einen Code.", nil},
		{areaSummary{AccountCount: 1, WithoutCodeCount: 1}, "1 von 1 Konto käme nach dem Einschalten nicht mehr hinein.", nil},
		{areaSummary{AccountCount: 8, WithoutCodeCount: 1, IsRequired: true}, "1 von 8 Konten kommt gerade nicht hinein.", nil},
		{areaSummary{AccountCount: 8, WithoutCodeCount: 2}, "2 von 8 Konten kämen nach dem Einschalten nicht mehr hinein.", nil},
		{areaSummary{AccountCount: 8, WithoutCodeCount: 2, IsRequired: true, UnknownCount: 1}, "2 von 8 Konten kommen gerade nicht hinein. Bei einem weiteren ist es unsicher.", []string{unknown}},
		{areaSummary{AccountCount: 8, WithoutCodeCount: 2, UnprovenCount: 2, UnknownCount: 1}, "2 von 8 Konten kämen nach dem Einschalten nicht mehr hinein. Bei 3 weiteren ist es unsicher.", []string{unproven, unknown}},
		{areaSummary{AccountCount: 1, UnprovenCount: 1}, "Bei dem einen Konto ist es unsicher.", []string{unproven}},
		{areaSummary{AccountCount: 8, UnprovenCount: 1}, "Bei 1 von 8 Konten ist unsicher, ob es nach dem Einschalten noch hineinkäme.", []string{unproven}},
		{areaSummary{AccountCount: 8, UnprovenCount: 1, UnknownCount: 1, IsRequired: true}, "Bei 2 von 8 Konten ist unsicher, ob sie hineinkommen.", []string{unproven, unknown}},
	} {
		testCase.summary.Area = auth.AreaManagement
		recorder := httptest.NewRecorder()
		renderer.Partial(recorder, http.StatusOK, "second_factor_accounts", accountReport{Summaries: []areaSummary{{Area: auth.AreaAdmin, AccountCount: 3}, testCase.summary}, CountedCount: 9, TotalCount: 9})
		text := strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(recorder.Body.String(), " ")), " ")
		rest, isFound := strings.CutPrefix(text, "Admin-Bereich: Alle 3 Konten haben einen Code. Verwaltung: "+testCase.want)
		if !isFound {
			t.Errorf("%+v: %q, want %q", testCase.summary, text, testCase.want)
			continue
		}
		for _, explanation := range []string{unproven, unknown} {
			if got, want := strings.Contains(rest, explanation), slices.Contains(testCase.wantNext, explanation); got != want {
				t.Errorf("%+v: explanation %q shown: %t, want %t", testCase.summary, explanation, got, want)
			}
		}
		if len(testCase.wantNext) == 0 && rest != "" {
			t.Errorf("%+v: %q follows, want nothing", testCase.summary, rest)
		}
	}

	recorder := httptest.NewRecorder()
	renderer.Partial(recorder, http.StatusOK, "second_factor_accounts", accountReport{CountedCount: 200, TotalCount: 201})
	if want := "Es gibt 201 Konten mit Zugang. Gezählt sind nur die ersten 200."; !strings.Contains(recorder.Body.String(), want) {
		t.Errorf("%q is missing in %s", want, recorder.Body)
	}
}

// fakeLoginMethods answers askLoginMethods. A subject starting with "code" has a code, one starting with "broken" gives an error.
type fakeLoginMethods struct {
	probeError              error
	asked                   atomic.Int32
	mutex                   sync.Mutex
	runningCount, peakCount int
	// onAsk runs before every answer; it may be nil.
	onAsk func()
	// onProbe runs before every answer of CountUsers; it may be nil.
	onProbe func()
}

// CountUsers is the check whether Keycloak answers at all.
func (fake *fakeLoginMethods) CountUsers(ctx context.Context) (int, error) {
	if fake.onProbe != nil {
		fake.onProbe()
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	return 0, fake.probeError
}

// LoginMethods answers by the name of the subject and notes how many questions ran at a time.
func (fake *fakeLoginMethods) LoginMethods(ctx context.Context, subject string) (keycloak.LoginMethods, error) {
	fake.asked.Add(1)
	fake.mutex.Lock()
	fake.runningCount++
	fake.peakCount = max(fake.peakCount, fake.runningCount)
	fake.mutex.Unlock()
	defer func() {
		fake.mutex.Lock()
		fake.runningCount--
		fake.mutex.Unlock()
	}()
	if fake.onAsk != nil {
		fake.onAsk()
	}
	switch {
	case ctx.Err() != nil:
		return keycloak.LoginMethods{}, ctx.Err()
	case strings.HasPrefix(subject, "broken"):
		return keycloak.LoginMethods{}, fmt.Errorf("%w: answered 500", keycloak.ErrUnavailable)
	case strings.HasPrefix(subject, "gone"):
		return keycloak.LoginMethods{}, keycloak.ErrNotFound
	}
	return keycloak.LoginMethods{HasPassword: true, HasCode: strings.HasPrefix(subject, "code")}, nil
}

// linkedAccounts returns accounts with these subjects and the IDs 1, 2, 3 …
func linkedAccounts(subjects ...string) []auth.AreaAccount {
	accounts := make([]auth.AreaAccount, len(subjects))
	for index, subject := range subjects {
		accounts[index] = auth.AreaAccount{ID: int64(index + 1), KeycloakSubject: subject}
	}
	return accounts
}

// TestAskLoginMethods checks that one refused account does not stop the others and that a missing answer never reads as "no code".
func TestAskLoginMethods(t *testing.T) {
	var log strings.Builder
	fake := &fakeLoginMethods{}
	answers := askLoginMethods(context.Background(), fake, linkedAccounts("code-a", "broken", "plain", "gone", "code-b"), slog.New(slog.NewTextHandler(&log, nil)))
	want := map[int64]keycloakCode{1: keycloakCodeSetUp, 3: keycloakCodeNone, 5: keycloakCodeSetUp}
	if !reflect.DeepEqual(answers, want) {
		t.Errorf("answers = %v, want %v", answers, want)
	}
	if lines := strings.Count(log.String(), "level=WARN"); lines != 2 || strings.Count(log.String(), "\n") != 2 {
		t.Errorf("want two warnings and nothing else, got:\n%s", log.String())
	}
	if !strings.Contains(log.String(), `msg="linked account does not exist in keycloak any more" user_id=4`) {
		t.Errorf("the log does not say which account is gone:\n%s", log.String())
	}
}

// TestAskLoginMethodsLimits checks that only a few questions run at a time. Every answer takes a second of the clock of synctest, which only goes on once all
// questions that may run at a time are running.
func TestAskLoginMethodsLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const accountCount = 5 * maxParallelQuestions
		fake := &fakeLoginMethods{onAsk: func() { time.Sleep(time.Second) }}
		answers := askLoginMethods(t.Context(), fake, linkedAccounts(make([]string, accountCount)...), slog.New(slog.DiscardHandler))
		if fake.peakCount != maxParallelQuestions || len(answers) != accountCount {
			t.Errorf("at a time: %d, want %d; answers: %d, want %d", fake.peakCount, maxParallelQuestions, len(answers), accountCount)
		}
	})
}

// TestAskLoginMethodsOutage checks that the questions stop as soon as Keycloak as a whole has failed, with one line in the log.
func TestAskLoginMethodsOutage(t *testing.T) {
	var log strings.Builder
	fake := &fakeLoginMethods{probeError: keycloak.ErrUnavailable}
	subjects := make([]string, 50)
	for index := range subjects {
		subjects[index] = "broken"
	}
	answers := askLoginMethods(context.Background(), fake, linkedAccounts(subjects...), slog.New(slog.NewTextHandler(&log, nil)))
	if asked := fake.asked.Load(); len(answers) != 0 || asked > 2*maxParallelQuestions {
		t.Errorf("%d answers, %d accounts asked", len(answers), asked)
	}
	if strings.Count(log.String(), "stopped asking") != 1 {
		t.Errorf("want one line about the outage, got:\n%s", log.String())
	}
}

// TestAskLoginMethodsAborted checks that a visitor who leaves ends the questions, without a word about Keycloak in the log.
func TestAskLoginMethodsAborted(t *testing.T) {
	var log strings.Builder
	ctx, abort := context.WithCancel(context.Background())
	fake := &fakeLoginMethods{probeError: errors.New("must not be asked")}
	var counting sync.Mutex // held while aborting, so that nobody is asked between the tenth account and the abort
	askedCount := 0
	fake.onAsk = func() {
		counting.Lock()
		defer counting.Unlock()
		if askedCount++; askedCount == 10 {
			abort()
		}
	}
	answers := askLoginMethods(ctx, fake, linkedAccounts(make([]string, 100)...), slog.New(slog.NewTextHandler(&log, nil)))
	if asked := fake.asked.Load(); len(answers) == 0 || asked < 10 || asked > 10+maxParallelQuestions {
		t.Errorf("%d answers, %d accounts asked", len(answers), asked)
	}
	if log.String() != "" {
		t.Errorf("log: %s", log.String())
	}
}

// TestAskLoginMethodsAbortedDuringProbe checks that a visitor who leaves while Keycloak is asked whether it answers at all does not look like an outage: the
// guide sends the operator to this line of the log.
func TestAskLoginMethodsAbortedDuringProbe(t *testing.T) {
	var log strings.Builder
	ctx, abort := context.WithCancel(context.Background())
	probeCount := 0
	fake := &fakeLoginMethods{onProbe: func() { probeCount++; abort() }}
	answers := askLoginMethods(ctx, fake, linkedAccounts("broken", "broken", "broken", "broken", "broken", "broken"), slog.New(slog.NewTextHandler(&log, nil)))
	if len(answers) != 0 || probeCount != 1 {
		t.Errorf("%d answers, %d probes, want none and one", len(answers), probeCount)
	}
	if log.String() != "" {
		t.Errorf("log: %s", log.String())
	}
}
