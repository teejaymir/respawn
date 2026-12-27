//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// testLoginDuringKeycloakOutage prüft die Anmeldung mit unbekannten Adressen, während Keycloak ausfällt: Sie bekommt
// dieselbe Antwort wie ein falsches Passwort, sonst ließe sich ablesen, welche Adressen es gibt. Der Versuch zählt für die
// Adresse, aber nicht für den ganzen Anschluss: Wer sonst nur in Keycloak existiert, tippt sein richtiges Passwort ein, und
// eine Halle hinter einem Anschluss sperrte sich so gegenseitig aus.
func (s *suite) testLoginDuringKeycloakOutage(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const clientAddress, localEmail, memberEmail = "203.0.113.90", "kc-ausfall-lokal@example.org", "kc-ausfall-team@example.org"
	for nickname, email := range map[string]string{"KcAusfallLokal": localEmail, "KcAusfallTeam": memberEmail} {
		_, registration := s.registerLocally(t, nickname, email)
		s.check(t, "Vorbereitung: "+email, "303", registration.code())
	}
	s.giveRole(t, memberEmail, teamRoleID)
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", memberEmail)
	fake.SetUnavailable(true)
	defer fake.SetUnavailable(false)

	login := func(email, password string) response {
		return s.anonymous.postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", clientAddress)
	}
	describe := func(answer response) string {
		return answer.code() + "|" + has(answer.Body, "E-Mail-Adresse oder Passwort ist falsch.")
	}
	s.check(t, "Keycloak aus: bekannte lokale Adresse, falsches Passwort", "401|1", describe(login(localEmail, "falsch1234")))
	s.check(t, "Keycloak aus: unbekannte Adresse antwortet genauso", "401|1", describe(login("kc-ausfall-niemand@example.org", "falsch1234")))
	s.check(t, "Keycloak aus: unverknüpftes Team-Mitglied ohne lokales Passwort weiter 503", "503|0", describe(login(memberEmail, "respawn123")))

	// Mehr unbekannte Adressen, als ein Anschluss Fehlversuche hat (50). Immer nur wenige gleichzeitig: Jeder Versuch hasht,
	// und auf einem einzelnen langsamen Prozessor käme der letzte von 55 sonst nicht mehr rechtzeitig dran
	const workerCount, loginsPerWorker = 5, 11
	const unknownCount = workerCount * loginsPerWorker
	var refusedCount atomic.Int64
	var logins sync.WaitGroup
	for worker := range workerCount {
		logins.Go(func() {
			for number := range loginsPerWorker {
				if describe(login(fmt.Sprintf("kc-ausfall-%d-%d@example.org", worker, number), "falsch1234")) == "401|1" {
					refusedCount.Add(1)
				}
			}
		})
	}
	logins.Wait()
	s.check(t, "Keycloak aus: viele unbekannte Adressen von einem Anschluss, alle 401", strconv.Itoa(unknownCount), strconv.FormatInt(refusedCount.Load(), 10))
	s.check(t, "… der Anschluss ist nicht gesperrt", "303", login(localEmail, "respawn123").code())
	var codes []string
	for range 6 {
		codes = append(codes, login("kc-ausfall-raten@example.org", "falsch1234").code())
	}
	s.check(t, "… dieselbe unbekannte Adresse nach fünf Versuchen schon", "401 401 401 401 401 429", strings.Join(codes, " "))
	s.testLoginFloodDuringOutage(t, localEmail)
	s.exec(t, "DELETE FROM users WHERE email IN ($1, $2)", localEmail, memberEmail)
}

