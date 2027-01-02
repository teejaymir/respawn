//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/app"
	"respawn/internal/auth"
	"respawn/internal/config"
	"respawn/internal/database"
	"respawn/internal/media"
	"respawn/internal/sampledata"
)

// newFreshDatabase legt neben der Datenbank der Regression eine leere Datenbank an und
// liefert einen Pool darauf; beides wird am Testende wieder entfernt. Für Tests, die beim
// allerersten Start ansetzen (Migrationen, Ersteinrichtung, Beispieldaten), und für solche, die
// eigene Services laden und deren Einstellungen die Regression nicht stören dürfen.
func newFreshDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	adminDatabaseURL := os.Getenv("E2E_DATABASE_URL")
	adminConnection, err := pgx.Connect(ctx, adminDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	databaseName := fmt.Sprintf("respawn_fresh_%d", time.Now().UnixNano())
	if _, err := adminConnection.Exec(ctx, "CREATE DATABASE "+databaseName); err != nil {
		t.Fatal(err)
	}
	databaseURL, err := url.Parse(adminDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	databaseURL.Path = "/" + databaseName
	pool, err := pgxpool.New(ctx, databaseURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if _, err := adminConnection.Exec(ctx, "DROP DATABASE "+databaseName+" WITH (FORCE)"); err != nil {
			t.Errorf("dropping %s: %v", databaseName, err)
		}
		adminConnection.Close(ctx)
	})
	return pool
}

