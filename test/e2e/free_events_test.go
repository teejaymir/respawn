//go:build e2e

// Events ohne Eintritt: Dort genügt der Status „angemeldet“ für alles, wozu man bei einem Event mit Eintritt „bezahlt“ sein
// muss. Dazu das Umstellen in beide Richtungen. Was dabei gleichzeitig geschieht, steht in lock_order_free_events_test.go.

package e2e

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/attendance"
	"respawn/internal/events"
	"respawn/internal/locations"
	"respawn/internal/seats"
	"respawn/internal/tournaments"
)

// freePlayer ist ein Konto dieses Bereichs mit Sitzung und ID.
type freePlayer struct {
	client *client
	id     string
}

// freeParty hält, was die Prüfungen dieses Bereichs gemeinsam brauchen.
type freeParty struct {
	players            []freePlayer
	locationID, planID string
}

// testFreeEvents prüft Events ohne Eintritt und das Umstellen.
func (s *suite) testFreeEvents(t *testing.T) {
	if s.orgaClient == nil || s.tournament.duelVersionID == "" || s.tournament.doublesVersionID == "" {
		t.Fatalf("orga oder turniervorlagen fehlen – vorige bereiche fehlgeschlagen")
	}
	var party freeParty
	party.locationID, party.planID = s.createSeatingPlanInSQL(t, "Freihalle", "Freireihe", seatHallCells, seatHallGroups, 5)
	for i := 1; i <= 5; i++ {
		number := strconv.Itoa(i)
		s.registerPlayer(t, "Freigast"+number, "gast"+number+"@frei.example.org")
		player := freePlayer{client: s.loginPlayer(t, "gast"+number+"@frei.example.org"),
			id: s.queryText(t, "SELECT id FROM users WHERE email = $1", "gast"+number+"@frei.example.org")}
		requireID(t, "Freigast"+number, player.id)
		party.players = append(party.players, player)
	}

	s.testRegisteredIsEnough(t, party)
	s.testFreeEventPlaces(t, party)
	s.testEventStartsToCost(t, party)
	s.testRunningEventStartsToCost(t, party)
	s.testCleanUpIsCaughtUp(t, party)
	s.testEventBecomesFree(t, party)
	s.testAttendanceRulesInSQL(t)

	s.exec(t, "DELETE FROM events WHERE name LIKE 'Freitest %'")
	s.exec(t, "DELETE FROM users WHERE email LIKE '%@frei.example.org'")
	s.exec(t, "DELETE FROM locations WHERE id = $1", party.locationID)
}

// notEligibleForSeat ist der Anfang der Ablehnung bei der Platzwahl.
const notEligibleForSeat = "Einen Platz wählen kann nur, wer bezahlt hat"

// ---------- Helfer ----------

// form ist das Formular eines Events mit Sitzplan und offener Platzwahl; hasEntryFee ist "1" oder "0".
func (party freeParty) form(name, maxParticipants, hasEntryFee, entryFee string) url.Values {
	return formValues("name", name, "starts_at", "2030-08-10T18:00", "ends_at", "2030-08-12T14:00", "max_participants", maxParticipants,
		"min_age", "0", "max_tournament_tokens", "20", "location_id", party.locationID, "seating_plan_id", party.planID,
		"seat_reservation_opens_at", "2020-01-01T10:00", "can_orga_join_tournaments", "on", "has_entry_fee", hasEntryFee, "entry_fee", entryFee)
}

// createParty legt so ein Event als Orga an und liefert seine ID.
func (s *suite) createParty(t *testing.T, party freeParty, name, maxParticipants, hasEntryFee, entryFee string) string {
	t.Helper()
	s.orgaClient.postHTMX(t, "/management/events", party.form(name, maxParticipants, hasEntryFee, entryFee))
	eventID := s.queryText(t, "SELECT id FROM events WHERE name = $1", name)
	requireID(t, name, eventID)
	return eventID
}

// takeSeat belegt per SQL einen Platz der Gruppe A.
func (s *suite) takeSeat(t *testing.T, party freeParty, eventID, userID string, number int) {
	t.Helper()
	s.exec(t, "INSERT INTO event_seats (event_id, seating_plan_id, seat_group, seat_number, user_id) VALUES ($1, $2, 'A', $3, $4)",
		eventID, party.planID, number, userID)
}

// seatedPlayers liefert, wer im Event auf welchem Platz sitzt: „1:Freigast2“, nach der Nummer.
func (s *suite) seatedPlayers(t *testing.T, eventID string) string {
	t.Helper()
	return s.queryText(t, `SELECT COALESCE(string_agg(seat_number || ':' || nickname, ',' ORDER BY seat_number), '')
		FROM event_seats JOIN users ON users.id = user_id WHERE event_id = $1`, eventID)
}

// enteredPlayers liefert, wer im Turnier eingetragen ist, alphabetisch.
func (s *suite) enteredPlayers(t *testing.T, tournamentID string) string {
	t.Helper()
	return s.queryText(t, `SELECT COALESCE(string_agg(nickname, ',' ORDER BY nickname), '')
		FROM tournament_entries JOIN users ON users.id = user_id WHERE tournament_id = $1`, tournamentID)
}

