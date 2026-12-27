//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Ein unverknüpftes Team-Mitglied bekommt ein neues Passwort und wird danach mit einem Keycloak-Konto
// verknüpft, das schon ein anderes hat (#242). Ab dem Verknüpfen entscheidet Keycloak, also muss das neue vorher dort sein. Was dabei
// scheitern kann, steht in keycloak_new_password_failures_test.go, Gleichzeitiges und die Gegenproben in keycloak_new_password_races_test.go.

// Die drei Passwörter eines returningMember: das lokale, das alte in Keycloak und das neue.
const (
	returnerLocalPassword    = "passwort123"
	returnerKeycloakPassword = "in-keycloak1"
	returnerNewPassword      = "neuespw123"
)

// returnerLocalHash ist der Hash von returnerLocalPassword, einmal für alle Konten berechnet.
var returnerLocalHash = sync.OnceValue(func() string {
	hash, err := bcrypt.GenerateFromPassword([]byte(returnerLocalPassword), 12)
	if err != nil {
		panic(err)
	}
	return string(hash)
})

// returningMember ist ein unverknüpftes Team-Mitglied mit einer Sitzung. Seine Adresse gehört auch einem Keycloak-Konto mit einem anderen Passwort.
type returningMember struct {
	*movingMember
	subject string
	session *client
}

// newReturningMember legt beide Konten an. Die Adresse ist in Keycloak bestätigt, hier nur mit isConfirmed. Ein gesperrtes Keycloak-Konto
// (isEnabled false) hat, wer das Team einmal verlassen hat. nickname beginnt mit KcNeu, so räumt removeReturningMembers auf.
func (s *suite) newReturningMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string, isConfirmed, isEnabled bool) *returningMember {
	t.Helper()
	email := strings.ToLower(nickname) + "@example.org"
	// Ohne die Seite zum Registrieren: Die vielen Konten kosteten sonst je eine Berechnung des Hashs
	s.exec(t, `INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city, birth_date, password_hash)
		VALUES ($1, $2, 'Neu', 'Verknüpft', 'Weg 1', '12345', 'Ort', '1995-04-12', $3)`, nickname, email, returnerLocalHash())
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT u.id, r.id FROM users u, roles r WHERE u.email = $1 AND r.is_default AND NOT r.is_superuser", email)
	session := s.loginPlayer(t, email) // vor der Rolle, sonst zöge das Konto dabei um
	s.giveRole(t, email, teamRoleID)
	if isConfirmed {
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", email)
	}
	subject := fake.AddUser(keycloaktest.User{Email: email, Password: returnerKeycloakPassword, IsEnabled: isEnabled, IsEmailVerified: true})
	return &returningMember{subject: subject, session: session, movingMember: &movingMember{suite: s, fake: fake, nickname: nickname, email: email,
		teamRoleID: teamRoleID, id: s.lockID(t, "SELECT id FROM users WHERE email = $1", email)}}
}

// removeReturningMembers löscht die Konten und die Links der Keycloak-Nutzer. lower macht auch aus dem Kelvin-Zeichen einer Adresse ein k.
func (s *suite) removeReturningMembers(t *testing.T) {
	s.exec(t, "DELETE FROM users WHERE lower(email) LIKE '%kcneu%@example.org'")
	s.exec(t, "DELETE FROM password_reset_tokens WHERE lower(email) LIKE '%kcneu%@example.org'")
}

// leaveTeam nimmt dem Mitglied die Team-Rolle, ohne dass ein Abgleich folgt.
func (member *returningMember) leaveTeam(t *testing.T) {
	member.suite.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2::bigint", member.id, member.teamRoleID)
}

// save sendet das Formular der Nutzerverwaltung ohne HTMX: 303 bei Erfolg, 422 bei einem Feldfehler. changes ergänzt Felder.
func (member *returningMember) save(t *testing.T, changes ...string) response {
	return member.suite.adminClient.saveLoadedPage(t, member.adminPath(), withValues(profileForm(member.nickname, member.email), changes...))
}

// saveNewPassword speichert das neue Passwort zusammen mit der Team-Rolle.
func (member *returningMember) saveNewPassword(t *testing.T) response {
	return member.save(t, "is_active", "on", "roles", member.teamRoleID, "password", returnerNewPassword)
}

// adminPath ist die Seite des Kontos in der Nutzerverwaltung.
func (member *returningMember) adminPath() string {
	return "/admin/users/" + strconv.FormatInt(member.id, 10)
}

// openLinks öffnet einen Passwort-Link des Kontos und einen seines Keycloak-Nutzers.
func (member *returningMember) openLinks(t *testing.T) (ofAccount, ofKeycloakUser string) {
	return member.suite.openResetLink(t, strconv.FormatInt(member.id, 10), "", member.email), member.suite.openResetLink(t, "", member.subject, member.email)
}

