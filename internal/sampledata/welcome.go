// Welcome news of the dev system: explains the test accounts, the sample event
// and the access to the database. Replaces title and text of the news from migration 0004_news.

package sampledata

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/locations"
)

// welcomeTitle is the title of the welcome news in the dev system.
const welcomeTitle = "Willkommen im Dev-System: Testkonten, Event und Datenbank"

// adminerURL is the database interface from compose.dev.yaml.
const adminerURL = "http://localhost:8081"

// databaseAccess are the access data for the database, as Adminer queries it.
type databaseAccess struct {
	Server   string // host name from the point of view of the containers (in compose.dev.yaml "db")
	Port     string
	User     string
	Password string
	Database string
}

// describeDatabaseAccess reads the access data from DATABASE_URL – so the
// guide is also correct when someone changes the dev access data. Missing details
// stay empty (the guide then shows "–").
func describeDatabaseAccess(databaseURL string) databaseAccess {
	parsedURL, err := url.Parse(databaseURL)
	if err != nil {
		return databaseAccess{}
	}
	password, _ := parsedURL.User.Password()
	access := databaseAccess{
		Server: parsedURL.Hostname(), Port: parsedURL.Port(),
		User: parsedURL.User.Username(), Password: password,
		Database: strings.TrimPrefix(parsedURL.Path, "/"),
	}
	if access.Port == "" {
		access.Port = "5432" // default port of PostgreSQL
	}
	return access
}

