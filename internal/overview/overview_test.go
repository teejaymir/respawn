package overview

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"respawn/internal/activity"
	"respawn/internal/auth"
	"respawn/internal/discord/gateway"
	"respawn/internal/security"
)

var testLocation = time.UTC

// testMoment is a fixed moment for the dates on the cards.
var testMoment = time.Date(2026, 12, 15, 18, 30, 0, 0, time.UTC)

// rowValue returns the value of the row with the label, or "" without one.
func rowValue(card Card, label string) string {
	for _, row := range card.Rows {
		if row.Label == label {
			return row.Value
		}
	}
	return ""
}

// TestSecurityCard: green and quiet without an active block, a warning with one, all four numbers. Published credentials decide the
// state, only a trusted address that hides visitors is worse than a published database password. An address that all visitors share counts only
// if there is nothing else, and the active blocks stay in their row.
func TestSecurityCard(t *testing.T) {
	quiet := buildSecurityCard(security.OverviewFigures{Blocks: 3, BotRejections: 2, CSPViolations: 1}, security.KnownCredentials{}, security.SharedAddress{})
	if quiet.State != StateOK || rowValue(quiet, "Aktive Sperren") != "0" || rowValue(quiet, "Sperren (24 Std.)") != "3" ||
		rowValue(quiet, "Abgewiesene Bots (24 Std.)") != "2" || rowValue(quiet, "CSP-Verstöße (24 Std.)") != "1" {
		t.Errorf("quiet card = %+v", quiet)
	}
	if blocked := buildSecurityCard(security.OverviewFigures{ActiveBlocks: 2}, security.KnownCredentials{}, security.SharedAddress{}); blocked.State != StateWarning || rowValue(blocked, "Aktive Sperren") != "2" {
		t.Errorf("card with blocks = %+v, want a warning", blocked)
	}
	if quiet.StateLabel != "keine Sperre" || quiet.LinkURL != "/admin/security" {
		t.Errorf("link = %q", quiet.LinkURL)
	}
	hidden := security.SharedAddress{Address: "10.89.0.3", Cause: security.CausePortForwarding}
	trusted := security.SharedAddress{Address: "10.89.0.3", Cause: security.CauseTrustedProxy}
	for _, test := range []struct {
		name             string
		knownCredentials security.KnownCredentials
		sharedAddress    security.SharedAddress
		activeBlocks     int
		wantState        State
		wantLabel        string
	}{
		{"nothing", security.KnownCredentials{}, security.SharedAddress{}, 0, StateOK, "keine Sperre"},
		{"only a block", security.KnownCredentials{}, security.SharedAddress{}, 1, StateWarning, "Sperren aktiv"},
		{"sample account", security.KnownCredentials{ActiveSampleAccounts: 1}, security.SharedAddress{}, 0, StateError, "bekannte Zugangsdaten"},
		{"client secret", security.KnownCredentials{IsKeycloakSecretKnown: true}, security.SharedAddress{}, 0, StateError, "bekannte Zugangsdaten"},
		{"database password", security.KnownCredentials{IsDatabasePasswordKnown: true}, security.SharedAddress{}, 0, StateWarning, "bekannte Zugangsdaten"},
		{"all of them", security.KnownCredentials{ActiveSampleAccounts: 31, IsKeycloakSecretKnown: true, IsDatabasePasswordKnown: true}, security.SharedAddress{}, 0, StateError, "bekannte Zugangsdaten"},
		{"sample account and a block", security.KnownCredentials{ActiveSampleAccounts: 1}, security.SharedAddress{}, 1, StateError, "bekannte Zugangsdaten"},
		{"database password and a block", security.KnownCredentials{IsDatabasePasswordKnown: true}, security.SharedAddress{}, 1, StateWarning, "bekannte Zugangsdaten"},
		{"shared address", security.KnownCredentials{}, hidden, 0, StateWarning, "gemeinsame Adresse"},
		{"shared address that may be normal", security.KnownCredentials{}, security.SharedAddress{Address: "203.0.113.7", Cause: security.CausePublic}, 0, StateOK, "keine Sperre"},
		{"shared address and a block", security.KnownCredentials{}, hidden, 1, StateWarning, "Sperren aktiv"},
		{"shared address and a database password", security.KnownCredentials{IsDatabasePasswordKnown: true}, hidden, 0, StateWarning, "bekannte Zugangsdaten"},
		{"trusted address", security.KnownCredentials{}, trusted, 0, StateError, "vertraute Adresse prüfen"},
		{"trusted address and a block", security.KnownCredentials{}, trusted, 1, StateError, "vertraute Adresse prüfen"},
		{"trusted address and a database password", security.KnownCredentials{IsDatabasePasswordKnown: true}, trusted, 0, StateError, "vertraute Adresse prüfen"},
		{"trusted address and a sample account", security.KnownCredentials{ActiveSampleAccounts: 1}, trusted, 0, StateError, "bekannte Zugangsdaten"},
	} {
		card := buildSecurityCard(security.OverviewFigures{ActiveBlocks: test.activeBlocks}, test.knownCredentials, test.sharedAddress)
		if card.State != test.wantState || card.StateLabel != test.wantLabel || rowValue(card, "Aktive Sperren") != number(test.activeBlocks) {
			t.Errorf("%s: %+v, want %s „%s“", test.name, card, test.wantState, test.wantLabel)
		}
	}
}

