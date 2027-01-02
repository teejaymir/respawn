//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: „Passwort ändern“ und „E-Mail ändern“ bei einem verknüpften Konto, dessen Passwort noch nicht in Keycloak
// ist, etwa weil die Richtlinie dort es ablehnt. Keycloak sagt dann zu jedem Passwort Nein, obwohl das eingegebene stimmt.

const unmovedPassword = "passwort123"

// newUnmovedMember legt ein verknüpftes Mitglied mit dem Passwort unmovedPassword an, das Keycloak abgelehnt hat, samt Sitzung.
func (s *suite) newUnmovedMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string) (*movingMember, *client) {
	t.Helper()
	member := s.newMovingMember(t, fake, teamRoleID, nickname, true)
	fake.SetMinimumPasswordLength(20)
	defer fake.SetMinimumPasswordLength(0)
	session := s.loginPlayer(t, member.email)
	s.check(t, nickname+": verknüpft, Passwort noch nicht in Keycloak", "true|true||true", member.state(t))
	return member, session
}

// changeEmail ändert die eigene Adresse und merkt sich die neue, wenn es geklappt hat.
func (member *movingMember) changeEmail(t *testing.T, session *client, currentPassword, newEmail string) string {
	t.Helper()
	code := session.post(t, "/account/email", formValues("current_password", currentPassword, "email", newEmail, "email_confirm", newEmail)).code()
	if code == "303" {
		member.email = newEmail
	}
	return code
}

// testUnmovedPassword ändert Passwort und Adresse, solange nur Respawn das Passwort kennt.
func (s *suite) testUnmovedPassword(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcrest%@example.org'")
	const newPassword, longPassword = "neuespw123", "ein-ausreichend-langes-passwort"
	changePassword := func(session *client, currentPassword, newPassword string) string {
		return session.post(t, "/account/password", newPasswordForm(currentPassword, newPassword)).code()
	}

	// ---------- Die Richtlinie lehnt das Passwort ab ----------
	short, session := s.newUnmovedMember(t, fake, teamRoleID, "KcRestKurz")
	fake.SetMinimumPasswordLength(20)
	s.check(t, "Passwort noch nicht in Keycloak, falsches aktuelles: abgelehnt", "422|422",
		changePassword(session, "falsch1234", longPassword)+"|"+short.changeEmail(t, session, "falsch1234", "kcrest-falsch@example.org"))
	s.check(t, "… E-Mail ändern: hier und in Keycloak neu, das Passwort bleibt hier", "303|true|true||true",
		short.changeEmail(t, session, unmovedPassword, "kcrestkurz-neu@example.org")+"|"+short.state(t))
	s.check(t, "… zu kurzes neues Passwort: abgelehnt, das alte bleibt", "422|true|true||true",
		changePassword(session, unmovedPassword, newPassword)+"|"+short.state(t))
	s.check(t, "… Passwort ändern: das neue ist in Keycloak, hier ist keins mehr", "303|true|false|"+longPassword+"|true",
		changePassword(session, unmovedPassword, longPassword)+"|"+short.state(t))
	fake.SetMinimumPasswordLength(0)
	s.check(t, "… Login", "401|303", short.login(t, unmovedPassword)+"|"+short.login(t, longPassword))

	// ---------- Zählen, auch wenn die Admin-API ausfällt ----------
	counted, session := s.newUnmovedMember(t, fake, teamRoleID, "KcRestZaehler")
	fake.SetAdminUnavailable(true)
	s.check(t, "Admin-API fällt aus: richtiges Passwort 503, falsches 422", "503|422",
		changePassword(session, unmovedPassword, newPassword)+"|"+changePassword(session, "falsch1234", newPassword))
	fake.SetAdminUnavailable(false)
	for range 4 {
		changePassword(session, "falsch1234", newPassword)
	}
	s.check(t, "Fünf falsche aktuelle Passwörter: gesperrt, auch das richtige", "429|true|true||true",
		changePassword(session, unmovedPassword, newPassword)+"|"+counted.state(t))

	// ---------- Keycloak hat ein anderes: Das lokale ist veraltet ----------
	stale, session := s.newUnmovedMember(t, fake, teamRoleID, "KcRestAlt")
	fake.SetPassword(s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", stale.id), "in-keycloak1")
	s.check(t, "Keycloak hat ein anderes Passwort: das lokale gilt nicht, genau einmal neu gefragt", "422|2",
		interruption.checksDuring(func() string { return changePassword(session, unmovedPassword, newPassword) }))
	s.check(t, "… das aus Keycloak gilt", "303|true|false|"+newPassword+"|true", changePassword(session, "in-keycloak1", newPassword)+"|"+stale.state(t))

	// ---------- Ein Login bringt das Passwort währenddessen nach Keycloak ----------
	for number, moment := range []struct {
		name, method, pathSuffix string
		isAfterAnswer            bool
	}{
		{"nach dem Nein", http.MethodPost, "/token", true},
		{"vor der Frage nach einem Passwort", http.MethodGet, "/credentials", false},
	} {
		member, session := s.newUnmovedMember(t, fake, teamRoleID, fmt.Sprintf("KcRestLogin%d", number))
		login := ""
		interruption.set(moment.method, moment.pathSuffix, moment.isAfterAnswer, func() { login = member.login(t, unmovedPassword) })
		s.check(t, "Passwort ändern, ein Login bringt das alte "+moment.name+" nach Keycloak: keine falsche Ablehnung",
			"303|303|true|false|"+newPassword+"|true", changePassword(session, unmovedPassword, newPassword)+"|"+login+"|"+member.state(t))
	}
}

// testChangeAfterFirstLogin ändert Passwort und Adresse mit dem Stand von vor dem ersten Login, der das Konto verknüpft und das Passwort hier
// entfernt hat. Das eingegebene Passwort stimmt, also darf keine Ablehnung kommen.
func (s *suite) testChangeAfterFirstLogin(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, false)
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'kcerster%@example.org'")
	changer := s.newOwnEmailChanger(t)
	const newPassword = "neuespw123"
	for _, change := range []struct {
		name, nickname, wantPassword string
		run                          func(user auth.User) error
	}{
		{"Passwort ändern", "KcErsterPasswort", newPassword, func(user auth.User) error {
			return changer.service.ChangePassword(context.Background(), user, credentials.CurrentPassword{Password: unmovedPassword}, newPassword, "")
		}},
		{"E-Mail ändern", "KcErsterAdresse", unmovedPassword, func(user auth.User) error {
			return changer.service.ChangeOwnEmail(context.Background(), user, credentials.CurrentPassword{Password: unmovedPassword}, "neu-"+user.Email, "")
		}},
	} {
		member := s.newMovingMember(t, fake, teamRoleID, change.nickname, true)
		user, err := changer.accounts.GetUser(context.Background(), member.id)
		if err != nil {
			t.Fatalf("konto laden: %v", err)
		}
		s.check(t, change.name+": der erste Login zieht das Konto um", "303|true|false|"+unmovedPassword+"|true",
			member.login(t, unmovedPassword)+"|"+member.state(t))
		result := outcomeOf(change.run(user))
		member.email = s.queryText(t, "SELECT email FROM users WHERE id = $1", member.id)
		s.check(t, "… mit dem Stand davor: keine falsche Ablehnung, die Änderung landet in Keycloak", "ok|true|false|"+change.wantPassword+"|true",
			result+"|"+member.state(t))
		s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
	}
}

