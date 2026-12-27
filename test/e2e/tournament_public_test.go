//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// teamPasswordPattern beschreibt ein Team-Passwort: 8 Zeichen aus dem Vorrat
// ohne leicht verwechselbare Zeichen (I, O, l, 0, 1).
const teamPasswordPattern = `^[A-HJ-NP-Za-km-z2-9]{8}$`

// testPublicTournaments prüft die öffentlichen Turnierseiten: Anmelden und
// Abmelden mit Tokens, Gründe gegen eine Anmeldung, Teams mit Passwort (gründen,
// beitreten, verlassen, Kapitänsrechte), den Start und das Melden von Ergebnissen
// durch die Teams sowie gelöschte Konten. Legt die Turniere „Solo“ und „Teuer“ an.
//
// Stand vorher: Turnierparty mit 7 Tokens pro Person, Orga-Erlaubnis aus; Spieler1–4
// und 6 bezahlt (je 2 Tokens im beendeten Duell Cup ausgegeben), Spieler5 entfernt
// (Eintrag im Duell Cup bleibt), Gast nur angemeldet, Lisa Orga.
func (s *suite) testPublicTournaments(t *testing.T) {
	anonymous, gast, orga := s.anonymous, s.gastClient, s.orgaClient
	state := &s.tournament
	eventID, players := state.eventID, state.playerIDs
	tournamentsURL := managementTournamentsURL(eventID)
	publicURL := publicTournamentsURL(eventID) // $PT

	// ---------- Sitzungen der Spieler, Turniere „Solo“ und „Teuer“ ----------
	for i := 1; i <= 6; i++ {
		state.playerClients[players[i-1]] = s.loginPlayer(t, fmt.Sprintf("spieler%d@example.org", i))
	}
	firstPlayer, secondPlayer, thirdPlayer, fourthPlayer, sixthPlayer :=
		s.playerClient(players[0]), s.playerClient(players[1]), s.playerClient(players[2]), s.playerClient(players[3]), s.playerClient(players[5])
	state.soloID = trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.duelVersionID, "Solo", "2030-08-11T18:00", "3", "2")).header("HX-Redirect"))
	state.expensiveID = trailingNumber(orga.postHTMX(t, tournamentsURL,
		tournamentForm(t, state.duelVersionID, "Teuer", "2030-08-11T19:00", "8", "4")).header("HX-Redirect"))
	requireID(t, "T3", state.soloID)
	requireID(t, "T4", state.expensiveID)
	soloID := state.soloID
	soloURL := publicURL + "/" + soloID
	expensiveURL := publicURL + "/" + state.expensiveID
	// tokensPaidInEvent summiert die Tokens, die ein Konto im Event ausgegeben hat
	tokensPaidInEvent := func(userID string) string {
		return s.queryText(t, "SELECT sum(tokens_paid) FROM tournament_entries WHERE event_id=$1 AND user_id=$2", eventID, userID)
	}
	// countEntries zählt die Einträge eines Kontos in einem Turnier
	countEntries := func(tournamentID, userID string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", tournamentID, userID)
	}

	// ---------- Turnierseite und Event-Seite ----------
	page := anonymous.get(t, soloURL).Body
	s.check(t, "Turnierseite anonym: Eckdaten, Regeln, Login", "1|1|1|1",
		has(page, "So 11.08., 18:00")+"|"+has(page, "<p>fair</p>")+"|"+has(page, "Single Elimination")+"|"+has(page, "/login?return_to=/events/"+eventID+"/tournaments/"+soloID))
	s.check(t, "Turnierseite: unbekannt 404", "404", anonymous.get(t, publicURL+"/999999").code())
	s.check(t, "Turnierseite: fremdes Event 404", "404", anonymous.get(t, publicTournamentsURL(s.eventID)+"/"+soloID).code())
	s.check(t, "Anmelden anonym → Login", "303", anonymous.post(t, soloURL+"/registration", nil).code())
	s.check(t, "Anmelden anonym HTMX → HX-Redirect", "/login?return_to=%2F", anonymous.postHTMX(t, soloURL+"/registration", nil).header("HX-Redirect"))
	page = anonymous.get(t, "/events/"+eventID).Body
	s.check(t, "Event-Seite: Karte Turniere anonym, ohne Tokens", "1|1|0",
		has(page, `href="/events/`+eventID+`/tournaments/`+soloID+`">Solo</a>`)+"|"+has(page, "1 Spieler · 0 / 3 Teams · 2 Tokens")+"|"+has(page, "Deine Tokens"))
	s.check(t, "Event-Seite: Tokens für Bezahlte", "1", has(firstPlayer.get(t, "/events/"+eventID).Body, "Deine Tokens: <strong>5 von 7</strong> frei"))
	s.check(t, "Event-Seite: keine Tokens für Angemeldete", "0", has(gast.get(t, "/events/"+eventID).Body, "Deine Tokens"))

	// ---------- Anmelden und Abmelden (Teamgröße 1) ----------
	s.check(t, "Seite: Grund nicht bezahlt", "1", has(gast.get(t, soloURL).Body, "Nur für Teilnehmer mit Status bezahlt"))
	s.check(t, "Angemeldet (nicht bezahlt) → 409", "409", gast.postHTMX(t, soloURL+"/registration", nil).code())
	s.check(t, "Seite: Anmelden-Button", "1", has(firstPlayer.get(t, soloURL).Body, "Anmelden (2 Tokens)"))
	result := firstPlayer.postHTMX(t, soloURL+"/registration", nil)
	s.check(t, "Bezahlt anmelden → Bereich + Toast", "1|1|1",
		has(result.Body, `id="tournament-participation"`)+"|"+has(result.Body, "Du bist angemeldet.")+"|"+has(result.header("HX-Trigger"), "angemeldet"))
	s.check(t, "… Tokens abgezogen (SQL)", "2|4",
		s.queryText(t, "SELECT tokens_paid FROM tournament_entries WHERE tournament_id=$1 AND user_id=$2", soloID, players[0])+"|"+tokensPaidInEvent(players[0]))
	s.check(t, "doppelt anmelden → 409", "409", firstPlayer.postHTMX(t, soloURL+"/registration", nil).code())
	s.check(t, "Seite: Grund zu wenig Tokens", "1", has(firstPlayer.get(t, expensiveURL).Body, "Nicht genug Tokens"))
	s.check(t, "Tokens reichen nicht → 409", "409", firstPlayer.postHTMX(t, expensiveURL+"/registration", nil).code())
	firstPlayer.deleteHTMX(t, soloURL+"/registration")
	s.check(t, "Abmelden vor Start → erstattet", "0|2",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", soloID)+"|"+tokensPaidInEvent(players[0]))
	s.check(t, "Abmelden: nicht angemeldet 404", "404", firstPlayer.deleteHTMX(t, soloURL+"/registration").code())
	s.check(t, "Anmelden ohne HTMX → Redirect zur Seite", "303 "+soloURL, firstPlayer.post(t, soloURL+"/registration", nil).codeAndRedirect())
	s.check(t, "Seite: Grund Orga ohne Erlaubnis", "1", has(orga.get(t, soloURL).Body, "Orga darf nicht teilnehmen"))
	s.check(t, "Orga ohne Erlaubnis → 409", "409", orga.postHTMX(t, soloURL+"/registration", nil).code())
	s.exec(t, "UPDATE events SET can_orga_join_tournaments=true WHERE id=$1", eventID)
	s.check(t, "Orga mit Erlaubnis → OK", "200|1", orga.postHTMX(t, soloURL+"/registration", nil).code()+"|"+countEntries(soloID, s.lisaID))
	secondPlayer.postHTMX(t, soloURL+"/registration", nil)
	s.check(t, "Seite: Turnier voll", "1", has(thirdPlayer.get(t, soloURL).Body, "Turnier voll"))
	s.check(t, "max. Teams erreicht → 409", "409", thirdPlayer.postHTMX(t, soloURL+"/registration", nil).code())
	s.check(t, "Größe 1: Team gründen → 409", "409", thirdPlayer.postHTMX(t, soloURL+"/teams", formValues("name", "X")).code())

	// ---------- Teams (Paare: Teamgröße 2, 2 Tokens) ----------
	pairsID := state.pairsID
	pairsURL := publicURL + "/" + pairsID
	s.check(t, "Seite: Team gründen", "1", has(thirdPlayer.get(t, pairsURL).Body, "Team gründen (2 Tokens)"))
	s.check(t, "Größe 2: Anmelden ohne Team → 409", "409", thirdPlayer.postHTMX(t, pairsURL+"/registration", nil).code())
	result = thirdPlayer.postHTMX(t, pairsURL+"/teams", formValues("name", ""))
	s.check(t, "Team ohne Namen → Feldfehler (HTMX 200)", "1|1", has(result.Body, "1 bis 40 Zeichen")+"|"+result.hasStatus(http.StatusOK))
	result = thirdPlayer.postHTMX(t, pairsURL+"/teams", formValues("name", "Alpha"))
	alphaTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name='Alpha'", pairsID) // $ALPHA
	alphaURL := pairsURL + "/teams/" + alphaTeamID
	s.check(t, "Team gründen → Kapitän, Tokens", players[2]+"|2|1",
		s.queryText(t, "SELECT captain_user_id FROM tournament_teams WHERE id=$1", alphaTeamID)+"|"+
			s.queryText(t, "SELECT tokens_paid FROM tournament_entries WHERE team_id=$1 AND user_id=$2", alphaTeamID, players[2])+"|"+
			has(result.Body, "offen 1/2"))
	result = sixthPlayer.postHTMX(t, pairsURL+"/teams", formValues("name", "alpha"))
	s.check(t, "Teamname doppelt → Feldfehler (HTMX 200)", "1|1", has(result.Body, "gibt es in diesem Turnier schon")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "Teamname doppelt ohne HTMX 422", "422", sixthPlayer.post(t, pairsURL+"/teams", formValues("name", "ALPHA")).code())
	page = fourthPlayer.get(t, pairsURL).Body
	s.check(t, "Seite: Beitreten an offenem Team (Passwortfeld)", "1|1",
		has(page, `hx-post="/events/`+eventID+`/tournaments/`+pairsID+`/teams/`+alphaTeamID+`/members"`)+"|"+has(page, `name="team_password"`))
	// alphaPassword liest das aktuelle Team-Passwort von Alpha ($PW)
	alphaPassword := func() string {
		return s.queryText(t, "SELECT join_password FROM tournament_teams WHERE id=$1", alphaTeamID)
	}
	teamPassword := alphaPassword()
	s.check(t, "Team-Passwort: 8 Zeichen aus dem Vorrat", "1", countRegexpLines(teamPassword, teamPasswordPattern))
	s.check(t, "Größe 1: Passwort leer", "0", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1 AND join_password<>''", soloID))
	s.check(t, "Kapitän sieht Passwort, Mitglied/Fremder/Gast nicht", "1|0|0",
		has(thirdPlayer.get(t, pairsURL).Body, teamPassword)+"|"+has(fourthPlayer.get(t, pairsURL).Body, teamPassword)+"|"+has(anonymous.get(t, pairsURL).Body, teamPassword))
	s.check(t, "Admin-Turnierseite zeigt Passwort", "1", has(orga.get(t, tournamentsURL+"/"+pairsID).Body, teamPassword))

	// ---------- Beitreten mit Passwort ----------
	result = fourthPlayer.postHTMX(t, alphaURL+"/members", nil)
	s.check(t, "Beitreten ohne Passwort → Feldfehler (HTMX 200), kein Eintrag", "1|1|0",
		has(result.Body, "Falsches Team-Passwort.")+"|"+result.hasStatus(http.StatusOK)+"|"+countEntries(pairsID, players[3]))
	s.check(t, "Beitreten falsches Passwort ohne HTMX 422", "422|0",
		fourthPlayer.post(t, alphaURL+"/members", formValues("team_password", "Falsch2345abcd")).code()+"|"+countEntries(pairsID, players[3]))
	s.check(t, "Beitreten anders geschrieben → falsch", "1|0",
		has(fourthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", swapLetterCase(teamPassword))).Body, "Falsches Team-Passwort.")+"|"+
			countEntries(pairsID, players[3]))
	result = fourthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", "  "+teamPassword+" "))
	s.check(t, "Beitreten (Passwort mit Leerzeichen) → vollständig", "2|1|1",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE team_id=$1", alphaTeamID)+"|"+has(result.Body, "vollständig")+"|"+has(result.header("HX-Trigger"), "beigetreten"))
	s.check(t, "Mitglied sieht Passwort nicht", "0", has(fourthPlayer.get(t, pairsURL).Body, teamPassword))
	s.check(t, "Beitreten: Team voll → 409", "409", sixthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", teamPassword)).code())
	s.check(t, "Beitreten: unbekanntes Team 404", "404", sixthPlayer.postHTMX(t, pairsURL+"/teams/999999/members", formValues("team_password", teamPassword)).code())

	// ---------- Kapitänsrechte: Mitglieder entfernen, neues Passwort ----------
	s.check(t, "Kein Kapitän: Entfernen → 409", "409", fourthPlayer.deleteHTMX(t, alphaURL+"/members/"+players[2]).code())
	s.check(t, "Kein Kapitän: neues Passwort → 409, unverändert", "409|"+teamPassword,
		fourthPlayer.postHTMX(t, alphaURL+"/password", nil).code()+"|"+alphaPassword())
	s.check(t, "Neues Passwort: Größe 1 → 404", "404", firstPlayer.postHTMX(t, soloURL+"/teams/"+alphaTeamID+"/password", nil).code())
	page = thirdPlayer.deleteHTMX(t, alphaURL+"/members/"+players[3]).Body
	s.check(t, "Kapitän entfernt Mitglied → erstattet", "0|1", countEntries(pairsID, players[3])+"|"+has(page, "offen 1/2"))
	result = thirdPlayer.postHTMX(t, alphaURL+"/password", nil)
	newTeamPassword := alphaPassword() // $PW2
	s.check(t, "Kapitän: neues Passwort → anders, Bereich + Toast", "1|1|1|1", strings.Join([]string{
		countRegexpLines(newTeamPassword, teamPasswordPattern), boolText(teamPassword != newTeamPassword),
		has(result.Body, newTeamPassword), has(result.header("HX-Trigger"), "Neues Team-Passwort erzeugt")}, "|"))
	s.check(t, "Altes Passwort gilt nicht mehr", "1|0",
		has(fourthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", teamPassword)).Body, "Falsches Team-Passwort.")+"|"+countEntries(pairsID, players[3]))
	s.check(t, "Neues Passwort ohne HTMX → Redirect", "303 "+pairsURL, thirdPlayer.post(t, alphaURL+"/password", nil).codeAndRedirect())
	teamPassword = alphaPassword()
	s.exec(t, "UPDATE tournaments SET status='running' WHERE id=$1", pairsID)
	s.check(t, "Neues Passwort nach dem Start → 409", "409", thirdPlayer.postHTMX(t, alphaURL+"/password", nil).code())
	s.exec(t, "UPDATE tournaments SET status='registration' WHERE id=$1", pairsID)

	// ---------- Verlassen ----------
	fourthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", teamPassword))
	fourthPlayer.deleteHTMX(t, alphaURL+"/members/"+players[3])
	s.check(t, "Mitglied verlässt → erstattet, Team bleibt", "0|1",
		countEntries(pairsID, players[3])+"|"+s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", alphaTeamID))
	s.check(t, "Verlassen: falsches Team 404", "404", thirdPlayer.deleteHTMX(t, pairsURL+"/teams/999999/members/"+players[2]).code())
	fourthPlayer.postHTMX(t, alphaURL+"/members", formValues("team_password", teamPassword))
	result = thirdPlayer.deleteHTMX(t, alphaURL+"/members/"+players[2])
	s.check(t, "Kapitän verlässt → Team weg, alle erstattet", "0|0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", alphaTeamID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", pairsID)+"|"+
			has(result.header("HX-Trigger"), "aufgel"))

	// ---------- Knöpfe oben im Abschnitt, Kapitän übergeben ----------
	scriptName := "<script>alert(1)</script>"
	thirdPlayer.postHTMX(t, pairsURL+"/teams", formValues("name", scriptName))
	gammaTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name=$2", pairsID, scriptName) // $GAMMA
	requireID(t, "Gamma", gammaTeamID)
	gammaURL := pairsURL + "/teams/" + gammaTeamID
	gammaPassword := s.queryText(t, "SELECT join_password FROM tournament_teams WHERE id=$1", gammaTeamID)
	fourthPlayer.postHTMX(t, gammaURL+"/members", formValues("team_password", gammaPassword))
	captainPage, memberPage := thirdPlayer.get(t, pairsURL).Body, fourthPlayer.get(t, pairsURL).Body
	s.check(t, "Knöpfe: Kapitän sieht „Team auflösen“, Mitglied „Team verlassen“", "1|0|0|1",
		has(captainPage, ">Team auflösen</button>")+"|"+has(captainPage, ">Team verlassen</button>")+"|"+
			has(memberPage, ">Team auflösen</button>")+"|"+has(memberPage, ">Team verlassen</button>"))
	s.check(t, "Knöpfe: Rückfrage nennt die Zahl der anderen Mitglieder", "1|1",
		has(captainPage, "1 anderes Mitglied wird aus dem Team entfernt")+"|"+has(captainPage, "zuerst jemand anderen zum Kapitän"))
	s.check(t, "Knöpfe: Teamname in der Rückfrage nur escaped", "0|1|1",
		has(captainPage, scriptName)+"|"+has(captainPage, "auflösen?")+"|"+has(captainPage, "&lt;script&gt;alert(1)&lt;/script&gt;"))
	s.check(t, "Knöpfe: kein „Verlassen“ neben dem eigenen Namen, „Entfernen“ bei anderen bleibt", "0|0|1|0",
		has(captainPage, ">Verlassen</button>")+"|"+has(memberPage, ">Verlassen</button>")+"|"+has(captainPage, ">Entfernen</button>")+"|"+has(memberPage, ">Entfernen</button>"))
	s.check(t, "Kapitän übergeben: Knopf nur für den Kapitän", "1|0",
		has(captainPage, ">Zum Kapitän machen</button>")+"|"+has(memberPage, ">Zum Kapitän machen</button>"))

	// teamLogCount zählt Protokolleinträge eines Teams mit der Aktion
	teamLogCount := func(teamID, action string) string {
		return s.queryText(t, "SELECT count(*) FROM tournament_log_entries WHERE team_id=$1 AND action=$2", teamID, action)
	}

	// Negativtests der Route
	handOverURL := gammaURL + "/captain"
	handOverTo := func(userID string) url.Values { return formValues("user_id", userID) }
	s.check(t, "Kapitän übergeben ohne Login → Weiterleitung", "303", anonymous.post(t, handOverURL, handOverTo(players[3])).code())
	s.check(t, "Kapitän übergeben: kein Kapitän → 409, unverändert", "409|"+players[2],
		fourthPlayer.postHTMX(t, handOverURL, handOverTo(players[3])).code()+"|"+s.queryText(t, "SELECT captain_user_id FROM tournament_teams WHERE id=$1", gammaTeamID))
	s.check(t, "Kapitän übergeben: Fremder → 409", "409", sixthPlayer.postHTMX(t, handOverURL, handOverTo(players[5])).code())
	sixthPlayer.postHTMX(t, pairsURL+"/teams", formValues("name", "Beta"))
	s.check(t, "Kapitän übergeben: Ziel in anderem Team → 404", "404", thirdPlayer.postHTMX(t, handOverURL, handOverTo(players[5])).code())
	s.check(t, "Kapitän übergeben: Ziel ohne Angabe oder unbekannt → 404", "404|404",
		thirdPlayer.postHTMX(t, handOverURL, nil).code()+"|"+thirdPlayer.postHTMX(t, handOverURL, handOverTo("999999")).code())
	s.check(t, "Kapitän übergeben: Team eines anderen Turniers 404", "404", thirdPlayer.postHTMX(t, soloURL+"/teams/"+gammaTeamID+"/captain", handOverTo(players[3])).code())
	s.check(t, "Kapitän übergeben: unbekanntes Team 404", "404", thirdPlayer.postHTMX(t, pairsURL+"/teams/999999/captain", handOverTo(players[3])).code())
	s.check(t, "Kapitän übergeben: an sich selbst → nichts", "200|0",
		thirdPlayer.postHTMX(t, handOverURL, handOverTo(players[2])).code()+"|"+teamLogCount(gammaTeamID, "captain_changed"))

	// Anmeldeschluss: Hinweis statt Knöpfen, Aktionen 409
	originalStart := s.queryText(t, "SELECT starts_at::text FROM tournaments WHERE id=$1", pairsID)
	s.exec(t, "UPDATE tournaments SET starts_at = now() - interval '1 minute' WHERE id=$1", pairsID)
	closedPage := thirdPlayer.get(t, pairsURL).Body
	s.check(t, "Anmeldeschluss: Hinweis statt Knöpfen", "1|0|0|0",
		has(closedPage, "Die Anmeldung ist geschlossen – zum Abmelden sprich die Orga an.")+"|"+has(closedPage, ">Team auflösen</button>")+"|"+
			has(closedPage, ">Team verlassen</button>")+"|"+has(closedPage, ">Zum Kapitän machen</button>"))
	s.check(t, "Anmeldeschluss: übergeben, verlassen, auflösen → 409", "409|409|409",
		thirdPlayer.postHTMX(t, handOverURL, handOverTo(players[3])).code()+"|"+
			fourthPlayer.deleteHTMX(t, gammaURL+"/members/"+players[3]).code()+"|"+thirdPlayer.deleteHTMX(t, gammaURL+"/members/"+players[2]).code())
	s.exec(t, "UPDATE tournaments SET starts_at = $2::timestamptz WHERE id=$1", pairsID, originalStart)

	// Übergeben: der neue Kapitän übernimmt Passwort und Rechte, der alte nur „Team verlassen“
	result = thirdPlayer.postHTMX(t, handOverURL, handOverTo(players[3]))
	s.check(t, "Kapitän übergeben → Kapitän, Protokoll, Toast", players[3]+"|1|"+players[2]+"|1|1",
		s.queryText(t, "SELECT captain_user_id FROM tournament_teams WHERE id=$1", gammaTeamID)+"|"+teamLogCount(gammaTeamID, "captain_changed")+"|"+
			s.queryText(t, "SELECT actor_user_id FROM tournament_log_entries WHERE team_id=$1 AND action='captain_changed'", gammaTeamID)+"|"+
			has(result.Body, `id="tournament-participation"`)+"|"+has(result.header("HX-Trigger"), "bergeben"))
	newCaptainPage, oldCaptainPage := fourthPlayer.get(t, pairsURL).Body, thirdPlayer.get(t, pairsURL).Body
	s.check(t, "Übergeben: neuer Kapitän sieht Passwort, Neues Passwort, Entfernen, Team auflösen", "1|1|1|1",
		has(newCaptainPage, gammaPassword)+"|"+has(newCaptainPage, ">Neues Passwort</button>")+"|"+has(newCaptainPage, ">Entfernen</button>")+"|"+has(newCaptainPage, ">Team auflösen</button>"))
	s.check(t, "Übergeben: alter Kapitän nur „Team verlassen“, ohne Passwort", "0|0|0|1|0",
		has(oldCaptainPage, gammaPassword)+"|"+has(oldCaptainPage, ">Neues Passwort</button>")+"|"+has(oldCaptainPage, ">Team auflösen</button>")+"|"+
			has(oldCaptainPage, ">Team verlassen</button>")+"|"+has(oldCaptainPage, ">Zum Kapitän machen</button>"))
	s.check(t, "Übergeben: Protokoll auf der Team-Seite der Orga", "1",
		has(orga.get(t, tournamentsURL+"/"+pairsID+"/teams/"+gammaTeamID).Body, "ist jetzt Kapitän von Team"))
	s.check(t, "Übergeben: alter Kapitän darf nicht mehr entfernen oder übergeben", "409|409",
		thirdPlayer.deleteHTMX(t, gammaURL+"/members/"+players[3]).code()+"|"+thirdPlayer.postHTMX(t, handOverURL, handOverTo(players[3])).code())

	// Alte Seite: „Team verlassen“ löst das Team nicht auf, wenn man inzwischen Kapitän ist; ein fremdes Team verlässt niemand
	s.check(t, "Team verlassen: Knopf nennt die erwartete Rolle, Auflösen nicht", "1|0",
		has(oldCaptainPage, `hx-delete="`+gammaURL+"/members/"+players[2]+`?expected_role=member"`)+"|"+has(newCaptainPage, "expected_role"))
	result = fourthPlayer.deleteHTMX(t, gammaURL+"/members/"+players[3]+"?expected_role=member")
	s.check(t, "Team verlassen von alter Seite, inzwischen Kapitän → 409, Team bleibt", "409|1|2", result.code()+"|"+
		has(result.Body, "Du bist inzwischen Kapitän dieses Teams")+"|"+s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE team_id=$1", gammaTeamID))
	betaTeamID := s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name='Beta'", pairsID)
	s.check(t, "Team verlassen: fremdes Team, Team eines anderen Turniers → 404, Team bleibt", "404|404|2",
		thirdPlayer.deleteHTMX(t, pairsURL+"/teams/"+betaTeamID+"/members/"+players[2]+"?expected_role=member").code()+"|"+
			thirdPlayer.deleteHTMX(t, soloURL+"/teams/"+gammaTeamID+"/members/"+players[2]).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE team_id=$1", gammaTeamID))

	// Mitglied verlässt: Team bleibt, eigene Tokens erstattet
	tokensBeforeLeaving := tokensPaidInEvent(players[2])
	thirdPlayer.deleteHTMX(t, gammaURL+"/members/"+players[2])
	s.check(t, "Mitglied verlässt → Team bleibt, Tokens erstattet", "1|0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", gammaTeamID)+"|"+countEntries(pairsID, players[2])+"|"+
			boolText(tokensPaidInEvent(players[2]) != tokensBeforeLeaving))

	// Auflösen mit mehreren: alle Tokens erstattet
	thirdPlayer.postHTMX(t, gammaURL+"/members", formValues("team_password", gammaPassword))
	fourthTokens := tokensPaidInEvent(players[3])
	result = fourthPlayer.deleteHTMX(t, gammaURL+"/members/"+players[3])
	s.check(t, "Kapitän löst Team auf → Team weg, beide erstattet", "0|0|1",
		s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE id=$1", gammaTeamID)+"|"+countEntries(pairsID, players[2])+
			"|"+has(result.header("HX-Trigger"), "aufgel"))
	s.check(t, "Auflösen: Tokens des Kapitäns zurück", "1", boolText(tokensPaidInEvent(players[3]) != fourthTokens))
	sixthPlayer.deleteHTMX(t, pairsURL+"/teams/"+s.queryText(t, "SELECT id FROM tournament_teams WHERE tournament_id=$1 AND name='Beta'", pairsID)+"/members/"+players[5])
	s.check(t, "Aufgeräumt: keine Teams mehr im Paare-Turnier", "0", s.queryText(t, "SELECT count(*) FROM tournament_teams WHERE tournament_id=$1", pairsID))

	// ---------- Start, Abmelden danach, Ergebnis melden (Solo: Spieler1, Lisa, Spieler2 → ein Spiel + ein Freilos) ----------
	orga.postHTMX(t, tournamentsURL+"/"+soloID+"/start", nil)
	s.check(t, "nach Start abmelden → 409", "409", firstPlayer.deleteHTMX(t, soloURL+"/registration").code())
	page = anonymous.get(t, soloURL).Body
	s.check(t, "Seite nach Start: Baum, geschlossen", "1|1", has(page, `id="tournament-bracket"`)+"|"+has(page, "Anmeldung geschlossen"))
	soloMatchID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=1 AND status='pending'", soloID) // $M3
	// captainOf liefert den Kapitän des Teams auf Platz 1 oder 2 eines Spiels
	captainOf := func(matchID, teamColumn string) string {
		return s.queryText(t, "SELECT tt.captain_user_id FROM tournament_matches m JOIN tournament_teams tt ON tt.id=m."+teamColumn+" WHERE m.id=$1", matchID)
	}
	firstCaptain := s.playerClient(captainOf(soloMatchID, "team1_id"))                                                                                                                                   // ck $C1
	secondCaptainID := captainOf(soloMatchID, "team2_id")                                                                                                                                                // $C2
	secondCaptain := s.playerClient(secondCaptainID)                                                                                                                                                     // ck $C2
	byeCaptain := s.playerClient(s.queryText(t, "SELECT tt.captain_user_id FROM tournament_matches m JOIN tournament_teams tt ON tt.id=m.team1_id WHERE m.tournament_id=$1 AND m.status='bye'", soloID)) // ck $CB
	soloMatchURL := soloURL + "/matches/" + soloMatchID
	s.check(t, "Seite: Ergebnis melden fürs eigene Spiel", "1|0",
		has(firstCaptain.get(t, soloURL).Body, `name="own_score"`)+"|"+has(byeCaptain.get(t, soloURL).Body, `name="own_score"`))
	s.check(t, "Fremdes Spiel melden → 409", "409 1", refusals("Ergebnisse meldet nur der Kapitän",
		byeCaptain.postHTMX(t, soloMatchURL+"/report", curlForm(t, "own_score=1&opponent_score=0"))))
	s.check(t, "Spiel eines anderen Turniers → 404", "404",
		firstCaptain.postHTMX(t, soloURL+"/matches/"+state.duelCupMatches.quarterFinalID+"/report", curlForm(t, "own_score=1&opponent_score=0")).code())
	result = firstCaptain.postMatchForm(t, soloMatchURL+"/report", curlForm(t, "own_score=2&opponent_score=2"))
	s.check(t, "Unentschieden → Feldfehler (HTMX 200)", "1|1", has(result.Body, "Unentschieden gibt es nicht")+"|"+result.hasStatus(http.StatusOK))
	s.check(t, "Unentschieden ohne HTMX 422", "422", firstCaptain.postMatchFormPage(t, soloMatchURL+"/report", curlForm(t, "own_score=2&opponent_score=2")).code())
	s.check(t, "Punkte fehlen → 422", "422", firstCaptain.postMatchFormPage(t, soloMatchURL+"/report", curlForm(t, "own_score=&opponent_score=1")).code())
	result = firstCaptain.postMatchForm(t, soloMatchURL+"/report", curlForm(t, "own_score=3&opponent_score=1"))
	s.check(t, "Team 1 meldet → reported, Baum + Toast", "reported|3|1|1|1",
		s.queryText(t, "SELECT status||'|'||score1||'|'||score2 FROM tournament_matches WHERE id=$1", soloMatchID)+"|"+
			has(result.Body, "wartet auf die Orga")+"|"+has(result.header("HX-Trigger"), "Ergebnis gemeldet"))
	secondCaptain.postMatchForm(t, soloMatchURL+"/report", curlForm(t, "own_score=2&opponent_score=0"))
	s.check(t, "Team 2 meldet → überschreibt, richtig zugeordnet", "0|2|"+secondCaptainID,
		s.queryText(t, "SELECT score1||'|'||score2||'|'||reported_by_user_id FROM tournament_matches WHERE id=$1", soloMatchID))
	orga.postMatchForm(t, tournamentsURL+"/"+soloID+"/matches/"+soloMatchID+"/confirm", nil)
	s.check(t, "Orga bestätigt → Team 2 rückt ins Finale", "confirmed|1",
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", soloMatchID)+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_matches f, tournament_matches m WHERE m.id=$1 AND f.tournament_id=$2 AND f.round=2 AND m.team2_id IN (f.team1_id, f.team2_id) AND f.team1_id IS NOT NULL AND f.team2_id IS NOT NULL", soloMatchID, soloID))
	s.check(t, "Bestätigtes Spiel melden → 409", "409 1", refusals(matchClosedMessage,
		firstCaptain.postHTMX(t, soloMatchURL+"/report", curlForm(t, "own_score=5&opponent_score=0"))))

	// ---------- Aus dem Event entfernt, Konto gelöscht ----------
	orga.deleteHTMX(t, "/management/events/"+eventID+"/attendees/"+players[1])
	s.check(t, "Laufendes Turnier: aus dem Event entfernt → Eintrag bleibt", "0|1",
		s.queryText(t, "SELECT count(*) FROM event_attendees WHERE event_id=$1 AND user_id=$2", eventID, players[1])+"|"+countEntries(soloID, players[1]))
	s.exec(t, "DELETE FROM users WHERE id=$1", players[4])
	s.check(t, "Konto gelöscht → Einträge weg", "0|4",
		s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE user_id=$1", players[4])+"|"+
			s.queryText(t, "SELECT count(*) FROM tournament_entries WHERE tournament_id=$1", state.duelCupID))
	s.check(t, "Konto gelöscht → Team heißt „gelöschtes Konto“ (Admin + öffentlich)", "1|1",
		has(orga.get(t, tournamentsURL+"/"+state.duelCupID).Body, "gelöschtes Konto")+"|"+has(anonymous.get(t, publicURL+"/"+state.duelCupID).Body, "gelöschtes Konto"))
	s.check(t, "Spielseite: Spiel eines anderen Turniers 404", "404",
		orga.get(t, tournamentsURL+"/"+soloID+"/matches/"+state.duelCupMatches.quarterFinalID).code())

	// ---------- Finale kampflos ----------
	soloFinalID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND round=2", soloID) // $MF3
	soloFinalFirstTeamID := s.queryText(t, "SELECT team1_id FROM tournament_matches WHERE id=$1", soloFinalID)    // $F3A
	soloFinalSecondCaptain := s.playerClient(captainOf(soloFinalID, "team2_id"))                                  // ck $CF3B
	s.check(t, "T3-Finale: Melde-Formular vor kampflos", "1", has(soloFinalSecondCaptain.get(t, soloURL).Body, `name="own_score"`))
	orga.postMatchForm(t, tournamentsURL+"/"+soloID+"/matches/"+soloFinalID+"/walkover", formValues("winner_team_id", soloFinalFirstTeamID))
	s.check(t, "T3-Finale kampflos → beendet, kein Melde-Formular, melden 409", "walkover|finished|0|409 1", strings.Join([]string{
		s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", soloFinalID),
		s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", soloID),
		has(soloFinalSecondCaptain.get(t, soloURL).Body, `name="own_score"`),
		refusals(matchClosedMessage, soloFinalSecondCaptain.postHTMX(t, soloURL+"/matches/"+soloFinalID+"/report", curlForm(t, "own_score=1&opponent_score=0")))}, "|"))
}
