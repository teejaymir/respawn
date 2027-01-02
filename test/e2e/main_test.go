//go:build e2e

// Package e2e enthält die Integrationstests von Respawn: Sie starten die
// komplette Anwendung (internal/app) mit httptest gegen eine frische Datenbank und
// prüfen alle Bereiche von außen über HTTP und per SQL – die Go-Fassung der
// Bash-Regression. Build-Tag e2e, damit `go test ./...` ohne Datenbank schnell bleibt;
// gestartet wird über `make e2e` (Wegwerf-Postgres im Container).
package e2e

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // Zeitzone wie im Server-Binary eingebettet

	"github.com/jackc/pgx/v5"

	"respawn/internal/app"
	"respawn/internal/config"
	"respawn/internal/discord/discordtest"
	"respawn/internal/paypal/paypaltest"
	"respawn/internal/webpush/webpushtest"
)

// noFillTime schaltet die Mindestzeit des Registrierungsformulars in den Tests aus.
var noFillTime time.Duration

// noAnswerStep lässt die Tests nach einer gescheiterten Anmeldung nicht auf die volle Sekunde warten (testLoginAnswerTime prüft es ohne).
var noAnswerStep time.Duration

// activityWindow ist länger als ein ganzer Lauf: Sonst fällt zwischen zwei Messungen von „Gerade aktiv“ jemand
// aus dem Fenster, und die Zahlen stimmen nicht mehr.
var activityWindow = 2 * time.Hour

// testSecretKey verschlüsselt in den Tests das Keycloak-Client-Secret (nur Testschlüssel).
var testSecretKey = func() []byte {
	key, err := hex.DecodeString("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		panic(err)
	}
	return key
}()

// testSuite ist der gemeinsame Zustand, den TestMain für TestRegression vorbereitet.
var testSuite *suite

// appLog sammelt das Log der App, damit TestRegression am Ende Fehlermeldungen
// zählen kann (wie "Fehler im Log" in run_regression.sh).
var appLog = &lockedBuffer{}

// lockedBuffer ist ein Puffer, in den mehrere Goroutinen (Handler) gleichzeitig schreiben dürfen.
type lockedBuffer struct {
	mutex sync.Mutex
	text  strings.Builder
}

// Write hängt Logausgabe an (io.Writer für slog).
func (buffer *lockedBuffer) Write(data []byte) (int, error) {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.text.Write(data)
}

// String liefert das bisher gesammelte Log.
func (buffer *lockedBuffer) String() string {
	buffer.mutex.Lock()
	defer buffer.mutex.Unlock()
	return buffer.text.String()
}

// TestMain richtet die Testumgebung ein, führt die Tests aus und räumt auf.
func TestMain(m *testing.M) {
	os.Exit(runWithTestDatabase(m))
}

// runWithTestDatabase legt eine frische Datenbank mit eindeutigem Namen an, startet
// die App darauf mit httptest und löscht danach alles wieder. Liefert den Exit-Code.
func runWithTestDatabase(m *testing.M) int {
	ctx := context.Background()

	// 1. Admin-Verbindung zur Wegwerf-Postgres (nie die Dev-Datenbank!)
	adminDatabaseURL := os.Getenv("E2E_DATABASE_URL")
	if adminDatabaseURL == "" {
		fmt.Fprintln(os.Stderr, "E2E_DATABASE_URL ist nicht gesetzt – Tests über `make e2e` starten")
		return 1
	}
	adminConnection, err := pgx.Connect(ctx, adminDatabaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "verbindung zur test-postgres fehlgeschlagen:", err)
		return 1
	}
	defer adminConnection.Close(ctx)

	// 2. Frische Datenbank anlegen; der Name ist eindeutig, damit ein abgebrochener
	//    Lauf den nächsten nicht stört. Gelöscht wird mit FORCE, falls noch
	//    Verbindungen offen sind.
	testDatabaseName := fmt.Sprintf("respawn_e2e_%d", time.Now().UnixNano())
	if _, err := adminConnection.Exec(ctx, "CREATE DATABASE "+testDatabaseName); err != nil {
		fmt.Fprintln(os.Stderr, "test-datenbank anlegen fehlgeschlagen:", err)
		return 1
	}
	defer func() {
		if _, err := adminConnection.Exec(ctx, "DROP DATABASE "+testDatabaseName+" WITH (FORCE)"); err != nil {
			fmt.Fprintln(os.Stderr, "test-datenbank löschen fehlgeschlagen:", err)
		}
	}()
	testDatabaseURL, err := url.Parse(adminDatabaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "E2E_DATABASE_URL ungültig:", err)
		return 1
	}
	testDatabaseURL.Path = "/" + testDatabaseName

	// 3. Medien in ein temporäres Verzeichnis
	mediaDirectory, err := os.MkdirTemp("", "respawn-e2e-media-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "medienverzeichnis anlegen fehlgeschlagen:", err)
		return 1
	}
	defer os.RemoveAll(mediaDirectory)

	// 4. Konfiguration wie in run_regression.sh: development, keine Beispieldaten,
	//    sonst die Standardwerte aus config.Load
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		fmt.Fprintln(os.Stderr, "zeitzone laden fehlgeschlagen:", err)
		return 1
	}
	testConfig := config.Config{
		DatabaseURL:                  testDatabaseURL.String(),
		Environment:                  "development",
		Location:                     location,
		IsRegistrationOpen:           true,
		MediaDirectory:               mediaDirectory,
		TrustedProxies:               []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		SecretKey:                    testSecretKey,
		RegistrationFillTimeOverride: &noFillTime,
		LoginAnswerStepOverride:      &noAnswerStep,
		ActivityWindowOverride:       &activityWindow,
	}

	// 5. Fake-Discord vor der App starten: Die App liest die Basis-Adresse beim Start
	discordFake := discordtest.NewServer()
	defer discordFake.Close()
	testConfig.DiscordBaseURL = discordFake.URL()
	testConfig.DiscordCDNBaseURL = discordFake.CDNURL()
	// Fake-PayPal ebenso: Nie echtes PayPal, auch die Bezahl-Links zeigen auf den Fake
	paypalFake := paypaltest.NewServer()
	defer paypalFake.Close()
	testConfig.PayPalBaseURL = paypalFake.URL()
	// Fake-Push-Dienst ebenso: Er ist der einzige erreichbare Push-Dienst, nie ein echter. Unter
	// *.push.invalid antwortet niemand (RFC 6761): So sieht ein Gerät mit erfundenem Host aus
	pushFake := webpushtest.NewServer()
	defer pushFake.Close()
	testConfig.WebPushTestHosts = []string{pushFake.Host(), "*.push.invalid"}

	// 6. App starten; Close vor dem Löschen der Datenbank (defer läuft rückwärts)
	appLogger := slog.New(slog.NewTextHandler(appLog, nil))
	application, err := app.New(ctx, testConfig, appLogger)
	if err != nil {
		fmt.Fprintln(os.Stderr, "app starten fehlgeschlagen:", err)
		return 1
	}
	defer application.Close()
	testServer := httptest.NewServer(application.Handler)
	defer testServer.Close()

	testSuite = &suite{
		baseURL:     testServer.URL,
		db:          application.DB,
		anonymous:   &client{httpClient: newHTTPClient(nil)},
		application: application,
		appLogger:   appLogger,
		appConfig:   testConfig,
		discordFake: discordFake,
		paypalFake:  paypalFake,
		pushFake:    pushFake,
	}
	testSuite.anonymous.suite = testSuite
	return m.Run()
}
