//go:build e2e

package e2e

import (
	"testing"
)

// Meldungen, mit denen Einreichen und Eintragen abgelehnt werden. Der Status 409 ist überall gleich, erst der Text sagt, welche Regel griff.
const (
	notHighscoreMessage          = "Dieses Turnier hat keine Bestenliste"
	submissionsClosedMessage     = "Einreichen geht nur, solange das Turnier läuft"
	submitNotEnteredMessage      = "Werte reicht nur ein, wer im Turnier eingetragen ist."
	submitCaptainOnlyMessage     = "Werte für das Team reicht der Kapitän ein."
	teamDisqualifiedMessage      = "Ein disqualifiziertes Team kann kein Spiel gewinnen"
	pointsFormatMessage          = "Bitte die Punkte als ganze Zahl angeben"
	teamRequiredMessage          = "Bitte ein Team wählen."
	tournamentNotStartedMessage  = "Das Turnier läuft noch nicht"
	tournamentTeamMissingMessage = "Dieses Team gibt es nicht (mehr)."
)

// highscoreRefusalPeople sind die Konten für testHighscoreRefusals, alle im Event angemeldet.
type highscoreRefusalPeople struct {
	captain, member, guest      *client // guest nimmt am Turnier nicht teil
	captainUserID, memberUserID string
	otherTournamentTeamID       string // Team eines anderen Turniers
	otherFormatPath             string // "/events/…/tournaments/…" eines Turniers ohne Bestenliste
}

