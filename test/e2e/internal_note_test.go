//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testInternalNote prüft die interne Notiz je Konto (Orga, Klartext): Speichern und Lesen unter
// Admin → Nutzer und im Personen-Panel der Kasse, die Rechte (nur lesen, fremdes Konto mit mehr
// Rechten, Übernahme, fremdes Event), Länge und Escaping – und dass der Nutzer selbst sie nie sieht.
// Die Gegenprobe über alle Seiten anderer Betrachter macht der Bereich „Template-Daten“.
func (s *suite) testInternalNote(t *testing.T) {
	anonymous, admin := s.anonymous, s.adminClient
	if admin == nil || s.chefID == "" {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Aufbau: Konten, Rollen, Events ----------
	createAccount := func(nickname, mailbox string) string {
		s.registerPlayer(t, nickname, mailbox+"@notiz.example.org")
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", mailbox+"@notiz.example.org")
		requireID(t, "Notiz-Konto "+mailbox, userID)
		return userID
	}
	createRole := func(name, userID string, permissions ...string) {
		roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", name)
		for _, permission := range permissions {
			s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
		}
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	}
	viewerID := createAccount("Notizleserin", "leser")
	createRole("E2E-Notiz-Lesen", viewerID, "admin.access", "users.view")
	managerID := createAccount("Notizverwalter", "verwalter")
	createRole("E2E-Notiz-Verwalten", managerID, "admin.access", "users.view", "users.manage")
	deskID := createAccount("Notizkasse", "kasse")
	createRole("E2E-Notiz-Kasse", deskID, "management.access", "events.check_in")

	targetID := createAccount("Notizziel", "ziel")
	strangerID := createAccount("Notizfremd", "fremd")
	elsewhereID := createAccount("Notizanderswo", "anderswo")

	eventID := s.createEvent(t, "Notizparty", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=0")
	otherEventID := s.createEvent(t, "Notizparty Zwei", "max_participants=20&min_age=0&max_tournament_tokens=0&entry_fee=0")
	requireID(t, "Notizparty", eventID)
	requireID(t, "Notizparty Zwei", otherEventID)
	s.addAttendee(t, eventID, targetID, "registered")
	s.addAttendee(t, eventID, s.chefID, "orga")
	s.addAttendee(t, otherEventID, elsewhereID, "registered")

	viewer := s.loginPlayer(t, "leser@notiz.example.org")
	manager := s.loginPlayer(t, "verwalter@notiz.example.org")
	desk := s.loginPlayer(t, "kasse@notiz.example.org")
	target := s.loginPlayer(t, "ziel@notiz.example.org")

	userURL := func(userID string) string { return "/admin/users/" + userID }
	noteURL := func(userID string) string { return userURL(userID) + "/internal-note" }
	deskPerson := func(userID string) string { return checkInURL(eventID) + "/attendees/" + userID }
	stored := func(userID string) string {
		return s.queryText(t, "SELECT internal_note FROM users WHERE id=$1", userID)
	}
	const textarea = `name="internal_note"`

	// ---------- Admin → Nutzer: speichern und lesen ----------
	s.check(t, "Bestehende Konten: leer", "", stored(targetID))
	s.check(t, "Liste ohne Notiz: keine Marke", "0", has(admin.getHTMX(t, "/admin/users?q=Notizziel").Body, ">Notiz</span>"))
	result := admin.postHTMX(t, noteURL(targetID), formValues("internal_note", "  Nussallergie\r\nsitzt neben der Technik  "))
	s.check(t, "Admin speichert: Karte und Toast", "200|1|1",
		result.code()+"|"+has(result.Body, `id="user-internal-note"`)+"|"+has(result.header("HX-Trigger"), "gespeichert"))
	s.check(t, "… ohne Leerraum, Zeilenumbruch als \\n", "Nussallergie\nsitzt neben der Technik", stored(targetID))
	s.check(t, "… Nutzerseite zeigt sie", "1", has(admin.get(t, userURL(targetID)).Body, "Nussallergie\nsitzt neben der Technik</textarea>"))
	s.check(t, "Ohne HTMX: Weiterleitung", "303 "+userURL(targetID),
		admin.post(t, noteURL(targetID), formValues("internal_note", "Nussallergie")).codeAndRedirect())
	list := admin.getHTMX(t, "/admin/users?q=Notizziel").Body
	s.check(t, "Liste: Marke, nie der Text", "1|0", has(list, ">Notiz</span>")+"|"+has(list, "Nussallergie"))
	s.check(t, "Leeren entfernt sie", "200|", admin.postHTMX(t, noteURL(targetID), formValues("internal_note", " \r\n ")).code()+"|"+stored(targetID))

	// ---------- Länge ----------
	atLimit := strings.Repeat("ä", 2000)
	s.check(t, "2000 Zeichen (Umlaute)", "200|2000",
		admin.postHTMX(t, noteURL(targetID), formValues("internal_note", atLimit)).code()+"|"+
			s.queryText(t, "SELECT char_length(internal_note) FROM users WHERE id=$1", targetID))
	result = admin.postHTMX(t, noteURL(targetID), formValues("internal_note", atLimit+"ö"))
	s.check(t, "2001 Zeichen: Meldung, Eingabe bleibt", "200|1|1",
		result.code()+"|"+has(result.Body, "Höchstens 2000 Zeichen")+"|"+has(result.Body, atLimit+"ö</textarea>"))
	s.check(t, "… ohne HTMX: 422", "422", admin.post(t, noteURL(targetID), formValues("internal_note", atLimit+"ö")).code())
	s.check(t, "… nichts geändert", atLimit, stored(targetID))

	// ---------- Rechte in Admin → Nutzer ----------
	admin.postHTMX(t, noteURL(targetID), formValues("internal_note", "GEHEIMNOTIZ Ziel"))
	s.check(t, "Anonym → Login", "303", anonymous.post(t, noteURL(targetID), formValues("internal_note", "x")).code())
	s.check(t, "Ohne Recht: 403", "403", target.postHTMX(t, noteURL(targetID), formValues("internal_note", "x")).code())
	page := viewer.get(t, userURL(targetID)).Body
	s.check(t, "users.view: liest nur", "1|0|0", has(page, "GEHEIMNOTIZ Ziel")+"|"+has(page, textarea)+"|"+has(page, "Notiz speichern"))
	s.check(t, "users.view: speichern 403", "403", viewer.postHTMX(t, noteURL(targetID), formValues("internal_note", "x")).code())
	s.check(t, "users.manage: speichern", "200", manager.postHTMX(t, noteURL(targetID), formValues("internal_note", "GEHEIMNOTIZ Ziel")).code())
	admin.postHTMX(t, noteURL(s.chefID), formValues("internal_note", "GEHEIMNOTIZ Chef"))
	s.check(t, "Konto mit mehr Rechten: nur lesen und 403", "0|403|GEHEIMNOTIZ Chef",
		has(manager.get(t, userURL(s.chefID)).Body, textarea)+"|"+
			manager.postHTMX(t, noteURL(s.chefID), formValues("internal_note", "x")).code()+"|"+stored(s.chefID))
	s.check(t, "Unbekanntes Konto: 404", "404", admin.postHTMX(t, noteURL("999999"), formValues("internal_note", "x")).code())
	s.check(t, "Kontoformular speichert und lässt die Notiz stehen", "200|GEHEIMNOTIZ Ziel",
		admin.saveLoaded(t, userURL(targetID), withValues(profileForm("Notizziel", "ziel@notiz.example.org"),
			"is_active", "on", "internal_note", "überschrieben")).code()+"|"+stored(targetID))

	// ---------- Kasse ----------
	panel := desk.getHTMX(t, deskPerson(targetID)).Body
	s.check(t, "Kasse: Notiz und Formular", "1|1|1",
		has(panel, `class="check-in-person__note"`)+"|"+has(panel, "GEHEIMNOTIZ Ziel")+"|"+
			has(panel, `hx-post="`+deskPerson(targetID)+`/internal-note"`))
	result = desk.postHTMX(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", "GEHEIMNOTIZ Kasse"))
	s.check(t, "Kasse speichert: Panel und Toast", "200|1|1|GEHEIMNOTIZ Kasse",
		result.code()+"|"+has(result.Body, "GEHEIMNOTIZ Kasse")+"|"+has(result.header("HX-Trigger"), "gespeichert")+"|"+stored(targetID))
	s.check(t, "… ohne HTMX: Weiterleitung", "303 "+deskPerson(targetID),
		desk.post(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", "GEHEIMNOTIZ Kasse")).codeAndRedirect())
	result = desk.postHTMX(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", atLimit+"ö"))
	s.check(t, "Kasse 2001 Zeichen: Meldung", "200|1|GEHEIMNOTIZ Kasse",
		result.code()+"|"+has(result.Body, "Höchstens 2000 Zeichen")+"|"+stored(targetID))
	s.check(t, "… ohne HTMX: 422", "422", desk.post(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", atLimit+"ö")).code())

	s.check(t, "Kasse anonym → Login", "303", anonymous.post(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", "x")).code())
	s.check(t, "Kasse ohne Recht: 403", "403", viewer.postHTMX(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", "x")).code())
	admin.postHTMX(t, noteURL(strangerID), formValues("internal_note", "GEHEIMNOTIZ Fremd"))
	admin.postHTMX(t, noteURL(elsewhereID), formValues("internal_note", "GEHEIMNOTIZ Anderswo"))
	s.check(t, "Kasse, nicht angemeldet: 404", "404|GEHEIMNOTIZ Fremd",
		desk.postHTMX(t, deskPerson(strangerID)+"/internal-note", formValues("internal_note", "x")).code()+"|"+stored(strangerID))
	s.check(t, "Kasse, anderes Event: 404", "404|GEHEIMNOTIZ Anderswo",
		desk.postHTMX(t, deskPerson(elsewhereID)+"/internal-note", formValues("internal_note", "x")).code()+"|"+stored(elsewhereID))
	panel = desk.getHTMX(t, deskPerson(strangerID)).Body
	s.check(t, "Kasse, nicht angemeldet: nur lesen", "1|0", has(panel, "GEHEIMNOTIZ Fremd")+"|"+has(panel, textarea))
	panel = desk.getHTMX(t, deskPerson(s.chefID)).Body
	s.check(t, "Kasse, Administrator: liest, ändert nicht", "1|0|403|GEHEIMNOTIZ Chef",
		has(panel, "GEHEIMNOTIZ Chef")+"|"+has(panel, textarea)+"|"+
			desk.postHTMX(t, deskPerson(s.chefID)+"/internal-note", formValues("internal_note", "x")).code()+"|"+stored(s.chefID))

	// ---------- Während einer Übernahme ----------
	admin.postHTMX(t, userURL(deskID)+"/impersonate", nil)
	s.check(t, "Übernahme an der Kasse: nur lesen und 403", "0|403",
		has(admin.getHTMX(t, deskPerson(targetID)).Body, textarea)+"|"+
			admin.postHTMX(t, deskPerson(targetID)+"/internal-note", formValues("internal_note", "x")).code())
	admin.post(t, "/impersonation/end", nil)
	admin.postHTMX(t, userURL(managerID)+"/impersonate", nil)
	s.check(t, "Übernahme im Admin: nur lesen und 403", "0|403",
		has(admin.get(t, userURL(targetID)).Body, textarea)+"|"+
			admin.postHTMX(t, noteURL(targetID), formValues("internal_note", "x")).code())
	admin.post(t, "/impersonation/end", nil)
	s.check(t, "… nichts geändert", "GEHEIMNOTIZ Kasse", stored(targetID))

	// ---------- Der Nutzer selbst sieht sie nie ----------
	for _, path := range []string{"/", "/account", "/dashboard", "/events/" + eventID} {
		s.check(t, "Eigene Seite "+path+": ohne Notiz", "200|0",
			target.get(t, path).code()+"|"+has(target.get(t, path).Body, "GEHEIMNOTIZ"))
	}

	// ---------- Escaping ----------
	admin.postHTMX(t, noteURL(targetID), formValues("internal_note", xssName))
	page = admin.get(t, userURL(targetID)).Body + viewer.get(t, userURL(targetID)).Body + desk.getHTMX(t, deskPerson(targetID)).Body
	s.checkNoRawPayload(t, "Interne Notiz", page)
	s.check(t, "… maskiert", "1", has(page, "&lt;script&gt;alert(1)"))
}
