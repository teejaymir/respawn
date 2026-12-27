//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"respawn/web/templates"
)

// ---------- Templates bekommen nur, was der Betrachter sehen darf ----------
//
// Ein Template kann nur ausgeben, was in seinen Daten steckt. Deshalb übergeben die Handler
// nur Daten, die der Betrachter sehen darf – ein {{if}} im Template ist kein Schutz, weil ein
// geändertes Template (Theme) es weglassen kann. Dieser Bereich beweist das für alle Seiten,
// die ein Betrachter erreicht: Er startet eine zweite App, deren Templates statt HTML nur
// {{dump .}} ausgeben – alles, was ein Template aus seinen Daten erreichen kann –, crawlt als
// Gast, Teilnehmer, Kapitän und Orga mit Teilrechten und sucht in jeder Antwort nach
// markierten Geheimnissen anderer Konten.

// maxURLsPerShape begrenzt, wie viele Adressen derselben Form (Ziffern als N) gecrawlt
// werden: Breite über alle Bereiche statt hundert News-Seiten.
const maxURLsPerShape = 3

// maxURLsPerViewer ist die Obergrenze je Betrachter, damit ein Fehler im Crawler die Suite
// nicht endlos laufen lässt.
const maxURLsPerViewer = 400

// leakSecret ist ein markierter Wert, den ein Betrachter nur in bestimmten Fällen sehen darf.
type leakSecret struct {
	kind    string // Art für die Fehlermeldung, z. B. "LAN-Card"
	value   string
	ownerID string // Konto, dem der Wert gehört ("" = keinem Konto)
}

// leakViewer ist ein Betrachter mit seinen Sitzungen in beiden Apps und dem, was er sehen darf.
type leakViewer struct {
	name       string
	userID     string  // "" = Gast
	normal     *client // gegen die normale App
	dump       *client // dieselbe Sitzung gegen die Dump-App
	seeds      []string
	isAllowed  func(secret leakSecret) bool
	visited    int
	dumpedSelf bool // die Dump-App hat Daten geliefert (Plausibilität)
}