// savedNote speichert das Event als Orga und liefert, was die Meldung danach sagt, ohne „Änderungen gespeichert.“.
func (s *suite) savedNote(t *testing.T, eventID string, form url.Values) string {
	t.Helper()
	target := s.orgaClient.saveEvent(t, eventID, form).header("HX-Redirect")
	if target != "/management/events/"+eventID {
		return "nicht gespeichert"
	}
	page := s.orgaClient.get(t, target).Body
	const saved = "Änderungen gespeichert."
	_, note, found := strings.Cut(page, saved)
	if !found {
		return "keine Meldung"
	}
	note, _, _ = strings.Cut(note, "<")
	return strings.TrimSpace(note)
}

// reportedSeat ist eine Meldung über einen geänderten Platz: wer, und mit welchem Grund.
type reportedSeat struct {
	userID int64
	reason string
}

// reportingEventService baut einen Event-Dienst, dessen Meldungen über geänderte Plätze in reported landen.
func (s *suite) reportingEventService(t *testing.T, reported *[]reportedSeat) *events.Service {
	t.Helper()
	seatService := seats.NewService(s.db, s.appLogger)
	seatService.SeatChanged.Add(func(_ context.Context, change seats.SeatChange) error {
		*reported = append(*reported, reportedSeat{userID: change.UserID, reason: change.Reason})
		return nil
	})
	return events.NewService(events.Dependencies{DB: s.db, Seats: seatService, Tournaments: tournaments.NewService(s.db, s.appLogger),
		Locations: locations.NewService(s.db), TimeZone: s.appConfig.Location, Log: s.appLogger})
}

// unchangedInput ist die Eingabe, die das Event samt Sitzplan unverändert speichert, mit dem Stand dazu.
func (s *suite) unchangedInput(t *testing.T, eventID int64) (events.Event, events.Input) {
	t.Helper()
	event, err := events.NewStore(s.db).Get(context.Background(), eventID, 0)
	if err != nil {
		t.Fatalf("event laden: %v", err)
	}
	return event, events.Input{Name: event.Name, StartsAt: &event.StartsAt, EndsAt: &event.EndsAt, MaxParticipants: &event.MaxParticipants,
		MinAge: &event.MinAge, LocationID: event.LocationID, SeatingPlanID: event.SeatingPlanID, MaxTournamentTokens: &event.MaxTournamentTokens,
		EntryFeeCents: &event.EntryFeeCents, CanOrgaJoinTournaments: event.CanOrgaJoinTournaments,
		SeatReservationOpensAt: event.SeatReservationOpensAt, SeatReservationClosesAt: event.SeatReservationClosesAt}
}

// numericID macht aus der ID einer Abfrage eine Zahl.
func numericID(t *testing.T, id string) int64 {
	t.Helper()
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		t.Fatalf("id %q: %v", id, err)
	}
	return number
}

// ---------- Angemeldet genügt ----------

