//go:build e2e

package e2e

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// overviewTitlePattern findet die Titel der Karten auf Admin → Übersicht (mit oder ohne Link).
var overviewTitlePattern = regexp.MustCompile(`<h2 class="overview-card__title">(?:<a [^>]*>)?([^<]+)`)

// overviewTitles liefert die Titel der Karten in der Reihenfolge der Seite, durch Komma getrennt.
func overviewTitles(page string) string {
	var titles []string
	for _, match := range overviewTitlePattern.FindAllStringSubmatch(page, -1) {
		titles = append(titles, strings.TrimSpace(match[1]))
	}
	return strings.Join(titles, ",")
}

// overviewCard liefert das HTML der Karte mit dem Titel ("" = keine solche Karte).
func overviewCard(page, title string) string {
	for _, card := range strings.Split(page, `<section class="card overview-card">`)[1:] {
		card, _, _ = strings.Cut(card, "</section>")
		if strings.Contains(card, ">"+title+"<") {
			return card
		}
	}
	return ""
}

// overviewRowPattern findet eine Zeile einer Karte: Beschriftung und Wert.
var overviewRowPattern = regexp.MustCompile(`<dt>([^<]*)</dt><dd>([^<]*)</dd>`)

// overviewValue liefert den Wert der Zeile mit der Beschriftung in der Karte ("" = keine solche Zeile).
func overviewValue(page, title, label string) string {
	for _, match := range overviewRowPattern.FindAllStringSubmatch(overviewCard(page, title), -1) {
		if match[1] == label {
			return strings.TrimSpace(match[2])
		}
	}
	return ""
}

