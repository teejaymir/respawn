//go:build e2e

package e2e

// Bereich „Turniere“: testTournaments ruft die Blöcke der Bash-Suite in fester
// Reihenfolge auf (je Block eine Datei tournament*_test.go). Die Blöcke bauen
// aufeinander auf; was spätere Blöcke brauchen, steht in tournamentState.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"unicode"
)

// tournamentTemplatesURL ist die Verwaltung der Turniervorlagen ($TT der Bash-Suite).
const tournamentTemplatesURL = "/management/tournament-templates"

// tournamentState ist der Zustand, den die Turnier-Blöcke nacheinander aufbauen
// (Bash-Variablen wie $TEV, $T1, $V1, P[…]). Teil 2 (B5: Turniermodi und
// Highscore) greift auf die mit „B5“ markierten Felder zu.
type tournamentState struct {
	// Vorlagen aus „Turniere im Event“
	duelTemplateID   string // $TT1 „Duell“, Teamgröße 1
	duelVersionID    string // $V1, erste Version von „Duell“
	doublesVersionID string // $V2, Version von „Doppel“ (Teamgröße 2)

	// Event „Turnierparty“ mit 7 Tokens pro Person ($TEV)
	eventID string

	// Turniere in der Turnierparty
	duelCupID      string // $T1 „Duell Cup“, 5 Spieler, am Ende beendet
	pairsID        string // $T2 „Paare“, Teamgröße 2
	soloID         string // $T3 „Solo“, höchstens 3 Teams
	expensiveID    string // $T4 „Teuer“, 4 Tokens
	duelCupMatches duelCupMatchIDs

	// Spieler1–6 nach E-Mail sortiert (P[…]) und ihre Sitzungen ($D/u<ID>)
	playerIDs     []string
	playerClients map[string]*client

	// B5: Double Elimination nutzt die Vorlage „ModusDE“, Highscore die
	// Zeit-Vorlage und das Event „Highscoreparty“
	doubleEliminationTemplateID string // $MDE
	highscoreTimeVersionID      string // $HSV „Zeitjagd Regression“ (Wertung Zeit, 120 Minuten)
	highscoreEventID            string // $TEVHS „Highscoreparty“
}

// duelCupMatchIDs sind die Spiele im Baum des Duell Cups (5 Teams, 3 Runden):
// Viertelfinale 1 offen, Viertelfinale 2–4 Freilose.
type duelCupMatchIDs struct {
	quarterFinalID    string // $M, Runde 1, Position 0 (das einzige echte Viertelfinale)
	byeID             string // $BYE, Runde 1, Position 1 (Freilos)
	firstSemiFinalID  string // $M2, Runde 2, Position 0
	secondSemiFinalID string // $M4, Runde 2, Position 1 (zwei Freilos-Sieger)
	finalID           string // $MF, Runde 3
}

// testTournaments prüft den Bereich Turniere: Vorlagen, Turniere im Event, Modi,
// Highscore-Grundlagen, Start, Spiele, öffentliche Seiten mit Anmeldung und Teams,
// Teamverwaltung und Turnierablauf.
func (s *suite) testTournaments(t *testing.T) {
	if s.gastClient == nil || s.orgaClient == nil || s.lisaID == "" || s.gastID == "" || s.eventID == "" {
		t.Fatalf("sitzungen, konten oder events fehlen – vorige bereiche fehlgeschlagen")
	}
	s.tournament = tournamentState{playerClients: map[string]*client{}}

	s.testTournamentTemplates(t)             // Vorlagen
	s.testTournamentsInEvent(t)              // Turniere im Event
	s.testTournamentFormatTemplates(t)       // Vorlagen: Modus und Parameter
	s.testHighscoreTemplates(t)              // Highscore: Vorlage, Werte, Start
	s.testTournamentStart(t)                 // Spieler eintragen und den Duell Cup starten
	s.testTournamentMatches(t)               // Spiele verwalten
	s.testTournamentEntriesOnStatusChange(t) // Status-Wechsel im Event entfernt Einträge
	s.testPublicTournaments(t)               // Öffentliche Turnierseiten und Anmeldung
	s.testTournamentTeams(t)                 // Teams verwalten
	s.testTeamChangeLimit(t)                 // Grenze der Team-Änderungen je Konto
	s.testTournamentOrgaEntries(t)           // Orga trägt Teilnehmer und Teams ein
	s.testTournamentControl(t)               // Turnier steuern
	s.testDoubleElimination(t)               // Double Elimination (Turniermodi Abschnitt 3)
	s.testGroupStage(t)                      // Gruppenmodus (Turniermodi Abschnitt 4)
	s.testSwissSystem(t)                     // Schweizer System (Turniermodi Abschnitt 5)
	s.testThirdPlace(t)                      // Spiel um Platz 3 und Platzierung
	s.testTournamentSeeding(t)               // Setzliste vor dem Start mit Vorschau
	s.testTournamentRules(t)                 // Regeln nur auf den Seiten, die sie zeigen
	s.testTournamentLists(t)                 // Listen für „Meine LAN“ und die Benachrichtigungen
}

// ---------- Hilfen ----------

// Meldungen, mit denen ein Spiel Eingriffe und Meldungen ablehnt (messages/tournaments.tmpl).
const (
	matchClosedMessage         = "Für dieses Spiel lässt sich (noch) kein Ergebnis eintragen."
	tournamentCancelledMessage = "Das Turnier ist abgebrochen"
)

// managementTournamentsURL ist die Turnierverwaltung eines Events ($TB, $TB4 … der Bash-Suite).
func managementTournamentsURL(eventID string) string {
	return "/management/events/" + eventID + "/tournaments"
}

