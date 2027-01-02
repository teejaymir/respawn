//go:build e2e

package e2e

// Regeln der Routen-Matrix (route_matrix_test.go): welche Route ohne Anmeldung, nur mit Anmeldung
// oder nur für Administratoren da ist, jeweils mit Grund. Wohin gehört eine neue Route?
//
//   - Unter /admin oder /management: nirgends, außer sie nutzt Guard.RequireAdministrator
//     (administratorRoutes) oder öffnet sich schon mit dem Zugangsrecht allein (areaEntryRoutes).
//   - Jede andere: in publicRoutes oder loginRoutes. Nennt eine Route aus loginRoutes ein Objekt in
//     der Adresse, dazu in eine der Objektprüfungen (accountObjectChecks, eventObjectChecks,
//     tournamentObjectChecks).
//
// Was die Matrix nicht merkt: dass eine Route nur für Administratoren da sein sollte, aber ohne
// RequireAdministrator registriert ist, und ob eine Admin-Route das fachlich richtige Recht verlangt.
// Konten und Objekte für den Objektschutz stehen in route_matrix_fixtures_test.go.

import "net/url"

// listedRoute ist eine Route mit dem Grund, warum sie in der Liste steht.
type listedRoute struct {
	pattern string // wie registriert, z. B. "GET /news/{id}"
	reason  string
}

// ---------- Öffentliche Routen ----------

// publicRoutes sind die Routen ohne Anmeldung. Dazu kommen die alten Adressen
// (legacyRedirectPrefixes).
var publicRoutes = []listedRoute{
	// Veröffentlichte Inhalte
	{"GET /{$}", "Startseite"},
	{"GET /news", "Liste der veröffentlichten News"},
	{"GET /news/{id}", "veröffentlichte News; Entwürfe sieht nur die Redaktion, alle anderen bekommen 404"},
	{"GET /gallery", "Liste der veröffentlichten Alben"},
	{"GET /gallery/{id}", "veröffentlichtes Album, sonst 404"},
	{"GET /gallery/{id}/{number}", "ein Bild eines veröffentlichten Albums"},
	{"GET /info", "Übersicht der veröffentlichten Artikel"},
	{"GET /articles/{slug}", "veröffentlichter Artikel (Impressum, Datenschutz), Entwürfe 404"},
	{"GET /team", "Teamseite"},
	{"GET /events", "Liste der Events; eingeschränkte filtert eventaccess heraus"},
	{"GET /events/{id}", "Event-Seite; eingeschränkte Events sperrt event_access.go mit 404"},
	{"GET /events/{id}/tournaments/{tid}", "Turnierseite, Aktionen darauf brauchen eine Anmeldung"},

	// Anmelden, Registrieren, Links aus Mails
	{"GET /login", "Anmeldeformular"},
	{"POST /login", "Anmelden"},
	{"POST /logout", "beendet nur die eigene Sitzung; ohne Sitzung passiert nichts"},
	{"GET /setup", "Ersteinrichtung; sobald es ein Konto gibt, nur noch Weiterleitung zur Anmeldung"},
	{"POST /setup", "wie GET /setup: legt nur das allererste Konto an, und nur mit dem Einrichtungscode aus dem Log"},
	{"GET /register", "Registrierungsformular"},
	{"POST /register", "Registrieren; geschützt durch Formular-Stempel und Grenze je Anschluss"},
	{"GET /account/confirm-email", "Seite hinter dem Link der Bestätigungsmail; der Token ist der Nachweis"},
	{"POST /account/confirm-email", "bestätigt die Adresse des Tokens aus der Mail"},
	{"POST /account/confirm-email/request", "Mail erneut senden, wenn die Anmeldung noch an der Bestätigung scheitert"},
	{"GET /account/forgot-password", "Formular „Passwort vergessen“"},
	{"POST /account/forgot-password", "fordert den Link an; antwortet für jede Adresse gleich"},
	{"GET /account/reset-password", "Seite hinter dem Link der Passwort-Mail; der Token ist der Nachweis"},
	{"POST /account/reset-password", "setzt das Passwort des Kontos, zu dem der Token gehört"},

	// Rückweg von PayPal: auf dem Handy oft in einem anderen Browser ohne Sitzung
	{"GET /events/{id}/payment/return", "Rückweg von PayPal; die Order ist an Konto und Event gebunden"},
	{"GET /events/{id}/payment/cancel", "Abbruch bei PayPal; ändert nichts"},

	// Dateien
	{"GET /media/{id}", "Bilder stehen in öffentlichen Seiten; auch Bilder aus Entwürfen, geschützt durch die zufällige ID"},
	{"GET /media/{id}/thumbnail", "wie GET /media/{id}"},
	{"GET /media/{id}/original", "wie GET /media/{id}"},
	{"GET /discord/server-icon/{hash}", "Symbol der Discord-Karte, nur solange sie gezeigt wird"},
	{"GET /discord/server-banner/{hash}", "Banner der Discord-Karte, nur solange es gezeigt wird"},
	{"GET /theme/theme.css", "Stylesheet des Theme-Ordners, jede Seite bindet es ein"},
	{"GET /theme/assets/{path...}", "Dateien des Theme-Ordners, jede Seite bindet sie ein"},
	{"GET /favicon.ico", "Weiterleitung auf das Favicon"},
	{"GET /static/", "CSS und JavaScript"},
	{"GET /manifest.webmanifest", "Manifest der installierbaren App"},
	{"GET /app-icon/{size}", "Symbol der installierbaren App"},
	{"GET /sw.js", "Service Worker"},
	{"GET /offline", "Offline-Seite des Service Workers"},

	// Technik
	{"GET /healthz", "Überwachung des Containers"},
	{"POST /csp-report", "Browser melden Verstöße ohne Sitzung; schreibt nur Log und Vorfall"},
	{"/", "404-Seite für alles ohne Route"},
}