// testRegisteredIsEnough geht ein freies Event ohne „bezahlt“ durch: anmelden, Platz, Turnier, Kasse. Daneben dasselbe Event mit
// Eintritt: Dort bleibt alles davon verboten, und zwar mit dem Grund, den es schon immer hatte.
func (s *suite) testRegisteredIsEnough(t *testing.T, party freeParty) {
	const (
		notEligibleForTournament = "Teilnehmen dürfen nur Teilnehmer mit Status bezahlt"
	)
	orga, player, stranger, orgaMember := s.orgaClient, party.players[0], party.players[1], party.players[2]
	freeID := s.createParty(t, party, "Freitest Gratis", "10", "0", "")
	paidID := s.createParty(t, party, "Freitest Eintritt", "10", "1", "12,50")
	s.check(t, "Gespeichert: 0 und 1250 Cent", "0|1250", s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id = $1", freeID)+"|"+
		s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id = $1", paidID))
	freeCupID := s.createTournament(t, freeID, s.tournament.duelVersionID, "Freier Cup", "2030-08-11T12:00", "8", "2")
	paidCupID := s.createTournament(t, paidID, s.tournament.duelVersionID, "Bezahlter Cup", "2030-08-11T12:00", "8", "2")
	registrationOf := func(eventID, tournamentID string) string {
		return publicTournamentsURL(eventID) + "/" + tournamentID + "/registration"
	}
	tournamentPage := func(visitor *client, eventID, tournamentID string) string {
		return visitor.get(t, publicTournamentsURL(eventID)+"/"+tournamentID).Body
	}

	// 1. Anmelden
	for _, eventID := range []string{freeID, paidID} {
		s.check(t, "Anmelden", "200", player.client.postHTMX(t, "/events/"+eventID+"/attendance", nil).code())
		s.addAttendee(t, eventID, orgaMember.id, "orga")
	}
	freePage, paidPage := player.client.get(t, "/events/"+freeID).Body, player.client.get(t, "/events/"+paidID).Body
	s.check(t, "Karte: frei zählt Angemeldete als belegt, mit Eintritt nur Bezahlte", "1|0|1|0", strings.Join([]string{
		has(freePage, "1 von 10 Plätzen belegt"), has(freePage, "Plätzen bezahlt"),
		has(paidPage, "0 von 10 Plätzen bezahlt"), has(paidPage, "Plätzen belegt")}, "|"))

	// 2. Platz im Sitzplan
	s.check(t, "Platz wählen: frei ja, mit Eintritt 403", "200|403|1", player.client.postHTMX(t, "/events/"+freeID+"/seat", formValues("seat", "A-01")).code()+"|"+
		player.client.post(t, "/events/"+paidID+"/seat", formValues("seat", "A-01")).code()+"|"+
		has(player.client.post(t, "/events/"+paidID+"/seat", formValues("seat", "A-01")).Body, notEligibleForSeat))
	s.check(t, "… gespeichert nur beim freien Event", "1:Freigast1|", s.seatedPlayers(t, freeID)+"|"+s.seatedPlayers(t, paidID))
	strangerSeat := stranger.client.post(t, "/events/"+freeID+"/seat", formValues("seat", "A-02"))
	s.check(t, "Platz wählen ohne Anmeldung: auch beim freien Event 403", "403|1", strangerSeat.code()+"|"+
		has(strangerSeat.Body, "Du bist für dieses Event nicht angemeldet."))
	orgaSeat := orgaMember.client.post(t, "/events/"+freeID+"/seat", formValues("seat", "A-02"))
	s.check(t, "Platz wählen mit Status Orga: auch beim freien Event 403", "403|1", orgaSeat.code()+"|"+has(orgaSeat.Body, notEligibleForSeat))
	seatsPage := orga.get(t, "/management/events/"+freeID+"/seats").Body
	s.check(t, "Platzvergabe: der echte Status, mit Anspruch sind Angemeldete und Orga", "1|1|0", strings.Join([]string{
		has(seatsPage, `<td class="seat-holders__status">angemeldet</td>`), has(seatsPage, "2 (angemeldet oder Orga)"), has(seatsPage, "bezahlt oder Orga")}, "|"))

	assign := func(eventID string) response {
		return orga.postHTMX(t, "/management/events/"+eventID+"/seats", formValues("user_id", player.id, "seat", "A-03"))
	}
	s.check(t, "Platzvergabe: Die Orga setzt Angemeldete nur beim freien Event um", "3:Freigast1|422|1|", func() string {
		assign(freeID)
		refused := assign(paidID)
		return s.seatedPlayers(t, freeID) + "|" + refused.code() + "|" + has(refused.Body, "Plätze bekommen nur bezahlte Teilnehmer und die Orga") + "|" + s.seatedPlayers(t, paidID)
	}())

	// 3. Turniere
	s.check(t, "Turnier: frei ja, mit Eintritt 409", "200|409|1", player.client.postHTMX(t, registrationOf(freeID, freeCupID), nil).code()+"|"+
		player.client.post(t, registrationOf(paidID, paidCupID), nil).code()+"|"+
		has(player.client.post(t, registrationOf(paidID, paidCupID), nil).Body, notEligibleForTournament))
	s.check(t, "… eingetragen nur beim freien Event", "Freigast1|", s.enteredPlayers(t, freeCupID)+"|"+s.enteredPlayers(t, paidCupID))
	strangerEntry := stranger.client.post(t, registrationOf(freeID, freeCupID), nil)
	s.check(t, "Turnier ohne Anmeldung zum Event: auch beim freien Event 409, die Seite nennt den Grund", "409|1|1|0", strangerEntry.code()+"|"+
		has(strangerEntry.Body, notEligibleForTournament)+"|"+has(tournamentPage(stranger.client, freeID, freeCupID), "Nur für Angemeldete des Events")+"|"+
		has(tournamentPage(stranger.client, freeID, freeCupID), "Nur für Teilnehmer mit Status bezahlt"))
	s.check(t, "… beim Event mit Eintritt weiter der Status", "1", has(tournamentPage(player.client, paidID, paidCupID), "Nur für Teilnehmer mit Status bezahlt"))

	candidates := func(eventID, tournamentID string) string {
		return has(orga.getHTMX(t, "/management/events/"+eventID+"/tournaments/"+tournamentID+"/candidates?q=Freigast1").Body, "Freigast1")
	}
	otherFreeCupID := s.createTournament(t, freeID, s.tournament.duelVersionID, "Freier Cup 2", "2030-08-11T14:00", "8", "2")
	s.check(t, "Orga trägt ein: Die Suche findet Angemeldete nur beim freien Event", "1|0", candidates(freeID, otherFreeCupID)+"|"+candidates(paidID, paidCupID))

	// 4. Kasse: einchecken ohne zu kassieren
	s.check(t, "Kasse: eingecheckt, der Status bleibt „angemeldet“", "200|registered|true", orga.postHTMX(t, checkInURL(freeID)+"/attendees/"+player.id+"/checked-in", nil).code()+"|"+
		s.queryText(t, "SELECT status || '|' || (checked_in_at IS NOT NULL)::text FROM event_attendees WHERE event_id = $1 AND user_id = $2", freeID, player.id))

	// 5. „bezahlt“ steht beim freien Event nicht zur Wahl, außer jemand hat es schon. Im Filter bleibt es
	paidOptions := func(eventID string) int {
		return len(submatches(orga.get(t, "/management/events/"+eventID).Body, `(<option value="paid")`))
	}
	withoutPaid := paidOptions(freeID)
	s.addAttendee(t, freeID, stranger.id, "paid")
	s.check(t, "Teilnehmerliste: „bezahlt“ nur im Filter, dazu bei der Person, die es schon ist", "1|1", strconv.Itoa(withoutPaid)+"|"+
		strconv.Itoa(paidOptions(freeID)-withoutPaid))
	s.check(t, "… beim Event mit Eintritt bei jeder Person", "true", strconv.FormatBool(paidOptions(paidID) >= 3))
}

// ---------- Plätze ----------

// testFreeEventPlaces prüft die Höchstzahl: Bei einem freien Event belegt jede Anmeldung einen Platz. Ist es voll, kommt niemand mehr
// selbst hinein, Orga und Kasse dürfen weiter und sehen eine Warnung.
func (s *suite) testFreeEventPlaces(t *testing.T, party freeParty) {
	const fullMessage = "Ausgebucht – im Moment ist kein Platz frei."
	orga, players := s.orgaClient, party.players
	eventID := s.createParty(t, party, "Freitest Voll", "2", "0", "")
	registrationURL, attendeesURL := "/events/"+eventID+"/attendance", "/management/events/"+eventID+"/attendees"
	takenPlaces := func() string {
		return s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id = $1", eventID)
	}

	// 1. Zwei wollen gleichzeitig den letzten Platz
	players[0].client.postHTMX(t, registrationURL, nil)
	register := func(player freePlayer) lockSide {
		return lockSide{"Anmelden", func(ctx context.Context) string {
			_, err := events.NewStore(s.db).AddAttendee(ctx, numericID(t, eventID), numericID(t, player.id))
			return outcomeOf(err)
		}}
	}
	first, second := s.crossLocks(t, heldEvent(numericID(t, eventID)), register(players[1]), register(players[2]))
	results := []string{first, second}
	slices.Sort(results)
	s.check(t, "Letzter Platz, zwei zugleich: genau einer bekommt ihn", events.ErrEventFull.Error()+"|ok|2", strings.Join(results, "|")+"|"+takenPlaces())

	// 2. Voll: kein Knopf, und wer die Anfrage selbst schickt, liest denselben Satz
	latecomer, seated := players[3], players[0]
	refused := latecomer.client.post(t, registrationURL, nil)
	s.check(t, "Voll: selbst anmelden 409 mit Grund, nichts gespeichert", "409|1|2", refused.code()+"|"+has(refused.Body, fullMessage)+"|"+takenPlaces())
	latecomerPage := latecomer.client.get(t, "/events/"+eventID).Body
	s.check(t, "Voll: die Karte zeigt den Hinweis statt des Knopfs, auch ohne Login", "1|0|1", has(latecomerPage, fullMessage)+"|"+
		has(latecomerPage, "Zum Event anmelden")+"|"+has(s.anonymous.get(t, "/events/"+eventID).Body, fullMessage))
	s.check(t, "Voll: Wer schon angemeldet ist, wird beim zweiten Klick nicht abgewiesen", "200|2",
		seated.client.postHTMX(t, registrationURL, nil).code()+"|"+takenPlaces())
	s.check(t, "… und sieht keinen Hinweis „Ausgebucht – im Moment“", "0", has(seated.client.get(t, "/events/"+eventID).Body, fullMessage))

	// 3. Orga und Kasse dürfen darüber hinaus
	byOrga := orga.postHTMX(t, attendeesURL, formValues("user_id", latecomer.id, "status", "registered"))
	s.check(t, "Voll: Die Orga meldet an, mit Warnung und „überbucht“", "200|3|1|1", byOrga.code()+"|"+takenPlaces()+"|"+
		has(byOrga.header("HX-Trigger"), "(3 / 2 belegt)")+"|"+has(orga.get(t, "/management/events/"+eventID).Body, `<span class="tag">überbucht</span>`))
	desk := checkInURL(eventID)
	s.check(t, "Voll: Die Kasse warnt vor dem Anmelden", "1", has(orga.getHTMX(t, desk+"/attendees/"+players[4].id).Body, "Achtung: Alle Plätze sind belegt (3 / 2)."))
	byDesk := orga.postHTMX(t, desk+"/attendees", formValues("user_id", players[4].id, "status", "registered"))
	s.check(t, "… und meldet an, mit Warnung", "200|4|1", byDesk.code()+"|"+takenPlaces()+"|"+has(byDesk.header("HX-Trigger"), "(4 / 2"))

	s.check(t, "Überbucht: Wer schon angemeldet ist, wird auch jetzt nicht abgewiesen", "200|4",
		seated.client.postHTMX(t, registrationURL, nil).code()+"|"+takenPlaces())

	// 4. Erst wenn wieder ein Platz frei ist, geht es selbst; die Orga belegt keinen
	registered := func() string {
		left := players[2]
		if first == "ok" {
			left = players[1]
		}
		for _, player := range []freePlayer{left, latecomer, players[4]} {
			player.client.deleteHTMX(t, registrationURL)
		}
		orga.postHTMX(t, attendeesURL, formValues("user_id", players[4].id, "status", "orga"))
		return latecomer.client.postHTMX(t, registrationURL, nil).code()
	}()
	s.check(t, "Ein Platz wieder frei, die Orga belegt keinen: Anmelden klappt", "200|3", registered+"|"+takenPlaces())
	again := players[1].client.post(t, registrationURL, nil)
	s.check(t, "… dann ist es wieder voll", "409|1", again.code()+"|"+has(again.Body, fullMessage))

	// 5. Mit Eintritt bleibt es, wie es war: Erst Bezahlen belegt einen Platz
	paidEventID := s.createParty(t, party, "Freitest Voll mit Eintritt", "1", "1", "10")
	s.addAttendee(t, paidEventID, players[0].id, "paid")
	s.check(t, "Volles Event mit Eintritt: Anmelden klappt weiter", "200|registered", players[1].client.postHTMX(t, "/events/"+paidEventID+"/attendance", nil).code()+"|"+
		s.queryText(t, "SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2", paidEventID, players[1].id))
	s.check(t, "… auch während PayPal gerade abbucht, ohne zu warten", "ok", s.registerDuringCapture(t, numericID(t, paidEventID), numericID(t, players[2].id)))
}

// registerDuringCapture meldet jemanden an, während eine Abbuchung das Event hält (loadEventFacts mit Sperre). Müsste die Anmeldung
// darauf warten, käme statt „ok“ der Ablauf der Frist zurück.
func (s *suite) registerDuringCapture(t *testing.T, eventID, userID int64) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), lockWaitTimeout)
	defer cancel()
	capture := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM events WHERE id = $1 FOR NO KEY UPDATE", []any{eventID}})
	defer capture.release()
	registrationCtx, cancelRegistration := context.WithTimeout(ctx, lockWaitTimeout/2)
	defer cancelRegistration()
	_, err := events.NewStore(s.db).AddAttendee(registrationCtx, eventID, userID)
	return outcomeOf(err)
}

