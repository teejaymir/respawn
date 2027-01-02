//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/events"
	"respawn/internal/seats"
	"respawn/internal/tournaments"
)

// testTournamentsInEvent prüft Turniere im Event: Token-Budget und Orga-Erlaubnis
// im Event-Formular, Anlegen und Bearbeiten eines Turniers, Upgrade auf eine neue
// Vorlagen-Version und Löschen. Legt das Event „Turnierparty“ und den Duell Cup an.
func (s *suite) testTournamentsInEvent(t *testing.T) {
	gast, orga := s.gastClient, s.orgaClient
	state := &s.tournament

	// ---------- Vorlagen „Duell“ (1 Spieler) und „Doppel“ (2 Spieler) ----------
	state.duelTemplateID = trailingNumber(orga.post(t, tournamentTemplatesURL,
		curlForm(t, "name=Duell&rules=fair&team_size=1&round_minutes=20&format=single_elimination")).redirectURL())
	doublesTemplateID := trailingNumber(orga.post(t, tournamentTemplatesURL,
		curlForm(t, "name=Doppel&rules=fair&team_size=2&round_minutes=30&format=single_elimination")).redirectURL()) // $TT2
	state.duelVersionID = s.queryText(t, "SELECT id FROM tournament_template_versions WHERE template_id=$1", state.duelTemplateID)
	state.doublesVersionID = s.queryText(t, "SELECT id FROM tournament_template_versions WHERE template_id=$1", doublesTemplateID)
	requireID(t, "V1", state.duelVersionID)
	requireID(t, "V2", state.doublesVersionID)
	duelVersionID, doublesVersionID := state.duelVersionID, state.doublesVersionID

	// ---------- Token-Budget und Orga-Erlaubnis im Event ----------
	s.check(t, "Event-Formular: Tokens vorbelegt", "1",
		has(orga.get(t, "/management/events/new").Body, `name="max_tournament_tokens" type="number" min="0" max="1000" required value="10"`))
	s.check(t, "Event-Formular: Tokens zu viele", "1",
		has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=X&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&max_participants=10&min_age=0&max_tournament_tokens=1001"))).Body, "0 bis 1000 Tokens"))
	s.check(t, "Event-Formular: Tokens fehlen", "1",
		has(orga.postHTMX(t, "/management/events", withEntryFee(curlForm(t, "name=X&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&max_participants=10&min_age=0"))).Body, "0 bis 1000 Tokens"))
	state.eventID = s.createEvent(t, "Turnierparty", "max_participants=50&min_age=0&max_tournament_tokens=7&can_orga_join_tournaments=1")
	requireID(t, "TEV", state.eventID)
	eventID := state.eventID
	s.check(t, "Event: Tokens und Orga gespeichert", "7|true",
		s.queryText(t, "SELECT max_tournament_tokens||'|'||can_orga_join_tournaments FROM events WHERE id=$1", eventID))
	page := orga.get(t, "/management/events/"+eventID).Body
	s.check(t, "Event-Seite: Eckdaten + Karte Turniere", "1|1|1",
		has(page, "7 pro Person")+"|"+has(page, "Orga in Turnieren</dt><dd>erlaubt")+"|"+has(page, `href="/management/events/`+eventID+`/tournaments/new"`))
	s.check(t, "Bearbeiten-Formular: Checkbox an", "1",
		has(orga.get(t, "/management/events/"+eventID+"/edit").Body, `name="can_orga_join_tournaments" type="checkbox" value="1" checked`))

	// ---------- Turnier anlegen ----------
	tournamentsURL := managementTournamentsURL(eventID) // $TB
	s.check(t, "Turnier: Teilnehmer verboten", "403", gast.get(t, tournamentsURL+"/new").code())
	s.check(t, "Turnier: Formular", "200", orga.get(t, tournamentsURL+"/new").code())
	s.check(t, "Turnier: unbekanntes Event 404", "404", orga.get(t, "/management/events/999999/tournaments/new").code())
	result := orga.postHTMX(t, tournamentsURL, tournamentForm(t, duelVersionID, "", "2031-01-01T12:00", "16", "2"))
	s.check(t, "Turnier: Start außerhalb → Feldfehler (HTMX 200)", "1|1",
		has(result.Body, "im Zeitraum des Events liegen")+"|"+result.hasStatus(http.StatusOK))
	page = orga.postHTMX(t, tournamentsURL, curlForm(t, "template_version_id="+duelVersionID+"&starts_at=2030-08-11T12:00&max_teams=1&token_cost=101")).Body
	s.check(t, "Turnier: Grenzen", "1|1", has(page, "zwischen 2 und 256")+"|"+has(page, "zwischen 0 und 100"))
	s.check(t, "Turnier: Fehler ohne HTMX 422", "422",
		orga.post(t, tournamentsURL, curlForm(t, "template_version_id="+duelVersionID+"&starts_at=kaputt&max_teams=16&token_cost=2")).code())
	createRedirect := orga.postHTMX(t, tournamentsURL, tournamentForm(t, duelVersionID, "", "2030-08-11T12:00", "16", "2")).header("HX-Redirect")
	state.duelCupID = s.queryText(t, "SELECT id FROM tournaments WHERE event_id=$1 AND template_version_id=$2", eventID, duelVersionID)
	requireID(t, "T1", state.duelCupID)
	duelCupID := state.duelCupID
	duelCupURL := tournamentsURL + "/" + duelCupID
	s.check(t, "Turnier anlegen → Seite, Name aus Vorlage", "/management/events/"+eventID+"/tournaments/"+duelCupID+"|Duell",
		createRedirect+"|"+s.queryText(t, "SELECT name FROM tournaments WHERE id=$1", duelCupID))
	page = orga.get(t, duelCupURL).Body
	s.check(t, "Turnier: Seite", "1|1", has(page, "So 11.08., 12:00")+"|"+has(page, "2 Tokens pro Person"))
	s.check(t, "Turnier: fremdes Event 404", "404", orga.get(t, managementTournamentsURL(s.eventID)+"/"+duelCupID).code())
	s.check(t, "Karte Turniere: Zeile", "1", has(orga.get(t, "/management/events/"+eventID).Body, "tournaments/"+duelCupID+`">Duell</a>`))
	s.check(t, "Vorlage: Link aufs Turnier", "1",
		has(orga.get(t, tournamentTemplatesURL+"/"+state.duelTemplateID).Body, "/management/events/"+eventID+"/tournaments/"+duelCupID+`"`))

	// ---------- Bearbeiten, Upgrade, Löschen ----------
	editRedirect := orga.postHTMX(t, duelCupURL, tournamentForm(t, duelVersionID, "Duell Cup", "2030-08-11T12:00", "8", "2")).header("HX-Redirect")
	s.check(t, "Turnier bearbeiten", "/management/events/"+eventID+"/tournaments/"+duelCupID+"|Duell Cup|8",
		editRedirect+"|"+s.queryText(t, "SELECT name||'|'||max_teams FROM tournaments WHERE id=$1", duelCupID))
	s.check(t, "Bearbeiten-Formular", "1", has(orga.get(t, duelCupURL+"/edit").Body, `value="Duell Cup"`))
	s.check(t, "Upgrade ohne neue Version 409", "409", orga.postHTMX(t, duelCupURL+"/upgrade", nil).code())
	orga.saveTemplate(t, tournamentTemplatesURL+"/"+state.duelTemplateID,
		curlForm(t, "name=Duell&rules=fairer&team_size=1&round_minutes=25&format=single_elimination"))
	s.check(t, "Seite: Auf Version 2 aktualisieren", "1", has(orga.get(t, duelCupURL).Body, "Auf Version 2 aktualisieren"))
	orga.postHTMX(t, duelCupURL+"/upgrade", nil)
	s.check(t, "Upgrade → Version 2", "2|Duell Cup",
		s.queryText(t, "SELECT v.version||'|'||t.name FROM tournaments t JOIN tournament_template_versions v ON v.id=t.template_version_id WHERE t.id=$1", duelCupID))
	s.check(t, "Vorlage mit Turnier löschen 409", "409", orga.deleteHTMX(t, tournamentTemplatesURL+"/"+state.duelTemplateID).code())
	throwawayID := trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, doublesVersionID, "Wegwerf", "2030-08-11T12:00", "4", "0")).header("HX-Redirect")) // $TX
	deleteRedirect := orga.deleteHTMX(t, tournamentsURL+"/"+throwawayID).header("HX-Redirect")
	s.check(t, "Turnier löschen → Event", "/management/events/"+eventID+"|0",
		deleteRedirect+"|"+s.queryText(t, "SELECT count(*) FROM tournaments WHERE id=$1", throwawayID))
}