// legacyRedirectPrefixes sind die umgezogenen Bereiche (internal/server/legacy_redirects.go). Jede hat
// zwei öffentliche Routen: Sie leiten ohne Anmeldung weiter, erst das Ziel prüft Anmeldung und Rechte.
var legacyRedirectPrefixes = []string{
	"/admin/news", "/admin/events", "/admin/tournament-templates", "/admin/locations", "/admin/support",
	"/admin/support-categories", "/admin/sponsors", "/admin/sponsor-levels", "/admin/appearance",
	"/admin/mail", "/admin/paypal", "/admin/discord", "/admin/keycloak",
}

// allPublicRoutes liefert publicRoutes samt den Weiterleitungen der alten Adressen.
func allPublicRoutes() []listedRoute {
	routes := append([]listedRoute(nil), publicRoutes...)
	for _, prefix := range legacyRedirectPrefixes {
		const reason = "alte Adresse: leitet nur weiter, das Ziel prüft Anmeldung und Rechte"
		routes = append(routes, listedRoute{"GET " + prefix, reason}, listedRoute{"GET " + prefix + "/{rest...}", reason})
	}
	return routes
}

// ---------- Routen für Angemeldete ----------

// loginRoutes brauchen eine Anmeldung, aber kein Recht. Nennt die Adresse ein Objekt ({…}), muss
// eine der Objektprüfungen unten die Route abdecken.
var loginRoutes = []listedRoute{
	{"GET /dashboard", "„Meine LAN“ zeigt nur das eigene Konto"},
	{"GET /account", "eigenes Konto"},
	{"GET /account/complete", "fehlende Angaben des eigenen Kontos"},
	{"POST /account/complete", "fehlende Angaben des eigenen Kontos"},
	{"POST /account/profile", "eigenes Konto"},
	{"POST /account/email", "eigenes Konto"},
	{"POST /account/email-change/resend", "eigenes Konto"},
	{"POST /account/email-change/discard", "eigenes Konto"},
	{"POST /account/password", "eigenes Konto"},
	{"GET /account/second-factor", "eigener Code; ohne Zugang zu Admin oder Verwaltung nur, wenn einer eingerichtet ist"},
	{"POST /account/second-factor", "richtet den eigenen Code ein, nur mit Zugang zu Admin oder Verwaltung (prüft der Service)"},
	{"POST /account/second-factor/recovery-codes", "eigene Ersatzcodes"},
	{"POST /account/second-factor/remove", "entfernt den eigenen Code"},
	{"POST /account/notifications", "eigenes Konto"},
	{"POST /account/color-mode", "eigenes Konto"},
	{"POST /account/push/subscriptions", "meldet ein Gerät am eigenen Konto an"},
	{"POST /account/push/subscriptions/{id}/delete", "nur eigene Geräte"},
	{"POST /account/confirm-email/resend", "Bestätigungsmail an die eigene Adresse"},
	{"POST /account/discord/connect", "verknüpft das eigene Konto"},
	{"GET /account/discord/callback", "Rückweg von Discord; der state im Cookie ist ans Konto gebunden"},
	{"POST /account/discord/unlink", "löst die eigene Verknüpfung"},
	{"POST /impersonation/end", "beendet die eigene Übernahme; die Sitzung gehört dem Übernehmenden"},
	{"GET /support", "nur eigene Tickets"},
	{"GET /support/new", "Formular für ein eigenes Ticket"},
	{"POST /support/new", "legt ein eigenes Ticket an"},
	{"GET /support/{id}", "nur eigene Tickets"},
	{"POST /support/{id}/replies", "nur eigene Tickets"},
	{"POST /support/{id}/close", "nur eigene Tickets"},
	{"POST /events/{id}/attendance", "meldet das eigene Konto an"},
	{"DELETE /events/{id}/attendance", "meldet das eigene Konto ab"},
	{"POST /events/{id}/seat", "eigener Platz; Regeln prüft der Store"},
	{"DELETE /events/{id}/seat", "gibt nur den eigenen Platz frei"},
	{"POST /events/{id}/payment", "bezahlt mit dem eigenen PayPal-Konto"},
	{"GET /events/{id}/payment/others", "Formular, um für andere zu bezahlen"},
	{"POST /events/{id}/payment/others", "Liste im Formular, speichert nichts"},
	{"GET /events/{id}/team/shifts", "nur Teammitglieder des Events (Status Orga), prüft der Handler"},
	{"POST /events/{id}/presence", "eigene Anwesenheit, nur Teammitglieder"},
	{"POST /events/{id}/presence/day", "eigene Anwesenheit, nur Teammitglieder"},
	{"POST /events/{id}/shifts/{shiftID}/assignment", "trägt das eigene Konto ein, nur Teammitglieder"},
	{"DELETE /events/{id}/shifts/{shiftID}/assignment", "trägt das eigene Konto aus, nur Teammitglieder"},
	{"POST /events/{id}/tournaments/{tid}/registration", "meldet das eigene Konto an"},
	{"DELETE /events/{id}/tournaments/{tid}/registration", "meldet das eigene Konto ab"},
	{"POST /events/{id}/tournaments/{tid}/teams", "gründet ein eigenes Team"},
	{"POST /events/{id}/tournaments/{tid}/teams/{teamID}/members", "Beitritt nur mit dem Team-Passwort"},
	{"POST /events/{id}/tournaments/{tid}/teams/{teamID}/password", "nur der Kapitän"},
	{"POST /events/{id}/tournaments/{tid}/teams/{teamID}/captain", "nur der Kapitän"},
	{"DELETE /events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID}", "der Kapitän oder man selbst"},
	{"POST /events/{id}/tournaments/{tid}/matches/{matchID}/report", "nur Kapitäne der beiden Teams"},
	{"POST /events/{id}/tournaments/{tid}/highscores", "nur Kapitäne von Teams im Turnier"},
}