// rewriteWelcomeNews replaces title and text of the welcome news (oldest news)
// and assigns it to the administrator. Its version 1 (migration
// 0007_revisions) is adjusted too – otherwise the version list would show the
// original text as the predecessor.
func rewriteWelcomeNews(ctx context.Context, db *pgxpool.Pool, adminID int64, access databaseAccess, hasKeycloak bool) error {
	body := buildWelcomeBody(access, hasKeycloak)
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var newsID int64
		err := tx.QueryRow(ctx, `
			UPDATE news SET title = $1, body = $2, author_name = 'Admin', author_id = $3, updated_at = now()
			WHERE id = (SELECT min(id) FROM news)
			RETURNING id`, welcomeTitle, body, adminID).Scan(&newsID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // welcome news was deleted – then there is nothing to adjust
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE revisions SET title = $1, body = $2, created_by = $3
			WHERE kind = 'news' AND entity_id = $4 AND version = 1`, welcomeTitle, body, adminID, newsID)
		return err
	})
}

// buildWelcomeBody builds the text of the welcome news (Markdown), section by section.
func buildWelcomeBody(access databaseAccess, hasKeycloak bool) string {
	var guide welcomeGuide
	guide.addIntroduction()
	guide.addAccounts()
	guide.addEvents()
	if hasKeycloak {
		guide.addKeycloak()
	}
	guide.addDatabase(access)
	return guide.text.String()
}

// welcomeGuide collects the lines of the welcome news. Every section but the last ends with an empty line.
type welcomeGuide struct {
	text strings.Builder
}

// addLine adds one line; format and values as with fmt.Sprintf.
func (guide *welcomeGuide) addLine(format string, values ...any) {
	fmt.Fprintf(&guide.text, format+"\n", values...)
}

// addIntroduction says what the dev system is.
func (guide *welcomeGuide) addIntroduction() {
	guide.addLine("Dieses System läuft im **Entwicklungsmodus** und wurde beim ersten Start mit Testkonten gefüllt, damit du alles mit verschiedenen Rollen ausprobieren kannst. Diese News lässt sich wie jede andere bearbeiten oder löschen.")
	guide.addLine("")
}

// addAccounts explains the roles and lists all test accounts.
func (guide *welcomeGuide) addAccounts() {
	guide.addLine("## Testkonten")
	guide.addLine("")
	guide.addLine("[Anmelden](/login) geht mit der E-Mail-Adresse; alle Konten haben das Passwort **`%s`**.", SamplePassword)
	guide.addLine("")
	guide.addLine("| Rolle | E-Mail | Darf … |")
	guide.addLine("|---|---|---|")
	guide.addLine("| Administrator | `%s` | alles – auch Rollen & Rechte, Artikel und Darstellung |", sampleEmail("admin"))
	guide.addLine("| Orga | `orga01@…` … `orga%02d@%s` | Verwaltung mit News und Events; Admin-Bereich mit Galerie, Team und Mediathek, Nutzer nur ansehen. Gehört zum [Team](/team). |", len(orgaPeople), emailDomain)
	guide.addLine("| Teilnehmer | `teilnehmer01@…` … `teilnehmer%02d@%s` | nur lesen – wie ein frisch registriertes Konto |", len(participantPeople), emailDomain)
	guide.addLine("")
	guide.addLine("Was eine Rolle genau darf, steht unter Admin → Rollen & Rechte (nur für den Administrator). Wer ein Konto sperrt oder löscht, kann jederzeit mit `make dev-reset` neu anfangen – beim nächsten Start entstehen die Testkonten wieder.")
	guide.addLine("")
	guide.addLine("### Alle Konten")
	guide.addLine("")
	guide.addLine("Jedes Konto hat vollständige persönliche Angaben (Name, Anschrift, Geburtsdatum, teils einen Clan) – zu sehen unter Mein Konto und Admin → Nutzer.")
	guide.addLine("")
	guide.addLine("| E-Mail | Nickname | Name | Clan | Rolle |")
	guide.addLine("|---|---|---|---|---|")
	for _, account := range sampleAccounts() {
		guide.addLine("| `%s` | %s | %s | %s | %s |", account.Email, account.Nickname, account.FullName(), valueOrDash(account.Clan), account.RoleName)
	}
	guide.addLine("")
}

// addEvents explains the sample events with their location, team plan, tournaments and circular mails.
func (guide *welcomeGuide) addEvents() {
	guide.addLine("## Events")
	guide.addLine("")
	lastParticipant := len(participantPeople)
	firstMinor := lastParticipant - len(minorBirthDates) + 1
	guide.addLine("Auf der Startseite und unter [Events](/events) stehen die Events:")
	guide.addLine("")
	guide.addLine("- **%s** in rund drei Wochen (30 Plätze, ab 18 Jahren, Anmeldung offen): alle Orga-Konten sind mit Status *Orga* dabei, `teilnehmer01@…` … `teilnehmer%02d@…` haben *bezahlt*, `teilnehmer%02d@…` … `teilnehmer%02d@…` sind *angemeldet*. Mit `teilnehmer%02d@…` … `teilnehmer%02d@…` kannst du das Anmelden selbst ausprobieren.",
		sampleEventName, sampleEventPaidParticipants, sampleEventPaidParticipants+1, sampleEventAttendingParticipants,
		sampleEventAttendingParticipants+1, firstMinor-1)
	guide.addLine("- **%s** in rund zehn Wochen (60 Plätze, ab 16 Jahren): Die Anmeldung öffnet erst in zwei Wochen.", sampleWinterEventName)
	guide.addLine("- **%s** (nur für die Rolle *%s* sichtbar): Teilnehmer und Besucher ohne Login sehen dieses Event nicht – seine Adresse antwortet für sie mit „nicht gefunden“.", sampleOrgaEventName, roleOrga)
	guide.addLine("")
	guide.addLine("`teilnehmer%02d@…` und `teilnehmer%02d@…` sind minderjährig und können sich für die Testparty nicht selbst anmelden – die Orga kann sie unter Verwaltung → Events trotzdem eintragen. Nur der Status *bezahlt* belegt einen Platz; wer bezahlt hat, kann sich nicht mehr selbst abmelden.",
		firstMinor, lastParticipant)
	guide.addLine("")
	guide.addLine("Alle drei Events finden in der Location **%s** statt, die Testparty mit dem Sitzplan *%s* (%d Plätze). Locations und ihre Sitzpläne verwaltest du unter [Verwaltung → Locations](/management/locations) – dort öffnet sich auch der Sitzplan-Editor; der leere Plan *%s* ist zum Ausprobieren da. Jede Tischreihe der *%s* ist eine Platzgruppe (%s–%s) mit den Nummern 1–%d, die Plätze heißen also `%s` … `%s`; Gruppen anlegen, Plätze zuweisen und nummerieren geht im Editor.",
		sampleLocationName, sampleHallName, sampleHallSeatCount, sampleSmallHallName, sampleHallName,
		sampleHallGroupNames[0], sampleHallGroupNames[len(sampleHallGroupNames)-1], 2*sampleHallTablesPerRow,
		locations.SeatLabel(sampleHallGroupNames[0], 1),
		locations.SeatLabel(sampleHallGroupNames[len(sampleHallGroupNames)-1], 2*sampleHallTablesPerRow))
	guide.addLine("")
	guide.addLine("Die Testparty hat eine **Teamplanung** (Anwesenheit von Donnerstag 10:00 bis Montag 12:00, Schichten *Aufbau*, *Einlass* und *Theke*). Sie ist nur für Orga-Konten auf der Event-Seite sichtbar – melde dich z. B. als `orga01@…` an; `orga07@…` … `orga10@…` sind erst ab Freitag 16:00 da. Verwaltet wird sie unter Verwaltung → Events → %s → Teamplanung.", sampleEventName)
	guide.addLine("")
	guide.addLine("Außerdem gibt es zwei **Turniere** am Samstag: *Rocket League Cup* (`teilnehmer01@…` … `teilnehmer06@…` angemeldet) und *CS2 Clanwar* mit den Teams *Pixelpiraten* (noch ein Platz frei) und *Respawn Crew* (Orga). Jede Person hat auf der Testparty **10 Tokens** für Turniere; die Kosten stehen am Turnier. Vorlagen unter Verwaltung → Turniere, die Turniere unter Verwaltung → Events → %s.", sampleEventName)
	guide.addLine("")
	guide.addLine("Unter [Verwaltung → Rundmails](/management/circulars) liegen eine gesendete Rundmail mit Bericht (`%s@…` hat Rundmails abbestellt) und eine, die für den Tag vor der Anmeldung zur %s geplant ist, dazu die Empfängergruppe *%s*. Mails, die du selbst verschickst, landen in Mailpit.",
		sampleCircularOptOutMailbox, sampleWinterEventName, sampleCircularGroupName)
	guide.addLine("")
}

// addKeycloak explains which accounts exist in Keycloak; only for a system with the connection.
func (guide *welcomeGuide) addKeycloak() {
	guide.addLine("## Keycloak")
	guide.addLine("")
	guide.addLine("Die Anbindung an Keycloak ist eingeschaltet (Admin → Keycloak, dort auch *Verbindung testen*). Die Admin-Konsole von Keycloak: [%s](%s) (Benutzer `admin`, Passwort `admin`). Das Passwort aller Keycloak-Konten ist `%s`.", keycloakAdminConsoleURL, keycloakAdminConsoleURL, SamplePassword)
	guide.addLine("")
	guide.addLine("- **Verknüpft:** `orga06@…` … `orga10@…` haben ein Respawn-Konto und ein Keycloak-Konto. Du meldest dich wie gewohnt an, Keycloak prüft das Passwort.")
	guide.addLine("- **Nur in Keycloak:** `keycloak01@…` … `keycloak05@…`. Beim ersten Anmelden entsteht das Respawn-Konto, und Respawn fragt die fehlenden persönlichen Angaben ab. `keycloak05@…` wird abgewiesen, weil die E-Mail-Adresse in Keycloak nicht bestätigt ist.")
	guide.addLine("- **Lokal:** `teilnehmer01@…` … `teilnehmer20@…` und der Administrator: Nach Keycloak gehören nur Team-Mitglieder (Rolle mit der Eigenschaft *Team*). `orga01@…` … `orga05@…` bekommen mit dem ersten Abgleich ein Keycloak-Konto, ihr Passwort wandert beim nächsten Anmelden dorthin.")
	guide.addLine("")
	guide.addLine("Respawn steuert Gruppen und Konten in Keycloak: Nach etwa einer Minute gibt es unter `/Respawn` je Rolle eine Gruppe, die Orga-Konten sind in `/Respawn/Orga`. Wer einem Teilnehmer die Rolle Orga gibt, findet ihn gleich danach dort; wird die Rolle wieder entfernt, wird das Konto in Keycloak gesperrt und die Verknüpfung gelöst. Sperren eines Orga-Kontos deaktiviert es auch in Keycloak. Wie andere Apps (z. B. Nextcloud) die Gruppen übernehmen, steht im Wiki unter Betrieb → Keycloak.")
	guide.addLine("")
}

// addDatabase shows the access data for Adminer and psql.
func (guide *welcomeGuide) addDatabase(access databaseAccess) {
	guide.addLine("## Datenbank")
	guide.addLine("")
	guide.addLine("**Adminer** (Datenbank-Oberfläche, nur mit `make dev`): [%s](%s)", adminerURL, adminerURL)
	guide.addLine("")
	guide.addLine("| Feld in Adminer | Wert |")
	guide.addLine("|---|---|")
	guide.addLine("| System | PostgreSQL |")
	guide.addLine("| Server | `%s` |", valueOrDash(access.Server))
	guide.addLine("| Benutzer | `%s` |", valueOrDash(access.User))
	guide.addLine("| Passwort | `%s` |", valueOrDash(access.Password))
	guide.addLine("| Datenbank | `%s` |", valueOrDash(access.Database))
	guide.addLine("")
	guide.addLine("Von deinem Rechner aus erreichst du die Datenbank unter `localhost:%s`, eine psql-Shell öffnet `make psql`.", access.Port)
}

// valueOrDash returns the value or "–" if it is empty.
func valueOrDash(value string) string {
	if value == "" {
		return "–"
	}
	return value
}