// TestConcurrentMigrations startet zwei Migrationsläufe gleichzeitig gegen eine leere
// Datenbank (zwei Instanzen, die zugleich starten): Dank der Sperre läuft jede Datei genau
// einmal, und keiner der beiden Läufe scheitert. Danach bekommen auch alle denselben Schlüssel für bekannte Geräte.
func TestConcurrentMigrations(t *testing.T) {
	pool := newFreshDatabase(t)
	log := slog.New(slog.NewTextHandler(&lockedBuffer{}, nil))

	var waitGroup sync.WaitGroup
	migrationErrors := make([]error, 2)
	for i := range migrationErrors {
		waitGroup.Go(func() { migrationErrors[i] = database.Migrate(context.Background(), pool, log) })
	}
	waitGroup.Wait()
	for i, err := range migrationErrors {
		if err != nil {
			t.Errorf("migration run %d: %v", i+1, err)
		}
	}

	// Jede Version steht genau einmal da, und ein dritter Lauf findet nichts mehr zu tun
	var versionCount, distinctCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*), count(DISTINCT version) FROM schema_migrations`).Scan(&versionCount, &distinctCount); err != nil {
		t.Fatal(err)
	}
	if versionCount == 0 || versionCount != distinctCount {
		t.Errorf("schema_migrations: %d rows, %d versions", versionCount, distinctCount)
	}
	if err := database.Migrate(context.Background(), pool, log); err != nil {
		t.Errorf("third run: %v", err)
	}

	// Der Schlüssel für bekannte Geräte entsteht beim ersten Start: Alle bekommen denselben
	keys := make([][]byte, 8)
	for i := range keys {
		waitGroup.Go(func() {
			var err error
			if keys[i], err = auth.NewStore(pool).LoadKnownDeviceKey(context.Background()); err != nil {
				t.Errorf("loading the known device key: %v", err)
			}
		})
	}
	waitGroup.Wait()
	for i, key := range keys {
		if len(key) != 32 || !bytes.Equal(key, keys[0]) {
			t.Errorf("start %d has the key %x, the first one %x", i+1, key, keys[0])
		}
	}
}

// TestSampleDataMarker legt die Beispieldaten auf einer leeren Datenbank an und prüft die
// Markierung gegen einen Halbstand: Nach einem vollständigen Lauf ist sie weg und ein zweiter
// Lauf tut nichts; steht sie noch da (ein früherer Start brach mitten im Anlegen ab), meldet
// Create ErrIncomplete, statt das halb gefüllte System als fertig anzusehen.
func TestSampleDataMarker(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	log := slog.New(slog.NewTextHandler(&lockedBuffer{}, nil))
	if err := database.Migrate(ctx, pool, log); err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	mediaFiles, err := media.NewFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	createSampleData := func() error {
		return sampledata.Create(ctx, pool, "postgres://respawn:respawn@localhost:5432/respawn", location,
			sampledata.KeycloakSample{}, mediaFiles, log)
	}

	// 1. Vollständiger Lauf: Konten da, Markierung weg
	if err := createSampleData(); err != nil {
		t.Fatalf("first run: %v", err)
	}
	countRows := func(query string) int {
		var count int
		if err := pool.QueryRow(ctx, query).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if users := countRows(`SELECT count(*) FROM users`); users != 31 {
		t.Errorf("%d accounts, want 31", users)
	}
	if markers := countRows(`SELECT count(*) FROM site_settings WHERE key LIKE 'sampledata.%'`); markers != 0 {
		t.Errorf("marker still there after a complete run")
	}
	// Rundmails: eine gesendete an 8 Bezahlte und 10 Orga (die Gruppe steckt darin), eine ohne
	// Mail wegen Abmeldung, alle Nachrichten zugestellt; dazu eine für später geplante
	circularChecks := []struct {
		name, query string
		want        int
	}{
		{"recipients of the sent mail", `SELECT count(*) FROM circular_mail_recipients`, 18},
		{"recipients without a mail", `SELECT count(*) FROM circular_mail_recipients WHERE skip_reason = 'notifications_off'`, 1},
		{"delivered messages", `SELECT count(*) FROM notification_messages WHERE circular_mail_id IS NOT NULL AND sent_at IS NOT NULL`, 17},
		{"waiting messages", `SELECT count(*) FROM notification_messages WHERE circular_mail_id IS NOT NULL AND sent_at IS NULL`, 0},
		{"planned mails with their sources", `SELECT count(*) FROM circular_mail_sources source JOIN circular_mails circular
			ON circular.id = source.circular_mail_id WHERE circular.status = 'scheduled' AND circular.scheduled_at > now()`, 2},
	}
	for _, circularCheck := range circularChecks {
		if got := countRows(circularCheck.query); got != circularCheck.want {
			t.Errorf("%s: %d, want %d", circularCheck.name, got, circularCheck.want)
		}
	}

	// 2. Zweiter Lauf auf dem gefüllten System: nichts passiert
	if err := createSampleData(); err != nil {
		t.Errorf("second run: %v", err)
	}
	if users := countRows(`SELECT count(*) FROM users`); users != 31 {
		t.Errorf("second run changed the accounts: %d", users)
	}

	// 3. Abgebrochener Lauf (Markierung steht noch): klare Meldung statt stillem Halbstand
	if _, err := pool.Exec(ctx, `INSERT INTO site_settings (key, value) VALUES ('sampledata.creation_started_at', 'x')`); err != nil {
		t.Fatal(err)
	}
	if err := createSampleData(); !errors.Is(err, sampledata.ErrIncomplete) {
		t.Errorf("run after an aborted creation: %v, want ErrIncomplete", err)
	}
}

// startAppWith startet eine App mit dieser Konfiguration und liefert Adresse und Log; am Ende des Tests wird sie beendet.
func startAppWith(t *testing.T, appConfig config.Config) (baseURL string, log *lockedBuffer) {
	t.Helper()
	log = &lockedBuffer{}
	application, err := app.New(context.Background(), appConfig, slog.New(slog.NewTextHandler(log, nil)))
	if err != nil {
		t.Fatalf("app starten: %v", err)
	}
	t.Cleanup(application.Close)
	server := httptest.NewServer(application.Handler)
	t.Cleanup(server.Close)
	return server.URL, log
}
