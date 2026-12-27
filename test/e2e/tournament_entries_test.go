//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// testTournamentOrgaEntries prüft das Eintragen durch die Orga (Issue 26) in einem eigenen
// Event „Eintragparty“ (10 Tokens) mit Soloturnier (2 Plätze, 4 Tokens) und Teamturnier
// (Größe 2, 2 Teams, 3 Tokens): Suche nach Nickname, Teilnehmer eintragen, Team anlegen und
// Mitglied hinzufügen – mit den Regeln der Anmeldung (berechtigt, aktiv, noch nicht im Turnier,
// genug Tokens, Platz), nach der Startzeit, nach dem Start, im abgebrochenen Turnier und den
// Gegenproben ohne Recht, ohne Login und mit fremdem Turnier oder Team.
func (s *suite) testTournamentOrgaEntries(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	state := &s.tournament

	// ---------- Eintrager1–7, Event, Turniere ----------
	for i := 1; i <= 7; i++ {
		s.registerPlayer(t, fmt.Sprintf("Eintrager%d", i), fmt.Sprintf("eintrager%d@example.org", i))
	}
	players := s.listIDs(t, "SELECT id FROM users WHERE email LIKE 'eintrager%@example.org' ORDER BY email")
	if len(players) != 7 {
		t.Fatalf("setup kaputt: players=%v", players)
	}
	eventID := s.createEvent(t, "Eintragparty", "max_participants=50&min_age=0&max_tournament_tokens=10")
	requireID(t, "Eintragparty", eventID)
	// Eintrager1–4 und 7 bezahlt, Eintrager5 nur angemeldet, Eintrager6 bezahlt, aber gesperrt
	for _, i := range []int{0, 1, 2, 3, 5, 6} {
		s.addAttendee(t, eventID, players[i], "paid")
	}
	s.addAttendee(t, eventID, players[4], "registered")
	s.exec(t, "UPDATE users SET is_active = false WHERE id = $1", players[5])

	tournamentsURL := managementTournamentsURL(eventID)
	soloCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.duelVersionID, "Eintrag Solo", "2030-08-11T12:00", "2", "4")).header("HX-Redirect"))
	pairCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.doublesVersionID, "Eintrag Paare", "2030-08-11T12:00", "2", "3")).header("HX-Redirect"))
	expensiveCupID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.duelVersionID, "Eintrag Teuer", "2030-08-11T12:00", "4", "8")).header("HX-Redirect"))
	for description, id := range map[string]string{"Solo": soloCupID, "Paare": pairCupID, "Teuer": expensiveCupID} {
		requireID(t, description, id)
	}
	// Eintrager4 hat im teuren Turnier 8 Tokens bezahlt: 2 frei reichen für keines der beiden
	s.addSoloTeam(t, expensiveCupID, eventID, players[3], "8")
	soloURL := tournamentsURL + "/" + soloCupID
	pairURL := tournamentsURL + "/" + pairCupID
	// hit meldet, ob die Trefferliste den Nickname als Treffer zeigt
	hit := func(hits string, nickname string) string { return has(hits, ">"+nickname+" <span") }
	tokensPaid := func(tournamentID, userID string) string {
		return s.queryText(t, "SELECT tokens_paid FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", tournamentID, userID)
	}
	logCount := func(tournamentID, action, nickname string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE tournament_id=$1 AND action=$2 AND details->>'nickname'=$3",
			tournamentID, action, nickname)
	}

	// ---------- Suche ----------
	page := orga.get(t, soloURL).Body
	s.check(t, "Soloturnier: Teilnehmer eintragen mit Suche, kein Team anlegen", "1|1|0", strings.Join([]string{
		has(page, "Teilnehmer eintragen"), has(page, `hx-get="`+soloURL+`/candidates"`), has(page, `id="tournament-team-add"`)}, "|"))
	hits := orga.getHTMX(t, soloURL+"/candidates?q=eintrager").Body
	s.check(t, "Suche: nur bezahlt, aktiv, mit genug Tokens", "1|1|1|1|0|0|0", strings.Join([]string{
		hit(hits, "Eintrager1"), hit(hits, "Eintrager2"), hit(hits, "Eintrager3"), hit(hits, "Eintrager7"),
		hit(hits, "Eintrager4"), hit(hits, "Eintrager5"), hit(hits, "Eintrager6")}, "|"))
	s.check(t, "Suche: Knopf trägt ein, freie Tokens", "1|1|1", strings.Join([]string{
		has(hits, `hx-post="`+soloURL+`/entries"`), has(hits, `name="user_id" value="`+players[0]+`"`), has(hits, "10 freie Tokens")}, "|"))
	s.check(t, "Suche: groß/klein egal, leer = nichts, kein Treffer, Platzhalter maskiert", "1|0|1|1", strings.Join([]string{
		hit(orga.getHTMX(t, soloURL+"/candidates?q=EINTRAGER1").Body, "Eintrager1"),
		has(orga.getHTMX(t, soloURL+"/candidates?q=+").Body, "<li"),
		has(orga.getHTMX(t, soloURL+"/candidates?q=gibtsnicht").Body, "Niemand gefunden"),
		has(orga.getHTMX(t, soloURL+"/candidates?q=%25").Body, "Niemand gefunden")}, "|"))
	s.check(t, "Suche: Teilnehmer 403, anonym → Login, fremdes Event 404", "403|303|404", strings.Join([]string{
		gast.getHTMX(t, soloURL+"/candidates?q=eintrager").code(),
		anonymous.get(t, soloURL+"/candidates?q=eintrager").code(),
		orga.getHTMX(t, managementTournamentsURL(state.eventID)+"/"+soloCupID+"/candidates?q=eintrager").code()}, "|"))

	// ---------- Teilnehmer eintragen (Teamgröße 1) ----------
	result := orga.postHTMX(t, soloURL+"/entries", formValues("user_id", players[0]))
	s.check(t, "eintragen → Eintrag zahlt, Toast, Abschnitt neu, Protokoll", "4|1|1|1", strings.Join([]string{
		tokensPaid(soloCupID, players[0]), has(result.header("HX-Trigger"), "Teilnehmer eingetragen"),
		has(result.Body, `id="tournament-teams"`), logCount(soloCupID, "team_created", "Eintrager1")}, "|"))
	s.check(t, "eintragen: Protokoll lesbar, eingetragen nicht mehr in der Suche", "1|0",
		has(orga.get(t, soloURL).Body, "Teilnehmer Eintrager1 eingetragen.")+"|"+
			hit(orga.getHTMX(t, soloURL+"/candidates?q=eintrager").Body, "Eintrager1"))
	entryError := func(userID string) string {
		return orga.postHTMX(t, soloURL+"/entries", formValues("user_id", userID)).bodyAndCode()
	}
	s.check(t, "eintragen: schon drin, nur angemeldet, gesperrt, zu wenig Tokens, unbekannt → 409", "1|1|1|1|1", strings.Join([]string{
		has(entryError(players[0]), "schon eingetragen. 409"), has(entryError(players[4]), "darf nicht teilnehmen"),
		has(entryError(players[5]), "darf nicht teilnehmen"), has(entryError(players[3]), "reichen für dieses Turnier nicht. 409"),
		has(entryError("abc"), " 409")}, "|"))
	s.check(t, "eintragen/Team anlegen: falsche Teamgröße → 409", "409|409",
		orga.postHTMX(t, pairURL+"/entries", formValues("user_id", players[1])).code()+"|"+
			orga.postHTMX(t, soloURL+"/teams", formValues("name", "X", "captain_user_id", players[1])).code())
	s.check(t, "eintragen: Teilnehmer 403, anonym → Login, fremdes Event 404", "403|303|404", strings.Join([]string{
		gast.postHTMX(t, soloURL+"/entries", formValues("user_id", players[1])).code(),
		anonymous.post(t, soloURL+"/entries", formValues("user_id", players[1])).code(),
		orga.postHTMX(t, managementTournamentsURL(state.eventID)+"/"+soloCupID+"/entries", formValues("user_id", players[1])).code()}, "|"))
	// Nach der Startzeit (noch nicht gestartet) ist die Anmeldung zu – die Orga trägt trotzdem ein
	s.exec(t, "UPDATE tournaments SET starts_at = now() - interval '1 hour' WHERE id = $1", soloCupID)
	s.check(t, "nach der Startzeit: selbst anmelden zu, Orga trägt ohne HTMX ein → Redirect", "409|303 "+soloURL+"|4", strings.Join([]string{
		s.loginPlayer(t, "eintrager2@example.org").postHTMX(t, publicTournamentsURL(eventID)+"/"+soloCupID+"/registration", nil).code(),
		orga.post(t, soloURL+"/entries", formValues("user_id", players[1])).codeAndRedirect(),
		tokensPaid(soloCupID, players[1])}, "|"))
	page = orga.get(t, soloURL).Body
	s.check(t, "voll: Hinweis statt Suche, eintragen → 409", "1|0|1", strings.Join([]string{
		has(page, "Das Turnier ist voll."), has(page, `hx-get="`+soloURL+`/candidates"`),
		has(entryError(players[2]), "keinen Platz für weitere Teams. 409")}, "|"))
	orga.postHTMX(t, soloURL+"/start", nil)
	s.exec(t, "UPDATE tournaments SET max_teams = 4 WHERE id = $1", soloCupID)
	s.check(t, "gestartet: kein Eintragen mehr (409), kein Block", "1|0",
		has(entryError(players[2]), "nur in der Anmeldephase. 409")+"|"+has(orga.get(t, soloURL).Body, "Teilnehmer eintragen"))

	// ---------- Team anlegen (Teamgröße 2) ----------
	page = orga.get(t, pairURL).Body
	s.check(t, "Teamturnier: Block Team anlegen mit Name und Kapitänssuche", "1|1|1", strings.Join([]string{
		has(page, `id="tournament-team-add"`), has(page, `id="tournament-new-team-name"`), has(page, `hx-get="`+pairURL+`/candidates"`)}, "|"))
	hits = orga.getHTMX(t, pairURL+"/candidates?q=eintrager").Body
	s.check(t, "Kapitänssuche: Knopf legt an, schickt Name und Suche mit", "1|1|1|1", strings.Join([]string{
		has(hits, `hx-post="`+pairURL+`/teams"`), has(hits, `name="captain_user_id" value="`+players[0]+`"`),
		has(hits, `hx-include="#tournament-new-team-name, #tournament-captain-search"`), has(hits, `hx-target="#tournament-team-add"`)}, "|"))
	result = orga.postHTMX(t, pairURL+"/teams", formValues("name", " ", "captain_user_id", players[0], "q", "eintrager"))
	s.check(t, "Team anlegen: leerer Name → Feldfehler im Block mit Treffern (HTMX 200), kein Team", "1|1|1|1|0", strings.Join([]string{
		has(result.Body, "1 bis 40 Zeichen"), result.hasStatus(http.StatusOK), has(result.Body, `id="tournament-team-add"`),
		hit(result.Body, "Eintrager1"), s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairCupID)}, "|"))
	s.check(t, "Team anlegen: leerer Name ohne HTMX 422", "422",
		orga.post(t, pairURL+"/teams", formValues("name", "", "captain_user_id", players[0])).code())
	xssName := "<script>x</script>"
	result = orga.postHTMX(t, pairURL+"/teams", formValues("name", xssName, "captain_user_id", players[0]))
	createdTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND captain_user_id=$2", pairCupID, players[0])
	requireID(t, "angelegtes Team", createdTeamID)
	createdTeamURL := pairURL + "/teams/" + createdTeamID
	s.check(t, "Team anlegen → Kapitän zahlt, Passwort, Weiterleitung zur Teamseite, Protokoll", createdTeamURL+"|3|8|1", strings.Join([]string{
		result.header("HX-Redirect"), tokensPaid(pairCupID, players[0]),
		s.queryText(t, "SELECT length(join_password) FROM tournament_teams WHERE id=$1", createdTeamID),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='team_created' AND details->>'team'=$2", createdTeamID, xssName)}, "|"))
	page = orga.get(t, createdTeamURL).Body
	publicPage := anonymous.get(t, publicTournamentsURL(eventID)+"/"+pairCupID).Body
	s.check(t, "Teamname escaped: Teamseite, Protokoll, öffentlich", "1|0|1|0", strings.Join([]string{
		has(page, "&lt;script&gt;x&lt;/script&gt;"), has(page, xssName),
		has(publicPage, "&lt;script&gt;x&lt;/script&gt;"), has(publicPage, xssName)}, "|"))
	createTeamError := func(name, captainUserID string) string {
		return orga.postHTMX(t, pairURL+"/teams", formValues("name", name, "captain_user_id", captainUserID)).bodyAndCode()
	}
	s.check(t, "Team anlegen: Name vergeben → Feldfehler; Kapitän schon drin, nicht berechtigt → 409", "1|1|1", strings.Join([]string{
		has(createTeamError(xssName, players[1]), "gibt es in diesem Turnier schon"),
		has(createTeamError("Andere", players[0]), "schon eingetragen. 409"),
		has(createTeamError("Andere", players[4]), "darf nicht teilnehmen")}, "|"))
	s.check(t, "Team anlegen: Teilnehmer 403, anonym → Login", "403|303",
		gast.postHTMX(t, pairURL+"/teams", formValues("name", "Gast", "captain_user_id", players[1])).code()+"|"+
			anonymous.post(t, pairURL+"/teams", formValues("name", "Gast", "captain_user_id", players[1])).code())

	// ---------- Mitglied hinzufügen ----------
	s.check(t, "Teamseite: Mitglied hinzufügen mit Suche", "1|1",
		has(page, "Mitglied hinzufügen")+"|"+has(page, `hx-get="`+createdTeamURL+`/candidates"`))
	hits = orga.getHTMX(t, createdTeamURL+"/candidates?q=eintrager").Body
	s.check(t, "Mitgliedersuche: Knopf fügt hinzu, ersetzt die Teamseite, Kapitän kein Treffer", "1|1|1|0", strings.Join([]string{
		has(hits, `hx-post="`+createdTeamURL+`/members"`), has(hits, `name="user_id" value="`+players[1]+`"`),
		has(hits, `hx-target="#tournament-team-admin"`), hit(hits, "Eintrager1")}, "|"))
	soloTeamID := s.queryText(t, "SELECT team_id FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", soloCupID, players[0])
	s.check(t, "hinzufügen: fremdes Team 404, Soloteam 409, nicht berechtigt 409, Teilnehmer 403, anonym → Login", "404|409|1|403|303", strings.Join([]string{
		orga.postHTMX(t, pairURL+"/teams/"+soloTeamID+"/members", formValues("user_id", players[1])).code(),
		orga.postHTMX(t, soloURL+"/teams/"+soloTeamID+"/members", formValues("user_id", players[2])).code(),
		has(orga.postHTMX(t, createdTeamURL+"/members", formValues("user_id", players[4])).Body, "darf nicht teilnehmen"),
		gast.postHTMX(t, createdTeamURL+"/members", formValues("user_id", players[1])).code(),
		anonymous.post(t, createdTeamURL+"/members", formValues("user_id", players[1])).code()}, "|"))
	result = orga.postHTMX(t, createdTeamURL+"/members", formValues("user_id", players[1]))
	s.check(t, "hinzufügen → Eintrag zahlt, Toast, Teamseite neu ohne Hinzufügen, Protokoll", "3|1|1|0|1", strings.Join([]string{
		tokensPaid(pairCupID, players[1]), has(result.header("HX-Trigger"), "Mitglied hinzugef"),
		has(result.Body, `id="tournament-team-admin"`), has(result.Body, createdTeamURL+`/candidates"`),
		s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action='member_added' AND details->>'nickname'='Eintrager2'", createdTeamID)}, "|"))
	s.check(t, "hinzufügen: volles Team → 409", "1",
		has(orga.postHTMX(t, createdTeamURL+"/members", formValues("user_id", players[2])).bodyAndCode(), "schon vollständig. 409"))

	// Zweites Team ohne HTMX (Redirect auf die Teamseite), dann voll. Eintrager4 bekommt seine
	// Tokens zurück, damit „voll“ und nicht „zu wenig Tokens“ greift
	s.exec(t, "DELETE FROM tournament_teams WHERE tournament_id=$1", expensiveCupID)
	result = orga.post(t, pairURL+"/teams", formValues("name", "Zwei", "captain_user_id", players[2]))
	secondTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name='Zwei'", pairCupID)
	requireID(t, "Team Zwei", secondTeamID)
	secondTeamURL := pairURL + "/teams/" + secondTeamID
	orga.postHTMX(t, secondTeamURL+"/members", formValues("user_id", players[6]))
	s.check(t, "Team anlegen ohne HTMX → Redirect; Turnier voll → Hinweis, 409", "303 "+secondTeamURL+"|1|1", strings.Join([]string{
		result.codeAndRedirect(), has(orga.get(t, pairURL).Body, "Das Turnier ist voll."),
		has(createTeamError("Drei", players[3]), "keinen Platz für weitere Teams. 409")}, "|"))

	// ---------- Nach dem Start und abgebrochen ----------
	orga.postHTMX(t, pairURL+"/start", nil)
	s.check(t, "gestartet: Team anlegen 409, kein Block", "1|0",
		has(createTeamError("Drei", players[3]), "nur in der Anmeldephase. 409")+"|"+has(orga.get(t, pairURL).Body, `id="tournament-team-add"`))
	// Ein Mitglied fällt weg (wie ein gelöschtes Konto): die Orga füllt das laufende Team wieder auf
	s.exec(t, "DELETE FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairCupID, players[6])
	s.check(t, "laufend: offenes Team bietet Hinzufügen an", "1", has(orga.get(t, secondTeamURL).Body, `hx-get="`+secondTeamURL+`/candidates"`))
	orga.postHTMX(t, secondTeamURL+"/members", formValues("user_id", players[6]))
	s.check(t, "laufend: hinzufügen → Eintrag zahlt", "3", tokensPaid(pairCupID, players[6]))
	s.exec(t, "DELETE FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairCupID, players[6])
	s.exec(t, "UPDATE tournaments SET status='cancelled' WHERE id=$1", pairCupID)
	s.check(t, "abgebrochen: hinzufügen 409, kein Werkzeug", "1|0",
		has(orga.postHTMX(t, secondTeamURL+"/members", formValues("user_id", players[6])).bodyAndCode(), "abgebrochen")+"|"+
			has(orga.get(t, secondTeamURL).Body, `hx-get="`+secondTeamURL+`/candidates"`))

	s.testTournamentLastPlace(t, eventID, players)
}

// testTournamentLastPlace meldet zwei Spieler gleichzeitig auf den letzten Platz an: Nur einer bekommt ihn.
func (s *suite) testTournamentLastPlace(t *testing.T, eventID string, players []string) {
	tournamentID := s.createTournament(t, eventID, s.tournament.duelVersionID, "Eintrag Letzter Platz", "2030-08-11T12:00", "2", "1")
	s.addSoloTeam(t, tournamentID, eventID, players[6], "1")
	registrationURL := publicTournamentsURL(eventID) + "/" + tournamentID + "/registration"
	register := func(email string) lockSide {
		player := s.loginPlayer(t, email)
		return lockSide{email + " meldet sich an", func(context.Context) string {
			return player.postHTMX(t, registrationURL, nil).code()
		}}
	}
	firstCode, secondCode := s.crossLocks(t, heldRow{"SELECT 1 FROM tournaments WHERE id = $1 FOR UPDATE", []any{tournamentID}},
		register("eintrager1@example.org"), register("eintrager2@example.org"))
	s.check(t, "letzter Platz: zwei gleichzeitige Anmeldungen, eine bekommt ihn", "200|409|2", firstCode+"|"+secondCode+"|"+
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", tournamentID))
}