// ---------- Umstellen auf „Kostet Eintritt“ ----------

// testEventStartsToCost führt einen Eintritt ein: Wer nur angemeldet ist, verliert Platz und Turniere in der Anmeldephase, alle
// anderen behalten beides.
func (s *suite) testEventStartsToCost(t *testing.T, party freeParty) {
	const name = "Freitest Umstellen"
	captain, paidMember, alone, orgaMember, idle := party.players[0], party.players[1], party.players[2], party.players[3], party.players[4]
	eventID := s.createParty(t, party, name, "10", "0", "")
	for _, attendee := range []struct {
		player freePlayer
		status string
	}{{captain, "registered"}, {paidMember, "paid"}, {alone, "registered"}, {orgaMember, "orga"}, {idle, "registered"}} {
		s.addAttendee(t, eventID, attendee.player.id, attendee.status)
	}
	for number, player := range []freePlayer{captain, paidMember, alone, orgaMember} {
		s.takeSeat(t, party, eventID, player.id, number+1)
	}
	// Im Team ist nur der Kapitän unbezahlt. Im zweiten Turnier spielt je einer jeder Art, das dritte läuft schon
	teamCupID := s.createTournament(t, eventID, s.tournament.doublesVersionID, "Umstell Teams", "2030-08-11T12:00", "8", "2")
	teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id) VALUES ($1, 'Umsteller', $2) RETURNING id", teamCupID, captain.id)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 2), ($1, $2, $3, $5, 2)",
		teamCupID, teamID, eventID, captain.id, paidMember.id)
	soloCupID := s.createTournament(t, eventID, s.tournament.duelVersionID, "Umstell Solo", "2030-08-11T14:00", "8", "1")
	runningCupID := s.createTournament(t, eventID, s.tournament.duelVersionID, "Umstell Läuft", "2030-08-11T16:00", "8", "1")
	for _, player := range []freePlayer{alone, paidMember, orgaMember} {
		s.addSoloTeam(t, soloCupID, eventID, player.id, "1")
	}
	s.addSoloTeam(t, runningCupID, eventID, alone.id, "1")
	s.exec(t, "UPDATE tournaments SET status = 'running' WHERE id = $1", runningCupID)
	state := func() string {
		return s.seatedPlayers(t, eventID) + "|" + s.enteredPlayers(t, teamCupID) + "|" + s.enteredPlayers(t, soloCupID) + "|" + s.enteredPlayers(t, runningCupID)
	}
	const before = "1:Freigast1,2:Freigast2,3:Freigast3,4:Freigast4|Freigast1,Freigast2|Freigast2,Freigast3,Freigast4|Freigast3"

	// 1. Das Formular warnt vorher, und ohne Umstellen verliert niemand etwas
	editForm := s.orgaClient.get(t, "/management/events/"+eventID+"/edit").Body
	s.check(t, "Formular eines freien Events: „Eintritt frei“ gewählt, Betrag leer, Warnung", "1|1|1|0", strings.Join([]string{
		has(editForm, `name="has_entry_fee" value="0" checked`), has(editForm, `placeholder="25,00" value=""`),
		has(editForm, "Das Event ist bisher frei. Wer den Status „angemeldet“ hat, verliert Sitzplatz und Turniere in der Anmeldephase. Ist die Person Kapitän, löst sich ihr Team auf."),
		has(editForm, "Das Event läuft schon")}, "|"))
	s.check(t, "Frei gespeichert: keine Zusätze in der Meldung, alles bleibt", "|"+before, s.savedNote(t, eventID, party.form(name, "10", "0", "99"))+"|"+state())
	s.check(t, "Betrag fehlt: nicht gespeichert, alles bleibt", "nicht gespeichert|"+before, s.savedNote(t, eventID, party.form(name, "10", "1", ""))+"|"+state())

	// 2. Umstellen. Gezählt ist auch das bezahlte Mitglied des aufgelösten Teams
	s.check(t, "Umgestellt: 2 Plätze und 3 Einträge weg, „bezahlt“, Orga und das laufende Turnier bleiben",
		"2 Sitzplätze freigegeben, 3 Turnier-Einträge entfernt (Tokens erstattet).|2:Freigast2,4:Freigast4||Freigast2,Freigast4|Freigast3",
		s.savedNote(t, eventID, party.form(name, "10", "1", "10"))+"|"+state())
	s.check(t, "… das Team ist aufgelöst, Status und Anmeldungen sind wie vorher", "0|3|1|1", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id = $1", teamID)+"|"+
		s.queryText(t, `SELECT count(*) FILTER (WHERE status = 'registered') || '|' || count(*) FILTER (WHERE status = 'paid') || '|' ||
			count(*) FILTER (WHERE status = 'orga') FROM event_attendees WHERE event_id = $1`, eventID))
	unpaidSeat := alone.client.post(t, "/events/"+eventID+"/seat", formValues("seat", "A-01"))
	s.check(t, "… wer noch zahlen muss, wählt keinen Platz mehr", "403|1|2:Freigast2,4:Freigast4",
		unpaidSeat.code()+"|"+has(unpaidSeat.Body, notEligibleForSeat)+"|"+s.seatedPlayers(t, eventID))

	// 3. Danach ändert weder noch einmal Speichern noch ein anderer Betrag etwas
	after := state()
	s.check(t, "Formular eines Events mit Eintritt: keine Warnung", "1|0", has(s.orgaClient.get(t, "/management/events/"+eventID+"/edit").Body, `name="has_entry_fee" value="1" checked`)+"|"+
		has(s.orgaClient.get(t, "/management/events/"+eventID+"/edit").Body, "Das Event ist bisher frei"))
	s.check(t, "Betrag geändert: niemand verliert etwas", "|"+after, s.savedNote(t, eventID, party.form(name, "10", "1", "12,50"))+"|"+state())

	// 4. Zurück auf frei: Plätze kommen nicht von selbst wieder, wählen geht
	s.check(t, "Zurück auf frei: nichts kommt von selbst wieder", "|"+after, s.savedNote(t, eventID, party.form(name, "10", "0", ""))+"|"+state())
	s.check(t, "… aber der Platz lässt sich neu wählen", "200", alone.client.postHTMX(t, "/events/"+eventID+"/seat", formValues("seat", "A-01")).code())

	// 5. Umstellen und die Orga-Teilnahme abschalten in einem Speichern: eine Meldung, eine Zahl
	s.addSoloTeam(t, soloCupID, eventID, alone.id, "1")
	withoutOrga := party.form(name, "10", "1", "10")
	withoutOrga.Del("can_orga_join_tournaments")
	s.check(t, "Eintritt an und Orga-Teilnahme aus zugleich: zusammengezählt", "1 Sitzplatz freigegeben, 2 Turnier-Einträge entfernt (Tokens erstattet).|Freigast2",
		s.savedNote(t, eventID, withoutOrga)+"|"+s.enteredPlayers(t, soloCupID))
}