// ---------- Ausnahmen und Verschärfungen in Admin und Verwaltung ----------

// areaEntryRoutes öffnet schon das Zugangsrecht des Bereichs allein. GET /management steht nicht
// darin: Ohne ein Fachrecht ist die Verwaltung leer und antwortet mit 403.
var areaEntryRoutes = []listedRoute{
	{"GET /admin", "Übersicht: zeigt mit admin.access allein nur Karten ohne eigenes Recht"},
}

// administratorRoutes sind nur für Administratoren, egal welche Rechte jemand sonst hat
// (Guard.RequireAdministrator). Neue Einträge einfach anhängen.
var administratorRoutes = []listedRoute{
	{"POST /admin/settings/keycloak", "wer Keycloak umstellt, bestimmt, wer sich anmelden darf"},
	{"POST /admin/settings/keycloak/transfer", "überträgt alle Konten nach Keycloak"},
	{"POST /admin/settings/keycloak/import", "legt Konten aus Keycloak an"},
	{"POST /admin/settings/keycloak/local-passwords/clear", "löscht die lokalen Passwörter aller Konten"},
	{"POST /admin/settings/mail", "der Mailserver liest Passwort- und Bestätigungslinks mit"},
	{"POST /admin/settings/appearance/public-url", "die Adresse steht in jedem Link einer Mail"},
	{"GET /admin/settings/second-factor", "gehört zu den Schaltern, die bestimmen, wer in Admin und Verwaltung kommt"},
	{"POST /admin/settings/second-factor", "bestimmt, wer in Admin und Verwaltung kommt"},
	{"GET /admin/settings/second-factor/accounts", "zeigt, wie viele Konten keinen zweiten Faktor haben"},
	{"POST /admin/settings/agpl", "der Link steht auf jeder Seite und könnte auf eine nachgemachte Anmeldung führen"},
	{"POST /admin/settings/paypal", "bestimmt, auf welches Konto der Eintritt geht"},
	{"POST /admin/settings/discord/bot", "der Bot bekommt alles, was Respawn auf Discord schreibt"},
	{"POST /admin/settings/discord/server", "bestimmt, wohin Nachrichten und Tickets gehen"},
	{"POST /admin/settings/discord/login", "Zugangsdaten für das Verknüpfen von Konten"},
	{"POST /admin/settings/discord/options", "bestimmt den Kanal, in dem Tickets erscheinen"},
}

