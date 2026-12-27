//go:build e2e

package e2e

// Bereich „Rundmail-Empfänger“: eigene Gruppen (anlegen, umbenennen, Mitglieder über die
// Suche nach Nickname, Name und E-Mail, löschen), die vier Empfängerquellen am Entwurf, das Zählen ohne Doppelte,
// Rechte, Grenzen und Negativtests.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/circulars"
)

// testCircularRecipients prüft Gruppen und Empfängerquellen der Rundmails.
func (s *suite) testCircularRecipients(t *testing.T) {
	participant, anonymous := s.gastClient, s.anonymous
	if participant == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	writer, _ := s.createAccountWithRole(t, "Empfänger Verfasser", "EmpfaengerVerfasser", "empfaenger-verfasser@example.org",
		"management.access", "circulars.manage")
	sender, _ := s.createAccountWithRole(t, "Empfänger Versand", "EmpfaengerVersand", "empfaenger-versand@example.org",
		"management.access", "circulars.send")

	// Vier Konten für die Quellen, eines davon gesperrt
	accountID := func(nickname, email string) string {
		s.registerPlayer(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		return userID
	}
	anna := accountID("QuelleAnna", "quelle-anna@example.org")
	bert := accountID("QuelleBert", "quelle-bert@example.org")
	cleo := accountID("QuelleCleo", "quelle-cleo@example.org")
	locked := accountID("QuelleGesperrt", "quelle-gesperrt@example.org")
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", locked)
	// Eindeutige Namen für die Suche (alle Testkonten heißen sonst „Max Muster“); Berts Vorname ist Markup
	s.exec(t, "UPDATE users SET first_name='Annegret', last_name='Sonnenquell' WHERE id=$1", anna)
	s.exec(t, "UPDATE users SET first_name='<script>alert(4)</script>', last_name='Bertram' WHERE id=$1", bert)
	s.exec(t, "UPDATE users SET first_name='Clementine', last_name='Wolkenfeld' WHERE id=$1", cleo)
	s.exec(t, "UPDATE users SET first_name='Gerda', last_name='Gesperrtmann' WHERE id=$1", locked)

	// pageText liefert die Seite mit einfachen Leerzeichen, damit Tabellenzellen vergleichbar sind.
	pageText := func(body string) string { return strings.Join(strings.Fields(body), " ") }

	// ---------- Gruppen: Rechte ----------
	const groupList = "/management/circular-groups"
	s.check(t, "Anonym: Gruppen → Login", "1|1", has(anonymous.get(t, groupList).redirectURL(), "/login")+"|"+
		has(anonymous.post(t, groupList, formValues("name", "x")).redirectURL(), "/login"))
	s.check(t, "Teilnehmer und reiner Versand: Gruppen verboten", "403|403|403|403",
		participant.get(t, groupList).code()+"|"+participant.post(t, groupList, formValues("name", "x")).code()+"|"+
			sender.get(t, groupList).code()+"|"+sender.post(t, groupList, formValues("name", "x")).code())
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM circular_groups"))

	// ---------- Gruppen anlegen und umbenennen ----------
	for _, invalid := range []struct{ name, value string }{
		{"leer", "  "}, {"Zeilenumbruch", "a\r\nb"}, {"zu lang", strings.Repeat("a", 101)},
	} {
		form := formValues("name", invalid.value)
		htmx := writer.postHTMX(t, groupList, form)
		s.check(t, "Gruppe "+invalid.name+": abgelehnt (HTMX 200, sonst 422)", "200|1|422",
			htmx.code()+"|"+has(htmx.Body, "field__error")+"|"+writer.post(t, groupList, form).code())
	}
	s.checkInvalidCharacters(t, writer, groupList, "name", "", formValues())
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM circular_groups"))
	created := writer.post(t, groupList, formValues("name", " Aufbau-Team "))
	groupID := trailingNumber(created.redirectURL())
	requireID(t, "Gruppe", groupID)
	groupPath := groupList + "/" + groupID
	s.check(t, "Gruppe angelegt, Name ohne Leerraum", "Aufbau-Team", s.queryText(t, "SELECT name FROM circular_groups WHERE id=$1", groupID))
	taken := writer.postHTMX(t, groupList, formValues("name", "aufbau-team"))
	s.check(t, "Gleicher Name (andere Schreibung): abgelehnt", "200|1|422|1",
		taken.code()+"|"+has(taken.Body, "gibt es schon")+"|"+writer.post(t, groupList, formValues("name", "AUFBAU-TEAM")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM circular_groups"))
	otherGroupID := trailingNumber(writer.post(t, groupList, formValues("name", "<script>alert(2)</script>")).redirectURL())
	requireID(t, "zweite Gruppe", otherGroupID)
	for name, path := range map[string]string{"Liste": groupList, "Seite": groupList + "/" + otherGroupID} {
		page := writer.get(t, path)
		s.check(t, "Gruppenname maskiert: "+name, "200|0|1", page.code()+"|"+has(page.Body, "<script>alert")+"|"+has(page.Body, "&lt;script&gt;alert"))
	}
	// The row is the way into a group: the link on its name and, as the first button, "Öffnen" with the same
	// address; "Löschen" stays
	groupListPage := writer.get(t, groupList)
	s.check(t, "Gruppenliste: Zeilen-Link, „Öffnen“-Knopf mit gleicher Adresse und Löschen", "1|1|1",
		has(groupListPage.Body, `class="table__link" href="`+groupPath+`"`)+"|"+
			has(groupListPage.Body, `<a class="btn btn--small" href="`+groupPath+`">Öffnen</a>`)+"|"+
			has(groupListPage.Body, `hx-delete="`+groupPath+`"`))
	renamed := writer.saveLoaded(t, groupPath, formValues("name", "Aufbau"))
	s.check(t, "Umbenennen (HTMX): Meldung", "200|1|Aufbau", renamed.code()+"|"+has(renamed.header("HX-Trigger"), "toast")+"|"+
		s.queryText(t, "SELECT name FROM circular_groups WHERE id=$1", groupID))
	s.checkSubmitLocked(t, "Neue Gruppe", `action="`+groupList+`" method`, groupListPage.Body)
	s.checkSubmitLocked(t, "Gruppe umbenennen", `id="circular-group-name"`, renamed.Body)
	// Das Formular aus der Antwort speichert gleich noch einmal, das der alten Seite nicht mehr
	renamedVersion := formVersionIn(renamed.Body)
	again := writer.postHTMX(t, groupPath, formValues("name", "Aufbau Halle", "form_version", renamedVersion))
	stale := writer.postHTMX(t, groupPath, formValues("name", "Veraltet", "form_version", renamedVersion))
	s.check(t, "Zweimal nacheinander umbenennen geht, mit altem Stand 409", "200|409|1|409|Aufbau Halle", again.code()+"|"+
		stale.code()+"|"+has(stale.Body, "inzwischen")+"|"+writer.post(t, groupPath, formValues("name", "Veraltet")).code()+"|"+
		s.queryText(t, "SELECT name FROM circular_groups WHERE id=$1", groupID))
	invalidName := writer.postHTMX(t, groupPath, formValues("name", "", "form_version", renamedVersion))
	s.check(t, "Feldfehler: Das Formular behält den alten Stand", "200|1|"+renamedVersion,
		invalidName.code()+"|"+has(invalidName.Body, "field__error")+"|"+formVersionIn(invalidName.Body))
	s.check(t, "Unbekannte Gruppe umbenennen → 404", "404",
		writer.postHTMX(t, groupList+"/999999", formValues("name", "x", "form_version", renamedVersion)).code())
	// Über die Seite fällt sie schon beim Laden auf; verschwindet sie erst danach, sagt es das Speichern selbst
	_, renameErr := s.lockCirculars().RenameGroup(context.Background(), 999999, time.Now(), circulars.GroupInput{Name: "x"})
	s.check(t, "… auch beim Speichern selbst nicht gefunden statt veraltet", "true", strconv.FormatBool(errors.Is(renameErr, circulars.ErrGroupNotFound)))
	s.check(t, "Umbenennen ohne HTMX → Seite", "303 "+groupPath, writer.post(t, groupPath,
		formValues("name", "Aufbau-Team", "form_version", writer.formVersion(t, groupPath))).codeAndRedirect())
	conflict := writer.saveLoaded(t, groupPath, formValues("name", "<SCRIPT>alert(2)</script>"))
	s.check(t, "Umbenennen auf vergebenen Namen: abgelehnt", "200|1|Aufbau-Team",
		conflict.code()+"|"+has(conflict.Body, "gibt es schon")+"|"+s.queryText(t, "SELECT name FROM circular_groups WHERE id=$1", groupID))

	s.checkInvalidCharacters(t, writer, groupPath, "name", "", formValues())
	s.check(t, "… nichts geändert", "Aufbau-Team", s.queryText(t, "SELECT name FROM circular_groups WHERE id=$1", groupID))

	// ---------- Mitglieder ----------
	candidatesPath := groupPath + "/candidates?q="
	found := writer.getHTMX(t, candidatesPath+"Quelle")
	s.check(t, "Suche: Nicknames ohne gesperrtes Konto, Treffer mit Name und E-Mail", "200|1|1|0|1|1",
		found.code()+"|"+has(found.Body, "QuelleAnna")+"|"+has(found.Body, "QuelleBert")+"|"+has(found.Body, "QuelleGesperrt")+"|"+
			has(found.Body, "Annegret Sonnenquell")+"|"+has(found.Body, "quelle-anna@example.org"))
	s.checkSubmitLocked(t, "Mitglied hinzufügen", `class="search-hits__form"`, found.Body)
	// Anna wird über jede der fünf Schreibweisen gefunden, auch bei anderer Groß-/Kleinschreibung
	for _, search := range []struct{ name, query string }{
		{"Nickname", "quelleAn"}, {"Vorname", "annegret"}, {"Nachname", "SONNENQUELL"},
		{"vollen Namen", "Annegret Sonnen"}, {"E-Mail", "quelle-anna@"},
	} {
		hit := writer.getHTMX(t, candidatesPath+url.QueryEscape(search.query))
		s.check(t, "Suche nach "+search.name+" findet Anna, sonst niemanden", "200|1|0|0",
			hit.code()+"|"+has(hit.Body, "QuelleAnna")+"|"+has(hit.Body, "QuelleBert")+"|"+has(hit.Body, "QuelleCleo"))
	}
	s.check(t, "Suche: gesperrtes Konto weder über Name noch E-Mail", "0|0|0",
		has(writer.getHTMX(t, candidatesPath+"Gesperrtmann").Body, "QuelleGesperrt")+"|"+
			has(writer.getHTMX(t, candidatesPath+url.QueryEscape("Gerda Gesperrt")).Body, "QuelleGesperrt")+"|"+
			has(writer.getHTMX(t, candidatesPath+url.QueryEscape("quelle-gesperrt@")).Body, "QuelleGesperrt"))
	s.check(t, "Suche: leer findet nichts", "0|0",
		has(writer.getHTMX(t, candidatesPath).Body, "search-hits")+"|"+has(writer.getHTMX(t, candidatesPath+"%20%20").Body, "search-hits"))
	s.check(t, "Suche: Sonderzeichen sind Text", "0", has(writer.getHTMX(t, candidatesPath+"%25").Body, "QuelleAnna"))
	// Der Name ist Eingabe: Markup erscheint nur maskiert, in den Treffern wie in der Mitgliedertabelle
	markupHit := writer.getHTMX(t, candidatesPath+url.QueryEscape("alert(4)"))
	s.check(t, "Suche: Name mit Markup nur maskiert", "1|0|1",
		has(markupHit.Body, "QuelleBert")+"|"+has(markupHit.Body, "<script>alert")+"|"+has(markupHit.Body, "&lt;script&gt;alert(4)"))
	membersPath := groupPath + "/members"
	memberCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM circular_group_members WHERE group_id=$1", groupID)
	}
	added := writer.postHTMX(t, membersPath, formValues("user_id", anna))
	s.check(t, "Mitglied hinzugefügt (Fragment)", "200|1|1", added.code()+"|"+has(added.Body, `id="circular-group-members"`)+"|"+has(added.Body, "QuelleAnna"))
	s.check(t, "Mitgliedertabelle: Name unter dem Nickname, keine E-Mail", "1|0",
		has(pageText(added.Body), "QuelleAnna <span class=\"table__secondary\">Annegret Sonnenquell</span>")+"|"+has(added.Body, "@example.org"))
	s.check(t, "Suche: wer schon Mitglied ist, wird nicht mehr angeboten", "0|0",
		has(writer.getHTMX(t, candidatesPath+"Annegret").Body, "QuelleAnna")+"|"+has(writer.getHTMX(t, candidatesPath+"Quelle").Body, "QuelleAnna"))
	writer.postHTMX(t, membersPath, formValues("user_id", anna))
	s.check(t, "… ein zweites Mal ändert nichts", "1", memberCount())
	s.check(t, "Mitglied ohne HTMX → Seite", "303 "+groupPath, writer.post(t, membersPath, formValues("user_id", bert)).codeAndRedirect())
	groupPage := writer.get(t, groupPath)
	s.check(t, "Mitglied mit Markup im Namen: nur maskiert", "200|0|1|1",
		groupPage.code()+"|"+has(groupPage.Body, "<script>alert(4)")+"|"+has(groupPage.Body, "&lt;script&gt;alert(4)")+"|"+has(groupPage.Body, "Bertram"))
	s.check(t, "Gesperrt, unbekannt, keine Zahl → 404", "404|404|404|2",
		writer.postHTMX(t, membersPath, formValues("user_id", locked)).code()+"|"+
			writer.postHTMX(t, membersPath, formValues("user_id", "999999")).code()+"|"+
			writer.postHTMX(t, membersPath, formValues("user_id", "abc")).code()+"|"+memberCount())
	s.check(t, "Anonym: Suche → Login", "1", has(anonymous.get(t, candidatesPath+"Quelle").redirectURL(), "/login"))
	s.check(t, "Teilnehmer und Versand: Gruppenseite, Suche, Mitglieder, Löschen verboten", "403|403|403|403|403",
		participant.get(t, groupPath).code()+"|"+sender.getHTMX(t, candidatesPath+"Quelle").code()+"|"+
			participant.postHTMX(t, membersPath, formValues("user_id", cleo)).code()+"|"+
			sender.deleteHTMX(t, membersPath+"/"+anna).code()+"|"+sender.deleteHTMX(t, groupPath).code())
	s.check(t, "GET auf Mitglied entfernt nichts", "2", func() string { writer.get(t, membersPath+"/"+anna); return memberCount() }())
	s.check(t, "Unbekannte Gruppe → 404", "404|404|404|404|404",
		writer.get(t, groupList+"/999999").code()+"|"+writer.get(t, groupList+"/abc").code()+"|"+
			writer.postHTMX(t, groupList+"/999999", formValues("name", "x")).code()+"|"+
			writer.postHTMX(t, groupList+"/999999/members", formValues("user_id", anna)).code()+"|"+
			writer.deleteHTMX(t, groupList+"/999999").code())
	s.check(t, "Mitglied entfernen", "200|1", writer.deleteHTMX(t, membersPath+"/"+bert).code()+"|"+memberCount())
	s.check(t, "… kein Mitglied → 404", "404", writer.deleteHTMX(t, membersPath+"/"+bert).code())
	writer.postHTMX(t, membersPath, formValues("user_id", bert))

	// ---------- Quellen ----------
	// Event: Anna bezahlt, Bert angemeldet; Rolle: Anna und Cleo
	eventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
		VALUES ('Rundmail-Event <b>x</b>', now() + interval '30 days', now() + interval '32 days', 50, 0) RETURNING id`)
	requireID(t, "Event", eventID)
	s.addAttendee(t, eventID, anna, "paid")
	s.addAttendee(t, eventID, bert, "registered")
	roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Quellenrolle') RETURNING id")
	requireID(t, "Rolle", roleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $3), ($2, $3)", anna, cleo, roleID)

	createCircular := func(subject string) string {
		circularID := trailingNumber(writer.postHTMX(t, "/management/circulars", formValues("subject", subject, "body", "x")).header("HX-Redirect"))
		requireID(t, subject, circularID)
		return circularID
	}
	circularID := createCircular("An viele")
	circularPath := "/management/circulars/" + circularID
	sourcesPath := circularPath + "/sources"
	sourceCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM circular_mail_sources WHERE circular_mail_id=$1", circularID)
	}
	editCount := func() string { return s.queryText(t, "SELECT edit_count FROM circular_mails WHERE id=$1", circularID) }
	page := writer.get(t, circularPath)
	s.check(t, "Entwurf: Empfängerkarte ohne Quellen", "200|1|1|0", page.code()+"|"+has(page.Body, "Noch keine Empfänger")+"|"+
		has(page.Body, "Derzeit 0 Konten")+"|"+has(page.Body, "<b>x</b>"))

	eventSource := url.Values{"kind": {"event"}, "event_id": {eventID}, "statuses": {"paid"}}
	card := writer.postHTMX(t, sourcesPath, eventSource)
	s.check(t, "Event-Quelle (bezahlt): ein Konto", "200|1|1", card.code()+"|"+has(card.Body, "Derzeit 1 Konto ")+"|"+has(card.Body, `id="circular-sources"`))
	s.check(t, "… Änderung gezählt", "1", editCount())
	s.check(t, "Quelle ohne HTMX → Editor", "303 "+circularPath,
		writer.post(t, sourcesPath, formValues("kind", "group", "group_id", groupID)).codeAndRedirect())
	writer.postHTMX(t, sourcesPath, formValues("kind", "role", "role_id", roleID))
	card = writer.get(t, circularPath)
	s.check(t, "Drei Quellen, jedes Konto einmal", "1", has(card.Body, "Derzeit 3 Konten"))
	text := pageText(card.Body)
	s.check(t, "Zählung je Quelle: Event, Gruppe, Rolle", "1|1|1",
		has(text, `bezahlt</span></td> <td>1</td> <td>1</td>`)+"|"+
			has(text, `Gruppe „Aufbau-Team“</td> <td>2</td> <td>1</td>`)+"|"+
			has(text, `Rolle „Quellenrolle“</td> <td>2</td> <td>1</td>`))
	s.check(t, "Eventname maskiert", "0", has(card.Body, "<b>x</b>"))
	writer.postHTMX(t, sourcesPath, url.Values{"kind": {"event"}, "event_id": {eventID}, "statuses": {"registered", "paid"}})
	s.check(t, "Event erneut: Status ersetzt, keine neue Quelle", "3|{registered,paid}",
		sourceCount()+"|"+s.queryText(t, "SELECT statuses::text FROM circular_mail_sources WHERE circular_mail_id=$1 AND kind='event'", circularID))
	writer.postHTMX(t, sourcesPath, formValues("kind", "team"))
	card = writer.postHTMX(t, sourcesPath, formValues("kind", "team"))
	s.check(t, "Team nur einmal", "200|4", card.code()+"|"+sourceCount())
	teamSize := s.queryText(t, "SELECT count(DISTINCT user_id) FROM user_roles JOIN roles ON roles.id = user_roles.role_id WHERE roles.is_team")
	s.check(t, "Team zählt alle mit Team-Rolle", "1", has(pageText(card.Body), "Team</td> <td>"+teamSize+"</td>"))

	// ---------- Ungültige Quellen ----------
	before := editCount()
	s.check(t, "Event ohne Status, unbekannter Status, unbekannte Art, Rolle ohne Zahl → 422", "422|422|422|422",
		writer.postHTMX(t, sourcesPath, formValues("kind", "event", "event_id", eventID)).code()+"|"+
			writer.postHTMX(t, sourcesPath, formValues("kind", "event", "event_id", eventID, "statuses", "boss")).code()+"|"+
			writer.postHTMX(t, sourcesPath, formValues("kind", "everyone")).code()+"|"+
			writer.postHTMX(t, sourcesPath, formValues("kind", "role", "role_id", "abc")).code())
	s.check(t, "Unbekanntes Event, Gruppe, Rolle → 404", "404|404|404",
		writer.postHTMX(t, sourcesPath, formValues("kind", "event", "event_id", "999999", "statuses", "paid")).code()+"|"+
			writer.postHTMX(t, sourcesPath, formValues("kind", "group", "group_id", "999999")).code()+"|"+
			writer.postHTMX(t, sourcesPath, formValues("kind", "role", "role_id", "999999")).code())
	s.check(t, "… nichts geändert", before+"|4", editCount()+"|"+sourceCount())
	s.check(t, "Teilnehmer, Versand, anonym: Quellen verboten", "403|403|1|4",
		participant.postHTMX(t, sourcesPath, formValues("kind", "team")).code()+"|"+
			sender.postHTMX(t, sourcesPath, formValues("kind", "team")).code()+"|"+
			has(anonymous.post(t, sourcesPath, formValues("kind", "team")).redirectURL(), "/login")+"|"+sourceCount())
	page = sender.get(t, circularPath)
	s.check(t, "Versand: sieht Quellen ohne Formulare", "200|1|0", page.code()+"|"+has(page.Body, "Quellenrolle")+"|"+has(page.Body, `name="kind"`))

	// ---------- Entfernen und fremde Quellen ----------
	roleSourceID := s.queryText(t, "SELECT id FROM circular_mail_sources WHERE circular_mail_id=$1 AND kind='role'", circularID)
	otherCircularID := createCircular("Andere")
	s.check(t, "Quelle einer anderen Rundmail, unbekannte Quelle, unbekannte Rundmail → 404", "404|404|404|4",
		writer.deleteHTMX(t, "/management/circulars/"+otherCircularID+"/sources/"+roleSourceID).code()+"|"+
			writer.deleteHTMX(t, sourcesPath+"/999999").code()+"|"+
			writer.postHTMX(t, "/management/circulars/999999/sources", formValues("kind", "team")).code()+"|"+sourceCount())
	s.check(t, "Versand: Quelle entfernen verboten", "403", sender.deleteHTMX(t, sourcesPath+"/"+roleSourceID).code())
	s.check(t, "Quelle entfernen", "200|3", writer.deleteHTMX(t, sourcesPath+"/"+roleSourceID).code()+"|"+sourceCount())

	// ---------- Grenze ----------
	// 19 weitere Rollen als Quellen direkt in der Datenbank, dazu die eine vorhandene Event-Quelle
	s.exec(t, "DELETE FROM circular_mail_sources WHERE circular_mail_id=$1 AND kind<>'event'", circularID)
	s.exec(t, `WITH new_roles AS (
		INSERT INTO roles (name) SELECT 'Grenzrolle ' || number FROM generate_series(1, 19) AS number RETURNING id, name)
		INSERT INTO circular_mail_sources (circular_mail_id, kind, role_id, role_name) SELECT $1, 'role', id, name FROM new_roles`, circularID)
	s.check(t, "20 Quellen: eine weitere → 422", "422|20", writer.postHTMX(t, sourcesPath, formValues("kind", "team")).code()+"|"+sourceCount())
	s.check(t, "… Status des Events ändern geht weiter", "200|20", writer.postHTMX(t, sourcesPath, eventSource).code()+"|"+sourceCount())
	s.exec(t, "DELETE FROM circular_mail_sources WHERE circular_mail_id=$1 AND kind<>'event'", circularID)
	s.exec(t, "DELETE FROM roles WHERE name LIKE 'Grenzrolle %'")

	// ---------- Gelöschte Bezüge, gesendete Rundmails ----------
	writer.postHTMX(t, sourcesPath, formValues("kind", "group", "group_id", groupID))
	s.check(t, "Gruppe von der Gruppenseite löschen → Liste", groupList, writer.deleteHTMX(t, groupPath+"?from=group").header("HX-Redirect"))
	s.check(t, "… Konten bleiben", "1", s.queryText(t, "SELECT count(*) FROM users WHERE id=$1", anna))
	card = writer.get(t, circularPath)
	s.check(t, "Gelöschte Gruppe: Quelle sagt es und erreicht niemanden", "1|1",
		has(pageText(card.Body), `Gruppe „Aufbau-Team“ <span class="tag">gelöscht – erreicht niemanden</span></td> <td>0</td> <td>0</td>`)+"|"+
			has(card.Body, "Derzeit 1 Konto "))
	s.check(t, "Gruppe aus der Liste löschen", "200|0", writer.deleteHTMX(t, groupList+"/"+otherGroupID).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM circular_groups"))
	eventSourceID := s.queryText(t, "SELECT id FROM circular_mail_sources WHERE circular_mail_id=$1 AND kind='event'", circularID)
	s.exec(t, "UPDATE circular_mails SET status='sent', sent_at=now() WHERE id=$1", circularID)
	count := sourceCount()
	s.check(t, "Gesendet: Quellen ändern → 409", "409|409|"+count,
		writer.postHTMX(t, sourcesPath, formValues("kind", "team")).code()+"|"+
			writer.deleteHTMX(t, sourcesPath+"/"+eventSourceID).code()+"|"+sourceCount())
	page = writer.get(t, circularPath)
	s.check(t, "Gesendet: keine Formulare", "200|0", page.code()+"|"+has(page.Body, `name="kind"`))

	// ---------- Aufräumen ----------
	s.exec(t, "DELETE FROM circular_mails WHERE id IN ($1, $2)", circularID, otherCircularID)
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
	s.exec(t, "DELETE FROM roles WHERE id=$1", roleID)
}