// testRunningEventStartsToCost stellt ein laufendes und ein vergangenes Event um und prüft, wer davon erfährt: beim laufenden alle, die ihren
// Platz verlieren, mit dem Grund; beim vergangenen bleibt alles stehen.
func (s *suite) testRunningEventStartsToCost(t *testing.T, party freeParty) {
	registered, paid := party.players[0], party.players[1]
	createEvent := func(name, period string) int64 {
		eventID := s.queryText(t, `INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, max_tournament_tokens, location_id, seating_plan_id, seat_reservation_opens_at)
			VALUES ($1, `+period+`, 10, 0, 20, $2, $3, '2020-01-01') RETURNING id`, name, party.locationID, party.planID)
		requireID(t, name, eventID)
		s.exec(t, "INSERT INTO event_attendees (event_id, user_id, status, checked_in_at) VALUES ($1, $2, 'registered', now()), ($1, $3, 'paid', now())",
			eventID, registered.id, paid.id)
		s.takeSeat(t, party, eventID, registered.id, 1)
		s.takeSeat(t, party, eventID, paid.id, 2)
		return numericID(t, eventID)
	}
	var reported []reportedSeat
	service := s.reportingEventService(t, &reported)
	entryFee := 1000
	startToCost := func(eventID int64) string {
		event, input := s.unchangedInput(t, eventID)
		input.EntryFeeCents = &entryFee
		result, err := service.Update(context.Background(), eventID, event.UpdatedAt, input)
		return outcomeOf(err) + "|" + strconv.Itoa(result.ReleasedSeatCount)
	}

	runningID := createEvent("Freitest Läuft", "now() - interval '1 hour', now() + interval '1 day'")
	runningForm := s.orgaClient.get(t, "/management/events/"+strconv.FormatInt(runningID, 10)+"/edit").Body
	s.check(t, "Formular eines laufenden freien Events: Die Warnung nennt auch Eingecheckte", "1", has(runningForm, "Das Event läuft schon: Das trifft auch Leute, die eingecheckt auf ihrem Platz sitzen."))
	s.check(t, "Laufendes Event umgestellt: Platz weg, der Check-in bleibt", "ok|1|2:Freigast2|2", startToCost(runningID)+"|"+s.seatedPlayers(t, strconv.FormatInt(runningID, 10))+"|"+
		s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id = $1 AND checked_in_at IS NOT NULL", runningID))
	s.check(t, "… gemeldet genau dieser Person, mit Grund", "1|true|Das Event kostet jetzt Eintritt. Einen Platz gibt es mit dem Status „bezahlt“.",
		strconv.Itoa(len(reported))+"|"+strconv.FormatBool(len(reported) == 1 && reported[0].userID == numericID(t, registered.id))+"|"+func() string {
			if len(reported) == 0 {
				return ""
			}
			return reported[0].reason
		}())

	reported = nil
	pastID := createEvent("Freitest Vorbei", "'2030-08-10', '2030-08-12'")
	pastText := strconv.FormatInt(pastID, 10)
	pastCupID := s.createTournament(t, pastText, s.tournament.duelVersionID, "Vorbei Cup", "2030-08-11T12:00", "8", "1")
	s.addSoloTeam(t, pastCupID, pastText, registered.id, "1")
	s.exec(t, "UPDATE events SET starts_at = now() - interval '3 days', ends_at = now() - interval '1 day' WHERE id = $1", pastID)
	s.check(t, "Formular eines vergangenen freien Events: keine Warnung", "0", has(s.orgaClient.get(t, "/management/events/"+pastText+"/edit").Body, "Das Event ist bisher frei"))
	s.check(t, "Vergangenes Event umgestellt: alles bleibt, niemand erfährt etwas", "ok|0|1:Freigast1,2:Freigast2|Freigast1|0|1000", startToCost(pastID)+"|"+
		s.seatedPlayers(t, pastText)+"|"+s.enteredPlayers(t, pastCupID)+"|"+strconv.Itoa(len(reported))+"|"+s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id = $1", pastID))
}

// testCleanUpIsCaughtUp lässt das Austragen aus den Turnieren scheitern: Der Eintritt ist dann schon gespeichert und die Meldung über den
// Platz schon unterwegs. Das nächste Speichern holt den Rest nach, obwohl es am Eintritt nichts mehr ändert.
func (s *suite) testCleanUpIsCaughtUp(t *testing.T, party freeParty) {
	player := party.players[0]
	eventText := s.createParty(t, party, "Freitest Nachholen", "10", "0", "")
	eventID := numericID(t, eventText)
	s.addAttendee(t, eventText, player.id, "registered")
	s.takeSeat(t, party, eventText, player.id, 1)
	cupID := s.createTournament(t, eventText, s.tournament.duelVersionID, "Nachhol Cup", "2030-08-11T12:00", "8", "1")
	s.addSoloTeam(t, cupID, eventText, player.id, "1")
	var reported []reportedSeat
	service := s.reportingEventService(t, &reported)
	entryFee := 1000
	save := func() string {
		event, input := s.unchangedInput(t, eventID)
		input.EntryFeeCents = &entryFee
		result, err := service.Update(context.Background(), eventID, event.UpdatedAt, input)
		return boolText(err != nil) + "|" + strconv.Itoa(result.ReleasedSeatCount) + "|" + strconv.Itoa(result.RemovedEntryCount) + "|" +
			strconv.Itoa(len(reported)) + "|" + s.seatedPlayers(t, eventText) + "|" + s.enteredPlayers(t, cupID)
	}
	s.exec(t, "CREATE FUNCTION refuse_entry_removal() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$")
	s.exec(t, "CREATE TRIGGER refuse_entry_removal BEFORE DELETE ON tournament_entries FOR EACH ROW WHEN (OLD.tournament_id = "+cupID+") EXECUTE FUNCTION refuse_entry_removal()")
	failed := save()
	s.exec(t, "DROP TRIGGER refuse_entry_removal ON tournament_entries")
	s.exec(t, "DROP FUNCTION refuse_entry_removal()")
	s.check(t, "Austragen scheitert: Fehler, aber Platz frei, gemeldet und der Eintritt gespeichert", "1|1|0|1||Freigast1|1000", failed+"|"+
		s.queryText(t, "SELECT entry_fee_cents FROM events WHERE id = $1", eventID))
	s.check(t, "Noch einmal gespeichert: Der Eintrag ist weg, keine zweite Meldung", "0|0|1|1||", save())
}

// ---------- Umstellen auf „Eintritt frei“ ----------

// testEventBecomesFree macht ein Event mit Eintritt frei, in dem mehr Leute angemeldet sind als Plätze da sind: Niemand verliert etwas,
// die Meldung nennt die Zahlen.
func (s *suite) testEventBecomesFree(t *testing.T, party freeParty) {
	const name = "Freitest Wird frei"
	players := party.players
	eventID := s.createParty(t, party, name, "2", "1", "10")
	for _, player := range players[:3] {
		s.addAttendee(t, eventID, player.id, "registered")
	}
	s.addAttendee(t, eventID, players[3].id, "paid")
	s.takeSeat(t, party, eventID, players[3].id, 4)
	s.check(t, "Wird frei mit zu vielen Angemeldeten: Die Meldung nennt es", "Achtung: Es sind mehr Leute angemeldet, als Plätze da sind (4 / 2).|4:Freigast4|4",
		s.savedNote(t, eventID, party.form(name, "2", "0", ""))+"|"+s.seatedPlayers(t, eventID)+"|"+s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id = $1", eventID))
	s.check(t, "… nur beim Umstellen, nicht bei jedem Speichern", "", s.savedNote(t, eventID, party.form(name, "2", "0", "")))
	s.check(t, "… Angemeldete wählen jetzt einen Platz", "200|1:Freigast1,4:Freigast4", players[0].client.postHTMX(t, "/events/"+eventID+"/seat", formValues("seat", "A-01")).code()+"|"+
		s.seatedPlayers(t, eventID))
	refused := players[4].client.post(t, "/events/"+eventID+"/attendance", nil)
	s.check(t, "… neu anmelden geht nicht, es ist voll", "409|1", refused.code()+"|"+has(refused.Body, "Ausgebucht – im Moment ist kein Platz frei."))

	// Wie in der Anleitung „Eintritt nachträglich abschaffen“: Das Geld ist bar zurück, der Status geht von Hand auf „angemeldet“
	cupID := s.createTournament(t, eventID, s.tournament.duelVersionID, "Frei gewordener Cup", "2030-08-11T12:00", "8", "1")
	s.addSoloTeam(t, cupID, eventID, players[3].id, "1")
	setBack := s.orgaClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+players[3].id+"/status", formValues("status", "registered"))
	s.check(t, "… „bezahlt“ von Hand auf „angemeldet“: Platz und Turnier bleiben", "200|registered|1:Freigast1,4:Freigast4|Freigast4", setBack.code()+"|"+
		s.queryText(t, "SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2", eventID, players[3].id)+"|"+s.seatedPlayers(t, eventID)+"|"+s.enteredPlayers(t, cupID))

	// Die Höchstzahl sinkt in einem freien Event unter die Zahl der Angemeldeten
	s.check(t, "Höchstzahl gesenkt: dieselbe Warnung, erhöht keine", "|Achtung: Es sind mehr Leute angemeldet, als Plätze da sind (4 / 2).", func() string {
		raised := s.savedNote(t, eventID, party.form(name, "3", "0", "")) // weiter überbucht, aber weniger als vorher
		return raised + "|" + s.savedNote(t, eventID, party.form(name, "2", "0", ""))
	}())
	s.check(t, "Wird frei mit genügend Plätzen: kein Hinweis", "", func() string {
		s.savedNote(t, eventID, party.form(name, "10", "1", "10"))
		return s.savedNote(t, eventID, party.form(name, "10", "0", ""))
	}())
}

// ---------- Dieselbe Regel in Go und SQL ----------

// testAttendanceRulesInSQL vergleicht die Bedingungen für SQL mit attendance.Rules, für jeden Status mit und ohne Eintritt.
func (s *suite) testAttendanceRulesInSQL(t *testing.T) {
	for _, status := range []string{attendance.StatusRegistered, attendance.StatusPaid, attendance.StatusOrga} {
		for _, entryFeeCents := range []int{0, 1, 2500} {
			rules := attendance.Rules{IsFree: attendance.IsFree(entryFeeCents)}
			s.check(t, "Regel in SQL wie in Go: "+status+" bei "+strconv.Itoa(entryFeeCents)+" Cent",
				strconv.FormatBool(rules.TakesPlace(status))+"|"+strconv.FormatBool(rules.CanHoldSeat(status)),
				s.queryText(t, "SELECT ("+attendance.TakesPlaceCondition("status", "fee")+")::text || '|' || ("+attendance.HoldsSeatCondition("status", "fee")+`)::text
					FROM (SELECT $1::text AS status, $2::int AS fee) AS registration`, status, entryFeeCents))
		}
	}
}