// testTournamentEntriesOnStatusChange prüft, dass ein Status-Wechsel im Event
// Einträge in Turnieren der Anmeldephase entfernt (und erstattet), laufende und
// beendete Turniere aber unverändert lässt – auch beim Entfernen aus dem Event
// und beim Abschalten der Orga-Erlaubnis. Legt das Turnier „Paare“ an.
func (s *suite) testTournamentEntriesOnStatusChange(t *testing.T) {
	orga := s.orgaClient
	state := &s.tournament
	eventID, players := state.eventID, state.playerIDs
	gastID, lisaID := s.gastID, s.lisaID
	tournamentsURL := managementTournamentsURL(eventID)
	attendeesURL := "/management/events/" + eventID + "/attendees"

	// ---------- Mitglied aus einem Team entfernen ----------
	state.pairsID = trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.doublesVersionID, "Paare", "2030-08-11T15:00", "8", "2")).header("HX-Redirect"))
	requireID(t, "T2", state.pairsID)
	pairsID := state.pairsID
	gastTeamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, name, captain_user_id) VALUES ($1, 'Gustavs', $2) RETURNING id", pairsID, gastID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 2), ($1, $2, $3, $5, 2)",
		pairsID, gastTeamID, eventID, gastID, players[5])
	page := orga.get(t, tournamentsURL+"/"+pairsID).Body
	s.check(t, "Seite: Team mit Kapitän", "1|1", has(page, "Gustavs")+"|"+has(page, "Kapitän"))
	page = orga.deleteHTMX(t, tournamentsURL+"/"+pairsID+"/entries/"+players[5]).Body
	s.check(t, "Mitglied entfernen → erstattet", "0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairsID, players[5])+"|"+has(page, "offen 1/2"))
	s.check(t, "Mitglied entfernen: nicht eingetragen 404", "404", orga.deleteHTMX(t, tournamentsURL+"/"+pairsID+"/entries/"+players[5]).code())
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 2)",
		pairsID, gastTeamID, eventID, players[5])

	// ---------- Status bezahlt → angemeldet, Entfernen aus dem Event ----------
	result := orga.postHTMX(t, attendeesURL+"/"+gastID+"/status", formValues("status", "registered"))
	s.check(t, "bezahlt → angemeldet: Kapitäns-Team aufgelöst", "0|0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", gastTeamID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", pairsID)+"|"+
			has(result.header("HX-Trigger"), "Aus Turnieren"))
	s.check(t, "… laufendes/beendetes Turnier unverändert", "5", s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", state.duelCupID))
	removedPlayerTeamID := s.addSoloTeam(t, pairsID, eventID, players[4], "2")
	orga.deleteHTMX(t, attendeesURL+"/"+players[4])
	s.check(t, "Entfernen aus dem Event → Team weg", "0", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", removedPlayerTeamID))
	s.check(t, "… Tokens der Anmeldephase erstattet", "0|2",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairsID, players[4])+"|"+
			s.queryText(t, "SELECT sum(tokens_paid) FROM tournament_entries WHERE event_id=$1 AND user_id=$2", eventID, players[4]))
	s.check(t, "… Eintrag im beendeten Turnier bleibt", "1|5",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", state.duelCupID, players[4])+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", state.duelCupID))

	// ---------- Orga in Turnieren ----------
	s.addSoloTeam(t, pairsID, eventID, lisaID, "2")
	orga.postHTMX(t, attendeesURL+"/"+lisaID+"/status", formValues("status", "orga"))
	s.check(t, "Orga-Status bleibt mit Erlaubnis", "1", s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairsID, lisaID))
	orga.saveEvent(t, eventID,
		curlForm(t, "name=Turnierparty&starts_at=2030-08-10T18:00&ends_at=2030-08-12T14:00&max_participants=50&min_age=0&max_tournament_tokens=7"))
	s.check(t, "Orga-Erlaubnis aus → Orga-Einträge weg", "f|0",
		s.queryText(t, "SELECT can_orga_join_tournaments FROM events WHERE id=$1", eventID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", pairsID, lisaID))
	s.check(t, "… Flash nennt es", "1", has(orga.get(t, "/management/events/"+eventID).Body, "1 Turnier-Eintrag entfernt (Tokens erstattet)."))
	s.testTournamentEntriesAfterAbort(t)
}

// ---------- Anfrage nach dem Speichern abgebrochen ----------

// ownEventService baut einen Event-Dienst neben dem der App: So bekommt ein Test den Context der Anfrage in die Hand.
func (s *suite) ownEventService(t *testing.T) *events.Service {
	t.Helper()
	return events.NewService(events.Dependencies{DB: s.db, Accounts: auth.NewStore(s.db), Payments: s.ownPaymentService(t, s.appLogger),
		Tournaments: tournaments.NewService(s.db, s.appLogger), Seats: seats.NewService(s.db, s.appLogger), TimeZone: s.appConfig.Location, Log: s.appLogger})
}

// actorOf liefert ein Konto als handelndes Konto für den direkten Aufruf eines Dienstes, ohne Übernahme.
func (s *suite) actorOf(t *testing.T, userID int64) *auth.CurrentUser {
	t.Helper()
	account, err := auth.NewStore(s.db).GetUser(context.Background(), userID)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}
	return auth.NewCurrentUser(account, nil, "")
}