// testTemplateLeaks prüft, dass keine Seite und kein Fragment Daten an Templates übergibt,
// die der Betrachter nicht sehen darf.
func (s *suite) testTemplateLeaks(t *testing.T) {
	state := &s.tournament
	if s.orgaClient == nil || state.doublesVersionID == "" {
		t.Fatalf("orga-sitzung oder turniervorlage fehlt – vorige bereiche fehlgeschlagen")
	}
	s.orgaClient.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))

	// 1. Konten: Kapitän, Mitglied, Orga mit Teilrechten (Verwaltung + Events)
	for _, number := range []string{"1", "2", "3"} {
		s.registerPlayer(t, "Leck"+number, "leck"+number+"@example.org")
	}
	accountIDs := s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'leck_@example.org' ORDER BY email")
	if len(accountIDs) != 3 {
		t.Fatalf("setup kaputt: leck-konten=%v", accountIDs)
	}
	captainID, memberID, orgaID := accountIDs[0], accountIDs[1], accountIDs[2]
	orgaRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Leck-Orga') RETURNING id")
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'management.access'), ($1, 'events.manage')", orgaRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", orgaID, orgaRoleID)

	// Eine Kassenkraft (Verwaltung + Check-in)
	s.registerPlayer(t, "LeckKasse", "leckkasse@example.org")
	deskID := s.queryText(t, "SELECT id FROM users WHERE email = 'leckkasse@example.org'")
	deskRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Leck-Kasse') RETURNING id")
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'management.access'), ($1, 'events.check_in')", deskRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", deskID, deskRoleID)

	// Ein Konto, das nur Sperren und Vorfälle sieht (Admin → Sicherheit); dazu eine Sperre des Mitglieds
	s.registerPlayer(t, "LeckWache", "leckwache@example.org")
	guardID := s.queryText(t, "SELECT id FROM users WHERE email = 'leckwache@example.org'")
	guardRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Leck-Wache') RETURNING id")
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'admin.access'), ($1, 'security.manage')", guardRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", guardID, guardRoleID)
	for range 5 {
		s.anonymous.postWithHeader(t, "/login", formValues("email", "leck2@example.org", "password", "falsch"), "X-Forwarded-For", "192.0.2.50")
	}

	// 2. Event mit Turnier und Team; ein Ticket des Mitglieds mit interner Notiz
	eventID := s.createEvent(t, "Leckparty", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "Leckparty", eventID)
	for _, userID := range accountIDs {
		s.addAttendee(t, eventID, userID, "paid")
	}
	tournamentID := s.createTournament(t, eventID, state.doublesVersionID, "Leck Cup", "2030-08-11T12:00", "8", "0")
	teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password) VALUES ($1, 'Leck-Team', $2, 'Platzhalter') RETURNING id", tournamentID, captainID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 0), ($1, $2, $3, $5, 0)",
		tournamentID, teamID, eventID, captainID, memberID)
	// Ein ausgeloster Einzelturnier-Cup: Paarungen und Zeitfenster bleiben bis zum Start geheim.
	// Die Hinweise der Spiele tragen die Markierung, damit jeder Weg der Paarungen in eine Seite auffällt.
	drawnTournamentID := s.createTournament(t, eventID, state.duelVersionID, "Leck Ausgelost", "2030-08-11T12:00", "8", "0")
	for _, userID := range accountIDs {
		s.addSoloTeam(t, drawnTournamentID, eventID, userID, "0")
	}
	if drawCode := s.orgaClient.postHTMX(t, managementTournamentsURL(eventID)+"/"+drawnTournamentID+"/draw", nil).code(); drawCode != "200" {
		t.Fatalf("setup kaputt: auslosen=%s", drawCode)
	}
	s.exec(t, "UPDATE tournament_matches SET note = 'LECKPAARUNG' || id || 'X' WHERE tournament_id = $1", drawnTournamentID)
	// Sitzplan mit zwei gesperrten Plätzen: A-02 sperrt der Plan, A-03 die Orga für dieses Event
	leakCells := strings.Replace(seatHallCells, `"group":"A","number":2}`, `"group":"A","number":2,"blocked":true,"blockNote":"LECKSPERREPLANX"}`, 1)
	locationID, planID := s.createSeatingPlanInSQL(t, "Leckhalle", "Leckplan", leakCells, seatHallGroups, 5)
	s.exec(t, "UPDATE events SET location_id = $1, seating_plan_id = $2 WHERE id = $3", locationID, planID, eventID)
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, block_note) VALUES ($1, $2, 'A', 3, 'Grund')", eventID, planID)
	ticketID := s.queryText(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Leckticket') RETURNING id", memberID)
	s.exec(t, "INSERT INTO support_ticket_posts (ticket_id, author_user_id, body) VALUES ($1, $2, 'Frage zum Turnier')", ticketID, memberID)
	s.exec(t, "INSERT INTO support_ticket_posts (ticket_id, author_user_id, is_internal_note, body) VALUES ($1, $2, true, 'Notiz')", ticketID, s.chefID)
	s.exec(t, "INSERT INTO news (title, body, author_name) VALUES ('Entwurf', 'Text', 'Chef')")
	s.exec(t, "INSERT INTO articles (slug, title, body) VALUES ('leck-entwurf', 'Entwurf', 'Text')")
	s.exec(t, "INSERT INTO gallery_albums (title) VALUES ('Entwurf')")
	// Rundmails: eine Gruppe, ein Entwurf, eine geplante und eine gesendete Rundmail mit den
	// Leck-Konten; ein Konto, das nur Rundmails schreibt und sendet
	circularGroupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Leck-Gruppe') RETURNING id")
	s.exec(t, "INSERT INTO circular_group_members (group_id, user_id) VALUES ($1, $2), ($1, $3)", circularGroupID, captainID, memberID)
	draftCircularID := s.queryText(t, "INSERT INTO circular_mails (subject, body, author_name) VALUES ('Leck-Entwurf', 'Text', 'Chef') RETURNING id")
	sentCircularID := s.queryText(t, "INSERT INTO circular_mails (subject, body, status, author_name, sender_name, sent_at) "+
		"VALUES ('Leck-Rundmail', 'Text', 'sent', 'Chef', 'Chef', now()) RETURNING id")
	scheduledCircularID := s.queryText(t, "INSERT INTO circular_mails (subject, body, status, scheduled_at, author_name, sender_name) "+
		"VALUES ('Leck-Geplant', 'Text', 'scheduled', now() + interval '1 day', 'Chef', 'Chef') RETURNING id")
	for _, circularID := range []string{draftCircularID, scheduledCircularID, sentCircularID} {
		s.exec(t, "INSERT INTO circular_mail_sources (circular_mail_id, kind, group_id, group_name) VALUES ($1, 'group', $2, 'Leck-Gruppe')",
			circularID, circularGroupID)
	}
	s.exec(t, "INSERT INTO circular_mail_recipients (circular_mail_id, user_id, source_id, skip_reason) "+
		"SELECT $1, member.user_id, source.id, 'email_unconfirmed' FROM circular_mail_sources source, circular_group_members member "+
		"WHERE source.circular_mail_id = $1 AND member.group_id = $2", sentCircularID, circularGroupID)
	s.registerPlayer(t, "LeckRund", "leckrund@example.org")
	circularOrgaID := s.queryText(t, "SELECT id FROM users WHERE email = 'leckrund@example.org'")
	circularRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Leck-Rundmails') RETURNING id")
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'management.access'), ($1, 'circulars.manage'), ($1, 'circulars.send')", circularRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", circularOrgaID, circularRoleID)
	// Sponsoren: einer aktiv mit allen privaten Feldern (erscheint in der Seitenleiste), einer inaktiv.
	// Über die Verwaltung angelegt, damit der Speicher der Leiste ihn kennt.
	leakSponsorForm := formValues("name", "Leck-Sponsor", "website_url", "https://leck-sponsor.example.org", "contact_person", "Kontakt",
		"email", "kontakt@example.org", "phone", "0541 123", "street", "Weg 1", "postal_code", "49074", "city", "Stadt", "info", "Infotext", "internal_notes", "Notiz")
	s.orgaClient.postHTMX(t, "/management/sponsors", withValues(leakSponsorForm, "is_active", "on"))
	s.orgaClient.postHTMX(t, "/management/sponsors", withValues(leakSponsorForm, "name", "Leck-Inaktiv-Sponsor"))

	// 3. Sitzungen anmelden, bevor die Adressen geändert werden
	captain := s.loginPlayer(t, "leck1@example.org")
	member := s.loginPlayer(t, "leck2@example.org")
	orga := s.loginPlayer(t, "leck3@example.org")
	circularOrga := s.loginPlayer(t, "leckrund@example.org")
	deskHelper := s.loginPlayer(t, "leckkasse@example.org")
	guard := s.loginPlayer(t, "leckwache@example.org")

	// 4. Geheimnisse markieren: eindeutige Werte, die nirgends zufällig vorkommen
	s.exec(t, "UPDATE users SET lan_card_id = 'LECKKARTE' || id || 'X', street = 'LECKSTRASSE' || id || 'X', "+
		"last_name = 'LECKNAME' || id || 'X', email = 'leckmail' || id || 'x@example.invalid', birth_date = DATE '1900-01-01' + id::int")
	s.exec(t, "UPDATE users SET internal_note = 'LECKKONTONOTIZ' || id || 'X'")
	s.exec(t, "UPDATE tournament_teams SET join_password = 'LECKPASS' || id || 'X' WHERE join_password <> ''")
	// Setzplatz und Gruppe, solange das Turnier nicht gestartet ist: Zahlen, die sonst nirgends vorkommen
	s.exec(t, "UPDATE tournament_teams SET seeding_position = 987100000 + id, group_number = 987200000 + id WHERE tournament_id = ANY($1)", []string{tournamentID, drawnTournamentID})
	s.exec(t, "UPDATE support_ticket_posts SET body = 'LECKNOTIZ' || id || 'X' WHERE is_internal_note")
	s.exec(t, "UPDATE sponsors SET internal_notes = 'LECKSPONSOR' || id || 'X', contact_person = 'LECKKONTAKT' || id || 'X', "+
		"email = 'leckkontakt' || id || 'x@example.invalid', phone = 'LECKTEL' || id || 'X', street = 'LECKSPONSORWEG' || id || 'X', "+
		"info = 'LECKINFO' || id || 'X'")
	s.exec(t, "UPDATE news SET title = 'LECKENTWURF' || id || 'X' WHERE published_at IS NULL")
	s.exec(t, "UPDATE articles SET title = 'LECKARTIKEL' || id || 'X' WHERE NOT is_published")
	s.exec(t, "UPDATE gallery_albums SET title = 'LECKALBUM' || id || 'X' WHERE NOT is_published")
	s.exec(t, "UPDATE event_seats SET block_note = 'LECKSPERRE' || event_id || 'X' WHERE user_id IS NULL AND block_note <> ''")
	secrets := s.loadLeakSecrets(t)

	// 5. Zweite App: alle Templates geben nur den Dump ihrer Daten aus
	onDumpServer, dumpLog := s.startDumpApp(t)

	// 6. Betrachter und was sie sehen dürfen: die eigenen Angaben (Konto-Seite), die Orga mit
	//    events.manage zusätzlich Namen und Adressen der Konten (Teilnehmerliste, Suche),
	//    der Kapitän das Passwort seines Teams – sonst nichts. Warum ein Platz gesperrt ist, liest jeder
	//    außer dem Gast
	isOwn := func(userID string) func(leakSecret) bool {
		return func(secret leakSecret) bool {
			if secret.kind == "Sperrgrund" {
				return true
			}
			return userID != "" && secret.ownerID == userID && (secret.kind == "Straße" || secret.kind == "Geburtsdatum" ||
				secret.kind == "Nachname" || secret.kind == "E-Mail")
		}
	}
	tournamentURL := publicTournamentsURL(eventID) + "/" + tournamentID
	publicSeeds := []string{"/", "/news", "/events", "/events/" + eventID, tournamentURL,
		publicTournamentsURL(eventID) + "/" + drawnTournamentID, "/gallery", "/team", "/info"}
	accountSeeds := append([]string{"/account", "/dashboard", "/support", "/support/" + ticketID}, publicSeeds...)
	viewers := []*leakViewer{
		{name: "Gast", seeds: publicSeeds, normal: s.anonymous, isAllowed: func(leakSecret) bool { return false }},
		{name: "Mitglied", userID: memberID, seeds: accountSeeds, normal: member, isAllowed: isOwn(memberID)},
		{name: "Kapitän", userID: captainID, seeds: accountSeeds, normal: captain, isAllowed: func(secret leakSecret) bool {
			return isOwn(captainID)(secret) || (secret.kind == "Team-Passwort" && secret.ownerID == captainID)
		}},
		{name: "Orga (Events)", userID: orgaID, normal: orga,
			seeds: append([]string{"/management", "/management/events", "/management/events/" + eventID}, accountSeeds...),
			isAllowed: func(secret leakSecret) bool {
				return isOwn(orgaID)(secret) || secret.kind == "Nachname" || secret.kind == "E-Mail"
			}},
		// Rundmails zeigen von anderen Konten den Nickname, in den Gruppen auch den Nachnamen (Mitgliedertabelle);
		// E-Mail nennen nur die Treffer der Mitgliedersuche, die der Crawler nicht ansteuert (unten geprüft)
		{name: "Orga (Rundmails)", userID: circularOrgaID, normal: circularOrga,
			seeds: append([]string{"/management", "/management/circulars", "/management/circulars/new",
				"/management/circulars/" + draftCircularID, "/management/circulars/" + draftCircularID + "/send",
				"/management/circulars/" + scheduledCircularID, "/management/circulars/" + sentCircularID, "/management/circular-groups", "/management/circular-groups/" + circularGroupID}, accountSeeds...),
			isAllowed: func(secret leakSecret) bool { return isOwn(circularOrgaID)(secret) || secret.kind == "Nachname" }},
		// Sperren und Vorfälle zeigen getippte Adressen und Nicknames, sonst nichts von einem Konto
		{name: "Wache (Sicherheit)", userID: guardID, normal: guard,
			seeds:     append([]string{"/admin", "/admin/security", "/admin/security?kind=login_blocked"}, accountSeeds...),
			isAllowed: isOwn(guardID)},
		// Die Kasse zeigt Namen aller Angemeldeten, im Personen-Panel auch E-Mail, Geburtsdatum,
		// LAN-Card und die interne Notiz (die außer ihr niemand hier sehen darf)
		{name: "Kasse", userID: deskID, normal: deskHelper,
			seeds: append([]string{"/management", "/management/check-in", checkInURL(eventID), checkInURL(eventID) + "?q=Leck",
				checkInURL(eventID) + "/counts", checkInURL(eventID) + "/candidates?q=LeckRund",
				checkInURL(eventID) + "/attendees/" + captainID, checkInURL(eventID) + "/attendees/" + memberID,
				// Nicht angemeldet: das Panel, das nur liest
				checkInURL(eventID) + "/attendees/" + circularOrgaID}, accountSeeds...),
			isAllowed: func(secret leakSecret) bool {
				return isOwn(deskID)(secret) || secret.kind == "Nachname" || secret.kind == "E-Mail" ||
					secret.kind == "Geburtsdatum" || secret.kind == "LAN-Card" || secret.kind == "Konto-Notiz"
			}},
	}

	// 7. Crawlen und prüfen
	for _, viewer := range viewers {
		viewer.dump = onDumpServer(viewer.normal)
		s.crawlForLeaks(t, viewer, secrets)
	}

	// 8. Plausibilität: Der Crawler hat genug gesehen, die Dump-App liefert Daten, und der
	//    Kapitän sieht im Dump sein Passwort (sonst bewiese das Fehlen bei den anderen nichts)
	for _, viewer := range viewers {
		s.check(t, "Lecktest "+viewer.name+": genug Seiten gecrawlt", "1", boolText(viewer.visited >= 10))
		s.check(t, "Lecktest "+viewer.name+": Dump-App liefert Daten", "1", boolText(viewer.dumpedSelf))
	}
	// Liste und Kandidaten der Kasse bekommen weniger als das Panel: keine E-Mail, keine LAN-Card,
	// keine interne Notiz und kein Geburtsdatum anderer Konten (nur das Alter)
	deskListDump := onDumpServer(deskHelper).get(t, checkInURL(eventID)).Body +
		onDumpServer(deskHelper).getHTMX(t, checkInURL(eventID)+"/candidates?q=LeckRund").Body
	s.check(t, "Lecktest Kasse: Dump der Liste liefert Daten", "1|1", has(deskListDump, "Leck1")+"|"+has(deskListDump, "LeckRund"))
	for _, secret := range secrets {
		isPanelOnly := secret.kind == "E-Mail" || secret.kind == "LAN-Card" || secret.kind == "Geburtsdatum" ||
			secret.kind == "Konto-Notiz"
		if isPanelOnly && secret.ownerID != deskID && strings.Contains(deskListDump, secret.value) {
			t.Errorf("Lecktest Kasse: %s von Konto %s in den Daten der Liste", secret.kind, secret.ownerID)
		}
	}
	// Wer nicht angemeldet ist, zeigt der Kasse weder E-Mail noch Geburtsdatum oder Adresse
	strangerDump := onDumpServer(deskHelper).getHTMX(t, checkInURL(eventID)+"/attendees/"+circularOrgaID).Body
	s.check(t, "Lecktest Kasse: Dump des Panels ohne Anmeldung liefert Daten", "1", has(strangerDump, "LeckRund"))
	s.check(t, "Lecktest Kasse: interne Notiz im Panel (angemeldet und nicht)", "1|1",
		has(onDumpServer(deskHelper).getHTMX(t, checkInURL(eventID)+"/attendees/"+captainID).Body, "LECKKONTONOTIZ"+captainID+"X")+"|"+
			has(strangerDump, "LECKKONTONOTIZ"+circularOrgaID+"X"))
	for _, secret := range secrets {
		isWithheld := secret.kind == "E-Mail" || secret.kind == "Geburtsdatum" || secret.kind == "Straße"
		if isWithheld && secret.ownerID == circularOrgaID && strings.Contains(strangerDump, secret.value) {
			t.Errorf("Lecktest Kasse: %s im Panel eines Nicht-Angemeldeten", secret.kind)
		}
	}
	// Rundmail-Gruppen: Die Mitgliedertabelle nennt den Nachnamen, die Treffer der Suche Nachnamen und E-Mail –
	// beides nie Straße, Geburtsdatum, LAN-Card oder Konto-Notiz. Gesucht wird nach der eindeutigen Adresse des
	// Orga-Kontos (jedes Konto trägt hier „leckmail…“, ein Treffer über „Leck“ würde bei 20 abgeschnitten).
	circularGroupURL := "/management/circular-groups/" + circularGroupID
	groupDump := onDumpServer(circularOrga).get(t, circularGroupURL).Body
	candidatesDump := onDumpServer(circularOrga).getHTMX(t, circularGroupURL+"/candidates?q=leckmail"+orgaID+"x").Body
	s.check(t, "Lecktest Rundmail-Gruppen: Dump liefert Daten", "1|1|1|1",
		has(groupDump, "LECKNAME"+captainID+"X")+"|"+has(candidatesDump, "Leck3")+"|"+
			has(candidatesDump, "LECKNAME"+orgaID+"X")+"|"+has(candidatesDump, "leckmail"+orgaID+"x@example.invalid"))
	for _, secret := range secrets {
		if secret.ownerID == circularOrgaID {
			continue
		}
		if secret.kind != "Nachname" && strings.Contains(groupDump, secret.value) {
			t.Errorf("Lecktest Rundmail-Gruppen: %s von Konto %s in den Daten der Gruppenseite", secret.kind, secret.ownerID)
		}
		if secret.kind != "Nachname" && secret.kind != "E-Mail" && strings.Contains(candidatesDump, secret.value) {
			t.Errorf("Lecktest Rundmail-Gruppen: %s von Konto %s in den Daten der Mitgliedersuche", secret.kind, secret.ownerID)
		}
	}
	guardDump := onDumpServer(guard).get(t, "/admin/security").Body
	s.check(t, "Lecktest Wache: Dump der Vorfälle liefert Daten", "1", has(guardDump, "Leck2"))
	captainPassword := s.queryText(t, "SELECT join_password FROM tournament_teams WHERE id=$1", teamID)
	s.check(t, "Lecktest: Kapitän sieht sein Passwort im Dump", "1", has(onDumpServer(captain).get(t, tournamentURL).Body, captainPassword))
	s.check(t, "Lecktest: Mitglied sieht es nicht", "0", has(onDumpServer(member).get(t, tournamentURL).Body, captainPassword))
	// Gründe der Sperren (vom Event und vom Sitzplan): Das Mitglied hat beide in den Daten der Event-Seite, der Gast
	// nur die gesperrten Plätze. Dass er keinen Grund sieht, prüft der Crawler oben auf allen Seiten
	blockNote := "LECKSPERRE" + eventID + "X"
	memberEventDump := onDumpServer(member).get(t, "/events/"+eventID).Body
	guestEventDump := onDumpServer(s.anonymous).get(t, "/events/"+eventID).Body
	s.check(t, "Lecktest: Mitglied sieht beide Sperrgründe im Dump", "1|1", has(memberEventDump, blockNote)+"|"+has(memberEventDump, "LECKSPERREPLANX"))
	s.check(t, "Lecktest: Gast bekommt den Sitzplan mit gesperrten Plätzen", "1|1|1", has(guestEventDump, "seats.seatMap")+"|"+
		has(guestEventDump, "A-02")+"|"+has(guestEventDump, "&#34;blocked&#34;"))
	for _, logLine := range strings.Split(dumpLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") {
			t.Errorf("dump-app: %s", logLine)
		}
	}
}