// ---------- Objektschutz ----------

// foreignAttempt ist ein Zugriff auf das Objekt eines anderen Kontos oder eines anderen Events.
type foreignAttempt struct {
	name   string
	viewer *client
	values pathValues // abweichende Werte der Adresse; nil = wie der Besitzer
	form   url.Values // abweichendes Formular; nil = wie der Besitzer
	code   string
	reason string // Pflicht bei jedem Code außer 403 und 404
	// redirectPrefix: Anfang des Ziels, wenn 303 allein nicht sagt, ob es geklappt hat
	redirectPrefix string
}

// objectCheck prüft eine Route Angemeldeter, deren Adresse ein Objekt nennt: fremde Zugriffe und
// unbekannte IDs scheitern und ändern nichts, der Besitzer hat mit gültigen Werten Erfolg.
type objectCheck struct {
	pattern   string
	owner     *client
	values    pathValues
	form      url.Values
	ownerCode string
	// changesNothingBecause: Grund, warum auch der Erfolg nichts speichert. Leer = nach dem Erfolg
	// müssen sich die Daten geändert haben. Für GET gilt immer „ändert nichts“ (GET /support/{id} merkt sich
	// nur, bis wohin das Ticket gelesen ist; das steht nicht in ownedData).
	changesNothingBecause string
	// foreign: mindestens ein Zugriff, und jeder Parameter außer {id} des Events muss dabei einmal ein
	// anderes, echtes Objekt nennen (checkForeignAttempts)
	foreign []foreignAttempt
}