// redeem löst einen Link mit dem neuen Passwort ein.
func (member *returningMember) redeem(t *testing.T, token string) response {
	return member.suite.anonymous.post(t, "/account/reset-password",
		formValues("token", token, "password", returnerNewPassword, "password_confirm", returnerNewPassword))
}

// logins meldet das Mitglied mit dem neuen, dem alten Keycloak- und dem alten lokalen Passwort an: „303|401|401“.
func (member *returningMember) logins(t *testing.T) string {
	return member.login(t, returnerNewPassword) + "|" + member.login(t, returnerKeycloakPassword) + "|" + member.login(t, returnerLocalPassword)
}

// sessionCount liefert die Zahl der Sitzungen.
func (member *returningMember) sessionCount(t *testing.T) string {
	return member.suite.queryText(t, "SELECT count(*) FROM sessions WHERE user_id = $1", member.id)
}

// onlyNewIsValid ist, was logins liefert, wenn nur das neue Passwort gilt.
const onlyNewIsValid = "303|401|401"

// testNewPasswordOnLink geht die drei Wege: Nutzerverwaltung, Passwort-Link des Kontos und der seines Keycloak-Nutzers.
func (s *suite) testNewPasswordOnLink(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.saveKeycloakSettings(t, fake, true, false)
	defer s.removeReturningMembers(t)
	const isLinked = "true|true|" + returnerNewPassword + "|true"

	for _, keepsLocalPasswords := range []bool{false, true} {
		s.saveKeycloakSettings(t, fake, true, keepsLocalPasswords)
		suffix := fmt.Sprintf(" (lokale Kopien: %t)", keepsLocalPasswords)

		// ---------- Zurück ins Team mit neuem Passwort, in einem Speichern ----------
		returner := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuRueck%t", keepsLocalPasswords), true, false)
		returner.leaveTeam(t)
		s.check(t, "Nutzerverwaltung: Team-Rolle und neues Passwort zusammen: gleich verknüpft, das neue ist in Keycloak, Sitzung beendet"+suffix,
			"303|"+isLinked+"|0", returner.saveNewPassword(t).code()+"|"+returner.state(t)+"|"+returner.sessionCount(t))
		s.check(t, "… Login neu|Keycloak alt|lokal alt", onlyNewIsValid, returner.logins(t))

		// ---------- Passwort-Link ----------
		// Eine bestätigte Adresse löst keinen Abgleich aus: Verknüpft wird das Konto dann erst später. Ob das Keycloak-Konto aktiv ist,
		// hat mit den lokalen Kopien nichts zu tun
		for _, link := range []struct {
			name                   string
			isOfKeycloakUser       bool
			isConfirmed, isEnabled bool
		}{
			{"Link des Kontos", false, false, true},
			{"Link des Kontos", false, false, false},
			{"Link des Kontos", false, true, true},
			{"Link des Kontos", false, true, false},
			{"Link des Keycloak-Nutzers", true, false, true},
			{"Link des Keycloak-Nutzers", true, true, true},
		} {
			if keepsLocalPasswords && !link.isEnabled {
				continue
			}
			member := s.newReturningMember(t, fake, teamRoleID,
				fmt.Sprintf("KcNeuLink%t%t%t%t", keepsLocalPasswords, link.isOfKeycloakUser, link.isConfirmed, link.isEnabled), link.isConfirmed, link.isEnabled)
			token, ofKeycloakUser := member.openLinks(t)
			if link.isOfKeycloakUser {
				token = ofKeycloakUser
			}
			want := isLinked
			if link.isConfirmed {
				want = fmt.Sprintf("false|true|%s|%t", returnerNewPassword, link.isEnabled)
			}
			name := fmt.Sprintf("%s, Adresse bestätigt: %t, Keycloak-Konto aktiv: %t%s", link.name, link.isConfirmed, link.isEnabled, suffix)
			s.check(t, name+": das neue ist in Keycloak, Sitzung beendet", "200|"+want+"|0",
				member.redeem(t, token).code()+"|"+member.state(t)+"|"+member.sessionCount(t))
			member.saveAsAdmin(t, "")
			s.check(t, "… nach dem nächsten Abgleich verknüpft, Login neu|Keycloak alt|lokal alt", isLinked+"|"+onlyNewIsValid,
				member.state(t)+"|"+member.logins(t))
		}
	}
}