// publicTournamentsURL sind die öffentlichen Turnierseiten eines Events ($PT).
func publicTournamentsURL(eventID string) string {
	return "/events/" + eventID + "/tournaments"
}

// playerClient liefert die Sitzung eines Spielers (ck() der Bash-Suite): Lisa
// spielt mit der Orga-Sitzung, alle anderen mit ihrer eigenen. Ohne Sitzung
// gibt es den anonymen Client – wie curl mit fehlender Cookie-Datei.
func (s *suite) playerClient(userID string) *client {
	if userID == s.lisaID {
		return s.orgaClient
	}
	if playerClient, isKnown := s.tournament.playerClients[userID]; isKnown {
		return playerClient
	}
	return s.anonymous
}

// addSoloTeam legt per SQL ein Team mit Kapitän an und trägt ihn mit den
// gezahlten Tokens ein; liefert die Team-ID (solo() der Bash-Suite, auch für die
// Steuerer, Highscore-Spieler und das Soloteam im Teamturnier).
func (s *suite) addSoloTeam(t *testing.T, tournamentID, eventID, userID, tokensPaid string) string {
	t.Helper()
	teamID := s.queryText(t, "INSERT INTO tournament_teams (tournament_id, captain_user_id) VALUES ($1, $2) RETURNING id", tournamentID, userID)
	s.exec(t, "INSERT INTO tournament_entries (tournament_id, team_id, event_id, user_id, tokens_paid) VALUES ($1, $2, $3, $4, $5)",
		tournamentID, teamID, eventID, userID, tokensPaid)
	return teamID
}

// swapLetterCase tauscht Groß- und Kleinbuchstaben (wie tr 'a-zA-Z' 'A-Za-z').
func swapLetterCase(text string) string {
	return strings.Map(func(letter rune) rune {
		if unicode.IsUpper(letter) {
			return unicode.ToLower(letter)
		}
		return unicode.ToUpper(letter)
	}, text)
}

// registerPaidPlayers registriert count Spieler (Nickname prefix1…, E-Mail
// emailPrefix1@example.org …), legt ein Event mit 20 Tokens an und trägt alle als
// bezahlt ein (Vorspann der Bash-Blöcke Double Elimination, Gruppen, Schweiz).
// Liefert die Spieler-IDs nach E-Mail sortiert und die Event-ID.
func (s *suite) registerPaidPlayers(t *testing.T, nicknamePrefix, emailPrefix string, count int, eventName string) ([]string, string) {
	t.Helper()
	for i := 1; i <= count; i++ {
		s.registerPlayer(t, fmt.Sprintf("%s%d", nicknamePrefix, i), fmt.Sprintf("%s%d@example.org", emailPrefix, i))
	}
	playerIDs := s.listIDs(t, "SELECT id FROM users WHERE email LIKE $1 ORDER BY email", emailPrefix+"%@example.org")
	if len(playerIDs) != count {
		t.Fatalf("setup kaputt: %s-spieler=%v", nicknamePrefix, playerIDs)
	}
	eventID := s.createEvent(t, eventName, "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "Event "+eventName, eventID)
	for _, userID := range playerIDs {
		s.addAttendee(t, eventID, userID, "paid")
	}
	return playerIDs, eventID
}

// createTournament legt als Orga ein Turnier im Event an (wie header HX-Redirect …
// | grep -o '[0-9]*$') und bricht ab, wenn keine ID zurückkommt.
func (s *suite) createTournament(t *testing.T, eventID, versionID, name, startsAt, maxTeams, tokenCost string) string {
	t.Helper()
	tournamentID := trailingNumber(s.orgaClient.postHTMX(t, managementTournamentsURL(eventID),
		tournamentForm(t, versionID, name, startsAt, maxTeams, tokenCost)).header("HX-Redirect"))
	requireID(t, "Turnier "+name, tournamentID)
	return tournamentID
}

// tournamentStatus liefert den Status eines Turniers (registration, running …).
func (s *suite) tournamentStatus(t *testing.T, tournamentID string) string {
	t.Helper()
	return s.queryText(t, "SELECT status FROM tournaments WHERE id=$1", tournamentID)
}

// templateVersionID liefert die ID der Vorlagen-Version mit diesem Namen und
// bricht ab, wenn es sie nicht gibt.
func (s *suite) templateVersionID(t *testing.T, name string) string {
	t.Helper()
	versionID := s.queryText(t, "SELECT id FROM tournament_template_versions WHERE name=$1", name)
	requireID(t, "Vorlage "+name, versionID)
	return versionID
}

// withoutLineBreaks entfernt Zeilenumbrüche (wie tr -d '\n'), damit Muster über
// mehrere Zeilen des HTML hinweg passen.
func withoutLineBreaks(text string) string {
	return strings.ReplaceAll(text, "\n", "")
}

// tooLongText sind 301 Zeichen – eins mehr, als Begründungen und Hinweise haben dürfen ($LONG).
var tooLongText = strings.Repeat("x", 301)

// tournamentForm baut das Formular für ein Turnier im Event (Vorlagen-Version,
// Name, Start, max. Teams, Token-Kosten) in der Schreibweise von curl -d.
func tournamentForm(t *testing.T, versionID, name, startsAt, maxTeams, tokenCost string) url.Values {
	t.Helper()
	return curlForm(t, "template_version_id="+versionID+"&name="+name+"&starts_at="+startsAt+"&max_teams="+maxTeams+"&token_cost="+tokenCost)
}
