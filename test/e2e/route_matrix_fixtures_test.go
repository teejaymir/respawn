//go:build e2e

package e2e

// Konten und Objekte der Routen-Matrix (route_matrix_test.go): zwei Events mit denselben Objekten, eines
// offen und eines nur für eine Rolle sichtbar, dazu Besitzer und Fremde.

import (
	"net/url"
	"strings"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// matrixTeamPassword ist das Passwort der Testteams. Auch das Team des anderen Turniers hat es, damit
// dort nur die Zuordnung zum Turnier den Beitritt verhindern kann.
const matrixTeamPassword = "Matrixpass"

// matrixEvent ist ein Event mit allem, was die Routen unter /events/{id} in der Adresse nennen.
type matrixEvent struct {
	id              string
	shiftID         string     // Schicht des Events
	soloID          string     // Turnier mit Teamgröße 1, noch ohne Anmeldung
	doublesID       string     // Turnier mit Teamgröße 2 …
	teamID          string     // … und dem Team des Kapitäns, ein Platz ist frei
	secondDoublesID string     // zweites Turnier mit Teamgröße 2 …
	otherTeamID     string     // … und einem Team mit demselben Passwort
	runningID       string     // laufendes Turnier …
	matchID         string     // … und ein Spiel, in dem fixtures.player nicht spielt
	matchTeams      url.Values // … dessen Paarung, wie „Ergebnis melden“ sie mitschickt
	matchPlayer     *client    // ein Kapitän dieses Spiels
	highscoreID     string     // laufendes Highscore-Turnier mit dem Kapitän
}

// values liefert die Werte der Adresse: das Event und die genannten Paare aus Parameter und Wert.
func (event matrixEvent) values(keyValuePairs ...string) pathValues {
	values := pathValues{"id": event.id}
	for i := 0; i+1 < len(keyValuePairs); i += 2 {
		values[keyValuePairs[i]] = keyValuePairs[i+1]
	}
	return values
}

// routeMatrixFixtures sind die Konten und Objekte des Bereichs. Die Besitzer haben die Rolle, die das
// verborgene Event sieht; die Fremden sind nur im offenen Event angemeldet.
type routeMatrixFixtures struct {
	// Besitzer
	captain, member  payer // bezahlt
	newcomer         payer // meldet sich erst an
	newcomerNickname string
	helper           payer // Status Orga, also im Team
	// Fremde
	player      payer // bezahlt, Teilnehmer ohne Rechte
	guest       payer // meldet sich erst an
	otherHelper payer // Status Orga im offenen Event

	checkoutURL  string // Seite von PayPal (Fake), zu der das Bezahlen führt
	ticketID     string // Ticket des Kapitäns
	pushDeviceID string // Push-Gerät des Kapitäns
	locationID   string // Location mit dem Sitzplan beider Events
	open, hidden matrixEvent
}

// createRouteMatrixFixtures legt Konten, ein offenes und ein verborgenes Event an und schaltet PayPal ein
// (gegen den Fake, mit öffentlicher Adresse für den Rückweg), damit die Gegenproben der Zahlung Erfolg
// haben. PayPal geht am Ende des Bereichs wieder aus, auch wenn der Aufbau abbricht.
func (s *suite) createRouteMatrixFixtures(t *testing.T) *routeMatrixFixtures {
	t.Helper()
	s.orgaClient.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))
	s.adminClient.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
	s.check(t, "Matrix: PayPal einschalten", "/admin/settings/paypal", s.adminClient.postHTMX(t, "/admin/settings/paypal", formValues(
		"is_enabled", "on", "mode", "sandbox", "client_id", paypaltest.ClientID, "client_secret", paypaltest.ClientSecret)).header("HX-Redirect"))
	t.Cleanup(func() {
		s.check(t, "Matrix: PayPal ausschalten", "/admin/settings/paypal", s.adminClient.postHTMX(t, "/admin/settings/paypal", formValues(
			"mode", "sandbox", "client_id", paypaltest.ClientID, "should_remove_client_secret", "on")).header("HX-Redirect"))
	})

	// 1. Konten; die Besitzer bekommen die Rolle des verborgenen Events
	fixtures := &routeMatrixFixtures{newcomerNickname: "MatrixNeuling", checkoutURL: s.paypalFake.URL() + "/checkoutnow"}
	fixtures.captain, fixtures.member = s.newPayer(t, "MatrixKapitaen"), s.newPayer(t, "MatrixMitglied")
	fixtures.newcomer, fixtures.helper = s.newPayer(t, fixtures.newcomerNickname), s.newPayer(t, "MatrixHelfer")
	fixtures.player, fixtures.guest, fixtures.otherHelper = s.newPayer(t, "MatrixFremd"), s.newPayer(t, "MatrixGast"), s.newPayer(t, "MatrixFremdhelfer")
	circleRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Matrixkreis') RETURNING id")
	requireID(t, "Matrixkreis", circleRoleID)
	for _, owner := range []payer{fixtures.captain, fixtures.member, fixtures.newcomer, fixtures.helper} {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", owner.userID, circleRoleID)
	}

	// 2. Was dem Kapitän unabhängig von Events gehört
	fixtures.ticketID = s.queryText(t, "INSERT INTO support_tickets (author_user_id, subject) VALUES ($1, 'Matrixticket') RETURNING id", fixtures.captain.userID)
	requireID(t, "Matrixticket", fixtures.ticketID)
	s.exec(t, "INSERT INTO support_ticket_posts (ticket_id, author_user_id, body) VALUES ($1, $2, 'Frage')", fixtures.ticketID, fixtures.captain.userID)
	fixtures.pushDeviceID = s.queryText(t, `INSERT INTO push_subscriptions (user_id, session_token_hash, endpoint, p256dh, auth)
		SELECT user_id, token_hash, $2, repeat('A', 87), repeat('A', 22) FROM sessions WHERE user_id = $1 LIMIT 1 RETURNING id`,
		fixtures.captain.userID, "http://"+s.pushFake.Host()+"/matrix")
	requireID(t, "Push-Gerät", fixtures.pushDeviceID)

	// 3. Vorlagen, Sitzplan und die beiden Events
	for _, template := range []string{"name=MatrixEinzel&team_size=1&format=single_elimination", "name=MatrixDoppel&team_size=2&format=single_elimination",
		"name=MatrixHighscore&team_size=1&format=highscore&score_kind=points&submission_minutes=90"} {
		s.orgaClient.postHTMX(t, tournamentTemplatesURL, curlForm(t, template+"&rules=fair&round_minutes=30"))
	}
	locationID, planID := s.createSeatingPlanInSQL(t, "Matrixhalle", "Matrixplan", seatHallCells, seatHallGroups, 5)
	fixtures.locationID = locationID
	eventFields := "max_participants=50&min_age=0&max_tournament_tokens=20&entry_fee=10&seat_reservation_opens_at=2020-01-01T00:00&location_id=" +
		locationID + "&seating_plan_id=" + planID
	fixtures.open = s.createMatrixEvent(t, fixtures, "Matrixoffen", eventFields, fixtures.player)
	s.addAttendee(t, fixtures.open.id, fixtures.otherHelper.userID, "orga")
	fixtures.hidden = s.createMatrixEvent(t, fixtures, "Matrixverborgen", eventFields+"&is_restricted=1&visible_role_ids="+circleRoleID)
	return fixtures
}

