//go:build e2e

package e2e

// Bereich „Support“: Tickets schreiben und beantworten, Status-Automatik, Zuweisen
// (auch Ablehnung eines Kontos ohne Recht), Reiter, Filter und Suche der Orga,
// interne Notizen, Kategorien, Grenzen (11. offenes Ticket, 500 Beiträge) und die
// Negativtests: ohne Login, fremdes Ticket, ohne Recht, Notiz nie beim Nutzer, XSS,
// GET ändert nichts.

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/eventaccess"
	"respawn/internal/support"
)

// testSupport prüft die Support-Tickets aus Sicht der Mitglieder und der Orga.
func (s *suite) testSupport(t *testing.T) {
	admin, orga, anonymous := s.adminClient, s.orgaClient, s.anonymous
	if admin == nil || orga == nil || s.lisaID == "" || s.gastID == "" || s.chefID == "" {
		t.Fatalf("sitzungen oder konten fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Vorbereitung: zwei Mitglieder, zwei Events ----------
	s.registerPlayer(t, "Supportfan Eins", "support-eins@example.org")
	s.registerPlayer(t, "Supportfan Zwei", "support-zwei@example.org")
	memberOneID := s.queryText(t, "SELECT id FROM users WHERE email='support-eins@example.org'")
	requireID(t, "memberOneID", memberOneID)
	memberTwoID := s.queryText(t, "SELECT id FROM users WHERE email='support-zwei@example.org'")
	requireID(t, "memberTwoID", memberTwoID)
	memberOne := s.loginPlayer(t, "support-eins@example.org")
	memberTwo := s.loginPlayer(t, "support-zwei@example.org")
	upcomingEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
		VALUES ('Supportparty Zukunft', '2031-05-08 18:00+02', '2031-05-10 14:00+02', 50, 0) RETURNING id`)
	requireID(t, "upcomingEventID", upcomingEventID)
	pastEventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age)
		VALUES ('Supportparty Vergangen', '2021-05-08 18:00+02', '2021-05-10 14:00+02', 50, 0) RETURNING id`)
	requireID(t, "pastEventID", pastEventID)
	technikID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Technik & Netzwerk'")
	requireID(t, "technikID", technikID)
	turniereID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Turniere'")
	requireID(t, "turniereID", turniereID)
	lisaNickname := s.queryText(t, "SELECT nickname FROM users WHERE id=$1", s.lisaID)
	chefNickname := s.queryText(t, "SELECT nickname FROM users WHERE id=$1", s.chefID)

	// ---------- Ohne Login, Menüs, ohne Recht ----------
	s.check(t, "Ohne Login: Liste → Login", "303 /login?return_to=%2Fsupport", anonymous.get(t, "/support").codeAndRedirect())
	s.check(t, "Ohne Login: Formular → Login", "303 /login?return_to=%2Fsupport%2Fnew", anonymous.get(t, "/support/new").codeAndRedirect())
	s.check(t, "Ohne Login: Ticket anlegen → Login", "303 /login?return_to=%2F",
		anonymous.post(t, "/support/new", formValues("subject", "Anonym Supporttest", "body", "x")).codeAndRedirect())
	s.check(t, "Ohne Login: HTMX 401", "401", anonymous.postHTMX(t, "/support/new", formValues("subject", "Anonym Supporttest", "body", "x")).code())
	s.check(t, "Ohne Login: Orga-Liste → Login", "303 /login?return_to=%2Fmanagement%2Fsupport", anonymous.get(t, "/management/support").codeAndRedirect())
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM support_tickets WHERE subject='Anonym Supporttest'"))
	page := memberOne.get(t, "/support").Body
	s.check(t, "Mitglied: Liste leer, Menü Support", "1|1", has(page, "noch keine Tickets")+"|"+has(page, `class="user-menu__link" href="/support" aria-current="page"`))
	s.check(t, "Mitglied: Mein Konto verlinkt Support", "1", has(memberOne.get(t, "/account").Body, `<a class="btn" href="/support">Meine Tickets</a>`))
	s.check(t, "Mitglied ohne Recht: Orga-Liste, Kategorien 403", "403|403|403",
		memberOne.get(t, "/management/support").code()+"|"+memberOne.get(t, "/management/support-categories").code()+"|"+
			memberOne.postHTMX(t, "/management/support-categories", formValues("name", "Verboten Supporttest")).code())
	s.check(t, "Orga: Verwaltungsmenü Support", "1", has(orga.get(t, "/management/events").Body, `href="/management/support"`))

	// ---------- Formular und Formularfehler ----------
	page = memberOne.get(t, "/support/new").Body
	s.check(t, "Formular: Hinweis, Kategorie, kommendes Event, kein altes", "1|1|1|0", strings.Join([]string{
		has(page, "Dein Ticket geht an das Support-Team"), has(page, `value="`+technikID+`">Technik &amp; Netzwerk`),
		has(page, `value="`+upcomingEventID+`">Supportparty Zukunft`), has(page, "Supportparty Vergangen")}, "|"))
	validTicket := formValues("subject", "Gültiger Betreff", "body", "Text", "category_id", technikID)
	emptySubject := withValues(formValues("body", "Text", "category_id", technikID), "subject", "")
	s.check(t, "Anlegen: Betreff fehlt (HTMX 200)", "1|200",
		has(memberOne.postHTMX(t, "/support/new", emptySubject).Body, "Bitte einen Betreff angeben")+"|"+memberOne.postHTMX(t, "/support/new", emptySubject).code())
	s.check(t, "Anlegen: Fehler ohne HTMX 422", "422", memberOne.post(t, "/support/new", emptySubject).code())
	s.check(t, "Anlegen: Betreff zu kurz", "1",
		has(memberOne.postHTMX(t, "/support/new", withValues(formValues("body", "Text", "category_id", technikID), "subject", "ab")).Body, "3 bis 150 Zeichen"))
	page = memberOne.postHTMX(t, "/support/new", formValues("subject", "Zu lang Supporttest", "body", strings.Repeat("x", 5001), "category_id", technikID)).Body
	s.check(t, "Anlegen: Text zu lang, Eingabe bleibt", "1|1", has(page, "höchstens 5000 Zeichen")+"|"+has(page, `value="Zu lang Supporttest"`))
	s.check(t, "Anlegen: Kategorie fehlt", "1",
		has(memberOne.postHTMX(t, "/support/new", formValues("subject", "Ohne Kategorie Supporttest", "body", "Text")).Body, "Bitte eine Kategorie wählen"))
	s.check(t, "Anlegen: altes Event abgelehnt", "1",
		has(memberOne.postHTMX(t, "/support/new", withValues(validTicket, "event_id", pastEventID)).Body, "kann nicht (mehr) gewählt werden"))
	s.check(t, "… nichts angelegt", "0", s.queryText(t, "SELECT count(*) FROM support_tickets WHERE author_user_id=$1", memberOneID))

	// ---------- Ticket schreiben (mit XSS-Versuch) ----------
	xssSubject := `<script>alert(1)</script> WLAN Supporttest`
	redirect := memberOne.postHTMX(t, "/support/new", formValues("subject", xssSubject, "category_id", technikID, "event_id", upcomingEventID,
		"body", "<b>fett</b>\r\nZeile zwei")).header("HX-Redirect")
	ticketID := s.queryText(t, "SELECT id FROM support_tickets WHERE author_user_id=$1", memberOneID)
	requireID(t, "ticketID", ticketID)
	ownTicketURL, managementTicketURL := "/support/"+ticketID, "/management/support/"+ticketID
	s.check(t, "Anlegen → Ticket (HX-Redirect)", ownTicketURL, redirect)
	s.check(t, "… gespeichert: offen, Kategorie, Event, ein Beitrag, gelesen", "open|"+technikID+"|"+upcomingEventID+"|1|1",
		s.queryText(t, "SELECT status||'|'||category_id||'|'||event_id FROM support_tickets WHERE id=$1", ticketID)+"|"+
			s.queryText(t, "SELECT count(*) FROM support_ticket_posts WHERE ticket_id=$1", ticketID)+"|"+
			s.queryText(t, "SELECT count(*) FROM support_ticket_reads WHERE ticket_id=$1 AND user_id=$2", ticketID, memberOneID))
	s.check(t, "… Zeilenumbruch vereinheitlicht", "<b>fett</b>\nZeile zwei", s.queryText(t, "SELECT body FROM support_ticket_posts WHERE ticket_id=$1", ticketID))
	page = memberOne.get(t, ownTicketURL).Body
	s.check(t, "Ticketseite: XSS escaped, Text mit Umbruch, nicht zugewiesen, offen", "0|1|1|1|1", strings.Join([]string{
		has(page, "<script>alert(1)"), has(page, "&lt;script&gt;alert(1)&lt;/script&gt; WLAN Supporttest"),
		has(page, "&lt;b&gt;fett&lt;/b&gt;\nZeile zwei</p>"), has(page, "Noch nicht zugewiesen"), has(page, ">Offen</span>")}, "|"))
	s.check(t, "Liste: Ticket mit Nummer, ohne Neu", "1|1|0",
		has(memberOne.get(t, "/support").Body, `href="`+ownTicketURL+`"`)+"|"+has(memberOne.get(t, "/support").Body, "#"+ticketID)+"|"+
			has(memberOne.get(t, "/support").Body, `class="badge">Neu`))

	// ---------- Fremdes Ticket, GET ändert nichts ----------
	s.check(t, "Fremdes Ticket: Seite, Antwort, Schließen 404", "404|404|404", strings.Join([]string{
		memberTwo.get(t, ownTicketURL).code(), memberTwo.post(t, ownTicketURL+"/replies", formValues("body", "Fremd Supporttest")).code(),
		memberTwo.post(t, ownTicketURL+"/close", nil).code()}, "|"))
	s.check(t, "Unbekanntes Ticket 404", "404|404", memberOne.get(t, "/support/999999").code()+"|"+orga.get(t, "/management/support/999999").code())
	s.check(t, "… fremd: nichts geändert", "1|open",
		s.queryText(t, "SELECT count(*) FROM support_ticket_posts WHERE ticket_id=$1", ticketID)+"|"+
			s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "GET auf Aktionen: keine Route", "404|404|404", strings.Join([]string{
		memberOne.get(t, ownTicketURL+"/close").code(), orga.get(t, managementTicketURL+"/status?status=closed").code(),
		orga.get(t, managementTicketURL+"/assignee?assignee_user_id=me").code()}, "|"))
	s.check(t, "… GET: nichts geändert", "open|", s.queryText(t, "SELECT status||'|'||COALESCE(assignee_user_id::text,'') FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Ohne Recht: Orga-Ticket und Aktionen 403", "403|403|403|403", strings.Join([]string{
		memberOne.get(t, managementTicketURL).code(), memberOne.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "me")).code(),
		memberOne.post(t, managementTicketURL+"/notes", formValues("body", "Verboten")).code(),
		memberOne.post(t, managementTicketURL+"/status", formValues("status", "closed")).code()}, "|"))

	// ---------- Orga: Reiter, Filter, Suche ----------
	page = orga.get(t, "/management/support").Body
	s.check(t, "Orga: Standard „Mir zugewiesen“ ohne das Ticket", "1|0",
		has(page, `aria-current="page">Mir zugewiesen`)+"|"+has(page, `href="`+managementTicketURL+`"`))
	page = orga.get(t, "/management/support?view=unassigned").Body
	s.check(t, "Reiter Nicht zugewiesen: Ticket, Neu, XSS escaped", "1|1|0|1", strings.Join([]string{
		has(page, `href="`+managementTicketURL+`"`), has(lineRange(page, `href="`+managementTicketURL+`"`, "</td>"), `class="badge">Neu`),
		has(page, "<script>alert(1)"), has(page, "&lt;script&gt;")}, "|"))
	tabCount := func(label, body string) string {
		return strings.Join(submatches(body, label+`<span class="support-tabs__count">([0-9]+)</span>`), "")
	}
	openCount := s.queryText(t, "SELECT count(*) FROM support_tickets WHERE status<>'closed'")
	s.check(t, "Reiter: Anzahl Alle offenen", openCount, tabCount("Alle offenen", page))
	searchByNumber := orga.getHTMX(t, "/management/support?view=open&q=%23"+ticketID).Body
	s.check(t, "Suche #Nummer (HTMX nur Ergebnisse)", "1|0|1",
		has(searchByNumber, `href="`+managementTicketURL+`"`)+"|"+has(searchByNumber, "support-filters")+"|"+tabCount("Alle offenen", searchByNumber))
	s.check(t, "Suche Betreff und Autor", "1|1",
		has(orga.get(t, "/management/support?view=open&q=wlan+supporttest").Body, `href="`+managementTicketURL+`"`)+"|"+
			has(orga.get(t, "/management/support?view=open&q=supportfan+eins").Body, `href="`+managementTicketURL+`"`))
	s.check(t, "Suche ohne Treffer", "1", has(orga.get(t, "/management/support?view=open&q=gibtsnichtsupport").Body, "Keine Tickets gefunden"))
	s.check(t, "Filter Kategorie, Event, nicht zugewiesen", "1|0|1|0|1", strings.Join([]string{
		has(orga.get(t, "/management/support?view=open&category="+technikID).Body, `href="`+managementTicketURL+`"`),
		has(orga.get(t, "/management/support?view=open&category="+turniereID).Body, `href="`+managementTicketURL+`"`),
		has(orga.get(t, "/management/support?view=open&event="+upcomingEventID).Body, `href="`+managementTicketURL+`"`),
		has(orga.get(t, "/management/support?view=open&event="+pastEventID).Body, `href="`+managementTicketURL+`"`),
		has(orga.get(t, "/management/support?view=open&assignee=none").Body, `href="`+managementTicketURL+`"`)}, "|"))
	s.check(t, "Unbekannte Werte und hohe Seite: 200", "200|1",
		orga.get(t, "/management/support?view=kaputt&category=abc&assignee=x&page=99").code()+"|"+
			has(orga.get(t, "/management/support?view=open&page=99").Body, "Keine Tickets gefunden"))

	// ---------- Orga: Ticketseite, Gelesen, interne Notiz ----------
	page = orga.get(t, managementTicketURL).Body
	s.check(t, "Orga-Ticket: Text, Mir zuweisen, Formulare", "1|1|1|1", strings.Join([]string{
		has(page, "&lt;b&gt;fett&lt;/b&gt;"), has(page, `name="assignee_user_id" value="me"`),
		has(page, `action="`+managementTicketURL+`/replies"`), has(page, `action="`+managementTicketURL+`/notes"`)}, "|"))
	s.check(t, "Nach dem Öffnen: nicht mehr neu", "0",
		has(lineRange(orga.get(t, "/management/support?view=unassigned").Body, `href="`+managementTicketURL+`"`, "</td>"), `class="badge">Neu`))
	s.check(t, "Notiz: leer (HTMX 200), ohne HTMX 422", "1|200|422",
		has(orga.postHTMX(t, managementTicketURL+"/notes", formValues("body", "  ")).Body, "Bitte einen Text schreiben")+"|"+
			orga.postHTMX(t, managementTicketURL+"/notes", formValues("body", "")).code()+"|"+orga.post(t, managementTicketURL+"/notes", formValues("body", "")).code())
	s.check(t, "Notiz speichern → Ticket", managementTicketURL, orga.postHTMX(t, managementTicketURL+"/notes", formValues("body", "Geheime Notiz Supporttest")).header("HX-Redirect"))
	s.check(t, "… Notiz intern, Status bleibt offen", "t|open",
		s.queryText(t, "SELECT is_internal_note FROM support_ticket_posts WHERE ticket_id=$1 AND body='Geheime Notiz Supporttest'", ticketID)+"|"+
			s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Orga sieht Notiz markiert", "1|1", has(orga.get(t, managementTicketURL).Body, "Geheime Notiz Supporttest")+"|"+
		has(orga.get(t, managementTicketURL).Body, `class="badge badge--warning">Interne Notiz`))
	s.check(t, "Mitglied sieht Notiz nie (Seite, Liste ohne Neu)", "0|0|0", has(memberOne.get(t, ownTicketURL).Body, "Geheime Notiz")+"|"+
		has(memberOne.get(t, ownTicketURL).Body, "Interne Notiz")+"|"+has(memberOne.get(t, "/support").Body, `class="badge">Neu`))

	// ---------- Zuweisen ----------
	s.check(t, "Zuweisen an Konto ohne Recht: 422 mit Meldung", "422|1",
		orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", memberTwoID)).code()+"|"+
			has(orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", s.gastID)).Body, "kann kein Ticket zugewiesen werden"))
	s.check(t, "Zuweisen: ungültige ID 422, HTMX-Toast", "422|422",
		orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "abc")).code()+"|"+
			orga.postHTMX(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "999999")).code())
	s.check(t, "… nicht zugewiesen", "", s.queryText(t, "SELECT COALESCE(assignee_user_id::text,'') FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Mir zuweisen → Ticket", "303 "+managementTicketURL, orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "me")).codeAndRedirect())
	s.check(t, "… zugewiesen, Status bleibt offen", s.lisaID+"|open",
		s.queryText(t, "SELECT assignee_user_id||'|'||status FROM support_tickets WHERE id=$1", ticketID))
	page = orga.get(t, managementTicketURL).Body
	s.check(t, "Verlauf: übernommen, kein Mir zuweisen mehr", "1|0", has(page, "hat das Ticket übernommen")+"|"+has(page, `value="me"`))
	s.check(t, "Mitglied sieht Bearbeiter", "1", has(memberOne.get(t, ownTicketURL).Body, "<dd>"+lisaNickname+"</dd>"))
	s.check(t, "Reiter Mir zugewiesen enthält das Ticket", "1", has(orga.get(t, "/management/support").Body, `href="`+managementTicketURL+`"`))
	s.check(t, "Zuweisen an Administrator", "303|"+s.chefID,
		orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", s.chefID)).code()+"|"+
			s.queryText(t, "SELECT assignee_user_id FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Verlauf: an Administrator zugewiesen", "1", has(orga.get(t, managementTicketURL).Body, "hat das Ticket <strong>"+chefNickname+"</strong> zugewiesen"))
	s.check(t, "Filter Zuständig", "1|0", has(orga.get(t, "/management/support?view=open&assignee="+s.chefID).Body, `href="`+managementTicketURL+`"`)+"|"+
		has(orga.get(t, "/management/support?view=open&assignee="+s.lisaID).Body, `href="`+managementTicketURL+`"`))
	orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", ""))
	s.check(t, "Zuweisung entfernen, Verlauf", "|1", s.queryText(t, "SELECT COALESCE(assignee_user_id::text,'') FROM support_tickets WHERE id=$1", ticketID)+"|"+
		has(orga.get(t, managementTicketURL).Body, "hat die Zuweisung entfernt"))
	orga.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "me"))
	s.check(t, "Verlauf: vier Einträge", "assigned,assigned,unassigned,assigned",
		s.queryText(t, "SELECT string_agg(action, ',' ORDER BY id) FROM support_ticket_events WHERE ticket_id=$1", ticketID))

	// ---------- Antworten und Status-Automatik ----------
	s.check(t, "Orga-Antwort → Ticket", managementTicketURL, orga.postHTMX(t, managementTicketURL+"/replies", formValues("body", "Antwort vom Team Supporttest")).header("HX-Redirect"))
	s.check(t, "… Status wartet", "waiting", s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Mitglied: Liste mit Neu", "1", has(memberOne.get(t, "/support").Body, `class="badge">Neu`))
	page = memberOne.get(t, ownTicketURL).Body
	s.check(t, "Mitglied sieht Antwort mit Support-Team, Status", "1|1|1", has(page, "Antwort vom Team Supporttest")+"|"+
		has(page, `class="badge">Support-Team`)+"|"+has(page, ">Wartet auf Antwort</span>"))
	s.check(t, "… nach dem Öffnen nicht mehr neu", "0", has(memberOne.get(t, "/support").Body, `class="badge">Neu`))
	s.check(t, "Antwort Mitglied: leer (HTMX 200), ohne HTMX 422", "1|422",
		has(memberOne.postHTMX(t, ownTicketURL+"/replies", formValues("body", "")).Body, "Bitte einen Text schreiben")+"|"+
			memberOne.post(t, ownTicketURL+"/replies", formValues("body", "")).code())
	s.check(t, "Antwort Mitglied → Ticket", "303 "+ownTicketURL, memberOne.post(t, ownTicketURL+"/replies", formValues("body", "Danke Supporttest")).codeAndRedirect())
	s.check(t, "… Status offen, Orga sieht Neu", "open|1", s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID)+"|"+
		has(lineRange(orga.get(t, "/management/support").Body, `href="`+managementTicketURL+`"`, "</td>"), `class="badge">Neu`))
	s.check(t, "Status von Hand: wartet", "303|waiting", orga.post(t, managementTicketURL+"/status", formValues("status", "waiting")).code()+"|"+
		s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Status unbekannt: 422, bleibt", "422|waiting", orga.post(t, managementTicketURL+"/status", formValues("status", "kaputt")).code()+"|"+
		s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Verlauf: Status gesetzt", "1", has(orga.get(t, managementTicketURL).Body, "hat den Status auf „Wartet auf Antwort“ gesetzt"))

	// ---------- Schließen und wieder öffnen ----------
	s.check(t, "Mitglied schließt → Ticket", "303 "+ownTicketURL, memberOne.post(t, ownTicketURL+"/close", nil).codeAndRedirect())
	s.check(t, "… erledigt mit Zeitpunkt", "closed|true", s.queryText(t, "SELECT status||'|'||(closed_at IS NOT NULL) FROM support_tickets WHERE id=$1", ticketID))
	page = memberOne.get(t, ownTicketURL).Body
	s.check(t, "Erledigt: kein Schließen, Hinweis Wiederöffnen", "0|1", has(page, "/close")+"|"+has(page, "Eine neue Antwort öffnet es wieder"))
	s.check(t, "Reiter Erledigt mit Zuständig", "1|1", has(orga.get(t, "/management/support?view=closed").Body, `href="`+managementTicketURL+`"`)+"|"+
		has(orga.get(t, "/management/support?view=closed").Body, "<th>Zuständig</th>"))
	memberOne.post(t, ownTicketURL+"/replies", formValues("body", "Doch noch eine Frage Supporttest"))
	s.check(t, "Antwort öffnet wieder", "open|false", s.queryText(t, "SELECT status||'|'||(closed_at IS NOT NULL) FROM support_tickets WHERE id=$1", ticketID))

	// ---------- Kategorie und Event ändern ----------
	s.check(t, "Einordnung ändern: Turniere, altes Event (Orga darf)", "303|"+turniereID+"|"+pastEventID,
		orga.post(t, managementTicketURL+"/details", formValues("category_id", turniereID, "event_id", pastEventID)).code()+"|"+
			s.queryText(t, "SELECT category_id||'|'||event_id FROM support_tickets WHERE id=$1", ticketID))
	page = orga.get(t, managementTicketURL).Body
	s.check(t, "Verlauf: Kategorie und Event", "1|1", has(page, "hat die Kategorie auf „Turniere“ geändert")+"|"+has(page, "hat das Event auf „Supportparty Vergangen“ geändert"))
	s.check(t, "Einordnung: unbekannte Kategorie 422, bleibt", "422|"+turniereID,
		orga.post(t, managementTicketURL+"/details", formValues("category_id", "999999", "event_id", pastEventID)).code()+"|"+
			s.queryText(t, "SELECT category_id FROM support_tickets WHERE id=$1", ticketID))

	// ---------- Grenzen ----------
	for i := 1; i <= 10; i++ {
		memberTwo.post(t, "/support/new", formValues("subject", "Limit Supporttest "+strings.Repeat("x", i), "body", "Text", "category_id", technikID))
		// Je Konto sind nur 3 neue Tickets pro Stunde erlaubt: zurückdatieren (die Grenzen folgen unten).
		s.exec(t, "UPDATE support_tickets SET created_at = created_at - interval '2 days' WHERE author_user_id=$1", memberTwoID)
		s.exec(t, "UPDATE support_ticket_posts SET created_at = created_at - interval '2 days' WHERE author_user_id=$1", memberTwoID)
	}
	s.check(t, "Zehn offene Tickets angelegt", "10", s.queryText(t, "SELECT count(*) FROM support_tickets WHERE author_user_id=$1 AND status<>'closed'", memberTwoID))
	page = memberTwo.postHTMX(t, "/support/new", formValues("subject", "Elftes Supporttest", "body", "Text", "category_id", technikID)).Body
	s.check(t, "11. offenes Ticket abgelehnt", "1|0", has(page, "schon 10 offene Tickets")+"|"+
		s.queryText(t, "SELECT count(*) FROM support_tickets WHERE subject='Elftes Supporttest'"))
	limitTicketID := s.queryText(t, "SELECT min(id) FROM support_tickets WHERE author_user_id=$1", memberTwoID)
	requireID(t, "limitTicketID", limitTicketID)
	memberTwo.post(t, "/support/"+limitTicketID+"/close", nil)
	s.check(t, "Nach dem Schließen wieder eins möglich", "303", memberTwo.post(t, "/support/new", formValues("subject", "Elftes Supporttest", "body", "Text", "category_id", technikID)).code())
	s.exec(t, "UPDATE support_tickets SET created_at = created_at - interval '2 days' WHERE author_user_id=$1", memberTwoID)
	s.exec(t, "UPDATE support_ticket_posts SET created_at = created_at - interval '2 days' WHERE author_user_id=$1", memberTwoID)
	s.check(t, "Wiederöffnen über das Limit abgelehnt", "1|closed",
		has(memberTwo.postHTMX(t, "/support/"+limitTicketID+"/replies", formValues("body", "Wieder auf Supporttest")).Body, "kann erst wieder geöffnet werden")+"|"+
			s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", limitTicketID))
	// Die Orga darf trotz Limit auf das erledigte Ticket antworten – das Limit gilt nur
	// für das Wiederöffnen durch das Mitglied selbst.
	s.check(t, "Orga-Antwort auf erledigtes Ticket trotz Limit", "/management/support/"+limitTicketID+"|waiting|1",
		orga.postHTMX(t, "/management/support/"+limitTicketID+"/replies", formValues("body", "Orga trotz Limit Supporttest")).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", limitTicketID)+"|"+
			s.queryText(t, "SELECT count(*) FROM support_ticket_posts WHERE ticket_id=$1 AND body='Orga trotz Limit Supporttest'", limitTicketID))
	s.exec(t, `INSERT INTO support_ticket_posts (ticket_id, author_user_id, body)
		SELECT $1, $2, 'Füllbeitrag ' || n
		FROM generate_series(1, 500 - (SELECT count(*) FROM support_ticket_posts WHERE ticket_id = $1)) AS n`, ticketID, memberOneID)
	s.check(t, "500 Beiträge: Antwort abgelehnt", "1|500",
		has(memberOne.postHTMX(t, ownTicketURL+"/replies", formValues("body", "Beitrag 501 Supporttest")).Body, "schon 500 Beiträge")+"|"+
			s.queryText(t, "SELECT count(*) FROM support_ticket_posts WHERE ticket_id=$1", ticketID))
	s.check(t, "500 Beiträge: auch Orga-Notiz abgelehnt", "1",
		has(orga.postHTMX(t, managementTicketURL+"/notes", formValues("body", "Notiz 501 Supporttest")).Body, "schon 500 Beiträge"))
	s.exec(t, "DELETE FROM support_ticket_posts WHERE ticket_id=$1 AND body LIKE 'Füllbeitrag %'", ticketID)

	// ---------- Grenzen je Konto: Tickets je Stunde/Tag, Antworten je Stunde ----------
	s.registerPlayer(t, "Supportfan Drei", "support-drei@example.org")
	memberThreeID := s.queryText(t, "SELECT id FROM users WHERE email='support-drei@example.org'")
	requireID(t, "memberThreeID", memberThreeID)
	memberThree := s.loginPlayer(t, "support-drei@example.org")
	newTicket := func(subject string) url.Values {
		return formValues("subject", subject, "body", "Text", "category_id", technikID)
	}
	var rateTicketIDs []string
	for i := 1; i <= 3; i++ {
		rateTicketIDs = append(rateTicketIDs, "")
		memberThree.post(t, "/support/new", newTicket("Rate Supporttest "+strings.Repeat("x", i)))
		rateTicketIDs[i-1] = s.queryText(t, "SELECT id FROM support_tickets WHERE subject=$1", "Rate Supporttest "+strings.Repeat("x", i))
		requireID(t, "rateTicketID", rateTicketIDs[i-1])
	}
	// Auch erledigte Tickets zählen – genau das war die Lücke der Grenze für offene Tickets.
	for _, rateTicketID := range rateTicketIDs {
		memberThree.post(t, "/support/"+rateTicketID+"/close", nil)
	}
	s.check(t, "4. Ticket binnen einer Stunde: HTMX 200 mit Text, ohne HTMX 429, nichts angelegt", "1|429|3",
		has(memberThree.postHTMX(t, "/support/new", newTicket("Viertes Supporttest")).Body, "in der letzten Stunde schon 3 Tickets")+"|"+
			memberThree.post(t, "/support/new", newTicket("Viertes Supporttest")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM support_tickets WHERE author_user_id=$1", memberThreeID))
	s.check(t, "… Eingabe bleibt im Formular", "1",
		has(memberThree.post(t, "/support/new", newTicket("Viertes Supporttest")).Body, `value="Viertes Supporttest"`))
	s.check(t, "Andere Konten bleiben unberührt", "303", memberOne.post(t, "/support/new", newTicket("Fremde Grenze Supporttest")).code())
	// Tageslimit: sieben Tickets vor zwei Stunden, dazu die drei von eben, ergibt zehn am Tag.
	s.exec(t, "UPDATE support_tickets SET created_at = now() - interval '2 hours' WHERE author_user_id=$1", memberThreeID)
	s.exec(t, "UPDATE support_ticket_posts SET created_at = now() - interval '2 hours' WHERE author_user_id=$1", memberThreeID)
	for i := 4; i <= 10; i++ {
		s.exec(t, `INSERT INTO support_tickets (author_user_id, subject, status, closed_at, created_at)
			VALUES ($1, $2, 'closed', now(), now() - interval '2 hours')`, memberThreeID, "Rate Supporttest Tag "+strings.Repeat("x", i))
	}
	s.check(t, "11. Ticket am Tag: Tageslimit (nicht die Stunde), 429", "1|429|10",
		has(memberThree.postHTMX(t, "/support/new", newTicket("Elftes Tag Supporttest")).Body, "heute schon 10 Tickets")+"|"+
			memberThree.post(t, "/support/new", newTicket("Elftes Tag Supporttest")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM support_tickets WHERE author_user_id=$1", memberThreeID))
	// Antworten: 20 in der Stunde. Die Beiträge der Tickets selbst zählen nicht mit.
	s.exec(t, "DELETE FROM support_tickets WHERE author_user_id=$1 AND subject LIKE 'Rate Supporttest Tag %'", memberThreeID)
	s.exec(t, "UPDATE support_tickets SET created_at = now() - interval '2 days' WHERE author_user_id=$1", memberThreeID)
	s.exec(t, "UPDATE support_ticket_posts SET created_at = now() - interval '2 days' WHERE author_user_id=$1", memberThreeID)
	replyTicketID := rateTicketIDs[0]
	s.exec(t, `INSERT INTO support_ticket_posts (ticket_id, author_user_id, body)
		SELECT $1, $2, 'Antwort ' || n FROM generate_series(1, 19) AS n`, replyTicketID, memberThreeID)
	s.check(t, "20. Antwort in der Stunde geht", "303", memberThree.post(t, "/support/"+replyTicketID+"/replies", formValues("body", "Antwort 20 Supporttest")).code())
	s.check(t, "21. Antwort in der Stunde: HTMX 200 mit Text, ohne HTMX 429, nicht gespeichert", "1|429|0",
		has(memberThree.postHTMX(t, "/support/"+replyTicketID+"/replies", formValues("body", "Antwort 21 Supporttest")).Body, "in der letzten Stunde schon 20 Antworten")+"|"+
			memberThree.post(t, "/support/"+replyTicketID+"/replies", formValues("body", "Antwort 21 Supporttest")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM support_ticket_posts WHERE body='Antwort 21 Supporttest'"))
	s.check(t, "Orga-Antworten und interne Notizen sind unbegrenzt", "303|303",
		orga.post(t, "/management/support/"+replyTicketID+"/replies", formValues("body", "Orga Antwort Rate Supporttest")).code()+"|"+
			orga.post(t, "/management/support/"+replyTicketID+"/notes", formValues("body", "Orga Notiz Rate Supporttest")).code())
	s.check(t, "Antwortgrenze berührt andere Konten nicht", "303", memberOne.post(t, ownTicketURL+"/replies", formValues("body", "Fremde Antwort Supporttest")).code())

	// ---------- Kategorien ----------
	page = orga.get(t, "/management/support-categories").Body
	s.check(t, "Kategorien: Seite mit Startinhalten, Link aus der Liste", "1|1",
		has(page, `value="Anmeldung &amp; Bezahlung"`)+"|"+has(orga.get(t, "/management/support").Body, `href="/management/support-categories"`))
	s.check(t, "Kategorie anlegen: Name fehlt (HTMX 200), ohne HTMX 422", "1|422",
		has(orga.postHTMX(t, "/management/support-categories", formValues("name", "")).Body, "Bitte einen Namen angeben")+"|"+
			orga.post(t, "/management/support-categories", formValues("name", "")).code())
	s.check(t, "Kategorie anlegen: kein Feld für die Reihenfolge mehr", "0|0", has(page, `name="sort_order"`)+"|"+has(page, "Kleinere Zahl"))
	// A forged "sort_order" is not read: the new category goes to the end (checked in "Reihenfolge" below)
	s.check(t, "Kategorie anlegen (Toast)", "1", countLines(orga.postHTMX(t, "/management/support-categories",
		formValues("name", "Catering Supporttest", "description", "Essen", "sort_order", "0", "is_active", "on")).header("HX-Trigger"), "Catering Supporttest"))
	cateringID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Catering Supporttest'")
	requireID(t, "cateringID", cateringID)
	s.check(t, "Kategorie anlegen: doppelt (Groß/klein egal)", "1|1",
		has(orga.postHTMX(t, "/management/support-categories", formValues("name", "CATERING supporttest")).Body, "Diese Kategorie gibt es schon")+"|"+
			s.queryText(t, "SELECT count(*) FROM support_categories WHERE lower(name)='catering supporttest'"))
	s.check(t, "Neue Kategorie im Formular", "1", has(memberOne.get(t, "/support/new").Body, `value="`+cateringID+`">Catering Supporttest`))
	s.testSupportCategoryOrder(t, memberOne, cateringID)
	s.check(t, "Kategorie deaktivieren (Toast)", "1|f", countLines(orga.postHTMX(t, "/management/support-categories/"+cateringID,
		formValues("name", "Catering Supporttest", "description", "Essen")).header("HX-Trigger"), "Catering Supporttest")+"|"+
		s.queryText(t, "SELECT is_active FROM support_categories WHERE id=$1", cateringID))
	s.check(t, "Inaktive Kategorie nicht im Formular, abgelehnt", "0|1", has(memberOne.get(t, "/support/new").Body, "Catering Supporttest")+"|"+
		has(memberOne.postHTMX(t, "/support/new", formValues("subject", "Inaktiv Supporttest", "body", "Text", "category_id", cateringID)).Body, "Diese Kategorie gibt es nicht"))
	s.check(t, "Kategorie ändern: unbekannt 404, Teilnehmer 403", "404|403",
		orga.postHTMX(t, "/management/support-categories/999999", formValues("name", "Nix Supporttest")).code()+"|"+
			memberOne.deleteHTMX(t, "/management/support-categories/"+cateringID).code())
	orga.post(t, managementTicketURL+"/details", formValues("category_id", cateringID, "event_id", ""))
	s.check(t, "Orga darf inaktive Kategorie setzen, Event entfernen", cateringID+"|", s.queryText(t, "SELECT category_id||'|'||COALESCE(event_id::text,'') FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Kategorie löschen (Toast), Ticket bleibt ohne Kategorie", "1|0|1|", strings.Join([]string{
		countLines(orga.deleteHTMX(t, "/management/support-categories/"+cateringID).header("HX-Trigger"), "Catering Supporttest"),
		s.queryText(t, "SELECT count(*) FROM support_categories WHERE id=$1", cateringID),
		s.queryText(t, "SELECT count(*) FROM support_tickets WHERE id=$1", ticketID),
		s.queryText(t, "SELECT COALESCE(category_id::text,'') FROM support_tickets WHERE id=$1", ticketID)}, "|"))
	s.check(t, "Liste: ohne Kategorie", "1", has(lineRange(orga.get(t, "/management/support").Body, `href="`+managementTicketURL+`"`, "</tr>"), "ohne Kategorie"))
	s.check(t, "Kategorie löschen: unbekannt 404", "404", orga.deleteHTMX(t, "/management/support-categories/"+cateringID).code())

	s.testSupportNobodyAssignable(t, memberOneID)
	s.testSupportClosedUnassigned(t, memberOneID, memberTwoID)
	s.testSupportDeletedWhileOpening(t, memberOne, memberOneID)
	s.testSupportAssignees(t, memberOneID)
	s.testSupportRestrictedEvent(t, memberOne, memberOneID)
	s.testSupportCharacters(t, memberOne, ticketID, technikID)
	s.testSupportDoubleSubmit(t, memberOne, memberOneID, technikID)
}

// testSupportNobodyAssignable prüft den Randfall, dass kein Konto Tickets bearbeiten darf: Dann stehen alle offenen
// Tickets unter „Nicht zugewiesen“. Über die Seiten ist das nicht zu sehen, denn wer sie öffnen darf, ist zuweisbar –
// deshalb fragt der Test den Service.
func (s *suite) testSupportNobodyAssignable(t *testing.T, authorID string) {
	ctx := context.Background()
	s.exec(t, "INSERT INTO support_tickets (author_user_id, subject, assignee_user_id) VALUES ($1, 'Niemand Supporttest', $2)", authorID, s.chefID)
	// unassignedAndOpen liefert, was der Reiter „Nicht zugewiesen“ zeigt und zählt und was „Alle offenen“ zählt
	unassignedAndOpen := func() (listed, unassignedCount, openCount int) {
		tickets, _, countsPerView, err := s.lockSupport().ListTickets(ctx, support.ListFilter{View: support.ViewUnassigned, Limit: 1000})
		if err != nil {
			t.Fatalf("tickets lesen: %v", err)
		}
		return len(tickets), countsPerView[support.ViewUnassigned], countsPerView[support.ViewOpen]
	}
	_, unassignedCount, openCount := unassignedAndOpen()
	s.check(t, "Mit zuweisbaren Konten: weniger nicht zugewiesene als offene", "1", boolText(unassignedCount < openCount))
	activeUserIDs := s.queryText(t, "SELECT '{'||string_agg(id::text, ',')||'}' FROM users WHERE is_active")
	listed, unassignedCount, openCount := func() (int, int, int) {
		// Vor dem Sperren angemeldet: Bricht der Test dazwischen ab, können sich die späteren Bereiche trotzdem anmelden
		defer s.exec(t, "UPDATE users SET is_active = true WHERE id = ANY($1::text::bigint[])", activeUserIDs)
		s.exec(t, "UPDATE users SET is_active = false")
		return unassignedAndOpen()
	}()
	s.check(t, "Niemand zuweisbar: alle offenen stehen unter Nicht zugewiesen", strconv.Itoa(openCount)+"|"+strconv.Itoa(openCount),
		strconv.Itoa(listed)+"|"+strconv.Itoa(unassignedCount))
	s.exec(t, "DELETE FROM support_tickets WHERE subject='Niemand Supporttest'")
}

// testSupportClosedUnassigned prüft den Filter „Nicht zugewiesen“ unter „Erledigt“: Ein erledigtes Ticket bleibt bei
// seinem Zuständigen, auch wenn der keine Tickets mehr bearbeiten darf (formerHelperID).
func (s *suite) testSupportClosedUnassigned(t *testing.T, authorID, formerHelperID string) {
	s.exec(t, `INSERT INTO support_tickets (author_user_id, subject, status, closed_at, assignee_user_id)
		VALUES ($1, 'Erledigt Helfer Supporttest', 'closed', now(), $2), ($1, 'Erledigt Niemand Supporttest', 'closed', now(), NULL)`, authorID, formerHelperID)
	// listed sagt, ob die Tickets des früheren Helfers und ohne Zuständige in der Liste stehen
	listed := func(filter string) string {
		page := s.orgaClient.get(t, "/management/support?view=closed&q=Supporttest"+filter).Body
		return has(page, "Erledigt Helfer Supporttest") + "|" + has(page, "Erledigt Niemand Supporttest")
	}
	s.check(t, "Erledigt ohne Filter: beide", "1|1", listed(""))
	s.check(t, "Erledigt, Filter Nicht zugewiesen: nur das ohne Zuständige", "0|1", listed("&assignee=none"))
	s.check(t, "Erledigt, Filter auf den früheren Helfer: nur seines", "1|0", listed("&assignee="+formerHelperID))
	s.exec(t, "DELETE FROM support_tickets WHERE subject IN ('Erledigt Helfer Supporttest', 'Erledigt Niemand Supporttest')")
}

// testSupportDeletedWhileOpening prüft ein Ticket, das zwischen dem Laden und dem Merken des Lesestands gelöscht wird:
// Es antwortet wie ein gelöschtes (404), nicht mit 500.
func (s *suite) testSupportDeletedWhileOpening(t *testing.T, member *client, authorID string) {
	viewerID, err := strconv.ParseInt(authorID, 10, 64)
	if err != nil {
		t.Fatalf("konto-id: %v", err)
	}
	err = s.lockSupport().MarkRead(context.Background(), 999999999, viewerID)
	s.check(t, "Lesestand ohne Ticket: nicht gefunden", support.ErrNotFound.Error(), outcomeOf(err))

	for _, page := range []struct {
		name, path string
		viewer     *client
	}{{"Teilnehmer", "/support/", member}, {"Orga", "/management/support/", s.orgaClient}} {
		ticketID := s.lockID(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Gelöscht Supporttest') RETURNING id", viewerID)
		answer := s.duringDeletion(t, "DELETE FROM support_tickets WHERE id = $1", ticketID, lockSide{page.name + " öffnet ein Ticket", func(context.Context) string {
			return page.viewer.get(t, page.path+strconv.FormatInt(ticketID, 10)).code()
		}})
		s.check(t, page.name+": Ticket beim Öffnen gelöscht → 404", "404", answer)
	}
}

// testSupportAssignees prüft, wem ein Ticket zugewiesen werden kann: wer die Verwaltung öffnen und Tickets bearbeiten
// darf. Der Zugang zum Admin-Bereich spielt keine Rolle, denn dort gibt es keine Tickets.
func (s *suite) testSupportAssignees(t *testing.T, authorID string) {
	ticketID := s.queryText(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Zuweisbar Supporttest') RETURNING id", authorID)
	requireID(t, "ticketID", ticketID)
	ticketURL := "/management/support/" + ticketID
	assigneeOf := func() string {
		return s.queryText(t, "SELECT COALESCE(assignee_user_id::text, '') FROM support_tickets WHERE id=$1", ticketID)
	}
	helper, helperID := s.createAccountWithRole(t, "Support-Helfer Supporttest", "Supporthelfer", "support-helfer@example.org", "management.access", "support.manage")
	_, adminOnlyID := s.createAccountWithRole(t, "Admin ohne Verwaltung Supporttest", "Supportadmin", "support-admin@example.org", "admin.access", "support.manage")

	page := s.orgaClient.get(t, ticketURL).Body
	s.check(t, "Auswahl: mit Verwaltung und Tickets ja, nur mit Admin-Bereich nein", "1|0",
		has(page, `<option value="`+helperID+`">Supporthelfer</option>`)+"|"+has(page, `<option value="`+adminOnlyID+`">Supportadmin</option>`))
	s.check(t, "Zuweisen mit Verwaltung und Tickets, ohne Admin-Bereich", "303 "+ticketURL+"|"+helperID,
		s.orgaClient.post(t, ticketURL+"/assignee", formValues("assignee_user_id", helperID)).codeAndRedirect()+"|"+assigneeOf())
	s.check(t, "… öffnet das Ticket und findet es unter Mir zugewiesen", "200|1",
		helper.get(t, ticketURL).code()+"|"+has(helper.get(t, "/management/support").Body, `href="`+ticketURL+`"`))
	refused := s.orgaClient.post(t, ticketURL+"/assignee", formValues("assignee_user_id", adminOnlyID))
	s.check(t, "Zuweisen mit Admin-Bereich, ohne Verwaltung: 422 mit Meldung, bleibt", "422|1|"+helperID,
		refused.code()+"|"+has(refused.Body, "es braucht das Recht „Tickets bearbeiten“ und Zugang zur Verwaltung")+"|"+assigneeOf())
	s.exec(t, "DELETE FROM support_tickets WHERE id=$1", ticketID)
}

// testSupportRestrictedEvent prüft, dass die Daten eines Mitglieds ein Event nicht nennen, das es nicht sehen darf. Die
// Orga kann so eines an sein Ticket setzen. Kein eingebautes Template zeigt das Event in den Listen, ein Theme könnte es –
// deshalb fragt der Test den Service.
func (s *suite) testSupportRestrictedEvent(t *testing.T, member *client, memberID string) {
	ctx := context.Background()
	service := s.lockSupport()
	eventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, is_restricted)
		VALUES ('Supportparty Geheim', '2031-06-08 18:00+02', '2031-06-10 14:00+02', 50, 0, true) RETURNING id`)
	requireID(t, "eventID", eventID)
	ticketID := s.queryText(t, "INSERT INTO support_tickets (author_user_id, subject, event_id) VALUES ($1, 'Geheim Supporttest', $2) RETURNING id", memberID, eventID)
	requireID(t, "ticketID", ticketID)
	memberUserID, err := strconv.ParseInt(memberID, 10, 64)
	if err != nil {
		t.Fatalf("id des mitglieds: %v", err)
	}
	// eventIn nennt das Event des Tickets in einer Liste als „Name#ID“, „#“ = keines
	eventIn := func(tickets []support.Ticket, err error) string {
		if err != nil {
			return err.Error()
		}
		for _, ticket := range tickets {
			if strconv.FormatInt(ticket.ID, 10) == ticketID {
				if ticket.EventID == nil {
					return ticket.EventName + "#"
				}
				return ticket.EventName + "#" + strconv.FormatInt(*ticket.EventID, 10)
			}
		}
		return "Ticket fehlt"
	}
	// eventsSeenBy liefert das Event in „Meine Tickets“ und in „Meine LAN“
	eventsSeenBy := func(viewer eventaccess.Viewer) string {
		tickets, _, err := service.ListOwnTickets(ctx, viewer, 100, 0)
		return eventIn(tickets, err) + "|" + eventIn(service.ListActiveOwnTickets(ctx, viewer))
	}
	viewer := eventaccess.Viewer{UserID: memberUserID}
	named := "Supportparty Geheim#" + eventID
	s.check(t, "Eigene Listen: eingeschränktes Event ohne ID und Name", "#|#", eventsSeenBy(viewer))
	s.check(t, "… wer alle Events sieht, sieht es auch hier", named+"|"+named, eventsSeenBy(eventaccess.Viewer{UserID: memberUserID, SeesAll: true}))
	s.check(t, "Eigene Ticketseite nennt es nicht, die Orga schon", "200|0|1", member.get(t, "/support/"+ticketID).code()+"|"+
		has(member.get(t, "/support/"+ticketID).Body, "Supportparty Geheim")+"|"+has(s.orgaClient.get(t, "/management/support/"+ticketID).Body, "Supportparty Geheim"))
	s.exec(t, "UPDATE events SET is_restricted = false WHERE id=$1", eventID)
	s.check(t, "Event für alle: Listen und Seite nennen es", named+"|"+named+"|1", eventsSeenBy(viewer)+"|"+
		has(member.get(t, "/support/"+ticketID).Body, "<dt>Event</dt><dd>Supportparty Geheim</dd>"))
	s.exec(t, "DELETE FROM support_tickets WHERE id=$1", ticketID)
	s.exec(t, "DELETE FROM events WHERE id=$1", eventID)
}

// testSupportCharacters prüft, dass Zeichen, die PostgreSQL nicht speichert, in jedem Formular des Bereichs am Feld
// erscheinen und nichts entsteht.
func (s *suite) testSupportCharacters(t *testing.T, member *client, ticketID, categoryID string) {
	counts := func() string {
		return s.queryText(t, `SELECT (SELECT count(*) FROM support_tickets)||'|'||(SELECT count(*) FROM support_ticket_posts)||'|'||
			(SELECT string_agg(name||description, ',' ORDER BY id) FROM support_categories)`)
	}
	countsBefore := counts()
	// Der Text zuerst: Ein Betreff, der durchrutscht, legt ein Ticket an, und die Grenze je Stunde verdeckte dann den Rest
	s.checkInvalidCharacters(t, member, "/support/new", "", "body", formValues("subject", "Zeichen Supporttest", "category_id", categoryID))
	s.checkInvalidCharacters(t, member, "/support/new", "subject", "", formValues("body", "Text", "category_id", categoryID))
	s.checkInvalidCharacters(t, member, "/support/"+ticketID+"/replies", "", "body", nil)
	s.checkInvalidCharacters(t, s.orgaClient, "/management/support/"+ticketID+"/replies", "", "body", nil)
	s.checkInvalidCharacters(t, s.orgaClient, "/management/support/"+ticketID+"/notes", "", "body", nil)
	for _, path := range []string{"/management/support-categories", "/management/support-categories/" + categoryID} {
		s.checkInvalidCharacters(t, s.orgaClient, path, "name", "", nil)
		s.checkInvalidCharacters(t, s.orgaClient, path, "description", "", formValues("name", "Zeichen Supporttest"))
	}
	s.check(t, "Ungültige Zeichen: nichts angelegt, nichts geändert", countsBefore, counts())
}

// testSupportDoubleSubmit prüft die Sperre gegen doppeltes Absenden an allen Formularen, die etwas anlegen oder abschicken.
func (s *suite) testSupportDoubleSubmit(t *testing.T, member *client, memberID, categoryID string) {
	t.Helper()
	openTicketID := s.queryText(t, "SELECT id FROM support_tickets WHERE author_user_id=$1 AND status <> 'closed' ORDER BY id LIMIT 1", memberID)
	requireID(t, "openTicketID", openTicketID)
	s.checkSubmitLocked(t, "Neues Ticket", `id="support-ticket-form"`, member.get(t, "/support/new").Body)
	memberPage := member.get(t, "/support/"+openTicketID).Body
	s.checkSubmitLocked(t, "Antworten", `id="support-member-reply-form"`, memberPage)
	s.checkSubmitLocked(t, "Ticket schließen", `action="/support/`+openTicketID+`/close"`, memberPage)
	staffPage := s.orgaClient.get(t, "/management/support/"+openTicketID).Body
	s.checkSubmitLocked(t, "Antwort an den Nutzer", `id="support-staff-reply-form"`, staffPage)
	s.checkSubmitLocked(t, "Interne Notiz", `id="support-internal-note-form"`, staffPage)
	categoriesPage := s.orgaClient.get(t, "/management/support-categories").Body
	s.checkSubmitLocked(t, "Kategorie anlegen", `support-categories__new"`, categoriesPage)
	s.checkSubmitLocked(t, "Kategorie ändern", `action="/management/support-categories/`+categoryID+`" method`, categoriesPage)
}

// testSupportCategoryOrder prüft die Reihenfolge der Support-Kategorien: die neue Kategorie steht
// zuletzt, Sortieren per Ziehen (POST …/order) und mit den Pfeilen (POST …/{id}/move), die Randfälle,
// die Reihenfolge im Formular „Neues Ticket“ und die Gegenproben (ohne Login, ohne Recht, GET).
// cateringID ist die eben angelegte, aktive Kategorie; am Ende ist die Reihenfolge wiederhergestellt.
func (s *suite) testSupportCategoryOrder(t *testing.T, member *client, cateringID string) {
	orga, anonymous := s.orgaClient, s.anonymous
	const orderURL = "/management/support-categories/order"
	const technik = "Technik &amp; Netzwerk" // wie im Formular „Neues Ticket“ (HTML-maskiert)
	const catering = "Catering Supporttest"

	categoryOrder := func() []string {
		return strings.Split(s.queryText(t, "SELECT COALESCE(string_agg(id::text, ',' ORDER BY sort_order, lower(name), id), '') FROM support_categories"), ",")
	}
	orderForm := func(categoryIDs ...string) url.Values {
		form := url.Values{}
		for _, categoryID := range categoryIDs {
			form.Add("order", categoryID)
		}
		return form
	}
	const positionsAreComplete = "SELECT count(DISTINCT sort_order) = count(*) AND min(sort_order) = 1 AND max(sort_order) = count(*) FROM support_categories"
	ticketForm := func() string { return member.get(t, "/support/new").Body }
	joined := func(categoryIDs []string) string { return strings.Join(categoryIDs, ",") }
	without := func(categoryIDs []string, removedID string) []string {
		return slices.DeleteFunc(slices.Clone(categoryIDs), func(categoryID string) bool { return categoryID == removedID })
	}

	// ---------- Neue Kategorie ganz hinten ----------
	initialOrder := categoryOrder()
	if len(initialOrder) < 3 {
		t.Fatalf("setup kaputt: zu wenige Kategorien %v", initialOrder)
	}
	s.check(t, "Reihenfolge: neue Kategorie steht zuletzt, Positionen 1…n", cateringID+"|t", initialOrder[len(initialOrder)-1]+"|"+s.queryText(t, positionsAreComplete))
	s.check(t, "Reihenfolge: im Formular „Neues Ticket“ zuletzt", "1", appearsBefore(ticketForm(), technik, catering))
	page := orga.get(t, "/management/support-categories").Body
	s.check(t, "Reihenfolge: Tabelle mit Griff und Pfeilen, erster ↑ und letzter ↓ gesperrt", "1|1|1", strings.Join([]string{
		has(page, `data-sort-url="/management/support-categories/order"`), has(page, `action="/management/support-categories/`+cateringID+`/move?direction=up"`),
		has(lineRange(page, `data-sort-id="`+initialOrder[0]+`"`, "nach unten"), `nach oben" disabled`)}, "|"))

	// ---------- Ziehen ----------
	reversedOrder := slices.Clone(initialOrder)
	slices.Reverse(reversedOrder)
	dragResponse := orga.post(t, orderURL, orderForm(reversedOrder...)) // app.js sendet ein Fetch ohne HTMX
	s.check(t, "Ziehen: Antwort ist nur die Tabelle (200)", "200|1|0|0", strings.Join([]string{dragResponse.code(),
		has(dragResponse.Body, `id="support-category-list"`), has(dragResponse.Body, "Kategorie anlegen"), has(dragResponse.Body, "<html")}, "|"))
	s.check(t, "Ziehen: Reihenfolge gespeichert, Positionen 1…n", joined(reversedOrder)+"|t", joined(categoryOrder())+"|"+s.queryText(t, positionsAreComplete))
	s.check(t, "Ziehen: Reihenfolge im Formular „Neues Ticket“", "1", appearsBefore(ticketForm(), catering, technik))

	// Unknown, repeated and unreadable IDs are ignored; categories that are not named follow in their old order
	lastID, firstID := reversedOrder[len(reversedOrder)-1], reversedOrder[0]
	middleIDs := reversedOrder[1 : len(reversedOrder)-1]
	orga.post(t, orderURL, orderForm(lastID, "999999", lastID, "abc", "-3", "0", firstID))
	s.check(t, "Ziehen: unbekannte, doppelte, ungültige IDs ignoriert, Rest dahinter", joined(append([]string{lastID, firstID}, middleIDs...)),
		joined(categoryOrder()))
	currentOrder := categoryOrder()
	orga.post(t, orderURL, orderForm(cateringID))
	s.check(t, "Ziehen: nur eine ID genannt, die anderen behalten ihre Reihenfolge dahinter", joined(append([]string{cateringID}, without(currentOrder, cateringID)...)),
		joined(categoryOrder()))
	currentOrder = categoryOrder()
	s.check(t, "Ziehen: leere Liste ändert nichts (200)", "200|"+joined(currentOrder), orga.post(t, orderURL, orderForm()).code()+"|"+joined(categoryOrder()))
	s.check(t, "Reihenfolge im Formular „Neues Ticket“: Catering jetzt vor Technik", "1", appearsBefore(ticketForm(), catering, technik))

	// ---------- Pfeile ----------
	moveURL := "/management/support-categories/" + cateringID + "/move"
	s.check(t, "Pfeil ↑ an der Spitze: 200 mit Tabelle, nichts ändert sich", "200|1|"+joined(currentOrder),
		orga.postHTMX(t, moveURL+"?direction=up", nil).code()+"|"+has(orga.postHTMX(t, moveURL+"?direction=up", nil).Body, `id="support-category-list"`)+"|"+joined(categoryOrder()))
	swappedOrder := slices.Clone(currentOrder)
	swappedOrder[0], swappedOrder[1] = swappedOrder[1], swappedOrder[0]
	s.check(t, "Pfeil ↓ (HTMX): eine Stelle nach unten", "200|"+joined(swappedOrder)+"|t",
		orga.postHTMX(t, moveURL+"?direction=down", nil).code()+"|"+joined(categoryOrder())+"|"+s.queryText(t, positionsAreComplete))
	s.check(t, "Pfeil ↑ ohne HTMX: Weiterleitung auf die Seite, eine Stelle nach oben", "303 /management/support-categories|"+joined(currentOrder),
		orga.post(t, moveURL+"?direction=up", nil).codeAndRedirect()+"|"+joined(categoryOrder()))
	bottomID := currentOrder[len(currentOrder)-1]
	s.check(t, "Pfeil ↓ ganz unten: nichts ändert sich", "200|"+joined(currentOrder),
		orga.postHTMX(t, "/management/support-categories/"+bottomID+"/move?direction=down", nil).code()+"|"+joined(categoryOrder()))
	s.check(t, "Pfeil: unbekannte Kategorie 404", "404|404", orga.postHTMX(t, "/management/support-categories/999999/move?direction=up", nil).code()+"|"+
		orga.post(t, "/management/support-categories/999999/move?direction=down", nil).code())

	// ---------- Gegenproben ----------
	s.check(t, "Ohne Login: Ziehen und Pfeil → Login, HTMX 401", "303 /login?return_to=%2F|303 /login?return_to=%2F|401|401", strings.Join([]string{
		anonymous.post(t, orderURL, orderForm(reversedOrder...)).codeAndRedirect(), anonymous.post(t, moveURL+"?direction=down", nil).codeAndRedirect(),
		anonymous.postHTMX(t, orderURL, orderForm(reversedOrder...)).code(), anonymous.postHTMX(t, moveURL+"?direction=down", nil).code()}, "|"))
	s.check(t, "Teilnehmer ohne Recht: Ziehen und Pfeil 403", "403|403|403|403", strings.Join([]string{
		member.post(t, orderURL, orderForm(reversedOrder...)).code(), member.postHTMX(t, orderURL, orderForm(reversedOrder...)).code(),
		member.post(t, moveURL+"?direction=down", nil).code(), member.postHTMX(t, moveURL+"?direction=down", nil).code()}, "|"))
	// Both addresses answer POST only; a GET falls through to the catch-all page (404) and changes nothing
	s.check(t, "GET ändert nichts (404)", "404|404", orga.get(t, orderURL).code()+"|"+orga.get(t, moveURL+"?direction=down").code())
	s.check(t, "… Reihenfolge blieb", joined(currentOrder), joined(categoryOrder()))

	// ---------- Alte Zahlen und das Limit ----------
	// Old data may share numbers or use a high one: the next category still lands last, the positions become 1…n again
	s.exec(t, "UPDATE support_categories SET sort_order = 999 WHERE id = $1", currentOrder[0])
	s.exec(t, "UPDATE support_categories SET sort_order = 7 WHERE id <> $1", currentOrder[0])
	orga.postHTMX(t, "/management/support-categories", formValues("name", "Hinten Supporttest", "is_active", "on"))
	lastCategoryID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Hinten Supporttest'")
	requireID(t, "lastCategoryID", lastCategoryID)
	s.check(t, "Neue Kategorie: trotz Zahl 999 und gleicher Zahlen ganz hinten, Positionen 1…n", lastCategoryID+"|t", categoryOrder()[len(categoryOrder())-1]+"|"+s.queryText(t, positionsAreComplete))
	s.exec(t, `INSERT INTO support_categories (name, sort_order) SELECT 'Füller Supporttest ' || g, 1 FROM generate_series(1, 100 - (SELECT count(*) FROM support_categories)) AS g`)
	s.check(t, "Limit: 101. Kategorie abgelehnt (HTMX 200 mit Text, ohne HTMX 422), nichts angelegt", "1|422|0", strings.Join([]string{
		has(orga.postHTMX(t, "/management/support-categories", formValues("name", "Zuviel Supporttest")).Body, "höchstens 100 Kategorien"),
		orga.post(t, "/management/support-categories", formValues("name", "Zuviel Supporttest")).code(),
		s.queryText(t, "SELECT count(*) FROM support_categories WHERE name='Zuviel Supporttest'")}, "|"))
	s.exec(t, "DELETE FROM support_categories WHERE name LIKE 'Füller Supporttest %'")
	s.check(t, "Kategorie löschen: Hinten Supporttest", "1", countLines(orga.deleteHTMX(t, "/management/support-categories/"+lastCategoryID).header("HX-Trigger"), "Hinten Supporttest"))

	// ---------- Wiederherstellen ----------
	orga.post(t, orderURL, orderForm(initialOrder...))
	s.check(t, "Reihenfolge wiederhergestellt", joined(initialOrder)+"|t", joined(categoryOrder())+"|"+s.queryText(t, positionsAreComplete))
}
