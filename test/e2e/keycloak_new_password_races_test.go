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

	"respawn/internal/auth"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/linktoken"
)

// Teil des Bereichs „Keycloak“: was gleichzeitig mit dem neuen Passwort für ein unverknüpftes Team-Mitglied geschieht (siehe
// keycloak_new_password_test.go), und wann das Passwort in Keycloak unberührt bleiben muss.

// countPasswordResets führt action aus und liefert ihr Ergebnis und wie oft Keycloak dabei ein Passwort bekommen sollte: „200|1“. Beim
// ersten Mal läuft vorher onFirst (nil = nichts).
func countPasswordResets(fake *keycloaktest.Server, onFirst func(), action func() string) string {
	var mutex sync.Mutex
	count := 0
	fake.BeforePasswordReset(func() {
		mutex.Lock()
		count++
		isFirst := count == 1
		mutex.Unlock()
		if isFirst && onFirst != nil {
			onFirst()
		}
	})
	defer fake.BeforePasswordReset(nil)
	result := action()
	mutex.Lock()
	defer mutex.Unlock()
	return fmt.Sprintf("%s|%d", result, count)
}

// testNewPasswordWhileLinked verknüpft das Konto, nachdem Keycloak das neue Passwort bekommen hat und bevor es hier gespeichert ist.
func (s *suite) testNewPasswordWhileLinked(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.saveKeycloakSettings(t, fake, true, false)
	defer s.removeReturningMembers(t)
	link := func(member *returningMember, subject string) func() {
		return func() { s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", member.id, subject) }
	}

	for _, keepsLocalPasswords := range []bool{false, true} {
		s.saveKeycloakSettings(t, fake, true, keepsLocalPasswords)
		for _, isOfKeycloakUser := range []bool{false, true} {
			member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuDabei%t%t", keepsLocalPasswords, isOfKeycloakUser), true, true)
			token, ofKeycloakUser := member.openLinks(t)
			if isOfKeycloakUser {
				token = ofKeycloakUser
			}
			s.check(t, fmt.Sprintf("Passwort-Link (des Keycloak-Nutzers: %t), währenddessen verknüpft (lokale Kopien: %t): Keycloak bekommt es nur einmal, Kopie und Sitzung folgen",
				isOfKeycloakUser, keepsLocalPasswords), fmt.Sprintf("200|1|true|%t|%s|true|0", keepsLocalPasswords, returnerNewPassword),
				countPasswordResets(fake, link(member, member.subject), func() string { return member.redeem(t, token).code() })+"|"+
					member.state(t)+"|"+member.sessionCount(t))
			s.check(t, "… Login neu|Keycloak alt|lokal alt", onlyNewIsValid, member.logins(t))
		}

		managed := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuDabeiAdmin%t", keepsLocalPasswords), true, true)
		s.check(t, fmt.Sprintf("Nutzerverwaltung, währenddessen verknüpft (lokale Kopien: %t): inzwischen geändert, das neue Passwort gilt aber schon", keepsLocalPasswords),
			"409|1|1|true|true|"+returnerNewPassword+"|true|"+onlyNewIsValid,
			countPasswordResets(fake, link(managed, managed.subject), func() string { return codeAndOutdated(managed.saveNewPassword(t)) })+"|"+
				managed.state(t)+"|"+managed.logins(t))
	}

	// Mit einem anderen Keycloak-Konto verknüpft: Dort entscheidet sich die Anmeldung, also muss das Passwort auch dorthin
	other := s.newReturningMember(t, fake, teamRoleID, "KcNeuDabeiAnderes", true, true)
	otherSubject := fake.AddUser(keycloaktest.User{Email: "kcneu-anderes@example.org", Password: returnerKeycloakPassword, IsEnabled: true, IsEmailVerified: true})
	token, _ := other.openLinks(t)
	result := countPasswordResets(fake, link(other, otherSubject), func() string { return other.redeem(t, token).code() })
	otherUser, _ := fake.User(otherSubject)
	s.check(t, "Passwort-Link, währenddessen mit einem anderen Keycloak-Konto verknüpft: auch dieses bekommt das neue", "200|2|"+returnerNewPassword,
		result+"|"+otherUser.Password)
}

// beforeHashingPause lässt einem Vorgang Zeit für alles, was er vor dem Hashen tut. Verlangt wird, dass dort nichts entschieden wird, was
// sich beim Warten ändern kann. Reichte die Pause einmal nicht, bliebe nur ein solcher Fehler unentdeckt; rot wird davon nichts.
const beforeHashingPause = 200 * time.Millisecond

// whileHashing löst einen Link ein und führt change aus, sobald er beansprucht ist und das Einlösen auf einen Platz zum Hashen wartet.
func (s *suite) whileHashing(t *testing.T, member *returningMember, token string, change func()) response {
	t.Helper()
	release := auth.HoldPasswordChecks()
	answered := make(chan response, 1)
	go func() { answered <- member.redeem(t, token) }()
	isClaimed := false
	for deadline := time.Now().Add(lockWaitTimeout); !isClaimed && time.Now().Before(deadline); time.Sleep(lockPollInterval) {
		isClaimed = s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE token_hash = $1 AND used_at IS NOT NULL", linktoken.Hash(token)) == "1"
	}
	time.Sleep(beforeHashingPause)
	s.check(t, "Link beansprucht, das Hashen wartet noch", "1|0", boolText(isClaimed)+"|"+strconv.Itoa(len(answered)))
	change()
	release()
	return <-answered
}

// testNewPasswordOutdated ändert das Konto, bevor Keycloak das Passwort bekommt. Verglichen wird erst nach dem Hashen, Keycloak bleibt unberührt.
func (s *suite) testNewPasswordOutdated(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeReturningMembers(t)
	moved := s.newReturningMember(t, fake, teamRoleID, "KcNeuWarteAdresse", true, true)
	token, _ := moved.openLinks(t)
	s.check(t, "Adresse wechselt, während das Hashen wartet: 409, Keycloak unberührt", "409|1|0|"+returnerKeycloakPassword,
		countPasswordResets(fake, nil, func() string {
			return codeAndMessage(s.whileHashing(t, moved, token, func() { s.exec(t, "UPDATE users SET email = 'neu-' || email WHERE id = $1", moved.id) }),
				resetAddressMessage)
		})+"|"+moved.passwordInKeycloak())

	left := s.newReturningMember(t, fake, teamRoleID, "KcNeuWarteRolle", true, true)
	token, _ = left.openLinks(t)
	s.check(t, "Team-Rolle entzogen, während das Hashen wartet: nur hier gespeichert, Keycloak unberührt", "200|0|"+returnerKeycloakPassword+"|"+onlyNewIsValid,
		countPasswordResets(fake, nil, func() string { return s.whileHashing(t, left, token, func() { left.leaveTeam(t) }).code() })+
			"|"+left.passwordInKeycloak()+"|"+left.logins(t))

	// Der Link eines Keycloak-Nutzers beweist nur die Adresse, an die er ging, und nur, solange sie dort bestätigt ist
	for number, change := range []struct {
		name string
		run  func(*returningMember)
	}{
		{"die Bestätigung der Adresse wird in Keycloak entzogen", func(member *returningMember) { fake.SetEmailVerified(member.subject, false) }},
		{"die Adresse wechselt in Keycloak", func(member *returningMember) { fake.SetEmail(member.subject, "anders-"+member.email) }},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuWarteLink%d", number), true, true)
		before := member.stored(t)
		_, token := member.openLinks(t)
		result := countPasswordResets(fake, nil, func() string {
			return codeAndMessage(s.whileHashing(t, member, token, func() { change.run(member) }), resetForbiddenMessage)
		})
		s.check(t, "Link des Keycloak-Nutzers, "+change.name+", während das Hashen wartet: abgelehnt, hier und dort nichts geändert",
			"403|1|0|"+returnerKeycloakPassword+"|true", fmt.Sprintf("%s|%s|%t", result, member.passwordInKeycloak(), member.stored(t) == before))
	}

	// Die Nutzerverwaltung: Das Formular ist noch aktuell, wenn das Warten beginnt
	changer := s.newOwnEmailChanger(t)
	for number, change := range []struct{ name, sql, want string }{
		{"jemand das Konto speichert", "UPDATE users SET updated_at = now() + interval '1 second' WHERE id = $1", auth.ErrChanged.Error()},
		{"das Konto mit einem anderen Keycloak-Konto verknüpft wird", "UPDATE users SET keycloak_subject = 'kcneu-fremd' WHERE id = $1", auth.ErrChanged.Error()},
		{"die Team-Rolle entzogen wird", "DELETE FROM user_roles WHERE user_id = $1", "ok"},
		{"die Bestätigung der Adresse entzogen wird", "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", "ok"},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuVeraltet%d", number), true, true)
		user, err := changer.accounts.GetUser(context.Background(), member.id)
		if err != nil {
			t.Fatalf("konto laden: %v", err)
		}
		release := auth.HoldPasswordChecks()
		s.check(t, "Nutzerverwaltung, das Hashen wartet noch, als "+change.name+": Keycloak unberührt", "0|"+change.want+"|0|"+returnerKeycloakPassword,
			countPasswordResets(fake, nil, func() string {
				saved := make(chan string, 1)
				go func() {
					_, err := changer.service.UpdateUser(context.Background(), user, user.UpdatedAt,
						auth.UserInput{Profile: user.Profile, IsActive: true, Password: returnerNewPassword}, false, "")
					saved <- outcomeOf(err)
				}()
				time.Sleep(beforeHashingPause)
				finishedCount := strconv.Itoa(len(saved))
				s.exec(t, change.sql, member.id)
				release()
				return finishedCount + "|" + <-saved
			})+"|"+member.passwordInKeycloak())
	}
}

// testNewPasswordKeepsKeycloak sind die Gegenproben: Wer nicht verknüpft wird, bekommt sein neues Passwort nur hier.
func (s *suite) testNewPasswordKeepsKeycloak(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.saveKeycloakSettings(t, fake, true, false)
	defer s.removeReturningMembers(t)
	save := func(member *returningMember) string { return member.saveNewPassword(t).code() }
	redeem := func(member *returningMember) string {
		token, _ := member.openLinks(t)
		return member.redeem(t, token).code()
	}
	redeemOfKeycloakUser := func(member *returningMember) string {
		_, token := member.openLinks(t)
		return member.redeem(t, token).code()
	}
	leaveTeam := func(member *returningMember) { member.leaveTeam(t) }
	loseVerification := func(member *returningMember) { fake.SetEmailVerified(member.subject, false) }
	giveAway := func(member *returningMember) {
		owner := "kcneu-besitzer-" + member.email
		s.registerPlayer(t, "Besitzer "+member.nickname, owner)
		s.giveRole(t, owner, teamRoleID)
		s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE email = $1", owner, member.subject)
	}
	useKelvinSign := func(member *returningMember) {
		member.email = strings.Replace(member.email, "k", "\u212a", 1)
		s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", member.id, member.email)
	}

	const onlyNewAnswers = "|0|" + returnerKeycloakPassword + "|303|401"
	for number, test := range []struct {
		name    string
		prepare func(*returningMember)
		change  func(*returningMember) string
		want    string // Ergebnis|wie oft Keycloak ein Passwort bekam|Passwort dort|Login neu|Login lokal alt
	}{
		{"Teilnehmer, Nutzerverwaltung", leaveTeam, func(member *returningMember) string {
			return member.save(t, "is_active", "on", "password", returnerNewPassword).code()
		}, "303" + onlyNewAnswers},
		{"Teilnehmer, Passwort-Link", leaveTeam, redeem, "200" + onlyNewAnswers},
		{"Teilnehmer, Link des Keycloak-Nutzers", leaveTeam, redeemOfKeycloakUser, "200" + onlyNewAnswers},
		{"Team-Rolle entzogen und neues Passwort zugleich", nil, func(member *returningMember) string {
			return member.save(t, "is_active", "on", "password", returnerNewPassword).code()
		}, "303" + onlyNewAnswers},
		{"Unbestätigte Adresse, Nutzerverwaltung", func(member *returningMember) {
			s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", member.id)
		}, save, "303" + onlyNewAnswers},
		{"Adresse in Keycloak unbestätigt, Nutzerverwaltung", loseVerification, save, "303" + onlyNewAnswers},
		{"Adresse in Keycloak unbestätigt, Passwort-Link", loseVerification, redeem, "200" + onlyNewAnswers},
		{"Keycloak-Konto eines anderen, Nutzerverwaltung", giveAway, save, "303" + onlyNewAnswers},
		{"Keycloak-Konto eines anderen, Passwort-Link", giveAway, redeem, "200" + onlyNewAnswers},
		{"Nur ähnliche Adresse in Keycloak, Nutzerverwaltung", useKelvinSign, save, "303" + onlyNewAnswers},
		{"Nur ähnliche Adresse in Keycloak, Passwort-Link", useKelvinSign, redeem, "200" + onlyNewAnswers},
		{"Eigenes „Passwort ändern“", nil, func(member *returningMember) string {
			// Die Sitzung stammt aus der Zeit vor der Team-Rolle
			return member.session.post(t, "/account/password", newPasswordForm(returnerLocalPassword, returnerNewPassword)).code()
		}, "303" + onlyNewAnswers},
		{"Neue Adresse und neues Passwort zugleich", nil, func(member *returningMember) string {
			member.email = "neu-" + member.email
			return member.saveNewPassword(t).code()
		}, "303" + onlyNewAnswers},
		{"Vergebener Nickname", nil, func(member *returningMember) string {
			member.nickname = "KcNeuGegen0"
			return codeAndMessage(member.saveNewPassword(t), "Dieser Nickname ist bereits vergeben.")
		}, "422|1|0|" + returnerKeycloakPassword + "|401|303"},
		{"Veraltetes Formular", nil, func(member *returningMember) string {
			version := s.adminClient.formVersion(t, member.adminPath())
			s.exec(t, "UPDATE users SET updated_at = now() + interval '1 second' WHERE id = $1", member.id)
			return codeAndOutdated(s.adminClient.post(t, member.adminPath(), withValues(profileForm(member.nickname, member.email), "is_active", "on",
				"roles", teamRoleID, "password", returnerNewPassword, "form_version", version)))
		}, "409|1|0|" + returnerKeycloakPassword + "|401|303"},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuGegen%d", number), true, true)
		if test.prepare != nil {
			test.prepare(member)
		}
		result := countPasswordResets(fake, nil, func() string { return test.change(member) }) + "|" + member.passwordInKeycloak()
		s.check(t, "Keycloak bleibt unberührt: "+test.name, test.want, result+"|"+member.login(t, returnerNewPassword)+"|"+member.login(t, returnerLocalPassword))
	}
}