// createMatrixEvent legt ein Event mit Schicht, belegtem Platz und fünf Turnieren an; extraPlayers sind
// zusätzlich bezahlt und spielen im laufenden Turnier mit.
func (s *suite) createMatrixEvent(t *testing.T, fixtures *routeMatrixFixtures, name, fields string, extraPlayers ...payer) matrixEvent {
	t.Helper()
	event := matrixEvent{id: s.createEvent(t, name, fields)}
	requireID(t, name, event.id)

	// 1. Anmeldungen, ein belegter Platz, eine Schicht
	players := append([]payer{fixtures.captain, fixtures.member}, extraPlayers...)
	for _, player := range players {
		s.addAttendee(t, event.id, player.userID, "paid")
	}
	s.addAttendee(t, event.id, fixtures.helper.userID, "orga")
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) SELECT id, seating_plan_id, 'A', 2, $2 FROM events WHERE id = $1",
		event.id, fixtures.member.userID)
	teamURL := "/management/events/" + event.id + "/team"
	s.orgaClient.postHTMX(t, teamURL, curlForm(t, "presence_starts_at=2030-08-09T18:00&presence_ends_at=2030-08-13T14:00&block_hours=2"))
	s.orgaClient.postHTMX(t, teamURL+"/shift-types", curlForm(t, "name=Theke&duration_hours=4&capacity=2&starts_at=2030-08-10T18:00&count=1"))
	event.shiftID = s.queryText(t, "SELECT shifts.id FROM shifts JOIN shift_types ON shift_types.id = shifts.shift_type_id WHERE shift_types.event_id = $1", event.id)
	requireID(t, "Schicht in "+name, event.shiftID)

	// 2. Turniere vor dem Start
	create := func(templateName, cupName string) string {
		return s.createTournament(t, event.id, s.templateVersionID(t, templateName), cupName, "2030-08-11T12:00", "8", "0")
	}
	addTeam := func(tournamentID, teamName string, captain payer) string {
		teamID := s.addSoloTeam(t, tournamentID, event.id, captain.userID, "0")
		s.exec(t, "UPDATE tournament_teams SET name = $2, join_password = $3 WHERE id = $1", teamID, teamName, matrixTeamPassword)
		return teamID
	}
	event.soloID, event.doublesID, event.secondDoublesID = create("MatrixEinzel", "Einzel"), create("MatrixDoppel", "Doppel"), create("MatrixDoppel", "Zweites Doppel")
	event.teamID, event.otherTeamID = addTeam(event.doublesID, "Kapitaensteam", fixtures.captain), addTeam(event.secondDoublesID, "Helferteam", fixtures.helper)

	// 3. Laufende Turniere; im offenen Event sind es drei Spieler und der Helfer, also zwei Spiele
	event.runningID, event.highscoreID = create("MatrixEinzel", "Laufend"), create("MatrixHighscore", "Highscore")
	if len(extraPlayers) > 0 {
		players = append(players, fixtures.helper)
	}
	for _, player := range players {
		s.addSoloTeam(t, event.runningID, event.id, player.userID, "0")
	}
	s.addSoloTeam(t, event.highscoreID, event.id, fixtures.captain.userID, "0")
	s.addSoloTeam(t, event.highscoreID, event.id, fixtures.member.userID, "0")
	for _, tournamentID := range []string{event.runningID, event.highscoreID} {
		s.orgaClient.postHTMX(t, managementTournamentsURL(event.id)+"/"+tournamentID+"/start", nil)
		s.check(t, "Matrix: Turnier läuft in "+name, "running", s.tournamentStatus(t, tournamentID))
	}
	match := strings.Split(s.queryText(t, `SELECT game.id, first_team.captain_user_id, first_team.id, second_team.id FROM tournament_matches game
		JOIN tournament_teams first_team ON first_team.id = game.team1_id JOIN tournament_teams second_team ON second_team.id = game.team2_id
		WHERE game.tournament_id = $1 AND game.status = 'pending' AND $2::bigint NOT IN (first_team.captain_user_id, second_team.captain_user_id)
		ORDER BY game.id LIMIT 1`, event.runningID, fixtures.player.userID), "|")
	requireID(t, "Spiel in "+name, match[0])
	event.matchID, event.matchTeams = match[0], formValues("team1_id", match[2], "team2_id", match[3])
	for _, owner := range []payer{fixtures.captain, fixtures.member, fixtures.helper} {
		if owner.userID == match[1] {
			event.matchPlayer = owner.client
		}
	}
	return event
}

