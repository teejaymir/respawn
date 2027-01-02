package security

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// ---------- Admission ----------

// TestAdmissionRepetitions checks that the same incident is admitted once and others are not
// affected; incidents without a key are never repetitions.
func TestAdmissionRepetitions(t *testing.T) {
	admission := newAdmission(100)
	key := repetitionKey(KindCSPViolation, "192.0.2.1", "script-src", "inline")
	if !admission.admits(KindCSPViolation, key) {
		t.Fatal("first incident refused")
	}
	if admission.admits(KindCSPViolation, key) {
		t.Error("repetition admitted")
	}
	if !admission.admits(KindCSPViolation, repetitionKey(KindCSPViolation, "192.0.2.2", "script-src", "inline")) {
		t.Error("same violation of another network refused")
	}
	for range 2 {
		if !admission.admits(KindLoginBlocked, "") {
			t.Error("incident without repetition key refused")
		}
	}
	if suppressed := admission.takeSuppressed(); len(suppressed) != 0 {
		t.Errorf("suppressed = %v, want none: repetitions do not count", suppressed)
	}
}

// TestAdmissionLimitPerKind checks that a flood of one kind is counted, not stored, takes no
// memory and leaves room for other kinds.
func TestAdmissionLimitPerKind(t *testing.T) {
	admission := newAdmission(3)
	admittedCount := 0
	for i := range 50 {
		if admission.admits(KindCSPViolation, repetitionKey(KindCSPViolation, fmt.Sprint(i))) {
			admittedCount++
		}
	}
	if admittedCount != 3 {
		t.Errorf("%d incidents admitted, want 3", admittedCount)
	}
	if blockedKeys := admission.repetitions.Blocked(); len(blockedKeys) != 3 {
		t.Errorf("%d repetition keys remembered, want 3", len(blockedKeys))
	}
	if !admission.admits(KindLoginBlocked, "") {
		t.Error("flood of CSP reports keeps out a blocked login")
	}
	if suppressed := admission.takeSuppressed(); len(suppressed) != 1 || suppressed[KindCSPViolation] != 47 {
		t.Errorf("suppressed = %v, want 47 CSP violations", suppressed)
	}
	if suppressed := admission.takeSuppressed(); len(suppressed) != 0 {
		t.Errorf("suppressed = %v after taking them, want none", suppressed)
	}
	admission.returnSuppressed(KindCSPViolation, 47)
	if suppressed := admission.takeSuppressed(); suppressed[KindCSPViolation] != 47 {
		t.Errorf("suppressed = %v, want the returned 47", suppressed)
	}
}

// ---------- Texts and kinds ----------

// TestCleanText checks that untrusted text is accepted by PostgreSQL, hides nothing and is cut by
// characters, not bytes.
func TestCleanText(t *testing.T) {
	cases := map[string]string{
		"lisa@example.org":              "lisa@example.org",
		"lisa\x00@example.org":          "lisa @example.org",
		"\x00\n":                        "",
		"a\r\nb\tc":                     "a  b c",
		"kaputt\xff":                    "kaputt\uFFFD",
		"gro.elpmaxe@\u202easil\u200b!": "gro.elpmaxe@ asil !",
		strings.Repeat("ä", 30):         strings.Repeat("ä", 20),
	}
	for text, want := range cases {
		got := cleanText(text, 20)
		if got != want {
			t.Errorf("cleanText(%q) = %q, want %q", text, got, want)
		}
		if !utf8.ValidString(got) || strings.ContainsRune(got, 0) || utf8.RuneCountInString(got) > 20 {
			t.Errorf("cleanText(%q) = %q is not fit for the database", text, got)
		}
	}
}