// loadLeakSecrets liest alle markierten Geheimnisse aus der Datenbank, dazu Passwort-Hashes,
// Sitzungen und Keycloak-Verknüpfungen, die niemand außer dem Server je sehen darf.
func (s *suite) loadLeakSecrets(t *testing.T) []leakSecret {
	t.Helper()
	var secrets []leakSecret
	collect := func(kind, sql string) {
		rows, err := s.db.Query(context.Background(), sql)
		if err != nil {
			t.Fatalf("geheimnisse %s lesen: %v", kind, err)
		}
		defer rows.Close()
		for rows.Next() {
			var value, ownerID string
			if err := rows.Scan(&value, &ownerID); err != nil {
				t.Fatalf("geheimnis %s lesen: %v", kind, err)
			}
			if value != "" {
				secrets = append(secrets, leakSecret{kind: kind, value: value, ownerID: ownerID})
			}
		}
	}
	collect("LAN-Card", "SELECT lan_card_id, id::text FROM users")
	collect("Straße", "SELECT street, id::text FROM users")
	collect("Nachname", "SELECT last_name, id::text FROM users")
	collect("E-Mail", "SELECT email, id::text FROM users")
	collect("Geburtsdatum", "SELECT to_char(birth_date, 'YYYY-MM-DD'), id::text FROM users WHERE birth_date IS NOT NULL")
	collect("Passwort-Hash", "SELECT password_hash, id::text FROM users WHERE password_hash IS NOT NULL")
	// Push: Adresse und Schlüssel der Geräte nennt keine Seite, auch nicht dem Besitzer
	collect("Push-Endpunkt", "SELECT endpoint, user_id::text FROM push_subscriptions")
	collect("Push-Schlüssel", "SELECT p256dh, user_id::text FROM push_subscriptions")
	collect("Push-Auth", "SELECT auth, user_id::text FROM push_subscriptions")
	if privateKey := s.pushPrivateKey(t); privateKey != "" {
		secrets = append(secrets, leakSecret{kind: "Push-Privatschlüssel", value: privateKey})
	}
	collect("Keycloak-Subject", "SELECT keycloak_subject, id::text FROM users WHERE keycloak_subject IS NOT NULL")
	collect("Sitzung", "SELECT token_hash, user_id::text FROM sessions")
	collect("Team-Passwort", "SELECT join_password, captain_user_id::text FROM tournament_teams")
	// Hinweise der Spiele eines ausgelosten Turniers (nur die Orga im Turnier sieht sie; hier loggt niemand so ein)
	collect("Paarung (ausgelost)", "SELECT m.note, '' FROM tournament_matches m JOIN tournaments t ON t.id = m.tournament_id WHERE t.status = 'drawn'")
	// Setzliste und Gruppen kennt bis zum Start nur die Orga des Turniers (hier loggt sie sich nicht ein)
	collect("Setzplatz", "SELECT seeding_position::text, '' FROM tournament_teams WHERE seeding_position > 987100000")
	collect("Gruppe", "SELECT group_number::text, '' FROM tournament_teams WHERE group_number > 987200000")
	collect("Interne Notiz", "SELECT body, '' FROM support_ticket_posts WHERE is_internal_note")
	collect("Konto-Notiz", "SELECT internal_note, id::text FROM users")
	collect("Sponsor-Notiz", "SELECT internal_notes, '' FROM sponsors")
	collect("Sponsor-Kontaktperson", "SELECT contact_person, '' FROM sponsors")
	collect("Sponsor-E-Mail", "SELECT email, '' FROM sponsors")
	collect("Sponsor-Telefon", "SELECT phone, '' FROM sponsors")
	collect("Sponsor-Straße", "SELECT street, '' FROM sponsors")
	collect("Sponsor-Info", "SELECT info, '' FROM sponsors")
	collect("Inaktiver Sponsor", "SELECT name, '' FROM sponsors WHERE NOT is_active")
	// Warum ein Platz gesperrt ist: für das Event durch die Orga oder im Sitzplan
	collect("Sperrgrund", "SELECT DISTINCT block_note, '' FROM event_seats WHERE user_id IS NULL")
	collect("Sperrgrund", "SELECT cell->>'blockNote', '' FROM seating_plans, jsonb_array_elements(cells) AS cell WHERE cell->>'blockNote' LIKE 'LECKSPERRE%'")
	collect("News-Entwurf", "SELECT title, '' FROM news WHERE published_at IS NULL")
	collect("Artikel-Entwurf", "SELECT title, '' FROM articles WHERE NOT is_published")
	collect("Album-Entwurf", "SELECT title, '' FROM gallery_albums WHERE NOT is_published")
	return secrets
}