// accountObjectChecks sind die Prüfungen der Objekte, die einem Konto gehören und zu keinem Event.
func (fixtures *routeMatrixFixtures) accountObjectChecks() []objectCheck {
	captain := fixtures.captain.client
	byStranger := []foreignAttempt{{name: "fremdes Konto", viewer: fixtures.player.client, code: "404"}}
	ticket := pathValues{"id": fixtures.ticketID}
	return []objectCheck{
		{pattern: "GET /support/{id}", owner: captain, values: ticket, ownerCode: "200", foreign: byStranger},
		{pattern: "POST /support/{id}/replies", owner: captain, values: ticket, form: formValues("body", "Matrix-Antwort"), ownerCode: "303", foreign: byStranger},
		{pattern: "POST /support/{id}/close", owner: captain, values: ticket, ownerCode: "303", foreign: byStranger},
		{pattern: "POST /account/push/subscriptions/{id}/delete", owner: captain, values: pathValues{"id": fixtures.pushDeviceID}, ownerCode: "303", foreign: byStranger},
	}
}

// eventObjectChecks sind die Prüfungen unter /events/{id} für ein Event, ohne Turniere. Sie laufen in dieser
// Reihenfolge und bauen aufeinander auf (anmelden, dann abmelden). Die fremden Zugriffe gelten für
// das offene Event, in dem alle Fremden angemeldet sind – sonst scheiterten sie schon daran; other
// ist das verborgene. Im verborgenen Event ersetzt sie testObjectProtection durch 404.
func (fixtures *routeMatrixFixtures) eventObjectChecks(event, other matrixEvent) []objectCheck {
	captain, newcomer, helper := fixtures.captain.client, fixtures.newcomer.client, fixtures.helper.client
	player, guest, otherHelper := fixtures.player.client, fixtures.guest.client, fixtures.otherHelper.client
	const ownOnly = "die Adresse nennt nur das Event: wirkt auf das eigene Konto, die Daten der anderen bleiben"
	at := func(keyValuePairs ...string) pathValues { return event.values(keyValuePairs...) }
	notInTeam := foreignAttempt{name: "Teilnehmer ohne Status Orga", viewer: player, code: "404"}
	otherShift := foreignAttempt{name: "Schicht eines anderen Events", viewer: otherHelper, values: at("shiftID", other.shiftID), code: "404"}

	return []objectCheck{
		// ---------- Anmeldung und Zahlung ----------
		{pattern: "POST /events/{id}/attendance", owner: newcomer, values: at(), ownerCode: "303",
			foreign: []foreignAttempt{{name: "anderes Konto", viewer: guest, code: "303", reason: ownOnly}}},
		{pattern: "GET /events/{id}/payment/others", owner: captain, values: at(), ownerCode: "200",
			foreign: []foreignAttempt{{name: "anderes Konto", viewer: player, code: "200", reason: ownOnly}}},
		{pattern: "POST /events/{id}/payment/others", owner: captain, values: at(), form: formValues("new_nickname", fixtures.newcomerNickname), ownerCode: "200",
			changesNothingBecause: "die Liste steht nur im Formular",
			foreign:               []foreignAttempt{{name: "anderes Konto", viewer: player, code: "200", reason: ownOnly}}},
		{pattern: "POST /events/{id}/payment", owner: newcomer, values: at(), ownerCode: "303",
			foreign: []foreignAttempt{{name: "anderes Konto", viewer: guest, code: "303", reason: ownOnly, redirectPrefix: fixtures.checkoutURL}}},
		{pattern: "DELETE /events/{id}/attendance", owner: newcomer, values: at(), ownerCode: "303",
			foreign: []foreignAttempt{{name: "anderes Konto", viewer: guest, code: "303", reason: ownOnly}}},

		// ---------- Platz ----------
		{pattern: "POST /events/{id}/seat", owner: captain, values: at(), form: formValues("seat", "A-01"), ownerCode: "303",
			foreign: []foreignAttempt{{name: "Platz eines anderen", viewer: player, form: formValues("seat", "A-02"), code: "409",
				reason: "der Platz ist belegt; wer wo sitzt, sehen alle Angemeldeten im Sitzplan"}}},
		{pattern: "DELETE /events/{id}/seat", owner: captain, values: at(), ownerCode: "303",
			foreign: []foreignAttempt{{name: "anderes Konto ohne Platz", viewer: player, code: "303", reason: ownOnly}}},

		// ---------- Teamplanung ----------
		{pattern: "GET /events/{id}/team/shifts", owner: helper, values: at(), ownerCode: "200", foreign: []foreignAttempt{notInTeam}},
		{pattern: "POST /events/{id}/presence", owner: helper, values: at(), form: formValues("block_start", "2030-08-11T08:00:00Z", "is_present", "true"), ownerCode: "303",
			foreign: []foreignAttempt{notInTeam, {name: "anderes Teammitglied", viewer: otherHelper, code: "303", reason: ownOnly}}},
		{pattern: "POST /events/{id}/presence/day", owner: helper, values: at(), form: formValues("day", "2030-08-10", "is_present", "true"), ownerCode: "303",
			foreign: []foreignAttempt{notInTeam, {name: "anderes Teammitglied", viewer: otherHelper, code: "303", reason: ownOnly}}},
		{pattern: "POST /events/{id}/shifts/{shiftID}/assignment", owner: helper, values: at("shiftID", event.shiftID), ownerCode: "303",
			foreign: []foreignAttempt{notInTeam, otherShift}},
		{pattern: "DELETE /events/{id}/shifts/{shiftID}/assignment", owner: helper, values: at("shiftID", event.shiftID), ownerCode: "303",
			foreign: []foreignAttempt{notInTeam, otherShift,
				{name: "anderes Teammitglied", viewer: otherHelper, code: "303", reason: "trägt nur sich selbst aus; wer nicht eingetragen ist, ändert nichts"}}},
	}
}