// TestActivityCard: two numbers and the hint with the window; no state (neither good nor bad).
func TestActivityCard(t *testing.T) {
	card := buildActivityCard(activity.Counts{Members: 4, Guests: 11}, activity.DefaultWindow)
	if rowValue(card, "Angemeldete Konten") != "4" || rowValue(card, "Gäste (ungefähr)") != "11" {
		t.Errorf("rows = %+v", card.Rows)
	}
	if card.StateLabel != "" || card.State != "" || !strings.Contains(card.Hint, "letzten 5 Minuten") {
		t.Errorf("state = %q/%q, hint = %q", card.State, card.StateLabel, card.Hint)
	}
}

// TestDiscordCard walks through the states of the bot.
func TestDiscordCard(t *testing.T) {
	queue := queueFigures{Waiting: 2, Dropped: 1}
	if card := buildDiscordCard(discordFigures{}, testLocation); card.State != StateOff || len(card.Rows) != 0 || card.Hint == "" {
		t.Errorf("off: %+v", card)
	}
	if card := buildDiscordCard(discordFigures{IsSecretUnreadable: true}, testLocation); card.State != StateError || !card.HasUnreadableSecret {
		t.Errorf("unreadable secret: %+v", card)
	}
	connected := buildDiscordCard(discordFigures{IsEnabled: true, GatewayState: gateway.StateConnected, ConnectedSince: testMoment, Queue: queue,
		HasLastSync: true, LastSync: syncSummary{FinishedAt: testMoment}}, testLocation)
	if connected.State != StateOK || !strings.Contains(rowValue(connected, "Bot"), "seit 15.12.2026") ||
		rowValue(connected, "Nachrichten wartend") != "2" || rowValue(connected, "Verworfen (24 Std.)") != "1" || !strings.Contains(rowValue(connected, "Letzter Abgleich"), "15.12.2026") {
		t.Errorf("connected: %+v", connected)
	}
	if card := buildDiscordCard(discordFigures{IsEnabled: true, GatewayState: gateway.StateConnecting}, testLocation); card.State != StateWarning {
		t.Errorf("connecting: %+v", card)
	}
	if card := buildDiscordCard(discordFigures{IsEnabled: true}, testLocation); card.State != StateWarning {
		t.Errorf("no session yet: %+v", card)
	}
	if card := buildDiscordCard(discordFigures{IsEnabled: true, GatewayState: gateway.StateStopped, HasFatalClose: true}, testLocation); card.State != StateError {
		t.Errorf("fatal close: %+v", card)
	}
	failedRun := buildDiscordCard(discordFigures{IsEnabled: true, GatewayState: gateway.StateConnected, ConnectedSince: testMoment,
		HasLastSync: true, LastSync: syncSummary{FinishedAt: testMoment, ProblemCount: 3, IsFailed: true}}, testLocation)
	if failedRun.State != StateWarning || !strings.Contains(rowValue(failedRun, "Letzter Abgleich"), "3 Probleme") {
		t.Errorf("failed run: %+v", failedRun)
	}
}

// TestPushAndMailCards: off, ready, and an error as soon as the last sending failed – showing the
// time of the failure but no text.
func TestPushAndMailCards(t *testing.T) {
	if card := buildPushCard(pushFigures{}, testLocation); card.State != StateOff {
		t.Errorf("push off: %+v", card)
	}
	ready := buildPushCard(pushFigures{IsEnabled: true, DeviceCount: 7}, testLocation)
	if ready.State != StateOK || rowValue(ready, "Geräte") != "7" || rowValue(ready, "Letzter Fehler") != "keiner" {
		t.Errorf("push ready: %+v", ready)
	}
	failed := buildPushCard(pushFigures{IsEnabled: true, HasLastError: true, LastErrorAt: testMoment}, testLocation)
	if failed.State != StateError || !strings.Contains(rowValue(failed, "Letzter Fehler"), "15.12.2026") {
		t.Errorf("push failed: %+v", failed)
	}
	if card := buildMailCard(mailFigures{IsEnabled: true, Queue: queueFigures{Waiting: 5}}, testLocation); card.State != StateOK ||
		rowValue(card, "Nachrichten wartend") != "5" {
		t.Errorf("mail on: %+v", card)
	}
	if card := buildMailCard(mailFigures{IsEnabled: true, HasLastError: true, LastErrorAt: testMoment}, testLocation); card.State != StateError {
		t.Errorf("mail failed: %+v", card)
	}
	if card := buildMailCard(mailFigures{IsSecretUnreadable: true}, testLocation); !card.HasUnreadableSecret {
		t.Errorf("mail unreadable: %+v", card)
	}
	// Enabled although the password is unreadable (a server without login): still no green card
	if card := buildMailCard(mailFigures{IsEnabled: true, IsSecretUnreadable: true}, testLocation); !card.HasUnreadableSecret || card.State != StateError {
		t.Errorf("mail enabled and unreadable: %+v", card)
	}
}