// testNewPasswordLinkedLater verknüpft erst, nachdem der Weg mit dem neuen Passwort vorbei ist: nach einem vollen Lauf, der die
// Synchronisation hält, und beim Entsperren. Dann kennt niemand mehr das Passwort.
func (s *suite) testNewPasswordLinkedLater(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.saveKeycloakSettings(t, fake, true, false)
	defer s.removeReturningMembers(t)
	const isLinked = "true|true|" + returnerNewPassword + "|true"

	// ---------- Während eines vollen Laufs ----------
	s.saveKeycloakSyncSettings(t, fake, true)
	saved := s.newReturningMember(t, fake, teamRoleID, "KcNeuLaufAdmin", true, false)
	redeemed := s.newReturningMember(t, fake, teamRoleID, "KcNeuLaufLink", false, false)
	saved.leaveTeam(t)
	token, _ := redeemed.openLinks(t)
	reached, release := fake.BlockUserList()
	defer release()
	isRunDone := make(chan struct{})
	go func() {
		defer close(isRunDone)
		s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
	}()
	select {
	case <-reached:
	case <-isRunDone:
		t.Fatal("der volle lauf endet, ohne die nutzer zu lesen")
	case <-time.After(10 * time.Second):
		t.Fatal("der volle lauf liest die nutzer nicht")
	}
	s.check(t, "Neues Passwort während eines vollen Laufs, Nutzerverwaltung: gespeichert, noch nicht verknüpft", "303|false",
		saved.saveNewPassword(t).code()+"|"+strings.Split(saved.state(t), "|")[0])
	s.check(t, "… Passwort-Link: ebenso", "200|false", redeemed.redeem(t, token).code()+"|"+strings.Split(redeemed.state(t), "|")[0])
	release()
	<-isRunDone
	for _, member := range []*returningMember{saved, redeemed} {
		s.check(t, member.nickname+": nach dem Lauf verknüpft, Login neu|Keycloak alt|lokal alt", isLinked+"|"+onlyNewIsValid,
			member.state(t)+"|"+member.logins(t))
	}
	s.saveKeycloakSyncSettings(t, fake, false)

	// ---------- Gesperrtes Mitglied ----------
	locked := s.newReturningMember(t, fake, teamRoleID, "KcNeuGesperrt", true, false)
	s.check(t, "Gesperrtes Mitglied bekommt ein neues Passwort: in Keycloak neu, nicht verknüpft, dort weiter gesperrt",
		"303|false|true|"+returnerNewPassword+"|false", locked.save(t, "roles", teamRoleID, "password", returnerNewPassword).code()+"|"+locked.state(t))
	locked.saveAsAdmin(t, "")
	s.check(t, "… entsperrt: verknüpft, Login neu|Keycloak alt|lokal alt", isLinked+"|"+onlyNewIsValid, locked.state(t)+"|"+locked.logins(t))
}

// testOldKeycloakPasswordWins hält fest, was bewusst offen ist: Das neue Passwort kommt zuerst, verknüpft wird später durch etwas
// anderes. Vorher darf Respawn das Passwort in Keycloak nicht setzen, weil die Adresse nicht bewiesen ist oder das Konto nicht ins Team
// gehört, und beim Verknüpfen kennt es das neue nicht mehr. Dann gilt das aus Keycloak.
func (s *suite) testOldKeycloakPasswordWins(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeReturningMembers(t)
	const isLinked, onlyKeycloakIsValid = "true|true|" + returnerKeycloakPassword + "|true", "401|303|401"

	unconfirmed := s.newReturningMember(t, fake, teamRoleID, "KcNeuOffenAdresse", false, false)
	unconfirmed.leaveTeam(t)
	s.check(t, "Offen: Rückkehrer mit unbestätigter Adresse, neues Passwort: nur hier", "303|false|true|"+returnerKeycloakPassword+"|false",
		unconfirmed.saveNewPassword(t).code()+"|"+unconfirmed.state(t))
	s.check(t, "… danach als bestätigt markiert: verknüpft", unconfirmed.adminPath()+"|"+isLinked,
		s.markEmailConfirmed(t, strconv.FormatInt(unconfirmed.id, 10)).header("HX-Redirect")+"|"+unconfirmed.state(t))
	s.check(t, "… es gilt das alte aus Keycloak, Login neu|Keycloak alt|lokal alt", onlyKeycloakIsValid, unconfirmed.logins(t))

	participant := s.newReturningMember(t, fake, teamRoleID, "KcNeuOffenRolle", true, false)
	participant.leaveTeam(t)
	s.check(t, "Offen: Teilnehmer ändert sein Passwort: nur hier, hier gilt das neue", "303|false|true|"+returnerKeycloakPassword+"|false|303|401",
		participant.session.post(t, "/account/password", newPasswordForm(returnerLocalPassword, returnerNewPassword)).code()+"|"+participant.state(t)+
			"|"+participant.login(t, returnerNewPassword)+"|"+participant.login(t, returnerLocalPassword))
	participant.saveAsAdmin(t, "")
	s.check(t, "… bekommt später nur die Team-Rolle: verknüpft, es gilt das alte aus Keycloak", isLinked+"|"+onlyKeycloakIsValid,
		participant.state(t)+"|"+participant.logins(t))
}