// dumpOverrides baut die Template-Overrides der Dump-App: das Layout "base" gibt zusätzlich zum
// Inhalt {{dump .}} aus, jedes öffentliche Fragment aus partials/ nur {{dump .}}. Seiten laufen über
// "base", öffentliche HTMX-Antworten über ihr Fragment – so erscheint in jeder Antwort alles, was ein
// Theme dort erreichen kann. Fragmente von Admin-Bereich und Verwaltung kann ein Theme nicht
// ersetzen (web/template_sets.go); ihre Seiten erfasst der Dump von "base".
func dumpOverrides(t *testing.T) fs.FS {
	t.Helper()
	definePattern := regexp.MustCompile(`\{\{-?\s*define\s+"([^"]+)"`)
	partialFiles, err := fs.Glob(templates.Files, "partials/*.html")
	if err != nil || len(partialFiles) == 0 {
		t.Fatalf("partials auflisten: %v", err)
	}
	var overrides strings.Builder
	for _, partialFile := range partialFiles {
		if fileName := filepath.Base(partialFile); fileName == "admin.html" || fileName == "management.html" || strings.HasSuffix(fileName, "_admin.html") {
			continue
		}
		content, err := fs.ReadFile(templates.Files, partialFile)
		if err != nil {
			t.Fatalf("%s lesen: %v", partialFile, err)
		}
		for _, match := range definePattern.FindAllStringSubmatch(string(content), -1) {
			fmt.Fprintf(&overrides, "{{define %q}}<pre class=\"dump\">{{dump .}}</pre>{{end}}\n", match[1])
		}
	}
	return fstest.MapFS{
		// "base" muss die geschützten Blöcke aufrufen (web/template_sets.go)
		"layouts/dump.html": {Data: []byte(`{{define "base"}}<!doctype html>{{template "html_start" .}}{{template "head_assets" .}}{{template "impersonation_bar" .}}` +
			`<pre class="dump">{{dump .}}</pre>{{template "site_main" .}}{{end}}`)},
		"partials/dump.html": {Data: []byte(overrides.String())},
	}
}

