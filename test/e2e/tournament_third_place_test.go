//go:build e2e

package e2e

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// submatchPairs liefert je Treffer die ersten beiden Klammergruppen.
func submatchPairs(text, pattern string) [][2]string {
	var pairs [][2]string
	for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1) {
		pairs = append(pairs, [2]string{match[1], match[2]})
	}
	return pairs
}

// placementCount zählt die Ränge in einem Text aus placementsText.
func placementCount(placements string) string {
	if placements == "" {
		return "0"
	}
	return strconv.Itoa(len(strings.Split(placements, ",")))
}

// placementsText liest die Platzierung ("1:Name,2:Name,3:Name") aus dem Kasten
// „tournament-placements“ einer Turnierseite; leer, wenn es keinen Kasten gibt.
func placementsText(page string) string {
	placementPattern := `tournament-placements__item--rank-(\d)">\s*<span class="tournament-placements__rank">\d\.</span>\s*<span class="tournament-placements__team[^"]*">([^<]*)</span>`
	var placements []string
	for _, rankAndLabel := range submatchPairs(page, placementPattern) {
		placements = append(placements, rankAndLabel[0]+":"+rankAndLabel[1])
	}
	return strings.Join(placements, ",")
}

// testThirdPlace prüft das Spiel um Platz 3 und die Platzierung im Event
// „Podestparty“: die Vorlagen-Einstellung „vor dem Finale“ (speichern, Versionen,
// Details, nie bei Double Elimination und Highscore), Single Elimination mit 4
// Teams gleichzeitig und vor dem Finale, 3 Teams ohne Spiel um Platz 3, die
// K.-o.-Runde nach Gruppen und nach dem Schweizer System sowie die Korrektur
// eines Halbfinales nach dem Spiel um Platz 3.
func (s *suite) testThirdPlace(t *testing.T) {
	anonymous, orga := s.anonymous, s.orgaClient

	// ---------- Vorlagen: Einstellung speichern, Version, Details ----------
	templateVersionCount := func(templateID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_template_versions WHERE template_id=$1", templateID)
	}
	isThirdPlaceBeforeFinal := func(name string) string {
		return s.queryText(t, "SELECT is_third_place_before_final FROM tournament_template_versions WHERE name=$1 ORDER BY version DESC LIMIT 1", name)
	}
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiGleich&"+formatTemplateRules+"&format=single_elimination&is_third_place_before_final=0"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiDavor&"+formatTemplateRules+"&format=single_elimination&is_third_place_before_final=1"))
	s.check(t, "Platz 3: Vorlage gleichzeitig / davor gespeichert (SQL)", "f|t",
		isThirdPlaceBeforeFinal("PlatzDreiGleich")+"|"+isThirdPlaceBeforeFinal("PlatzDreiDavor"))
	simultaneousTemplateID := s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='PlatzDreiGleich'")
	requireID(t, "PlatzDreiGleich", simultaneousTemplateID)
	simultaneousTemplateURL := tournamentTemplatesURL + "/" + simultaneousTemplateID
	s.check(t, "Platz 3: Details nennen „gleichzeitig mit dem Finale“", "1",
		has(orga.get(t, simultaneousTemplateURL).Body, "Spiel um Platz 3 gleichzeitig mit dem Finale."))
	orga.saveTemplate(t, simultaneousTemplateURL, curlForm(t, "name=PlatzDreiGleich&"+formatTemplateRules+"&format=single_elimination&is_third_place_before_final=1"))
	s.check(t, "Platz 3: Änderung der Einstellung → Version 2, Details „vor dem Finale“", "2|t|1",
		templateVersionCount(simultaneousTemplateID)+"|"+isThirdPlaceBeforeFinal("PlatzDreiGleich")+"|"+
			has(orga.get(t, simultaneousTemplateURL).Body, "Spiel um Platz 3 vor dem Finale."))
	orga.saveTemplate(t, simultaneousTemplateURL, curlForm(t, "name=PlatzDreiGleich&"+formatTemplateRules+"&format=single_elimination&is_third_place_before_final=0"))
	s.check(t, "Platz 3: zurückgestellt → Version 3, wieder gleichzeitig", "3|f",
		templateVersionCount(simultaneousTemplateID)+"|"+isThirdPlaceBeforeFinal("PlatzDreiGleich"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiDE&"+formatTemplateRules+"&format=double_elimination&is_third_place_before_final=1"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiHS&"+formatTemplateRules+"&format=highscore&score_kind=points&submission_minutes=60&is_third_place_before_final=1"))
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiSchweiz&"+formatTemplateRules+"&format=swiss&swiss_round_count=0&playoff_team_count=0&is_third_place_before_final=1"))
	s.check(t, "Platz 3: bei Double Elimination, Highscore und Schweizer System ohne K.-o. nie gespeichert", "f|f|f",
		isThirdPlaceBeforeFinal("PlatzDreiDE")+"|"+isThirdPlaceBeforeFinal("PlatzDreiHS")+"|"+isThirdPlaceBeforeFinal("PlatzDreiSchweiz"))

	// ---------- Spieler, Event, Hilfen ----------
	players, eventID := s.registerPaidPlayers(t, "Podest", "podest", 8, "Podestparty")
	tournamentsURL := managementTournamentsURL(eventID)
	versionOf := func(name string) string {
		return s.queryText(t, "SELECT id FROM tournament_template_versions WHERE name=$1 ORDER BY version DESC LIMIT 1", name)
	}
	// teamNickname liefert den Nickname des Kapitäns eines Einzelteams (so heißt das Team in der Anzeige)
	teamNickname := func(teamID string) string {
		return s.queryText(t, "SELECT u.nickname FROM tournament_teams t JOIN users u ON u.id=t.captain_user_id WHERE t.id=$1", teamID)
	}
	// startCup legt ein Turnier mit den ersten teamCount Spielern an und startet es; liefert Admin-URL, öffentliche URL und ID
	startCup := func(name, versionName string, teamCount int) (cupURL, publicCupURL, cupID string) {
		cupID = s.createTournament(t, eventID, versionOf(versionName), name, "2030-08-11T12:00", "8", "0")
		for i := 0; i < teamCount; i++ {
			s.addSoloTeam(t, cupID, eventID, players[i], "0")
		}
		cupURL = tournamentsURL + "/" + cupID
		orga.postHTMX(t, cupURL+"/start", nil)
		return cupURL, publicTournamentsURL(eventID) + "/" + cupID, cupID
	}
	// matchID liefert die ID eines Spiels des Turniers nach Bedingung
	matchID := func(cupID, condition string) string {
		return s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND "+condition, cupID)
	}
	// matchColumns liest Spalten eines Spiels
	matchColumns := func(columns, id string) string {
		return s.queryText(t, "SELECT "+columns+" FROM tournament_matches WHERE id=$1", id)
	}
	// playMatch trägt ein Ergebnis ein: Team 1 gewinnt 1:0
	playMatch := func(cupURL, id string) {
		orga.postMatchForm(t, cupURL+"/matches/"+id+"/score", curlForm(t, "score1=1&score2=0"))
	}
	// playOpenMatches spielt alle offenen Spiele der Bereiche mit zwei bekannten Teams (Team 1 gewinnt 1:0)
	playOpenMatches := func(cupURL, cupID, stages string) {
		for attempt := 1; attempt <= 20; attempt++ {
			nextMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage IN ("+stages+") AND status='pending' AND team1_id IS NOT NULL AND team2_id IS NOT NULL ORDER BY time_slot, id LIMIT 1", cupID)
			if nextMatchID == "" {
				return
			}
			playMatch(cupURL, nextMatchID)
		}
	}
	timeSlotCount := func(cupID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_time_slots WHERE tournament_id=$1", cupID)
	}

	// ---------- Single Elimination, 4 Teams, gleichzeitig ----------
	cupURL, publicCupURL, cupID := startCup("Podest Gleich", "PlatzDreiGleich", 4)
	semiFinalIDs := []string{matchID(cupID, "stage='bracket' AND round=1 AND position=0"), matchID(cupID, "stage='bracket' AND round=1 AND position=1")}
	finalID := matchID(cupID, "stage='bracket' AND round=2")
	thirdPlaceID := matchID(cupID, "stage='third_place' AND round=1 AND position=0")
	requireID(t, "Platz 3 Spiel", thirdPlaceID)
	s.check(t, "Platz 3 (4 Teams, gleichzeitig): 4 Spiele, 2 Zeitfenster, Spiel im Zeitfenster des Finales", "4|2|2|2",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", cupID)+"|"+timeSlotCount(cupID)+"|"+
			matchColumns("time_slot", thirdPlaceID)+"|"+matchColumns("time_slot", finalID))
	s.check(t, "Platz 3: Halbfinal-Verlierer verweisen auf Platz 1 und 2 des Spiels (SQL)", "1|2",
		matchColumns("loser_next_slot", semiFinalIDs[0])+"|"+matchColumns("loser_next_slot", semiFinalIDs[1]))
	s.check(t, "Platz 3: beide Verweise zeigen auf das Spiel", "1|1",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND loser_next_match_id=$2", semiFinalIDs[0], thirdPlaceID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND loser_next_match_id=$2", semiFinalIDs[1], thirdPlaceID))
	s.check(t, "Platz 3: Zeitplan-Auswahl nennt „Finale · Spiel um Platz 3“", "1", has(orga.get(t, cupURL).Body, `Finale · Spiel um Platz 3 – `))
	s.check(t, "Platz 3: noch keine Platzierung", "", placementsText(anonymous.get(t, publicCupURL).Body))
	playMatch(cupURL, semiFinalIDs[0])
	playMatch(cupURL, semiFinalIDs[1])
	firstLoserID := matchColumns("team2_id", semiFinalIDs[0])
	secondLoserID := matchColumns("team2_id", semiFinalIDs[1])
	s.check(t, "Platz 3: nach den Halbfinals stehen die Verlierer im Spiel", "1|1",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND team1_id=$2", thirdPlaceID, firstLoserID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE id=$1 AND team2_id=$2", thirdPlaceID, secondLoserID))
	champion, runnerUp := matchColumns("team1_id", finalID), matchColumns("team2_id", finalID)
	playMatch(cupURL, finalID)
	s.check(t, "Platz 3: nach dem Finale allein läuft das Turnier noch, keine Platzierung", "running|",
		s.tournamentStatus(t, cupID)+"|"+placementsText(anonymous.get(t, publicCupURL).Body))
	playMatch(cupURL, thirdPlaceID)
	expectedPlacements := "1:" + teamNickname(champion) + ",2:" + teamNickname(runnerUp) + ",3:" + teamNickname(firstLoserID)
	s.check(t, "Platz 3: nach dem Spiel um Platz 3 beendet, öffentliche Platzierung Rang 1–3", "finished|"+expectedPlacements,
		s.tournamentStatus(t, cupID)+"|"+placementsText(anonymous.get(t, publicCupURL).Body))
	s.check(t, "Platz 3: Platzierung auch im Admin", expectedPlacements, placementsText(orga.get(t, cupURL).Body))

	// ---------- Korrektur eines Halbfinales nach dem Spiel um Platz 3 ----------
	semiScoreURL := cupURL + "/matches/" + semiFinalIDs[0] + "/score"
	result := orga.postMatchForm(t, semiScoreURL, curlForm(t, "score1=0&score2=1&reason=Vertauscht"))
	s.check(t, "Platz 3: Halbfinale korrigieren → Rückfrage „Folgespiele zurücksetzen?“ nennt das Spiel, nichts geändert", "1|1|confirmed|finished",
		has(result.Body, "Folgespiele zurücksetzen?")+"|"+has(result.Body, "<li>Spiel um Platz 3</li>")+"|"+
			matchColumns("status", thirdPlaceID)+"|"+s.tournamentStatus(t, cupID))
	orga.postFollowUpPrompt(t, result)
	s.check(t, "Platz 3: … bestätigt → Spiel um Platz 3 wieder offen, Turnier läuft, keine Platzierung", "pending|running|",
		matchColumns("status", thirdPlaceID)+"|"+s.tournamentStatus(t, cupID)+"|"+placementsText(anonymous.get(t, publicCupURL).Body))

	// ---------- Single Elimination, 4 Teams, vor dem Finale ----------
	cupURL, _, cupID = startCup("Podest Davor", "PlatzDreiDavor", 4)
	finalID = matchID(cupID, "stage='bracket' AND round=2")
	thirdPlaceID = matchID(cupID, "stage='third_place'")
	s.check(t, "Platz 3 (vor dem Finale): 3 Zeitfenster, Spiel in Fenster 2, Finale in Fenster 3", "3|2|3",
		timeSlotCount(cupID)+"|"+matchColumns("time_slot", thirdPlaceID)+"|"+matchColumns("time_slot", finalID))
	page := orga.get(t, cupURL).Body
	s.check(t, "Platz 3 (vor dem Finale): Zeitplan-Auswahl nennt „Spiel um Platz 3“ und „Finale“", "1|1|0",
		has(page, `<option value="2">Spiel um Platz 3 – `)+"|"+has(page, `<option value="3">Finale – `)+"|"+has(page, "Finale · Spiel um Platz 3"))
	s.check(t, "Platz 3 (vor dem Finale): Zubringer des Finales liegen früher", "0",
		s.queryText(t, "SELECT count(*) FROM tournament_matches m JOIN tournament_matches n ON n.id IN (m.winner_next_match_id, m.loser_next_match_id) WHERE m.tournament_id=$1 AND n.time_slot <= m.time_slot", cupID))
	playOpenMatches(cupURL, cupID, "'bracket','third_place'")
	s.check(t, "Platz 3 (vor dem Finale): durchgespielt → beendet, Platzierung mit 3 Rängen", "finished|3",
		s.tournamentStatus(t, cupID)+"|"+placementCount(placementsText(orga.get(t, cupURL).Body)))

	// ---------- 3 Teams: kein Spiel um Platz 3 ----------
	cupURL, publicCupURL, cupID = startCup("Podest Drei", "PlatzDreiGleich", 3)
	s.check(t, "Platz 3 (3 Teams): kein Spiel um Platz 3, 3 Spiele (Freilos, Halbfinale, Finale)", "0|3",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", cupID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1", cupID))
	realSemiFinalID := matchID(cupID, "stage='bracket' AND round=1 AND status='pending'")
	requireID(t, "Halbfinale 3 Teams", realSemiFinalID)
	semiLoserID := matchColumns("team2_id", realSemiFinalID)
	playMatch(cupURL, realSemiFinalID)
	finalID = matchID(cupID, "stage='bracket' AND round=2")
	champion, runnerUp = matchColumns("team1_id", finalID), matchColumns("team2_id", finalID)
	playMatch(cupURL, finalID)
	s.check(t, "Platz 3 (3 Teams): nach dem Finale beendet, Platz 3 = Verlierer des Halbfinales", "finished|1:"+teamNickname(champion)+",2:"+teamNickname(runnerUp)+",3:"+teamNickname(semiLoserID),
		s.tournamentStatus(t, cupID)+"|"+placementsText(anonymous.get(t, publicCupURL).Body))

	// ---------- Gruppen mit K.-o.-Runde, vor dem Finale ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiGruppen&"+formatTemplateRules+"&format=groups&group_size=3&advancing_per_group=2&is_third_place_before_final=1"))
	s.check(t, "Platz 3: Gruppen-Vorlage speichert „vor dem Finale“, Details nennen es", "t|1",
		isThirdPlaceBeforeFinal("PlatzDreiGruppen")+"|"+
			has(orga.get(t, tournamentTemplatesURL+"/"+s.queryText(t, "SELECT template_id FROM tournament_template_versions WHERE name='PlatzDreiGruppen'")).Body, "Spiel um Platz 3 vor dem Finale."))
	cupURL, publicCupURL, cupID = startCup("Podest Gruppen", "PlatzDreiGruppen", 6)
	playOpenMatches(cupURL, cupID, "'group'")
	s.check(t, "Platz 3 (Gruppen): Vorrunde hat 3 Zeitfenster", "3", timeSlotCount(cupID))
	orga.postHTMX(t, cupURL+"/playoff", nil)
	s.check(t, "Platz 3 (Gruppen, vor dem Finale): K.-o.-Runde mit Spiel um Platz 3, 3 weitere Zeitfenster (SQL)", "1|6|5|6",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", cupID)+"|"+timeSlotCount(cupID)+"|"+
			s.queryText(t, "SELECT time_slot FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", cupID)+"|"+
			s.queryText(t, "SELECT max(time_slot) FROM tournament_matches WHERE tournament_id=$1 AND stage='playoff'", cupID))
	playOpenMatches(cupURL, cupID, "'playoff','third_place'")
	s.check(t, "Platz 3 (Gruppen): K.-o.-Runde durchgespielt → beendet, Platzierung mit 3 Rängen", "finished|3",
		s.tournamentStatus(t, cupID)+"|"+placementCount(placementsText(anonymous.get(t, publicCupURL).Body)))

	// ---------- Schweizer System mit K.-o.-Runde, vor dem Finale ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PlatzDreiSchweizKO&"+formatTemplateRules+"&format=swiss&swiss_round_count=2&playoff_team_count=4&is_third_place_before_final=1"))
	s.check(t, "Platz 3: Schweizer Vorlage mit K.-o. speichert „vor dem Finale“", "t", isThirdPlaceBeforeFinal("PlatzDreiSchweizKO"))
	cupURL, publicCupURL, cupID = startCup("Podest Schweiz", "PlatzDreiSchweizKO", 4)
	playOpenMatches(cupURL, cupID, "'swiss'")
	orga.postHTMX(t, cupURL+"/swiss-rounds", nil)
	playOpenMatches(cupURL, cupID, "'swiss'")
	orga.postHTMX(t, cupURL+"/playoff", nil)
	s.check(t, "Platz 3 (Schweiz, vor dem Finale): Spiel um Platz 3, 2 + 3 Zeitfenster (SQL)", "1|5|4",
		s.queryText(t, "SELECT count(*) FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", cupID)+"|"+timeSlotCount(cupID)+"|"+
			s.queryText(t, "SELECT time_slot FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", cupID))
	playOpenMatches(cupURL, cupID, "'playoff','third_place'")
	s.check(t, "Platz 3 (Schweiz): K.-o.-Runde durchgespielt → beendet, Platzierung mit 3 Rängen", "finished|3",
		s.tournamentStatus(t, cupID)+"|"+placementCount(placementsText(anonymous.get(t, publicCupURL).Body)))
}