// tournamentObjectChecks sind die Prüfungen unter /events/{id}/tournaments/{tid}. Für Reihenfolge und
// fremde Zugriffe gilt dasselbe wie bei eventObjectChecks.
func (fixtures *routeMatrixFixtures) tournamentObjectChecks(event, other matrixEvent) []objectCheck {
	captain, member, player := fixtures.captain.client, fixtures.member.client, fixtures.player.client
	const publicTeam = "Team und Kapitän stehen öffentlich auf der Turnierseite, 409 verrät nichts"
	at := func(keyValuePairs ...string) pathValues { return event.values(keyValuePairs...) }
	// Der Kapitän darf beides für sein Team – aber nur unter der Adresse des Turniers und des Events, zu
	// denen es gehört. Sonst gälten die Regeln (Frist, Status) eines anderen Turniers.
	mismatched := func(viewer *client, keyValuePairs ...string) []foreignAttempt {
		return []foreignAttempt{
			{name: "eigenes Team unter einem anderen Turnier", viewer: viewer, code: "404",
				values: at(append([]string{"tid", event.secondDoublesID, "teamID", event.teamID}, keyValuePairs...)...)},
			{name: "eigenes Team eines anderen Events", viewer: captain, code: "404",
				values: at(append([]string{"tid", other.doublesID, "teamID", other.teamID}, keyValuePairs...)...)},
		}
	}
	return []objectCheck{
		// ---------- Anmeldung zum Turnier (Teamgröße 1) ----------
		{pattern: "POST /events/{id}/tournaments/{tid}/registration", owner: captain, values: at("tid", event.soloID), ownerCode: "303",
			foreign: []foreignAttempt{{name: "Turnier eines anderen Events", viewer: player, values: at("tid", other.soloID), code: "404"}}},
		{pattern: "DELETE /events/{id}/tournaments/{tid}/registration", owner: captain, values: at("tid", event.soloID), ownerCode: "303",
			foreign: []foreignAttempt{{name: "nicht angemeldet", viewer: player, code: "404"},
				{name: "Turnier eines anderen Events", viewer: player, values: at("tid", other.soloID), code: "404"}}},

		// ---------- Teams ----------
		{pattern: "POST /events/{id}/tournaments/{tid}/teams", owner: member, values: at("tid", event.secondDoublesID), form: formValues("name", "Matrixteam"), ownerCode: "303",
			foreign: []foreignAttempt{{name: "Turnier eines anderen Events", viewer: player, values: at("tid", other.secondDoublesID), code: "404"}}},
		{pattern: "POST /events/{id}/tournaments/{tid}/teams/{teamID}/members", owner: member, values: at("tid", event.doublesID, "teamID", event.teamID),
			form: formValues("team_password", matrixTeamPassword), ownerCode: "303",
			foreign: []foreignAttempt{
				{name: "falsches Passwort", viewer: player, form: formValues("team_password", "falsch"), code: "422",
					reason: "wer dazugehört, entscheidet das Team-Passwort: Meldung am Passwortfeld"},
				{name: "Team eines anderen Turniers", viewer: player, values: at("tid", event.doublesID, "teamID", event.otherTeamID), code: "404"},
				{name: "Team eines anderen Events", viewer: player, values: at("tid", other.doublesID, "teamID", other.teamID), code: "404"}}},
		{pattern: "POST /events/{id}/tournaments/{tid}/teams/{teamID}/password", owner: captain, values: at("tid", event.doublesID, "teamID", event.teamID), ownerCode: "303",
			foreign: append(mismatched(captain), foreignAttempt{name: "nicht im Team", viewer: player, code: "409", reason: publicTeam},
				foreignAttempt{name: "Mitglied, aber nicht Kapitän", viewer: member, code: "409", reason: publicTeam})},
		{pattern: "POST /events/{id}/tournaments/{tid}/teams/{teamID}/captain", owner: captain, values: at("tid", event.doublesID, "teamID", event.teamID),
			form: formValues("user_id", fixtures.member.userID), ownerCode: "303",
			foreign: append(mismatched(captain), foreignAttempt{name: "nicht im Team", viewer: player, code: "409", reason: publicTeam},
				foreignAttempt{name: "Mitglied, aber nicht Kapitän", viewer: member, code: "409", reason: publicTeam})},
		// Seit der Zeile davor ist das Mitglied Kapitän und entfernt den früheren
		{pattern: "DELETE /events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID}", owner: member,
			values: at("tid", event.doublesID, "teamID", event.teamID, "userID", fixtures.captain.userID), ownerCode: "303",
			foreign: append(mismatched(member, "userID", fixtures.captain.userID), foreignAttempt{name: "nicht im Team", viewer: player, code: "409", reason: publicTeam},
				foreignAttempt{name: "sich selbst aus einem fremden Team", viewer: player, code: "404",
					values: at("tid", event.doublesID, "teamID", event.teamID, "userID", fixtures.player.userID)})},

		// ---------- Ergebnisse ----------
		{pattern: "POST /events/{id}/tournaments/{tid}/matches/{matchID}/report", owner: event.matchPlayer, values: at("tid", event.runningID, "matchID", event.matchID),
			form: mergeValues(formValues("own_score", "2", "opponent_score", "1"), event.matchTeams), ownerCode: "303",
			foreign: []foreignAttempt{{name: "Spiel zweier anderer", viewer: player, code: "409", reason: "die Paarungen eines laufenden Turniers sind öffentlich"},
				{name: "Spiel eines anderen Turniers", viewer: player, values: at("tid", event.highscoreID, "matchID", event.matchID), code: "404"},
				{name: "eigenes Spiel eines anderen Events", viewer: other.matchPlayer, values: at("tid", other.runningID, "matchID", other.matchID), code: "404"}}},
		{pattern: "POST /events/{id}/tournaments/{tid}/highscores", owner: captain, values: at("tid", event.highscoreID), form: formValues("score", "1000"), ownerCode: "303",
			foreign: []foreignAttempt{{name: "nicht im Turnier", viewer: player, code: "409", reason: "Turnier und Bestenliste sind öffentlich"},
				{name: "Turnier eines anderen Events", viewer: player, values: at("tid", other.highscoreID), code: "404"}}},
	}
}