// linkPattern findet Adressen in Links und HTMX-Attributen (GET).
var linkPattern = regexp.MustCompile(`(href|hx-get)="(/[^"]*)"`)

// crawlSkipped sind Adressen, die der Crawler nicht aufruft: Dateien, Rückwege fremder
// Dienste (die einzigen GET-Routen, die etwas speichern) und Abmelden.
var crawlSkipped = []string{"/static/", "/media/", "/favicon.ico", "/logout", "/payment/return", "/discord/callback", "/csp-report"}

// crawlForLeaks besucht ab den Startadressen alle erreichbaren Seiten und HTMX-Fragmente
// (GET) eines Betrachters, ruft jede auch auf der Dump-App ab und meldet jedes Geheimnis,
// das der Betrachter nicht sehen darf.
func (s *suite) crawlForLeaks(t *testing.T, viewer *leakViewer, secrets []leakSecret) {
	t.Helper()
	type crawlTarget struct {
		path    string
		isHTMX  bool
		isSeed  bool
		viaPath string
	}
	queue := make([]crawlTarget, 0, len(viewer.seeds))
	for _, seed := range viewer.seeds {
		queue = append(queue, crawlTarget{path: seed, isSeed: true})
	}
	seen := map[string]bool{}
	shapeCounts := map[string]int{}
	digitsPattern := regexp.MustCompile(`[0-9]+`)
	reported := map[string]bool{}

	for len(queue) > 0 && viewer.visited < maxURLsPerViewer {
		target := queue[0]
		queue = queue[1:]
		key := fmt.Sprintf("%t %s", target.isHTMX, target.path)
		if seen[key] || isCrawlSkipped(target.path) {
			continue
		}
		seen[key] = true
		shape := fmt.Sprintf("%t %s", target.isHTMX, digitsPattern.ReplaceAllString(target.path, "N"))
		if !target.isSeed && shapeCounts[shape] >= maxURLsPerShape {
			continue
		}
		shapeCounts[shape]++
		viewer.visited++

		// 1. Normale App: Links für den weiteren Weg
		normalResponse := viewer.normal.send(t, http.MethodGet, target.path, nil, target.isHTMX)
		for _, match := range linkPattern.FindAllStringSubmatch(normalResponse.Body, -1) {
			path, _, _ := strings.Cut(html.UnescapeString(match[2]), "#")
			if path != "" && !strings.HasPrefix(path, "//") {
				queue = append(queue, crawlTarget{path: path, isHTMX: match[1] == "hx-get", viaPath: target.path})
			}
		}
		if location := normalResponse.Header.Get("Location"); strings.HasPrefix(location, "/") && !strings.HasPrefix(location, "//") {
			queue = append(queue, crawlTarget{path: location, isHTMX: target.isHTMX, viaPath: target.path})
		}

		// 2. Dump-App: alles, was die Templates dieser Antwort erreichen
		dumpResponse := viewer.dump.send(t, http.MethodGet, target.path, nil, target.isHTMX)
		if strings.Contains(dumpResponse.Body, "web.PageData") {
			viewer.dumpedSelf = true
		}
		if normalResponse.Status < 500 && dumpResponse.Status >= 500 {
			t.Errorf("%s: %s liefert in der dump-app %d", viewer.name, target.path, dumpResponse.Status)
		}

		// 3. Geheimnisse in beiden Antworten
		for _, secret := range secrets {
			if viewer.isAllowed(secret) {
				continue
			}
			for _, body := range []string{normalResponse.Body, dumpResponse.Body} {
				if !strings.Contains(body, secret.value) {
					continue
				}
				reportKey := secret.kind + " " + shape
				if !reported[reportKey] {
					reported[reportKey] = true
					t.Errorf("%s sieht %s %q (Konto %s) unter %s (htmx=%t, gefunden über %s)",
						viewer.name, secret.kind, secret.value, secret.ownerID, target.path, target.isHTMX, target.viaPath)
				}
				break
			}
		}
	}
	shapes := make([]string, 0, len(shapeCounts))
	for shape := range shapeCounts {
		shapes = append(shapes, shape)
	}
	sort.Strings(shapes)
	t.Logf("%s: %d Adressen, %d Formen", viewer.name, viewer.visited, len(shapes))
}

// isCrawlSkipped meldet, ob der Crawler die Adresse auslässt.
func isCrawlSkipped(path string) bool {
	parsedURL, err := url.Parse(path)
	if err != nil {
		return true
	}
	for _, skipped := range crawlSkipped {
		if strings.Contains(parsedURL.Path, skipped) {
			return true
		}
	}
	return false
}