// removeRouteMatrixFixtures räumt Events, Sitzplan, Ticket und Gerät weg, damit der Bereich
// „Template-Daten“ davon nichts sieht. Die Konten bleiben wie in allen Bereichen.
func (s *suite) removeRouteMatrixFixtures(t *testing.T, fixtures *routeMatrixFixtures) {
	t.Helper()
	s.exec(t, "DELETE FROM events WHERE id = ANY(string_to_array($1, ',')::bigint[])", fixtures.open.id+","+fixtures.hidden.id)
	s.exec(t, "DELETE FROM locations WHERE id = $1", fixtures.locationID)
	s.exec(t, "DELETE FROM support_tickets WHERE id = $1", fixtures.ticketID)
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id = $1", fixtures.captain.userID)
}

// ownedData liefert alle Zeilen, die den Besitzern gehören, je Tabelle eine Zeile Text. Teams und ihre
// Einträge zählen auch dann, wenn ein Fremder darin steht; Spiele und Einreichungen hängen am Turnier.
func (s *suite) ownedData(t *testing.T, fixtures *routeMatrixFixtures) string {
	t.Helper()
	ownerIDs := strings.Join([]string{fixtures.captain.userID, fixtures.member.userID, fixtures.newcomer.userID, fixtures.helper.userID}, ",")
	const isOwner = " = ANY(string_to_array($1, ',')::bigint[])"
	const ownTeams = "(SELECT id FROM tournament_teams WHERE captain_user_id" + isOwner + ")"
	const ownTournaments = "(SELECT tournament_id FROM tournament_teams WHERE captain_user_id" + isOwner + ")"
	var tables []string
	for _, owned := range []struct{ table, condition string }{
		{"event_attendees", "user_id" + isOwner}, {"event_seats", "user_id" + isOwner}, {"event_payment_shares", "user_id" + isOwner},
		{"event_payments", "payer_user_id" + isOwner},
		{"team_presence", "user_id" + isOwner}, {"shift_assignments", "user_id" + isOwner},
		{"tournament_teams", "captain_user_id" + isOwner}, {"tournament_entries", "user_id" + isOwner + " OR team_id IN " + ownTeams},
		{"tournament_matches", "tournament_id IN " + ownTournaments}, {"tournament_highscore_entries", "tournament_id IN " + ownTournaments},
		{"support_tickets", "author_user_id" + isOwner}, {"push_subscriptions", "user_id" + isOwner},
		{"support_ticket_posts", "ticket_id IN (SELECT id FROM support_tickets WHERE author_user_id" + isOwner + ")"},
	} {
		tables = append(tables, owned.table+" "+s.queryText(t, "SELECT COALESCE(json_agg(owned ORDER BY owned::text)::text, '-') FROM "+
			owned.table+" owned WHERE "+owned.condition, ownerIDs))
	}
	return strings.Join(tables, "\n")
}
