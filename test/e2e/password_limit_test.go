//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// testOwnPasswordLimit prüft den Zähler für das aktuelle Passwort unter „Mein Konto“: fünf falsche in zehn Minuten je Konto,
// gemeinsam für „Passwort ändern“ und „E-Mail ändern“. Sonst ließe sich das Passwort mit einer gestohlenen Sitzung in Ruhe
// durchprobieren, denn der Login zählt hier nicht mit.
func (s *suite) testOwnPasswordLimit(t *testing.T) {
	const email, newEmail, takenEmail, password = "rateversuch@example.org", "rateversuch-neu@example.org", "chef@example.org", "passwort123"
	s.registerPlayer(t, "Rateversuch", email)
	player := s.loginPlayer(t, email)
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	changePassword := func(current string) response {
		return player.post(t, "/account/password", formValues("current_password", current, "password", password, "password_confirm", password))
	}
	changeEmail := func(current, address string) response {
		return player.post(t, "/account/email", formValues("current_password", current, "email", address, "email_confirm", address))
	}
	failFourTimes := func() string {
		return strings.Join([]string{changePassword("falsch1234").code(), changeEmail("falsch1234", newEmail).code(),
			changePassword("falsch1234").code(), changeEmail("falsch1234", newEmail).code()}, " ")
	}
	incidentCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind = 'account_password_blocked' AND user_id = $1", userID)
	}

	// ---------- Was zählt und was nicht ----------
	s.check(t, "Vier falsche Passwörter in beiden Formularen", "422 422 422 422", failFourTimes())
	s.check(t, "… vergebene Adresse mit richtigem Passwort setzt zurück", "422|1", func() string {
		answer := changeEmail(password, takenEmail)
		return answer.code() + "|" + has(answer.Body, "wird bereits verwendet")
	}())
	s.check(t, "… wieder vier falsche, dann das richtige", "422 422 422 422|303", failFourTimes()+"|"+changePassword(password).code())
	s.check(t, "Volllast zählt nicht als Fehlversuch", "503|1 503|1 503|1 503|1 503|1", func() string {
		answers := make([]string, 5)
		for number := range answers {
			answers[number] = whileBusy(func() response { return changePassword(password) })
		}
		return strings.Join(answers, " ")
	}())
	s.check(t, "… und kein Vorfall", "0", incidentCount())

	// ---------- Sperre ----------
	s.check(t, "Fünf falsche Passwörter", "422 422 422 422|422", failFourTimes()+"|"+changePassword("falsch1234").code())
	const blockedMessage = "Zu viele Fehlversuche. Bitte versuche es in einigen Minuten erneut."
	blockedPassword, blockedEmail := changePassword(password), changeEmail(password, newEmail)
	s.check(t, "Sechster Versuch: gesperrt, auch mit dem richtigen Passwort und im anderen Formular", "429|1|429|1",
		blockedPassword.code()+"|"+has(blockedPassword.Body, blockedMessage)+"|"+blockedEmail.code()+"|"+has(blockedEmail.Body, blockedMessage))
	withHTMX := player.postHTMX(t, "/account/email", formValues("current_password", password, "email", newEmail, "email_confirm", newEmail))
	s.check(t, "… mit HTMX: Feldfehler am Passwort", "200|1|0", withHTMX.code()+"|"+has(withHTMX.Body, blockedMessage)+"|"+has(withHTMX.Body, "<html"))
	s.check(t, "… Adresse unverändert, der Login geht noch", email+"|303", s.queryText(t, "SELECT email FROM users WHERE id = $1", userID)+"|"+
		s.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code())

	// ---------- Admin → Sicherheit ----------
	s.check(t, "Ein Vorfall, Sperre auf der Seite mit dem Konto", "1|1", incidentCount()+"|"+
		s.hasBlock(t, s.adminClient, "Passwortabfrage im Konto", "5 Fehlversuche", "Rateversuch"))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, "Passwortabfrage im Konto", "Rateversuch"), nil)
	s.check(t, "… aufgehoben: geht wieder", "0|303", s.hasBlock(t, s.adminClient, "Passwortabfrage im Konto", "Rateversuch")+"|"+
		changeEmail(password, newEmail).code())
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}
