//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// crowdedLoginMessage ist die Meldung, wenn gerade zu viele Anmeldungen zugleich geprüft werden.
const crowdedLoginMessage = "Gerade melden sich sehr viele Personen gleichzeitig an. Bitte versuche es gleich noch einmal."

// testParallelLogins prüft die Login-Sperre bei gleichzeitigen Versuchen: Das Prüfen eines Passworts dauert. Zählte der
// Server erst danach, käme ein ganzer Schwung an der Grenze von fünf vorbei.
func (s *suite) testParallelLogins(t *testing.T) {
	const email, guesserAddress, crowdedAddress = "schwall-login@example.org", "203.0.113.101", "203.0.113.102"
	s.registerPlayer(t, "SchwallLogin", email)
	login := func(address, password string) response {
		return s.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", address)
	}

	// ---------- Schwall falscher Passwörter ----------
	const guessCount = 30
	codes := make([]string, guessCount)
	var guesses sync.WaitGroup
	for number := range guessCount {
		guesses.Go(func() { codes[number] = login(guesserAddress, fmt.Sprintf("falsch%04d", number)).code() })
	}
	guesses.Wait()
	countOf := func(code string) string { return strconv.Itoa(strings.Count(strings.Join(codes, " "), code)) }
	s.check(t, "30 falsche Passwörter zugleich: fünf geprüft, der Rest abgelehnt", "5|25", countOf("401")+"|"+countOf("429"))
	s.check(t, "… danach gesperrt, ein Vorfall", "429|1", login(guesserAddress, "passwort123").code()+"|"+
		s.incidentCount(t, "login_blocked", guesserAddress))

	// ---------- Zu viele zugleich ist keine Sperre ----------
	// Vier Fehlversuche, der fünfte Versuch hängt mit dem richtigen Passwort an der Zeile des Kontos
	ctx, cancel := context.WithTimeout(context.Background(), lockSideTimeout)
	defer cancel()
	for range 4 {
		login(crowdedAddress, "falsch1234")
	}
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE email = $1 FOR UPDATE", []any{email}})
	running := startSide(ctx, lockSide{"Login", func(context.Context) string { return login(crowdedAddress, "passwort123").code() }})
	s.check(t, "Der fünfte Login läuft noch", "1", boolText(waitBlockedBy(t, ctx, observer, holder.pid, running) != 0))
	first, second := login(crowdedAddress, "falsch1234"), login(crowdedAddress, "falsch1234")
	s.check(t, "… weitere: 429 mit eigener Meldung", "429|1|429|1",
		first.code()+"|"+has(first.Body, crowdedLoginMessage)+"|"+second.code()+"|"+has(second.Body, crowdedLoginMessage))
	holder.release()
	s.check(t, "… der laufende gelingt, danach geht jeder wieder, kein Vorfall", "303|303|0",
		<-running+"|"+login(crowdedAddress, "passwort123").code()+"|"+s.incidentCount(t, "login_blocked", crowdedAddress))
	s.check(t, "… im Log eine Warnung mit dem Netz, ohne die Adresse", "1",
		strconv.Itoa(strings.Count(appLog.String(), `level=WARN msg="too many logins at the same time" client=`+crowdedAddress+"\n")))
	s.exec(t, "DELETE FROM users WHERE email = $1", email)
}

// testLoginFloodDuringOutage prüft einen Anschluss, der während eines Ausfalls von Keycloak immer neue unbekannte Adressen
// probiert. Weder der Zähler je Adresse noch der je Anschluss (50) bemerkt ihn, trotzdem kostet jeder Versuch so viel
// Rechenzeit wie eine echte Anmeldung. Nach 300 ist Schluss, bevor etwas geprüft wird. Keycloak muss ausgefallen sein;
// localEmail ist ein lokales Konto mit dem Passwort respawn123.
func (s *suite) testLoginFloodDuringOutage(t *testing.T, localEmail string) {
	const floodAddress, otherAddress = "203.0.113.103", "203.0.113.104"
	login := func(address, email, password string) string {
		return s.anonymous.postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", address).code()
	}
	knownDevice := s.newClient(t)
	knownDevice.loginFrom(t, otherAddress, localEmail, "respawn123")
	const workerCount, loginsPerWorker = 10, 30
	var checkedCount atomic.Int64
	var logins sync.WaitGroup
	for worker := range workerCount {
		logins.Go(func() {
			for number := range loginsPerWorker {
				if login(floodAddress, fmt.Sprintf("kc-flut-%d-%d@example.org", worker, number), "falsch1234") == "401" {
					checkedCount.Add(1)
				}
			}
		})
	}
	logins.Wait()
	s.check(t, "Keycloak aus: 300 unbekannte Adressen von einem Anschluss werden geprüft", "300", strconv.FormatInt(checkedCount.Load(), 10))
	s.check(t, "… danach keine mehr, auch kein bekanntes Konto; ein anderer Anschluss schon", "429|429|303",
		login(floodAddress, "kc-flut-mehr@example.org", "falsch1234")+"|"+login(floodAddress, localEmail, "respawn123")+"|"+
			login(otherAddress, localEmail, "respawn123"))
	s.check(t, "… auf einem bekannten Gerät schon", "303|0", knownDevice.loginFrom(t, floodAddress, localEmail, "respawn123"))
	s.check(t, "… als Sperre des Netzes sichtbar, ein Vorfall", "1|1|login_per_network",
		s.hasBlock(t, s.adminClient, floodAddress, "Anmeldung je Netz", "300 Fehlversuche")+"|"+s.incidentCount(t, "login_blocked", floodAddress)+"|"+
			s.queryText(t, "SELECT string_agg(detail, ' ') FROM security_incidents WHERE client_network = $1", floodAddress))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, floodAddress), nil)
	s.check(t, "… nach dem Entsperren geht es sofort wieder", "303|0", login(floodAddress, localEmail, "respawn123")+"|"+
		s.hasBlock(t, s.adminClient, floodAddress))
}