// testLoginDuringAdminOutage prüft die Anmeldung verknüpfter Konten mit lokaler Kopie, während nur die Admin-Schnittstelle von
// Keycloak ausfällt (oder das Dienstkonto keine Rechte hat): Die Anmeldung dort sagt „falsch“, aber ob das Konto überhaupt ein
// Passwort hat, weiß niemand. Ein falsches Passwort zählt trotzdem als Fehlversuch, sonst ließe es sich unbegrenzt raten.
func (s *suite) testLoginDuringAdminOutage(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const email, password = "kc-ausfall-admin@example.org", "passwort123"
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	s.check(t, "Vorbereitung: verknüpftes Konto mit lokaler Kopie", "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcAusfallAdmin", email), "is_active", "on", "roles", teamRoleID, "password", password)).code())
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1 AND password_hash IS NOT NULL", email)
	login := func(clientAddress, password string) string {
		return s.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", clientAddress).code()
	}
	fake.SetAdminUnavailable(true)
	defer fake.SetAdminUnavailable(false)

	var codes []string
	for number := range 6 {
		codes = append(codes, login("203.0.113.92", fmt.Sprintf("falsch%04d", number)))
	}
	s.check(t, "Admin-Schnittstelle aus: falsche Passwörter zählen, danach gesperrt", "401 401 401 401 401 429", strings.Join(codes, " "))
	s.check(t, "… auch das richtige geht vom gesperrten Anschluss nicht mehr, von einem anderen schon", "429|303",
		login("203.0.113.92", password)+"|"+login("203.0.113.93", password))

	// Keycloak kennt ein anderes Passwort als die Kopie: Ob die Kopie gilt, entscheidet nur die Admin-Schnittstelle
	fake.SetPassword(subject, "anderes123")
	codes = nil
	for range 6 {
		codes = append(codes, login("203.0.113.94", password))
	}
	s.check(t, "… nur die lokale Kopie passt: nicht möglich, kein Fehlversuch", "503 503 503 503 503 503", strings.Join(codes, " "))
	fake.SetAdminUnavailable(false)
	s.check(t, "Admin-Schnittstelle wieder da: Keycloak hat ein anderes Passwort, die Kopie gilt nicht", "401", login("203.0.113.94", password))
	s.exec(t, "DELETE FROM users WHERE email = $1", email)
}

// testRefusedLoginInput prüft eine Eingabe, die Keycloak gar nicht annimmt (413 bei einem endlosen Passwort): Verknüpftes Konto,
// Team-Mitglied ohne lokales Passwort und unbekannte Adresse antworten gleich und rechnen gleich lange. Sonst ließe sich
// ablesen, wer im Team ist. Ein echter Ausfall bleibt einer.
func (s *suite) testRefusedLoginInput(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const linkedEmail, unlinkedEmail, unknownEmail = "kc-abgelehnt@example.org", "kc-abgelehnt-frei@example.org", "kc-abgelehnt-niemand@example.org"
	s.check(t, "Vorbereitung: verknüpftes Konto", "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcAbgelehnt", linkedEmail), "is_active", "on", "roles", teamRoleID, "password", "passwort123")).code())
	s.registerPlayer(t, "KcAbgelehntFrei", unlinkedEmail)
	s.giveRole(t, unlinkedEmail, teamRoleID)
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", unlinkedEmail)
	s.check(t, "Vorbereitung: beide ohne lokales Passwort, eines verknüpft", "false|false true|false",
		s.keycloakAccess(t, linkedEmail)+" "+s.keycloakAccess(t, unlinkedEmail))
	login := func(email string) response {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", "passwort123"))
	}
	answerWith := func(status int) {
		fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", status) })
	}
	defer fake.AnswerTokenRequests(nil)

	answerWith(http.StatusRequestEntityTooLarge)
	for name, email := range map[string]string{"verknüpft": linkedEmail, "Team ohne lokales Passwort": unlinkedEmail, "unbekannt": unknownEmail} {
		answer := login(email)
		s.check(t, "Keycloak lehnt die Eingabe ab, "+name+": wie falsches Passwort, auch unter Volllast", "401|1|503|1",
			answer.code()+"|"+has(answer.Body, "E-Mail-Adresse oder Passwort ist falsch.")+"|"+whileBusy(func() response { return login(email) }))
	}
	answerWith(http.StatusBadGateway)
	s.check(t, "Gegenprobe: Ausfall bleibt für beide 503", "503|503", login(linkedEmail).code()+"|"+login(unlinkedEmail).code())
	s.exec(t, "DELETE FROM users WHERE email IN ($1, $2)", linkedEmail, unlinkedEmail)
}
