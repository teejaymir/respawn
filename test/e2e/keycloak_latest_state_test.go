//go:build e2e

package e2e

import (
	"net/http"
	"strconv"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Zwischen einer Antwort von Keycloak und dem Speichern ändert jemand die Adresse oder verknüpft das Konto (#243).
// Respawn sieht dann noch einmal nach, statt die alte Antwort zu verwenden.

// testLatestState braucht die Anbindung ohne Abgleich und ohne lokale Kopien.
func (s *suite) testLatestState(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kcstand%@example.org'")
	defer s.removeReturningMembers(t)
	s.testAddressChangeDuringLogin(t, fake, teamRoleID, interruption)
	s.testLinkDuringKeycloakUserReset(t, fake, teamRoleID, interruption)
}

// testAddressChangeDuringLogin: In Keycloak steht eine andere Adresse, der Login damit übernimmt sie. Die Antwort auf den Login kann aber älter sein
// als die letzte Änderung.
func (s *suite) testAddressChangeDuringLogin(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	number := 0
	// newMember legt ein verknüpftes Mitglied an, dessen Adresse in Keycloak schon „zwei-…“ ist
	newMember := func() (member *verifiedEmailMember, second, third string) {
		number++
		member = s.newVerifiedEmailMember(t, fake, teamRoleID, "KcStand"+strconv.Itoa(number))
		second, third = "zwei-"+member.email, "drei-"+member.email
		fake.SetEmail(member.subject, second)
		return member, second, third
	}
	path := func(member *verifiedEmailMember) string { return "/users/" + member.subject }

	// ---------- Gegenprobe ----------
	member, second, _ := newMember()
	s.check(t, "Login mit der Adresse aus Keycloak: übernommen und bestätigt", "303|"+second+" true|"+second+" true", member.login(t, second)+"|"+member.state(t))

	// ---------- Neuere Adresse auf beiden Seiten ----------
	member, second, third := newMember()
	interruption.set(http.MethodPost, "/token", true, func() { member.saveAsAdmin(t, third, "") })
	s.check(t, "Adresse nach der Antwort auf den Login geändert: Beide Seiten behalten die neueste", "303|"+third+" false|"+third+" false",
		member.login(t, second)+"|"+member.state(t))

	member, second, third = newMember()
	logLengthBefore := len(appLog.String())
	interruption.set(http.MethodGet, path(member), true, func() { member.saveAsAdmin(t, third, "") })
	s.check(t, "… erst nach der zweiten Frage geändert: ebenso", "303|"+third+" false|"+third+" false", member.login(t, second)+"|"+member.state(t))
	s.check(t, "… und nichts gilt als übernommen", "0", has(appLog.String()[logLengthBefore:], "e-mail address adopted from keycloak"))

	member, second, third = newMember()
	interruption.set(http.MethodGet, path(member), true, func() {
		member.saveAsAdmin(t, third, "")
		s.exec(t, "UPDATE users SET is_active = false WHERE id = $1", member.id)
	})
	s.check(t, "… und das Konto dabei gesperrt: abgelehnt", "401", member.login(t, second))

	member, second, _ = newMember()
	interruption.set(http.MethodGet, path(member), true, func() {
		otherSubject := fake.AddUser(keycloaktest.User{Email: "anders-" + member.email, IsEnabled: true, IsEmailVerified: true})
		s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", member.id, otherSubject)
	})
	s.check(t, "… stattdessen an ein anderes Keycloak-Konto gehängt: Die Adresse des alten wird nicht übernommen", "303|"+second+" true|"+member.email+" true",
		member.login(t, second)+"|"+member.state(t))

	// ---------- Bestätigt ist nur, was die zweite Antwort bestätigt nennt ----------
	member, second, _ = newMember()
	interruption.set(http.MethodPost, "/token", true, func() { fake.SetEmailVerified(member.subject, false) })
	s.check(t, "Adresse ist inzwischen in Keycloak nicht mehr bestätigt: übernommen, aber hier auch nicht bestätigt", "303|"+second+" false|"+second+" false",
		member.login(t, second)+"|"+member.state(t))

	// ---------- Ohne brauchbare zweite Antwort gilt das Gespeicherte ----------
	member, second, _ = newMember()
	interruption.set(http.MethodPost, "/token", true, func() { fake.SetEmail(member.subject, "") })
	s.check(t, "Adresse inzwischen in Keycloak entfernt: Login klappt, hier bleibt die alte", "303| true|"+member.email+" true", member.login(t, second)+"|"+member.state(t))

	member, second, _ = newMember()
	interruption.set(http.MethodPost, "/token", true, func() { fake.SetAdminUnavailable(true) })
	code := member.login(t, second)
	fake.SetAdminUnavailable(false)
	s.check(t, "Admin-Schnittstelle fällt aus: Login klappt, hier bleibt die alte", "303|"+second+" true|"+member.email+" true", code+"|"+member.state(t))
	s.check(t, "… der nächste Login übernimmt sie", "303|"+second+" true|"+second+" true", member.login(t, second)+"|"+member.state(t))
}

// testLinkDuringKeycloakUserReset löst den Passwort-Link eines Keycloak-Nutzers ein. Er hat noch kein Passwort, das neue gehörte also nur hierher.
// Während Respawn danach fragt, wird das Konto verknüpft, und jetzt entscheidet Keycloak.
func (s *suite) testLinkDuringKeycloakUserReset(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	link := func(member *returningMember, subject string) {
		s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", member.id, subject)
	}
	newMember := func(suffix string) *returningMember {
		member := s.newReturningMember(t, fake, teamRoleID, "KcNeuStand"+suffix, true, true)
		fake.SetPassword(member.subject, "")
		return member
	}
	// redeemWhile löst den Link ein und führt linkAccount zwischen der Frage nach dem Passwort und der Antwort aus
	redeemWhile := func(member *returningMember, linkAccount func()) response {
		_, ofKeycloakUser := member.openLinks(t)
		interruption.set(http.MethodGet, "/users/"+member.subject+"/credentials", true, linkAccount)
		return member.redeem(t, ofKeycloakUser)
	}
	keycloakPassword := func(subject string) string {
		user, _ := fake.User(subject)
		return user.Password
	}

	same := newMember("Selbes")
	s.check(t, "Link eines Keycloak-Nutzers, das Konto dabei mit ihm verknüpft: Er wirkt, nur das neue Passwort gilt", "200|"+onlyNewIsValid+"|"+returnerNewPassword,
		redeemWhile(same, func() { link(same, same.subject) }).code()+"|"+same.logins(t)+"|"+keycloakPassword(same.subject))

	other := newMember("Anderes")
	otherSubject := fake.AddUser(keycloaktest.User{Email: "anders-" + other.email, Password: returnerKeycloakPassword, IsEnabled: true, IsEmailVerified: true})
	answer := redeemWhile(other, func() { link(other, otherSubject) })
	s.check(t, "… mit einem anderen verknüpft: später noch einmal, kein Passwort geändert", "503|1||"+returnerKeycloakPassword,
		codeAndMessage(answer, resetUnavailableMessage)+"|"+keycloakPassword(other.subject)+"|"+keycloakPassword(otherSubject))
	ofAccount, _ := other.openLinks(t)
	s.check(t, "… ein neuer Link des Kontos wirkt", "200|"+returnerNewPassword, other.redeem(t, ofAccount).code()+"|"+keycloakPassword(otherSubject))

	// Der zweite Blick prüft dasselbe wie der erste
	for _, testCase := range []struct {
		name, suffix string
		change       func(subject string)
	}{
		{"gesperrt", "Gesperrt", func(subject string) { fake.SetUserEnabled(subject, false) }},
		{"mit unbestätigter Adresse", "Unbestaetigt", func(subject string) { fake.SetEmailVerified(subject, false) }},
		{"mit einer anderen Adresse", "Adresse", func(subject string) { fake.SetEmail(subject, "kcneu-umgezogen@example.org") }},
	} {
		member := newMember(testCase.suffix)
		answer := redeemWhile(member, func() {
			link(member, member.subject)
			testCase.change(member.subject)
		})
		s.check(t, "… verknüpft, der Keycloak-Nutzer dabei "+testCase.name+": später noch einmal, er bekommt kein Passwort", "503|1|",
			codeAndMessage(answer, resetUnavailableMessage)+"|"+keycloakPassword(member.subject))
	}
}