// TestPayPalAndKeycloakCards: mode of PayPal, account control, failed run and run with problems of Keycloak.
func TestPayPalAndKeycloakCards(t *testing.T) {
	if card := buildPayPalCard(paypalFigures{}, testLocation); card.State != StateOff {
		t.Errorf("paypal off: %+v", card)
	}
	live := buildPayPalCard(paypalFigures{IsReady: true}, testLocation)
	sandbox := buildPayPalCard(paypalFigures{IsReady: true, IsSandbox: true}, testLocation)
	if rowValue(live, "Modus") != "Live" || !strings.HasPrefix(rowValue(sandbox, "Modus"), "Sandbox") || live.State != StateOK {
		t.Errorf("paypal modes: %+v / %+v", live, sandbox)
	}
	if card := buildPayPalCard(paypalFigures{IsReady: true, HasLastError: true, LastErrorAt: testMoment}, testLocation); card.State != StateError {
		t.Errorf("paypal failed: %+v", card)
	}
	if card := buildKeycloakCard(keycloakFigures{}, testLocation); card.State != StateOff {
		t.Errorf("keycloak off: %+v", card)
	}
	on := buildKeycloakCard(keycloakFigures{IsEnabled: true, IsAccountSyncOn: true}, testLocation)
	if on.State != StateOK || rowValue(on, "Konten-Steuerung") != "an" || rowValue(on, "Letzter Abgleich") != "noch keiner" {
		t.Errorf("keycloak on: %+v", on)
	}
	if card := buildKeycloakCard(keycloakFigures{IsEnabled: true, HasLastSync: true, LastSync: syncSummary{FinishedAt: testMoment, IsFailed: true}}, testLocation); card.State != StateError {
		t.Errorf("keycloak failed run: %+v", card)
	}
	// A failed run has a problem text as well and stays red
	for isFailed, wantState := range map[bool]State{false: StateWarning, true: StateError} {
		lastSync := syncSummary{FinishedAt: testMoment, ProblemCount: 2, IsFailed: isFailed}
		if card := buildKeycloakCard(keycloakFigures{IsEnabled: true, HasLastSync: true, LastSync: lastSync}, testLocation); card.State != wantState {
			t.Errorf("keycloak run with problems, failed %v: %+v, want %s", isFailed, card, wantState)
		}
	}
}

// TestUsersCard: three numbers, no state.
func TestUsersCard(t *testing.T) {
	card := buildUsersCard(5, 2, 1)
	if rowValue(card, "Neu (7 Tage)") != "5" || rowValue(card, "Adresse unbestätigt") != "2" || rowValue(card, "Gesperrt") != "1" || card.StateLabel != "" {
		t.Errorf("users card: %+v", card)
	}
}

// TestSystemCard: version, start and theme; a warning for unreadable secrets (named) and for a missing theme.
func TestSystemCard(t *testing.T) {
	plain := buildSystemCard(systemFigures{Version: "0.3.0", StartedAt: testMoment}, testLocation)
	if rowValue(plain, "Version") != "0.3.0" || !strings.Contains(rowValue(plain, "Läuft seit"), "15.12.2026") ||
		rowValue(plain, "Aussehen") != "eingebaut" || plain.State != "" {
		t.Errorf("plain: %+v", plain)
	}
	themed := buildSystemCard(systemFigures{Version: "x", StartedAt: testMoment, ThemeName: "signal"}, testLocation)
	if rowValue(themed, "Aussehen") != "Theme „signal“" || themed.State != "" {
		t.Errorf("themed: %+v", themed)
	}
	missing := buildSystemCard(systemFigures{Version: "x", StartedAt: testMoment, ThemeName: "gone", IsThemeMissing: true}, testLocation)
	if missing.State != StateWarning || !strings.Contains(rowValue(missing, "Aussehen"), "fehlt") {
		t.Errorf("missing theme: %+v", missing)
	}
	secrets := buildSystemCard(systemFigures{Version: "x", StartedAt: testMoment, UnreadableSecretTitles: []string{"Discord", "E-Mail"}}, testLocation)
	if secrets.State != StateWarning || !strings.Contains(rowValue(secrets, "Zugangsdaten"), "Discord, E-Mail") {
		t.Errorf("unreadable secrets: %+v", secrets)
	}
}