// allLimiters are the limiters of Respawn.
var allLimiters = []ratelimit.LimiterName{ratelimit.LimiterLoginPerAccount, ratelimit.LimiterLoginPerNetwork,
	ratelimit.LimiterRegistration, ratelimit.LimiterAddressLookup, ratelimit.LimiterEmailConfirmation, ratelimit.LimiterPasswordReset,
	ratelimit.LimiterPaymentLookup, ratelimit.LimiterAccountPassword, ratelimit.LimiterTeamChanges, ratelimit.LimiterSecondFactor,
	ratelimit.LimiterSecondFactorKnownDevice, ratelimit.LimiterLoginBusy, ratelimit.LimiterAccountPasswordBusy}

// TestKindOfLimiter checks that every limiter has a kind the page can filter by and treats as a
// block.
func TestKindOfLimiter(t *testing.T) {
	for _, limiter := range allLimiters {
		kind, isKnown := kindOfLimiter(limiter)
		if !isKnown || !isBlockKind(kind) || knownFilterKind(string(kind)) != kind {
			t.Errorf("limiter %s: kind %q, known %v", limiter, kind, isKnown)
		}
	}
	if kind, isKnown := kindOfLimiter("other"); isKnown {
		t.Errorf("unknown limiter has kind %q", kind)
	}
	for _, requested := range []string{"", "suppressed", "x' OR 1=1"} {
		if kind := knownFilterKind(requested); kind != "" {
			t.Errorf("knownFilterKind(%q) = %q, want all", requested, kind)
		}
	}
}

