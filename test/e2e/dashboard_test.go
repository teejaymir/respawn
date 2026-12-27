//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testDashboard prüft die persönliche Seite „Meine LAN“ (/dashboard): Anmeldung nötig, das
// Event des Teilnehmers mit Status und Tokens, die eigenen Turniere mit dem nächsten Spiel
// (Zeit, Gegner, Runde), das Melden eines Ergebnisses, offene Tickets, der leere Zustand, das
// Fragment der Selbstaktualisierung und dass nur Eigenes erscheint (fremde Spieler, fremde
// Tickets, XSS in Namen).
//
// Legt das Event „Dashboardparty“ mit drei bezahlten Spielern (Dashi1–3, 20 Tokens) und die
// Turniere „Dash Cup“ (Dashi1 gegen Dashi2, 3 Tokens) und „<script>…“ (nur Dashi1) an.
func (s *suite) testDashboard(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient

	// ---------- Spieler, Event, Turniere ----------
	players, eventID := s.registerPaidPlayers(t, "Dashi", "dashi", 3, "Dashboardparty")
	firstPlayer, secondPlayer, thirdPlayer :=
		s.loginPlayer(t, "dashi1@example.org"), s.loginPlayer(t, "dashi2@example.org"), s.loginPlayer(t, "dashi3@example.org")
	cupID := s.createTournament(t, eventID, s.tournament.duelVersionID, "Dash Cup", "2030-08-11T12:00", "4", "3")
	cupURL := publicTournamentsURL(eventID) + "/" + cupID
	s.addSoloTeam(t, cupID, eventID, players[0], "3")
	s.addSoloTeam(t, cupID, eventID, players[1], "3")
	xssName := "<script>alert(1)</script>"
	xssTournamentID := s.createTournament(t, eventID, s.tournament.duelVersionID, xssName, "2030-08-11T14:00", "4", "0")
	s.addSoloTeam(t, xssTournamentID, eventID, players[0], "0")

	// ---------- Zugang ----------
	s.check(t, "Ohne Login → Login", "303 /login?return_to=%2Fdashboard", anonymous.get(t, "/dashboard").codeAndRedirect())
	result := anonymous.getHTMX(t, "/dashboard")
	s.check(t, "Ohne Login per HTMX → 401 mit HX-Redirect", "401|/login?return_to=%2Fdashboard", result.code()+"|"+result.header("HX-Redirect"))

	// ---------- Vor dem Start: Event, Status, Tokens, Turniere in der Anmeldung ----------
	result = firstPlayer.get(t, "/dashboard")
	page := result.Body
	s.check(t, "Seite: Titel, Menü, Event, Status, Tokens (3 + 0 ausgegeben)", "1|1|1|1|1", strings.Join([]string{
		has(page, `<h1 class="page-title">Meine LAN</h1>`), has(page, `href="/dashboard" aria-current="page">Meine LAN</a>`),
		has(page, "Dashboardparty"), has(page, `<span class="tag">bezahlt</span>`), has(page, "Deine Tokens: <strong>17 von 20</strong> frei")}, "|"))
	s.check(t, "Seite: Turnier in der Anmeldung mit Start", "1|1|1",
		has(page, `href="/events/`+eventID+`/tournaments/`+cupID+`">Dash Cup</a>`)+"|"+has(page, "Start So 11.08., 12:00")+"|"+has(page, ">Anmeldung</span>"))
	s.check(t, "Seite: persönlich – nicht zwischenspeichern, nicht mit dem Fragment verwechseln", "no-store|HX-Request",
		result.header("Cache-Control")+"|"+result.header("Vary"))
	s.check(t, "Seite: kein Platzplan, keine Schichten, keine Tickets, kein Fremder", "0|0|0|0",
		has(page, "Dein Platz")+"|"+has(page, "Meine Schichten")+"|"+has(page, "Offene Tickets")+"|"+has(page, "Dashi3"))
	page = thirdPlayer.get(t, "/dashboard").Body
	s.check(t, "Spieler ohne Turnier: Hinweis, volle Tokens, keine fremden Turniere", "1|1|0",
		has(page, "Du bist noch in keinem Turnier angemeldet.")+"|"+has(page, "Deine Tokens: <strong>20 von 20</strong> frei")+"|"+has(page, "Dash Cup"))

	// ---------- Ort des Events: der Name verlinkt auf die Website der Location (#175) ----------
	hallID := s.queryText(t, `INSERT INTO locations (name, street, postal_code, city, website_url)
		VALUES ('Dashboard Halle', 'Weg 1', '49074', 'Osnabrueck', 'https://halle.example.org/anfahrt?a=1&b=2') RETURNING id`)
	requireID(t, "hallID", hallID)
	s.exec(t, "UPDATE events SET location_id=$1 WHERE id=$2", hallID, eventID)
	s.check(t, "Seite: Ort mit Website ist ein Link", "1", has(firstPlayer.get(t, "/dashboard").Body,
		`<p class="meta"><a class="event-location-link" href="https://halle.example.org/anfahrt?a=1&amp;b=2" target="_blank" rel="noopener noreferrer">Dashboard Halle</a></p>`))
	s.exec(t, "UPDATE locations SET website_url='' WHERE id=$1", hallID)
	page = firstPlayer.get(t, "/dashboard").Body
	s.check(t, "Seite: Ort ohne Website ist Text", "1|0", has(page, `<p class="meta">Dashboard Halle</p>`)+"|"+has(page, "event-location-link"))
	s.exec(t, "UPDATE events SET location_id=NULL WHERE id=$1", eventID)
	s.exec(t, "DELETE FROM locations WHERE id=$1", hallID)

	// ---------- XSS: Turniername erscheint nur escaped ----------
	page = firstPlayer.get(t, "/dashboard").Body
	s.check(t, "Turniername mit <script> nur escaped", "0|1",
		has(page, "<script>alert(1)")+"|"+has(page, "&lt;script&gt;alert(1)&lt;/script&gt;"))

	// ---------- Nach dem Start: nächstes Spiel ----------
	orga.postHTMX(t, managementTournamentsURL(eventID)+"/"+cupID+"/start", nil)
	s.check(t, "Dash Cup läuft", "running", s.tournamentStatus(t, cupID))
	matchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL", cupID)
	requireID(t, "Spiel im Dash Cup", matchID)
	page = firstPlayer.get(t, "/dashboard").Body
	s.check(t, "Spieler 1: Zeit, Gegner, Runde, Melden-Link", "1|1|1|1", strings.Join([]string{
		has(page, "Nächstes Spiel: <strong>So 11.08., 12:00</strong>"), has(page, "gegen <strong>Dashi2</strong>"),
		has(page, "Finale"), has(page, `href="`+cupURL+`">Ergebnis melden</a>`)}, "|"))
	page = secondPlayer.get(t, "/dashboard").Body
	s.check(t, "Spieler 2: gleiches Spiel aus seiner Sicht, nichts von Spieler 3", "1|0",
		has(page, "gegen <strong>Dashi1</strong>")+"|"+has(page, "Dashi3"))
	s.check(t, "Spieler 3 sieht das Spiel nicht", "0|0",
		has(thirdPlayer.get(t, "/dashboard").Body, "Nächstes Spiel")+"|"+has(thirdPlayer.get(t, "/dashboard").Body, "Dashi1"))
	s.check(t, "Spiel in der Anmeldung steht nicht als nächstes Spiel (zweites Turnier)", "1",
		has(firstPlayer.get(t, "/dashboard").Body, "Start So 11.08., 14:00"))

	// ---------- Ergebnis gemeldet: wartet auf die Orga ----------
	firstPlayer.postMatchForm(t, cupURL+"/matches/"+matchID+"/report", curlForm(t, "own_score=2&opponent_score=1"))
	s.check(t, "Spiel gemeldet", "reported", s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", matchID))
	for _, playerPage := range []string{firstPlayer.get(t, "/dashboard").Body, secondPlayer.get(t, "/dashboard").Body} {
		s.check(t, "Nach der Meldung: Hinweis statt Melden-Link", "1|0",
			has(playerPage, "Ergebnis gemeldet – die Orga bestätigt es noch.")+"|"+has(playerPage, ">Ergebnis melden</a>"))
	}

	// ---------- Turnier beendet: kein nächstes Spiel mehr ----------
	s.exec(t, "UPDATE tournament_matches SET status='confirmed', winner_team_id=team1_id WHERE id=$1", matchID)
	s.exec(t, "UPDATE tournaments SET status='finished' WHERE id=$1", cupID)
	page = firstPlayer.get(t, "/dashboard").Body
	s.check(t, "Beendetes Turnier: Status, kein nächstes Spiel", "1|0",
		has(page, ">beendet</span>")+"|"+has(page, "Nächstes Spiel"))

	// ---------- Offene Tickets: nur die eigenen ----------
	categoryID := s.queryText(t, "SELECT id FROM support_categories WHERE is_active ORDER BY sort_order, id LIMIT 1")
	requireID(t, "Support-Kategorie", categoryID)
	firstPlayer.postHTMX(t, "/support/new", formValues("subject", "<script>alert(1)</script> Dashboard Ticket", "body", "Text", "category_id", categoryID))
	ticketID := s.queryText(t, "SELECT id FROM support_tickets WHERE author_user_id=$1", players[0])
	requireID(t, "Ticket von Dashi1", ticketID)
	page = firstPlayer.get(t, "/dashboard").Body
	s.check(t, "Eigenes Ticket: Karte, Link, Subject escaped", "1|1|0|1", strings.Join([]string{
		has(page, "Offene Tickets"), has(page, `href="/support/`+ticketID+`"`), has(page, "<script>alert(1) Dashboard"),
		has(page, "&lt;script&gt;alert(1)&lt;/script&gt; Dashboard Ticket")}, "|"))
	s.check(t, "Fremdes Ticket erscheint nicht", "0", has(secondPlayer.get(t, "/dashboard").Body, "Dashboard Ticket"))
	firstPlayer.postHTMX(t, "/support/"+ticketID+"/close", nil)
	s.check(t, "Ticket erledigt", "closed", s.queryText(t, "SELECT status FROM support_tickets WHERE id=$1", ticketID))
	s.check(t, "Erledigtes Ticket verschwindet", "0", has(firstPlayer.get(t, "/dashboard").Body, "Offene Tickets"))

	// ---------- Fragment der Selbstaktualisierung ----------
	result = firstPlayer.getHTMX(t, "/dashboard")
	s.check(t, "HTMX: nur das Fragment, lädt sich alle 30 Sekunden neu", "1|1|0|0", strings.Join([]string{
		has(result.Body, `id="dashboard-content"`), has(result.Body, `hx-trigger="every 30s"`),
		has(result.Body, "<html"), has(result.Body, "<h1")}, "|"))
	s.check(t, "HTMX: nicht zwischenspeichern, Vary", "no-store|HX-Request", result.header("Cache-Control")+"|"+result.header("Vary"))

	// ---------- Ohne Event ----------
	s.registerPlayer(t, "Dashleer", "dashleer@example.org")
	page = s.loginPlayer(t, "dashleer@example.org").get(t, "/dashboard").Body
	s.check(t, "Ohne Event: Hinweis und Link, keine Karten", "1|1|0|0",
		has(page, "Kein Event in Sicht")+"|"+has(page, `href="/events">Zu den Events</a>`)+"|"+has(page, "Meine Turniere")+"|"+has(page, "Dein Platz"))
}