// newTestService builds a service over the given sources, with a fixed system card.
func newTestService(sources ...source) *Service {
	return &Service{sources: sources, location: testLocation, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:        func() time.Time { return testMoment },
		readSystem: func() systemFigures { return systemFigures{Version: "test", StartedAt: testMoment} }}
}

// loaderOf returns a source function that gives the card.
func loaderOf(card Card) func(context.Context, *auth.CurrentUser, time.Time) (Card, error) {
	return func(context.Context, *auth.CurrentUser, time.Time) (Card, error) { return card, nil }
}

// TestCardsFilterByPermission: everybody gets the cards without permission and the system card, the
// others only with all their permissions, in the order of the sources.
func TestCardsFilterByPermission(t *testing.T) {
	service := newTestService(
		source{permissions: []auth.Permission{security.PermManage}, title: "A", load: loaderOf(Card{Title: "Security"})},
		source{title: "B", load: loaderOf(Card{Title: "Open"})},
		source{permissions: []auth.Permission{security.PermManage, auth.PermUsersView}, title: "C", load: loaderOf(Card{Title: "Both"})},
	)
	titlesFor := func(roles ...auth.Role) string {
		var titles []string
		for _, card := range service.Cards(context.Background(), auth.NewCurrentUser(auth.User{ID: 1, IsActive: true, Roles: roles}, nil, "")) {
			titles = append(titles, card.Title)
		}
		return strings.Join(titles, ",")
	}
	securityRole := auth.Role{ID: 2, Permissions: []auth.Permission{security.PermManage}}
	bothRole := auth.Role{ID: 3, Permissions: []auth.Permission{security.PermManage, auth.PermUsersView}}
	superuser := auth.Role{ID: 1, IsSuperuser: true}
	for _, test := range []struct {
		name  string
		roles []auth.Role
		want  string
	}{
		{"no permission", nil, "Open,System"},
		{"one of two permissions", []auth.Role{securityRole}, "Security,Open,System"},
		{"both permissions", []auth.Role{bothRole}, "Security,Open,Both,System"},
		{"administrator", []auth.Role{superuser}, "Security,Open,Both,System"},
	} {
		if got := titlesFor(test.roles...); got != test.want {
			t.Errorf("%s: cards = %q, want %q", test.name, got, test.want)
		}
	}
}

// TestCardsShowAFailedCardAndGoOn: a source that fails becomes a card that says so, the others are unaffected.
func TestCardsShowAFailedCardAndGoOn(t *testing.T) {
	service := newTestService(
		source{title: "Broken", load: func(context.Context, *auth.CurrentUser, time.Time) (Card, error) {
			return Card{}, errors.New("database down")
		}},
		source{title: "Fine", load: loaderOf(Card{Title: "Fine", State: StateOK})},
	)
	cards := service.Cards(context.Background(), auth.NewCurrentUser(auth.User{ID: 1, Roles: []auth.Role{{ID: 1, IsSuperuser: true}}}, nil, ""))
	if len(cards) != 3 || cards[0].Title != "Broken" || cards[0].State != StateError || cards[0].StateLabel != "nicht ladbar" ||
		len(cards[0].Rows) != 0 || cards[1].Title != "Fine" {
		t.Errorf("cards = %+v", cards)
	}
}

// TestSystemCardNamesUnreadableSecretsOfVisibleCards: only the cards the viewer sees count.
func TestSystemCardNamesUnreadableSecretsOfVisibleCards(t *testing.T) {
	service := newTestService(
		source{title: "x", load: loaderOf(Card{Title: "Discord", HasUnreadableSecret: true})},
		source{permissions: []auth.Permission{security.PermManage}, title: "y", load: loaderOf(Card{Title: "E-Mail", HasUnreadableSecret: true})},
	)
	cards := service.Cards(context.Background(), auth.NewCurrentUser(auth.User{ID: 1, Roles: []auth.Role{{ID: 2}}}, nil, ""))
	system := cards[len(cards)-1]
	if value := rowValue(system, "Zugangsdaten"); !strings.Contains(value, "Discord") || strings.Contains(value, "E-Mail") {
		t.Errorf("system card names %q, want only the visible Discord", value)
	}
}
