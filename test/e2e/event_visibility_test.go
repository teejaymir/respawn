//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// testEventVisibility prüft eingeschränkte Events (internal/eventaccess): Formular, wer sie sieht,
// 404 auf jeder Adresse unter /events/{id} für alle anderen, keine Liste und Auswahl, Rolle
// verloren oder gelöscht, Support-Ticket, der Rückweg von PayPal und das Aufheben. Der
// Discord-Kanal steckt in testDiscordNotifications. Räumt Events und PayPal am Ende wieder auf.
func (s *suite) testEventVisibility(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.paypalFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake fehlen – vorige bereiche fehlgeschlagen")
	}

	// ---------- Aufbau: Rollen und Konten ----------
	createRole := func(name string, permissions ...string) string {
		roleID := s.queryText(t, "INSERT INTO roles (name, color) VALUES ($1, '#336699') RETURNING id", name)
		requireID(t, "Rolle "+name, roleID)
		for _, permission := range permissions {
			s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
		}
		return roleID
	}
	giveRole := func(member payer, roleID string) {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", member.userID, roleID)
	}
	const rawRoleName, escapedRoleName = "Sichtkreis<i>", "Sichtkreis&lt;i&gt;"
	circleRoleID := createRole(rawRoleName)

	outsider := s.newPayer(t, "SichtFremd")
	roleHolder := s.newPayer(t, "SichtRolle")
	latecomer := s.newPayer(t, "SichtSpaet")
	manager := s.newPayer(t, "SichtVerwaltung")
	deskHelper := s.newPayer(t, "SichtKasse")
	giveRole(roleHolder, circleRoleID)
	giveRole(latecomer, circleRoleID)
	giveRole(manager, createRole("E2E-Sicht-Verwaltung", "management.access", "events.manage"))
	giveRole(deskHelper, createRole("E2E-Sicht-Kasse", "management.access", "events.check_in"))

	// ---------- Formular ----------
	const rawName, escapedName, nameStart = "Geheimlan <script>x</script>", "Geheimlan &lt;script&gt;x", "Geheimlan"
	eventFields := "max_participants=10&min_age=0&max_tournament_tokens=5&entry_fee=10"
	periodFields := "starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&"
	formURL := "/management/events/new"
	s.check(t, "Formular bietet die Rolle an (nur escaped)", "1|1|0", has(orga.get(t, formURL).Body, `name="is_restricted"`)+"|"+
		has(orga.get(t, formURL).Body, escapedRoleName)+"|"+has(orga.get(t, formURL).Body, rawRoleName))
	unknownRole := orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t,
		"name=Sichtfehler&"+periodFields+eventFields+"&is_restricted=1&visible_role_ids=999999")))
	s.check(t, "Unbekannte Rolle → Feldfehler, nichts angelegt", "200|1|0", unknownRole.code()+"|"+
		has(unknownRole.Body, "Eine der gewählten Rollen gibt es nicht mehr")+"|"+
		s.queryText(t, "SELECT count(*) FROM events WHERE name='Sichtfehler'"))
	s.check(t, "Unlesbare Rolle → Feldfehler", "1", has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t,
		"name=Sichtfehler&"+periodFields+eventFields+"&is_restricted=1&visible_role_ids=abc"))).Body, "Eine der gewählten Rollen gibt es nicht mehr"))

	eventID := s.createEvent(t, rawName, eventFields+"&is_restricted=1&visible_role_ids="+circleRoleID)
	requireID(t, "eingeschränktes Event", eventID)
	openEventID := s.createEvent(t, "Sichtoffen", eventFields)
	requireID(t, "offenes Event", openEventID)
	defer s.exec(t, "DELETE FROM events WHERE id = ANY(string_to_array($1, ',')::bigint[])", eventID+","+openEventID)
	restriction := func() string {
		return s.queryText(t, `SELECT is_restricted::text||'|'||(SELECT count(*) FROM event_visible_roles WHERE event_id=events.id)
			FROM events WHERE id=$1`, eventID)
	}
	s.check(t, "Gespeichert: eingeschränkt, eine Rolle", "true|1", restriction())
	s.check(t, "Bestehende Events bleiben öffentlich", "false", s.queryText(t, "SELECT is_restricted::text FROM events WHERE id=$1", openEventID))
	editPage := orga.get(t, "/management/events/"+eventID+"/edit").Body
	s.check(t, "Bearbeiten: Haken und Rolle gesetzt", "1|1",
		has(editPage, `name="is_restricted" type="checkbox" value="1" checked`)+"|"+
			has(editPage, `name="visible_role_ids" value="`+circleRoleID+`" checked`))
	s.check(t, "Verwaltungsliste: Kennzeichen", "1", has(orga.get(t, "/management/events").Body, `>eingeschränkt</span>`))
	s.check(t, "Verwaltungsseite: Sichtbar für", "1|1", has(orga.get(t, "/management/events/"+eventID).Body, "<dt>Sichtbar für</dt>")+"|"+
		has(orga.get(t, "/management/events/"+eventID).Body, escapedRoleName))

	// Ein Turnier im Event, damit auch seine Adressen geprüft werden
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=SichtKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	tournamentID := s.createTournament(t, eventID, s.templateVersionID(t, "SichtKO"), "Sichtpokal", "2030-08-11T12:00", "8", "0")

	// ---------- Alle Adressen unter /events/{id}: 404 wie ein Event, das es nicht gibt ----------
	routes := []struct{ method, path string }{
		{http.MethodGet, ""},
		{http.MethodPost, "/attendance"},
		{http.MethodDelete, "/attendance"},
		{http.MethodPost, "/seat"},
		{http.MethodDelete, "/seat"},
		{http.MethodPost, "/payment"},
		{http.MethodGet, "/payment/others"},
		{http.MethodPost, "/payment/others"},
		{http.MethodGet, "/payment/return?token=UNKNOWNORDER"},
		{http.MethodGet, "/payment/cancel"},
		{http.MethodGet, "/team/shifts"},
		{http.MethodPost, "/presence"},
		{http.MethodPost, "/presence/day"},
		{http.MethodPost, "/shifts/1/assignment"},
		{http.MethodDelete, "/shifts/1/assignment"},
		{http.MethodGet, "/tournaments/" + tournamentID},
		{http.MethodPost, "/tournaments/" + tournamentID + "/registration"},
		{http.MethodDelete, "/tournaments/" + tournamentID + "/registration"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/teams"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/teams/1/members"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/teams/1/password"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/teams/1/captain"},
		{http.MethodDelete, "/tournaments/" + tournamentID + "/teams/1/members/1"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/matches/1/report"},
		{http.MethodPost, "/tournaments/" + tournamentID + "/highscores"},
	}
	viewers := []struct {
		name   string
		client *client
	}{{"Anonym", anonymous}, {"Ohne Rolle", outsider.client}}
	for _, viewer := range viewers {
		for _, route := range routes {
			hidden := viewer.client.send(t, route.method, "/events/"+eventID+route.path, nil, route.method != http.MethodGet)
			missing := viewer.client.send(t, route.method, "/events/999999"+route.path, nil, route.method != http.MethodGet)
			s.check(t, viewer.name+": "+route.method+" …"+route.path+" wie unbekannt, ohne den Namen", "404|404|0",
				hidden.code()+"|"+missing.code()+"|"+has(hidden.Body, nameStart))
		}
	}
	s.check(t, "Nichts davon hat etwas gespeichert", "0|0", s.queryText(t, `SELECT
		(SELECT count(*) FROM event_attendees WHERE event_id=$1)||'|'||(SELECT count(*) FROM event_payments WHERE event_id=$1)`, eventID))

	// ---------- In keiner Liste und Auswahl ----------
	for _, viewer := range viewers {
		for _, path := range []string{"/", "/events"} {
			page := viewer.client.get(t, path)
			s.check(t, viewer.name+": "+path+" ohne das Event, mit dem offenen", "200|0|1",
				page.code()+"|"+has(page.Body, nameStart)+"|"+has(page.Body, "Sichtoffen"))
		}
	}
	s.check(t, "Ohne Rolle: Meine LAN und Ticket-Formular ohne das Event", "0|0|1",
		has(outsider.client.get(t, "/dashboard").Body, nameStart)+"|"+has(outsider.client.get(t, "/support/new").Body, nameStart)+"|"+
			has(outsider.client.get(t, "/support/new").Body, "Sichtoffen"))
	s.exec(t, "UPDATE events SET starts_at = now() - interval '10 days', ends_at = now() - interval '8 days' WHERE id=$1", eventID)
	s.check(t, "Vergangen: auch nicht bei den alten Events", "0|1",
		has(anonymous.get(t, "/events").Body, nameStart)+"|"+has(roleHolder.client.get(t, "/events").Body, escapedName))
	s.exec(t, "UPDATE events SET starts_at = '2030-08-10 18:00+02', ends_at = '2030-08-12 14:00+02' WHERE id=$1", eventID)

	// ---------- Ticket: das Event lässt sich nicht wählen und wird nicht genannt ----------
	createTicket := func(member payer, subject, ticketEventID string) response {
		categoryID := s.queryText(t, "SELECT COALESCE((SELECT id::text FROM support_categories WHERE is_active ORDER BY id LIMIT 1), '')")
		return member.client.postHTMX(t, "/support/new", formValues("subject", subject, "body", "Frage", "category_id", categoryID,
			"event_id", ticketEventID))
	}
	forged := createTicket(outsider, "Sicht geraten", eventID)
	s.check(t, "Fremde Event-ID im Ticket → Feldfehler", "1|0", has(forged.Body, "Dieses Event kann nicht (mehr) gewählt werden")+"|"+
		s.queryText(t, "SELECT count(*) FROM support_tickets WHERE subject='Sicht geraten'"))
	createTicket(outsider, "Sicht ohne Event", "")
	outsiderTicketID := s.queryText(t, "SELECT id FROM support_tickets WHERE subject='Sicht ohne Event'")
	requireID(t, "Ticket ohne Event", outsiderTicketID)
	// Die Orga setzt das eingeschränkte Event auf das Ticket
	s.exec(t, "UPDATE support_tickets SET event_id=$2 WHERE id=$1", outsiderTicketID, eventID)
	ticketPage := outsider.client.get(t, "/support/"+outsiderTicketID)
	s.check(t, "Eigenes Ticket nennt das fremde Event nicht", "200|0", ticketPage.code()+"|"+has(ticketPage.Body, nameStart))
	createTicket(roleHolder, "Sicht mit Rolle", eventID)
	holderTicketID := s.queryText(t, "SELECT id FROM support_tickets WHERE subject='Sicht mit Rolle'")
	requireID(t, "Ticket mit Event", holderTicketID)
	s.check(t, "Mit Rolle: Ticket nennt das Event", "1", has(roleHolder.client.get(t, "/support/"+holderTicketID).Body, escapedName))

	// ---------- Wer es sehen darf ----------
	holderPage := roleHolder.client.get(t, "/events/"+eventID)
	s.check(t, "Rolle: Event-Seite mit Hinweis, Name und Rolle escaped", "200|1|1|1|0|0", holderPage.code()+"|"+
		has(holderPage.Body, "Nur für: ")+"|"+has(holderPage.Body, escapedName)+"|"+has(holderPage.Body, escapedRoleName)+"|"+
		has(holderPage.Body, rawName)+"|"+has(holderPage.Body, rawRoleName))
	s.check(t, "Rolle: Startseite, Übersicht, Turnier, Ticket-Formular", "1|1|200|1",
		has(roleHolder.client.get(t, "/").Body, escapedName)+"|"+has(roleHolder.client.get(t, "/events").Body, escapedName)+"|"+
			roleHolder.client.get(t, "/events/"+eventID+"/tournaments/"+tournamentID).code()+"|"+
			has(roleHolder.client.get(t, "/support/new").Body, escapedName))
	s.attend(t, latecomer, eventID)
	s.exec(t, "DELETE FROM user_roles WHERE user_id=$1 AND role_id=$2", latecomer.userID, circleRoleID)
	s.check(t, "Angemeldet, Rolle weg: sieht es weiter", "200|1|1", latecomer.client.get(t, "/events/"+eventID).code()+"|"+
		has(latecomer.client.get(t, "/events").Body, escapedName)+"|"+has(latecomer.client.get(t, "/dashboard").Body, escapedName))
	s.check(t, "events.manage sieht es", "200|1", manager.client.get(t, "/events/"+eventID).code()+"|"+
		has(manager.client.get(t, "/events").Body, escapedName))
	s.check(t, "events.check_in sieht es", "200|200", deskHelper.client.get(t, "/events/"+eventID).code()+"|"+
		deskHelper.client.get(t, checkInURL(eventID)).code())
	// Läuft das Event, listet die Auswahl der Kasse es (oder leitet als einziges laufendes hin)
	s.exec(t, "UPDATE events SET starts_at = now() - interval '1 hour', ends_at = now() + interval '1 hour' WHERE id=$1", eventID)
	s.check(t, "Check-in-Auswahl führt zum Event", "1",
		has(deskHelper.client.get(t, "/management/check-in").Body, `href="`+checkInURL(eventID)+`"`))
	s.exec(t, "UPDATE events SET starts_at = '2030-08-10 18:00+02', ends_at = '2030-08-12 14:00+02' WHERE id=$1", eventID)

	// ---------- Der Rückweg von PayPal: die zahlende Person zählt ----------
	s.check(t, "PayPal einschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("is_enabled", "on",
		"mode", "sandbox", "client_id", paypaltest.ClientID, "client_secret", paypaltest.ClientSecret)).header("HX-Redirect"))
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	fake.SetUnavailable(false)
	s.attend(t, roleHolder, eventID)
	_, orderID := s.startPayment(t, roleHolder, eventID)
	requireID(t, "Order im eingeschränkten Event", boolText(orderID != ""))
	returnPath := s.approveAtPayPal(t, roleHolder, orderID)
	s.check(t, "Abbruch ohne Order und mit fremder Order: 404", "404|404|303",
		anonymous.get(t, "/events/"+eventID+"/payment/cancel").code()+"|"+
			anonymous.get(t, "/events/"+eventID+"/payment/cancel?token=UNKNOWNORDER").code()+"|"+
			anonymous.get(t, "/events/"+openEventID+"/payment/cancel").code())
	s.check(t, "Abbruch der eigenen Order ohne Login → Anmelden", "303 /login?return_to=/events/"+eventID,
		anonymous.get(t, "/events/"+eventID+"/payment/cancel?token="+orderID).codeAndRedirect())
	s.check(t, "Rückweg im anderen Browser: abgebucht, → Anmelden", "303 /login?return_to=/events/"+eventID+"|completed||paid",
		anonymous.get(t, returnPath).codeAndRedirect()+"|"+s.paymentState(t, orderID))
	s.check(t, "Rückweg erneut im eigenen Browser → Event", "303 /events/"+eventID,
		roleHolder.client.get(t, returnPath).codeAndRedirect())
	// Wer zahlte, darf das Event nicht mehr sehen: Rolle und Anmeldung sind weg (die Anmeldung geht kurz an ein anderes Konto)
	cancelPath := "/events/" + eventID + "/payment/cancel?token=" + orderID
	moveRegistration := func(fromUserID, toUserID string) {
		s.exec(t, "UPDATE event_attendees SET user_id=$3 WHERE event_id=$1 AND user_id=$2", eventID, fromUserID, toUserID)
	}
	s.exec(t, "DELETE FROM user_roles WHERE user_id=$1 AND role_id=$2", roleHolder.userID, circleRoleID)
	s.check(t, "Zahlende Person nur ohne Rolle: Order öffnet den Rückweg weiter", "303|303",
		anonymous.get(t, returnPath).code()+"|"+anonymous.get(t, cancelPath).code())
	moveRegistration(roleHolder.userID, outsider.userID)
	s.check(t, "… ohne Rolle und Anmeldung: 404 mit und ohne Login", "404|404|404|404",
		anonymous.get(t, returnPath).code()+"|"+anonymous.get(t, cancelPath).code()+"|"+
			roleHolder.client.get(t, returnPath).code()+"|"+roleHolder.client.get(t, cancelPath).code())
	moveRegistration(outsider.userID, roleHolder.userID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", roleHolder.userID, circleRoleID)
	s.check(t, "Dieselbe Order auf einem anderen eingeschränkten Weg: 404", "404",
		anonymous.get(t, "/events/"+eventID+"?"+strings.SplitN(returnPath, "?", 2)[1]).code())
	s.check(t, "PayPal ausschalten", "/admin/settings/paypal", admin.postHTMX(t, "/admin/settings/paypal", formValues("mode", "sandbox",
		"client_id", paypaltest.ClientID, "should_remove_client_secret", "on")).header("HX-Redirect"))

	// ---------- Rolle gelöscht: bleibt eingeschränkt ----------
	s.exec(t, "DELETE FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, latecomer.userID)
	s.check(t, "Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+circleRoleID).header("HX-Redirect"))
	s.check(t, "… eingeschränkt ohne Rolle", "true|0", restriction())
	s.check(t, "… für alle anderen weiter 404", "404|404|404", anonymous.get(t, "/events/"+eventID).code()+"|"+
		outsider.client.get(t, "/events/"+eventID).code()+"|"+latecomer.client.get(t, "/events/"+eventID).code())
	s.check(t, "… die Angemeldeten und die Verwaltung sehen es", "200|200|1", roleHolder.client.get(t, "/events/"+eventID).code()+"|"+
		manager.client.get(t, "/events/"+eventID).code()+"|"+
		has(manager.client.get(t, "/events/"+eventID).Body, "Nur für die Orga und Angemeldete"))

	// ---------- Aufheben ----------
	s.check(t, "Haken entfernt → öffentlich", "/management/events/"+eventID, orga.saveEvent(t, eventID,
		curlForm(t, "name="+rawName+"&"+periodFields+eventFields)).header("HX-Redirect"))
	s.check(t, "… gespeichert", "false|0", restriction())
	s.check(t, "… wieder für alle da", "200|1|0", anonymous.get(t, "/events/"+eventID).code()+"|"+
		has(anonymous.get(t, "/events").Body, escapedName)+"|"+has(anonymous.get(t, "/events/"+eventID).Body, "Nur für"))
}