// TestWords checks that the page has words for every kind it filters by and every limiter: without
// them the templates show the code, and the question before lifting a block would be the one for mails.
func TestWords(t *testing.T) {
	renderer, err := web.NewRenderer(slog.New(slog.DiscardHandler), web.Options{Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	renderFragment := func(name string, data any) string {
		recorder := httptest.NewRecorder()
		renderer.Partial(recorder, http.StatusOK, name, data)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d", name, recorder.Code)
		}
		return strings.TrimSpace(recorder.Body.String())
	}
	for _, kind := range filterKinds {
		if words := renderFragment("admin_security_kind", kind); words == string(kind) {
			t.Errorf("kind %s has no words", kind)
		}
	}
	for _, limiter := range allLimiters {
		if words := renderFragment("admin_security_limiter", string(limiter)); words == string(limiter) {
			t.Errorf("limiter %s has no words", limiter)
		}
	}

	// The limiters of an account name the account and what they count
	for _, expected := range []struct {
		limiter              ratelimit.LimiterName
		questionWord, counts string
	}{
		{ratelimit.LimiterAccountPassword, "Passwort", "Fehlversuche"},
		{ratelimit.LimiterAccountPasswordBusy, "Passwort", "Versuche ohne Ergebnis"},
		{ratelimit.LimiterTeamChanges, "Teams", "Team-Änderungen"},
		{ratelimit.LimiterSecondFactor, "Codes", "falsche Codes"},
		{ratelimit.LimiterSecondFactorKnownDevice, "Codes", "falsche Codes"},
	} {
		row := blockRow{Limiter: string(expected.limiter), Nickname: "Lisa"}
		if question := renderFragment("admin_security_unblock_question", row); !strings.Contains(question, "das Konto „Lisa“") ||
			!strings.Contains(question, expected.questionWord) {
			t.Errorf("question before lifting a block of %s: %q", expected.limiter, question)
		}
		if unit := renderFragment("admin_security_limiter_unit", row.Limiter); unit != expected.counts {
			t.Errorf("unit of %s = %q, want %s", expected.limiter, unit, expected.counts)
		}
	}

	// A block of logins without a result names the address and the network, and says that the failures stay
	busyRow := blockRow{Limiter: string(ratelimit.LimiterLoginBusy), Email: "lisa@example.org", ClientNetwork: "192.0.2.1"}
	if question := renderFragment("admin_security_unblock_question", busyRow); !strings.Contains(question, "Sperre für „lisa@example.org“ im Netz 192.0.2.1 aufheben?") ||
		!strings.Contains(question, "Die Fehlversuche bleiben gezählt.") {
		t.Errorf("question before lifting a block of logins without a result: %q", question)
	}
	if unit := renderFragment("admin_security_limiter_unit", busyRow.Limiter); unit != "Versuche ohne Ergebnis" {
		t.Errorf("unit of logins without a result = %q", unit)
	}

	// The question for address lookups says what becomes possible again; without words of its own it would speak of mails
	row := blockRow{Limiter: string(ratelimit.LimiterAddressLookup), ClientNetwork: "192.0.2.1"}
	if question := renderFragment("admin_security_unblock_question", row); !strings.Contains(question, "Sperre für 192.0.2.1 aufheben?") ||
		!strings.Contains(question, "welche E-Mail-Adressen ein Konto haben") {
		t.Errorf("question before lifting a block of address lookups: %q", question)
	}
	if unit := renderFragment("admin_security_limiter_unit", row.Limiter); unit != "Abfragen" {
		t.Errorf("unit of address lookups = %q", unit)
	}
}

// ---------- Blocks ----------

// TestUnblockRefused checks that nobody lifts a block during an impersonation or with a made-up ID. The
// service has no database here: both have to be refused before anything is stored.
func TestUnblockRefused(t *testing.T) {
	registry := ratelimit.NewRegistry()
	service := &Service{registry: registry}
	window := ratelimit.NewWindow(1, time.Hour)
	registry.Register(ratelimit.Limiter{Name: ratelimit.LimiterAccountPassword, Window: window, Describe: ratelimit.DescribeUser})
	window.Record(ratelimit.UserKey(7))
	blockID := registry.Blocks()[0].ID

	admin := &auth.CurrentUser{User: auth.User{ID: 1}}
	impersonating := &auth.CurrentUser{User: auth.User{ID: 2}, Impersonator: &auth.User{ID: 1}}
	if err := service.unblock(t.Context(), impersonating, blockID); !errors.Is(err, errLockedDuringImpersonation) {
		t.Errorf("during an impersonation: %v, want %v", err, errLockedDuringImpersonation)
	}
	if err := service.unblock(t.Context(), admin, "made-up"); !errors.Is(err, errBlockNotFound) {
		t.Errorf("made-up ID: %v, want %v", err, errBlockNotFound)
	}
	if len(registry.Blocks()) != 1 {
		t.Error("a refused request lifted the block")
	}
}

// TestActiveBlocksOrder checks that the latest refused block comes first and used-up limits last,
// and that only the incident of the running block counts as active.
func TestActiveBlocksOrder(t *testing.T) {
	registry := ratelimit.NewRegistry()
	service := &Service{registry: registry}
	window := ratelimit.NewWindow(1, time.Hour)
	registry.Register(ratelimit.Limiter{Name: ratelimit.LimiterRegistration, Window: window, Describe: ratelimit.DescribeClientNetwork})
	window.Allow("used-up")
	for _, key := range []string{"first", "second"} {
		window.Allow(key)
		window.Allow(key)
		time.Sleep(2 * time.Millisecond) // the order is by time
	}

	blocks := service.activeBlocks()
	if len(blocks) != 3 || blocks[0].Subject.ClientNetwork != "second" || blocks[1].Subject.ClientNetwork != "first" ||
		blocks[2].Subject.ClientNetwork != "used-up" {
		t.Fatalf("blocks = %+v, want second, first, used-up", blocks)
	}
	reports := reportsOf(blocks)
	if len(reports) != 2 {
		t.Errorf("%d active reports, want 2 (nobody was refused in used-up)", len(reports))
	}
	storedAt := blocks[0].ReportedAt.Truncate(time.Microsecond) // as PostgreSQL returns it
	if !reports[reportOf("registration", "second", storedAt)] {
		t.Error("incident of the running block is not active")
	}
	if reports[reportOf("registration", "second", storedAt.Add(-time.Hour))] || reports[reportOf("registration", "first", storedAt)] {
		t.Error("an older incident or another network looks active")
	}
}