// testSessionsWithoutCopy lässt nach einem Wechsel in Keycloak die lokale Kopie scheitern. Das neue Passwort gilt dann schon, also müssen
// die Sitzungen trotzdem enden.
func (s *suite) testSessionsWithoutCopy(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	const newPassword = "neuespw123"
	member := s.newMovingMember(t, fake, teamRoleID, "KcOhneKopie", true)
	defer s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
	s.check(t, "Kopie scheitert: Vorbereitung, umgezogen mit Kopie", "303|true|true|"+unmovedPassword+"|true",
		member.login(t, unmovedPassword)+"|"+member.state(t))
	changer := s.newOwnEmailChanger(t)
	reports := 0
	changer.service.PasswordChanged.Add(func(context.Context, credentials.PasswordChange) error {
		reports++
		return nil
	})
	user, err := changer.accounts.GetUser(context.Background(), member.id)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}

	s.exec(t, fmt.Sprintf("ALTER TABLE users ADD CONSTRAINT e2e_copy CHECK (id <> %d OR password_hash = '%s')", member.id,
		s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", member.id)))
	defer s.exec(t, "ALTER TABLE users DROP CONSTRAINT e2e_copy")
	err = changer.service.ChangePassword(context.Background(), user, credentials.CurrentPassword{Password: unmovedPassword}, newPassword, "")
	s.check(t, "Neues Passwort in Keycloak, die lokale Kopie scheitert: gemeldet, die Sitzungen sind trotzdem beendet, der Hook kommt einmal", "true|1|0|true|true|"+newPassword+"|true",
		fmt.Sprintf("%t|%d|", err != nil && strings.Contains(err.Error(), "e2e_copy"), reports)+
			s.queryText(t, "SELECT count(*) FROM sessions WHERE user_id = $1", member.id)+"|"+member.state(t))
}