// lockSoloEntry trägt ein Konto als Einzelspieler in ein Turnier von lockTournament ein.
func (s *suite) lockSoloEntry(t *testing.T, tournamentID, eventID, userID int64) {
	t.Helper()
	s.addSoloTeam(t, strconv.FormatInt(tournamentID, 10), strconv.FormatInt(eventID, 10), strconv.FormatInt(userID, 10), "1")
}

// abortAtTournament startet change und bricht dessen Anfrage ab, sobald es auf das gehaltene Turnier wartet – dann ist die
// Änderung am Event schon gespeichert. Danach wird das Turnier frei. wantOutcome ist, womit change
// endet (outcomeOf). Geliefert wird, wie viele Einträge das Turnier noch hat.
func (s *suite) abortAtTournament(t *testing.T, name string, tournamentID int64, wantOutcome string, change func(requestContext context.Context) error) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	tournamentRow := s.holdRow(t, ctx, heldTournament(tournamentID))
	requestContext, abort := context.WithCancel(ctx)
	defer abort()
	done := startSide(ctx, lockSide{name, func(context.Context) string { return outcomeOf(change(requestContext)) }})
	s.check(t, name+": wartet auf das Turnier", "1", boolText(waitBlockedBy(t, ctx, observer, tournamentRow.pid, done) != 0))
	abort()
	tournamentRow.release()
	s.check(t, name+": Ergebnis nach dem Abbruch", wantOutcome, <-done)
	return s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id = $1", tournamentID)
}