// testHighscoreRefusals prüft, welche Regel zuerst greift, wenn beim Einreichen (Teilnehmer) oder Eintragen (Orga) mehreres
// zugleich nicht stimmt: Die Antwort nennt den ersten Grund, ein Feldfehler kommt erst, wenn die Aktion an sich erlaubt ist.
func (s *suite) testHighscoreRefusals(t *testing.T, eventID string, people highscoreRefusalPeople) {
	orga := s.orgaClient
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=Punkteduo&rules=fair&team_size=2&round_minutes=30&format=highscore&score_kind=points&submission_minutes=90"))
	cupID := s.createTournament(t, eventID, s.templateVersionID(t, "Punkteduo"), "Punkteduo Bestenliste", "2030-08-11T17:00", "8", "0")
	teamID := s.addSoloTeam(t, cupID, eventID, people.captainUserID, "0")
	s.exec(t, "UPDATE tournament_teams SET name='Duo' WHERE id=$1", teamID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, 0)", cupID, teamID, eventID, people.memberUserID)
	submitURL, enterURL := publicTournamentsURL(eventID)+"/"+cupID+"/highscores", managementTournamentsURL(eventID)+"/"+cupID+"/highscores"
	invalid, valid := formValues("score", "quatsch"), formValues("score", "100")
	// setCup stellt Status und Ende der Einreichzeit ein, setDisqualified die Disqualifikation des Teams
	setCup := func(status, submissionsEnd string) {
		s.exec(t, "UPDATE tournaments SET status=$2, submissions_end_at=now()+$3::interval WHERE id=$1", cupID, status, submissionsEnd)
	}
	setDisqualified := func(isDisqualified bool) {
		s.exec(t, "UPDATE tournament_teams SET is_disqualified=$2 WHERE id=$1", teamID, isDisqualified)
	}

	// ---------- Kein Highscore → abgebrochen → geschlossen, auch für Fremde und mit ungültigem Wert ----------
	otherFormatID := trailingNumber(people.otherFormatPath)
	previousStatus := s.tournamentStatus(t, otherFormatID)
	s.exec(t, "UPDATE tournaments SET status='cancelled' WHERE id=$1", otherFormatID)
	s.check(t, "Highscore: abgebrochenes Turnier ohne Bestenliste nennt den Modus (einreichen, eintragen)", "409 1|409 1", refusals(notHighscoreMessage,
		people.guest.postHTMX(t, people.otherFormatPath+"/highscores", invalid), orga.postHTMX(t, "/management"+people.otherFormatPath+"/highscores", invalid)))
	s.exec(t, "UPDATE tournaments SET status=$2 WHERE id=$1", otherFormatID, previousStatus)
	setCup("cancelled", "1 hour")
	s.check(t, "Highscore: abgebrochen vor allem Weiteren (fremd, Mitglied, Captain, gültiger Wert, ohne HTMX)", "409 1|409 1|409 1|409 1|409 1", refusals(tournamentCancelledMessage,
		people.guest.postHTMX(t, submitURL, invalid), people.member.postHTMX(t, submitURL, invalid), people.captain.postHTMX(t, submitURL, invalid),
		people.captain.postHTMX(t, submitURL, valid), people.captain.post(t, submitURL, invalid)))
	setCup("running", "-1 minute")
	s.check(t, "Highscore: Einreichzeit vorbei vor „nicht im Turnier“, „kein Captain“ und Feldfehler", "409 1|409 1|409 1", refusals(submissionsClosedMessage,
		people.guest.postHTMX(t, submitURL, invalid), people.member.postHTMX(t, submitURL, invalid), people.captain.postHTMX(t, submitURL, invalid)))

	// ---------- Nicht im Turnier → kein Captain → disqualifiziert → Feldfehler → drei offene ----------
	setCup("running", "1 hour")
	setDisqualified(true)
	s.check(t, "Highscore: nicht im Turnier mit ungültigem und gültigem Wert", "409 1|409 1", refusals(submitNotEnteredMessage,
		people.guest.postHTMX(t, submitURL, invalid), people.guest.post(t, submitURL, valid)))
	s.check(t, "Highscore: Mitglied eines disqualifizierten Teams → nur der Captain", "409 1|409 1", refusals(submitCaptainOnlyMessage,
		people.member.postHTMX(t, submitURL, invalid), people.member.post(t, submitURL, valid)))
	s.check(t, "Highscore: Captain eines disqualifizierten Teams, vor dem Feldfehler", "409 1|409 1", refusals(teamDisqualifiedMessage,
		people.captain.postHTMX(t, submitURL, invalid), people.captain.post(t, submitURL, valid)))
	setDisqualified(false)
	s.exec(t, "INSERT INTO tournament_highscore_entries (tournament_id, team_id, value) SELECT $1, $2, generate_series(1, 3)", cupID, teamID)
	s.check(t, "Highscore: Feldfehler vor der Grenze offener Einträge (HTMX 200, sonst 422)", "200 1|422 1", refusals(pointsFormatMessage,
		people.captain.postHTMX(t, submitURL, invalid), people.captain.post(t, submitURL, invalid)))
	s.check(t, "Highscore: gültiger Wert bei drei offenen (HTMX 200, sonst 429)", "200 1|429 1", refusals("schon 3 Einträge, die noch nicht bestätigt",
		people.captain.postHTMX(t, submitURL, valid), people.captain.post(t, submitURL, valid)))

	// ---------- Orga trägt ein: Turnier und Status → Feldfehler → Team 404 → disqualifiziert ----------
	setDisqualified(true)
	ofTeam := func(teamID, score string) response {
		return orga.postHTMX(t, enterURL, formValues("team_id", teamID, "score", score))
	}
	setCup("registration", "1 hour")
	s.check(t, "Highscore eintragen: nicht gestartet vor Team und Wert", "409 1|409 1|409 1", refusals(tournamentNotStartedMessage,
		ofTeam("", "quatsch"), ofTeam(people.otherTournamentTeamID, "100"), ofTeam(teamID, "100")))
	setCup("cancelled", "1 hour")
	s.check(t, "Highscore eintragen: abgebrochen vor Team und Wert", "409 1|409 1|409 1", refusals(tournamentCancelledMessage,
		ofTeam("", "quatsch"), ofTeam(people.otherTournamentTeamID, "100"), ofTeam(teamID, "quatsch")))
	setCup("running", "1 hour")
	both := ofTeam("", "quatsch")
	s.check(t, "Highscore eintragen: fehlendes Team und falscher Wert zusammen am Formular", "200 1|200 1", refusals(teamRequiredMessage, both)+"|"+refusals(pointsFormatMessage, both))
	s.check(t, "Highscore eintragen: Feldfehler vor fremdem und disqualifiziertem Team", "200 1|200 1", refusals(pointsFormatMessage,
		ofTeam(people.otherTournamentTeamID, "quatsch"), ofTeam(teamID, "quatsch")))
	s.check(t, "Highscore eintragen: fremdes Team 404, disqualifiziertes 409", "404 1|409 1",
		refusals(tournamentTeamMissingMessage, ofTeam(people.otherTournamentTeamID, "100"))+"|"+refusals(teamDisqualifiedMessage, ofTeam(teamID, "100")))

	// ---------- Ablehnen mit zu langer Begründung: Turnier und Einreichung zuerst, denn ohne sie gibt es kein Formular für den Feldfehler ----------
	entryID := s.queryText(t, "SELECT min(id) FROM tournament_highscore_entries WHERE tournament_id=$1", cupID)
	rejectWith := func(adminPath, reason string) response {
		return orga.postHTMX(t, adminPath+"/highscores/"+entryID+"/rejection", formValues("reason", reason))
	}
	cupAdminURL := managementTournamentsURL(eventID) + "/" + cupID
	s.check(t, "Highscore ablehnen: Einreichung eines anderen Turniers 404, auch mit zu langer Begründung", "404 1|404 1", refusals("Diese Einreichung gibt es nicht",
		rejectWith("/management"+people.otherFormatPath, "x"), rejectWith("/management"+people.otherFormatPath, tooLongText)))
	setCup("registration", "1 hour")
	s.check(t, "Highscore ablehnen: nicht gestartet vor zu langer Begründung", "409 1|409 1", refusals(tournamentNotStartedMessage,
		rejectWith(cupAdminURL, "x"), rejectWith(cupAdminURL, tooLongText)))
	setCup("running", "1 hour")
	s.exec(t, "UPDATE tournament_highscore_entries SET status='rejected' WHERE id=$1", entryID)
	s.check(t, "Highscore ablehnen: schon abgelehnt vor zu langer Begründung", "409 1", refusals("schon abgelehnt", rejectWith(cupAdminURL, tooLongText)))
	s.check(t, "Highscore: nichts davon gespeichert", "3", s.queryText(t, "SELECT count(*) FROM tournament_highscore_entries WHERE tournament_id=$1", cupID))
}
