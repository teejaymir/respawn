//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: ein überlanges Passwort (#304). bcrypt sieht nur die ersten 72 Bytes und wiederholt ein kürzeres mit einem
// NUL-Zeichen dazwischen. Das Passwort der lokalen Kopie passte deshalb auch, wenn es endlos aneinandergehängt ist, und genau das nimmt
// Keycloak nicht an. Respawn hielt es für einen Ausfall und ließ mit der Kopie hinein.

// overlong hängt password so oft aneinander, dass Keycloak die Eingabe mit 413 ablehnt. bcrypt sieht darin dasselbe Passwort.
func overlong(password string) string {
	return strings.Repeat(password+"\x00", keycloaktest.MaxFormFieldLength/len(password)+1)
}

// testOverlongPassword prüft jede Zeile der Tabelle aus #304: Die überlange Eingabe wird abgelehnt und sieht aus wie jedes falsche Passwort.
func (s *suite) testOverlongPassword(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const email, password, newPassword = "kc-ueberlang@example.org", "passwort123", "neues12345"
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	s.check(t, "Vorbereitung: verknüpftes Konto mit lokaler Kopie", "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcUeberlang", email), "is_active", "on", "roles", teamRoleID, "password", password)).code())
	defer s.exec(t, "DELETE FROM users WHERE email = $1", email)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1 AND password_hash IS NOT NULL", email)
	member := s.loginPlayer(t, email)
	nextNetwork := 0
	attempt := func(email, typed string) *loginAttempts {
		nextNetwork++
		return &loginAttempts{suite: s, address: fmt.Sprintf("198.18.32.%d", nextNetwork), email: email, password: typed}
	}
	refused := func(name, typed string) {
		t.Helper()
		attempts := attempt(email, typed)
		s.check(t, name+": wie falsches Passwort", "401|1", codeAndMessage(attempts.send(t), wrongLoginText))
		attempts.checkTakesPlace(t, name)
	}
	refused("Überlang, das richtige Passwort", overlong(password))
	refused("Überlang, ein falsches Passwort", overlong("falsch1234"))

	// ---------- In Keycloak geändert, die Kopie hat noch das alte ----------
	fake.SetPassword(subject, newPassword)
	refused("In Keycloak geändert, das alte Passwort", password)
	refused("In Keycloak geändert, das alte überlang", overlong(password))
	s.checkOverlongOwnPassword(t, member, password, email)
	user, _ := fake.User(subject)
	s.check(t, "… Passwort und Adresse in Keycloak unverändert", newPassword+"|"+email, user.Password+"|"+user.Email)

	// ---------- In Keycloak gesperrt ----------
	fake.SetPassword(subject, password)
	fake.SetUserEnabled(subject, false)
	s.check(t, "In Keycloak gesperrt: das richtige Passwort liest „gesperrt“", "401|1", codeAndMessage(attempt(email, password).send(t), "Dieses Konto ist gesperrt."))
	refused("In Keycloak gesperrt, überlang", overlong(password))
	fake.SetUserEnabled(subject, true)

	// ---------- Gegenprobe ----------
	fake.AnswerTokenRequests(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "proxy", http.StatusRequestEntityTooLarge) })
	s.check(t, "Ein Proxy lehnt normale Anmeldungen ab: Die lokale Kopie hilft weiter", "303", attempt(email, password).send(t).code())
	fake.AnswerTokenRequests(nil)

	// ---------- In Keycloak gilt ein Passwort, das bcrypt nicht fasst ----------
	unhashable := strings.Repeat("sehrlang-", 9) // 81 Bytes
	fake.SetPassword(subject, unhashable)
	s.check(t, "Langes Passwort aus Keycloak: angemeldet, die Kopie des alten ist weg", "303|false|false",
		attempt(email, unhashable).send(t).code()+"|"+s.keycloakAccess(t, email))
	fake.SetUnavailable(true)
	s.check(t, "… bei einem Ausfall hilft das alte nicht mehr", "503", attempt(email, password).send(t).code())
	fake.SetUnavailable(false)
	s.testOverlongLocalPassword(t, attempt)
}

// checkOverlongOwnPassword prüft „Mein Konto“ mit dem überlangen aktuellen Passwort: Weder Passwort noch Adresse ändern sich, und die
// Meldung ist die eines falschen Passworts.
func (s *suite) checkOverlongOwnPassword(t *testing.T, member *client, password, email string) {
	t.Helper()
	const otherEmail = "kc-ueberlang-neu@example.org"
	before := s.queryText(t, "SELECT email || '|' || coalesce(password_hash, '') FROM users WHERE email = $1", email)
	for name, typed := range map[string]string{"normal getippt": password, "überlang": overlong(password)} {
		s.check(t, "Mein Konto, altes Passwort "+name+": Passwort ändern", "422|1", codeAndMessage(member.post(t, "/account/password",
			formValues("current_password", typed, "password", "ganzanders1", "password_confirm", "ganzanders1")), wrongPasswordOrCodeText))
		s.check(t, "Mein Konto, altes Passwort "+name+": Adresse ändern", "422|1", codeAndMessage(member.post(t, "/account/email",
			formValues("current_password", typed, "email", otherEmail, "email_confirm", otherEmail)), wrongPasswordOrCodeText))
	}
	s.check(t, "… nichts gespeichert", before, s.queryText(t, "SELECT email || '|' || coalesce(password_hash, '') FROM users WHERE email = $1", email))
}

// testOverlongLocalPassword prüft dasselbe an einem Konto, das Keycloak nicht kennt, und was weiter gehen muss: genau 72 Bytes und Umlaute.
func (s *suite) testOverlongLocalPassword(t *testing.T, attempt func(email, typed string) *loginAttempts) {
	const email, wrongPasswordText = "kc-ueberlang-lokal@example.org", "Das aktuelle Passwort ist falsch."
	s.registerPlayer(t, "KcUeberlangLokal", email)
	defer s.exec(t, "DELETE FROM users WHERE email = $1", email)
	player := s.loginPlayer(t, email)
	changePassword := func(current, next string) response {
		return player.post(t, "/account/password", formValues("current_password", current, "password", next, "password_confirm", next))
	}
	s.check(t, "Teilnehmer, Passwort mit NUL-Zeichen wiederholt", "401|1", codeAndMessage(attempt(email, "passwort123\x00passwort123").send(t), wrongLoginText))
	s.check(t, "… ebenso unter Mein Konto", "422|1", codeAndMessage(changePassword("passwort123\x00passwort123", "ganzanders1"), wrongPasswordText))
	s.check(t, "Neues Passwort mit NUL-Zeichen: abgelehnt", "422|1",
		codeAndMessage(changePassword("passwort123", "passwort\x00123"), "Die Eingabe enthält ungültige Zeichen"))

	longest := strings.Repeat("ü", 36) // 72 Bytes
	s.check(t, "Neues Passwort mit genau 72 Bytes", "303", changePassword("passwort123", longest).code())
	s.check(t, "… damit anmelden", "303", attempt(email, longest).send(t).code())
	s.check(t, "… ein Zeichen mehr ist ein falsches Passwort", "401|1", codeAndMessage(attempt(email, longest+"x").send(t), wrongLoginText))
}