// testTournamentEntriesAfterAbort: Der Browser bricht ab, nachdem der neue Status gespeichert ist, aber bevor die Person aus
// den Turnieren ist. Die Einträge gehen trotzdem, sonst spielte jemand mit, der nicht mehr darf. Die Erstattung prüft
// testPaymentRefundAborted, sie braucht PayPal.
func (s *suite) testTournamentEntriesAfterAbort(t *testing.T) {
	service := s.ownEventService(t)
	player, leaving, helper := s.lockUser(t, "AbbruchSpieler"), s.lockUser(t, "AbbruchGeht"), s.lockUser(t, "AbbruchOrga")
	statusOf := func(eventID, userID int64) string {
		return s.queryText(t, "SELECT COALESCE((SELECT status FROM event_attendees WHERE event_id = $1 AND user_id = $2), 'abgemeldet')", eventID, userID)
	}

	// 1. Die Orga setzt „bezahlt“ zurück
	paidEventID := s.lockEvent(t, "Abbruch Status", "paid", player)
	tournamentID := s.lockTournament(t, paidEventID, "Abbruch Status", 1)
	s.lockSoloEntry(t, tournamentID, paidEventID, player)
	left := s.abortAtTournament(t, "Status ändern", tournamentID, "ok", func(requestContext context.Context) error {
		_, err := service.ChangeAttendeeStatus(requestContext, paidEventID, player, attendance.StatusRegistered)
		return err
	})
	s.check(t, "Status geändert, Anfrage abgebrochen: Eintrag trotzdem weg", "registered|0", statusOf(paidEventID, player)+"|"+left)

	// 2. Jemand meldet sich selbst ab, der als „angemeldet“ noch einen alten Eintrag hat
	withdrawnEventID := s.lockEvent(t, "Abbruch Abmelden", "registered", leaving)
	tournamentID = s.lockTournament(t, withdrawnEventID, "Abbruch Abmelden", 1)
	s.lockSoloEntry(t, tournamentID, withdrawnEventID, leaving)
	leavingActor := s.actorOf(t, leaving)
	left = s.abortAtTournament(t, "Abmelden", tournamentID, "ok", func(requestContext context.Context) error {
		_, err := service.Withdraw(requestContext, leavingActor, withdrawnEventID)
		return err
	})
	s.check(t, "Abgemeldet, Anfrage abgebrochen: Eintrag trotzdem weg", "abgemeldet|0", statusOf(withdrawnEventID, leaving)+"|"+left)

	// 3. Das Event lässt die Orga nicht mehr an Turnieren teilnehmen
	orgaEventID := s.lockEvent(t, "Abbruch Orga", "orga", helper)
	tournamentID = s.lockTournament(t, orgaEventID, "Abbruch Orga", 1)
	s.lockSoloEntry(t, tournamentID, orgaEventID, helper)
	event, err := service.Get(context.Background(), orgaEventID, 0)
	if err != nil {
		t.Fatalf("event laden: %v", err)
	}
	left = s.abortAtTournament(t, "Orga-Erlaubnis abschalten", tournamentID, "ok", func(requestContext context.Context) error {
		_, err := service.Update(requestContext, orgaEventID, event.UpdatedAt, events.Input{Name: event.Name, StartsAt: &event.StartsAt,
			EndsAt: &event.EndsAt, MaxParticipants: &event.MaxParticipants, MinAge: &event.MinAge,
			MaxTournamentTokens: &event.MaxTournamentTokens, EntryFeeCents: &event.EntryFeeCents})
		return err
	})
	s.check(t, "Orga-Erlaubnis aus, Anfrage abgebrochen: Eintrag trotzdem weg", "false|0",
		s.queryText(t, "SELECT can_orga_join_tournaments::text FROM events WHERE id = $1", orgaEventID)+"|"+left)

	s.exec(t, "DELETE FROM events WHERE id = ANY($1)", []int64{paidEventID, withdrawnEventID, orgaEventID})
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{player, leaving, helper})
	s.exec(t, "DELETE FROM tournament_templates WHERE id IN (SELECT template_id FROM tournament_template_versions WHERE name = ANY($1))",
		[]string{"Abbruch Status", "Abbruch Abmelden", "Abbruch Orga"})
}