// testAdminOverview prüft die Karten von Admin → Übersicht (#190): welche Karte wer sieht, die Zahlen gegen
// die Datenbank, das Nachladen als Fragment ohne Zwischenspeicher, die Zähler „Gerade aktiv“ und die
// Gegenproben (ohne Login, ohne Recht).
func (s *suite) testAdminOverview(t *testing.T) {
	anonymous, admin, participant := s.anonymous, s.adminClient, s.gastClient
	if anonymous == nil || admin == nil || participant == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	allTitles := "Sicherheit,Gerade aktiv,Discord,Web-Push,E-Mail,PayPal,Keycloak,Nutzer,System"

	// ---------- Gegenproben ----------
	s.check(t, "Anonym: Übersicht → Login", "/login?return_to=%2Fadmin", anonymous.get(t, "/admin").redirectURL())
	anonymousFragment := anonymous.getHTMX(t, "/admin")
	s.check(t, "Anonym: Fragment → Login", "1", has(anonymousFragment.redirectURL()+anonymousFragment.header("HX-Redirect"), "/login"))
	s.check(t, "Teilnehmer: Übersicht verboten", "403", participant.get(t, "/admin").code())
	s.check(t, "Teilnehmer: Fragment verboten", "403", participant.getHTMX(t, "/admin").code())

	// ---------- Der Admin sieht alle Karten ----------
	page := admin.get(t, "/admin")
	s.check(t, "Admin: Seite", "200", page.code())
	s.check(t, "Admin: alle Karten in der Reihenfolge", allTitles, overviewTitles(page.Body))
	s.check(t, "Admin: Seite nie zwischenspeichern", "no-store", page.header("Cache-Control"))
	s.check(t, "Admin: Karten laden sich alle 30 Sekunden neu", "1|1|1",
		has(page.Body, `id="overview-cards"`)+"|"+has(page.Body, `hx-trigger="every 30s"`)+"|"+has(page.Body, `hx-get="/admin"`))

	// ---------- Nachladen: nur das Fragment, nie zwischengespeichert ----------
	fragment := admin.getHTMX(t, "/admin")
	s.check(t, "Fragment: Status, Karten, keine ganze Seite", "200|"+allTitles+"|0",
		fragment.code()+"|"+overviewTitles(fragment.Body)+"|"+has(fragment.Body, "<html"))
	s.check(t, "Fragment: no-store und getrennt nach HX-Request", "no-store|1",
		fragment.header("Cache-Control")+"|"+has(fragment.header("Vary"), "HX-Request"))
	s.check(t, "Fragment: lädt sich weiter neu", "1", boolText(strings.Contains(fragment.Body, `hx-trigger="every 30s"`)))

	// ---------- Die Zahlen stimmen mit der Datenbank überein ----------
	s.check(t, "Nutzer: neu in 7 Tagen", s.queryText(t, "SELECT count(*) FROM users WHERE created_at >= now() - interval '7 days'"),
		overviewValue(page.Body, "Nutzer", "Neu (7 Tage)"))
	s.check(t, "Nutzer: Adresse unbestätigt", s.queryText(t, "SELECT count(*) FROM users WHERE requires_email_confirmation AND email_confirmed_at IS NULL"),
		overviewValue(page.Body, "Nutzer", "Adresse unbestätigt"))
	s.check(t, "Nutzer: gesperrt", s.queryText(t, "SELECT count(*) FROM users WHERE NOT is_active"), overviewValue(page.Body, "Nutzer", "Gesperrt"))
	incidentsIn24Hours := func(kind string) string {
		return s.queryText(t, `SELECT COALESCE(SUM(CASE WHEN kind = 'suppressed' THEN suppressed_count ELSE 1 END), 0)
			FROM security_incidents WHERE occurred_at >= now() - interval '24 hours'
			AND (kind = $1 OR (kind = 'suppressed' AND detail = $1))`, kind)
	}
	s.check(t, "Sicherheit: abgewiesene Bots (24 Std.)", incidentsIn24Hours("registration_bot_rejected"),
		overviewValue(page.Body, "Sicherheit", "Abgewiesene Bots (24 Std.)"))
	s.check(t, "Sicherheit: CSP-Verstöße (24 Std.)", incidentsIn24Hours("csp_violation"),
		overviewValue(page.Body, "Sicherheit", "CSP-Verstöße (24 Std.)"))
	s.check(t, "Sicherheit: aktive Sperren wie auf der Sicherheitsseite", strconv.Itoa(len(unblockURLPattern.FindAllString(admin.get(t, "/admin/security").Body, -1))),
		overviewValue(page.Body, "Sicherheit", "Aktive Sperren"))
	s.check(t, "System: Version und Start stehen da", "1|1",
		boolText(overviewValue(page.Body, "System", "Version") != "")+"|"+boolText(strings.Contains(overviewValue(page.Body, "System", "Läuft seit"), " Uhr")))
	s.check(t, "E-Mail-Karte zeigt nur die Zeit eines Fehlers, nie dessen Text", "0",
		has(overviewCard(page.Body, "E-Mail"), "SMTP"))

	// ---------- Nur Admin-Zugang: nur Karten ohne eigenes Recht ----------
	minimalViewer, minimalID := s.createAccountWithRole(t, "Nur Zugang", "Nurzugang", "nurzugang@respawn.test", "admin.access")
	requireID(t, "Nurzugang", minimalID)
	s.check(t, "Nur admin.access: nur Aktive und System", "Gerade aktiv,System", overviewTitles(minimalViewer.get(t, "/admin").Body))
	s.check(t, "… auch das Fragment", "Gerade aktiv,System", overviewTitles(minimalViewer.getHTMX(t, "/admin").Body))
	// Die Karten der Anbindungen sind ohne Recht nicht nur ausgeblendet: Zahlen und Namen fehlen im HTML
	minimalPage := minimalViewer.get(t, "/admin").Body
	s.check(t, "… keine Zahlen fremder Karten im HTML", "0|0|0",
		has(minimalPage, "Abgewiesene Bots")+"|"+has(minimalPage, "Adresse unbestätigt")+"|"+has(minimalPage, "Nachrichten wartend"))

	// ---------- Je ein Recht, je eine Karte ----------
	for index, test := range []struct{ permission, title string }{
		{"security.manage", "Sicherheit"}, {"discord.manage", "Discord"}, {"push.manage", "Web-Push"},
		{"mail.manage", "E-Mail"}, {"paypal.manage", "PayPal"}, {"keycloak.manage", "Keycloak"}, {"users.view", "Nutzer"},
	} {
		viewer, _ := s.createAccountWithRole(t, "Karte "+test.permission, fmt.Sprintf("Kartenseher%d", index),
			fmt.Sprintf("kartenseher%d@respawn.test", index), "admin.access", test.permission)
		got := overviewTitles(viewer.get(t, "/admin").Body)
		s.check(t, "Recht "+test.permission+": genau die eine Karte dazu", "1|1|1",
			boolText(strings.Contains(","+got+",", ","+test.title+","))+"|"+boolText(strings.HasPrefix(got, "Gerade aktiv,") || strings.Contains(got, ",Gerade aktiv,"))+"|"+
				boolText(strings.Count(got, ",") == 2))
	}

	// ---------- Gerade aktiv ----------
	activeNumbers := func() (members, guests int) {
		current := admin.get(t, "/admin").Body
		members, _ = strconv.Atoi(overviewValue(current, "Gerade aktiv", "Angemeldete Konten"))
		guests, _ = strconv.Atoi(overviewValue(current, "Gerade aktiv", "Gäste (ungefähr)"))
		return members, guests
	}
	membersBefore, _ := activeNumbers()
	s.check(t, "Aktive: Zahlen lesbar, der Admin zählt selbst", "1", boolText(membersBefore >= 1))

	// Ein neues Konto zählt einmal, egal wie oft es Seiten aufruft
	freshViewer, _ := s.createAccountWithRole(t, "Zähl-Konto", "Zaehlkonto", "zaehlkonto@respawn.test")
	for range 3 {
		freshViewer.get(t, "/")
	}
	membersAfter, _ := activeNumbers()
	s.check(t, "Aktive: ein neues Konto zählt einmal", strconv.Itoa(membersBefore+1), strconv.Itoa(membersAfter))
	// Erst jetzt der Gäste-Ausgangswert: Das Anlegen des Kontos (Registrieren mit eigener Testadresse) hat selbst
	// einen Gast gezählt
	_, guestsBefore := activeNumbers()

	// Gäste: gezählt nach Adresse und Browser; Dateien zählen nicht, Fehlerseiten auch nicht
	guestBrowser := "e2e-guest-" + s.queryText(t, "SELECT md5(random()::text)")
	anonymous.getWithHeader(t, "/static/css/main.css", "User-Agent", guestBrowser)
	anonymous.getWithHeader(t, "/healthz", "User-Agent", guestBrowser)
	anonymous.getWithHeader(t, "/gibt-es-nicht", "User-Agent", guestBrowser)
	_, guestsAfterFiles := activeNumbers()
	s.check(t, "Aktive: Dateien, /healthz und Fehlerseiten zählen nicht", strconv.Itoa(guestsBefore), strconv.Itoa(guestsAfterFiles))
	anonymous.getWithHeader(t, "/news", "User-Agent", guestBrowser)
	anonymous.getWithHeader(t, "/events", "User-Agent", guestBrowser)
	_, guestsAfterPages := activeNumbers()
	s.check(t, "Aktive: ein Gast zählt einmal, egal wie viele Seiten", strconv.Itoa(guestsBefore+1), strconv.Itoa(guestsAfterPages))
	anonymous.getWithHeader(t, "/news", "User-Agent", guestBrowser+"-zweiter")
	_, guestsAfterSecond := activeNumbers()
	s.check(t, "Aktive: anderer Browser zählt als weiterer Gast", strconv.Itoa(guestsBefore+2), strconv.Itoa(guestsAfterSecond))

	// Nur Zahlen: weder Nicknames noch Adressen noch Browser stehen auf der Seite
	finalPage := admin.get(t, "/admin").Body
	s.check(t, "Aktive: nur Zahlen, keine Namen, Adressen oder Browser", "0|0|0",
		has(finalPage, "Zaehlkonto")+"|"+has(finalPage, guestBrowser)+"|"+has(overviewCard(finalPage, "Gerade aktiv"), "@"))
}
