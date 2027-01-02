//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Wann eine Adresse in Keycloak als bestätigt gilt. Andere Apps halten die Person dann für die
// Besitzerin der Adresse; eine geänderte darf es deshalb erst sein, wenn sie hier bestätigt ist. Trotzdem darf sich niemand
// aussperren: Ein verknüpftes Konto folgt beim Login auch einer unbestätigten Adresse.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/mail/mailtest"
)

// verifiedEmailMember ist ein verknüpftes Team-Mitglied mit dem Passwort passwort123.
type verifiedEmailMember struct {
	suite                        *suite
	fake                         *keycloaktest.Server
	nickname, id, subject, email string
	teamRoleID                   string
}

// newVerifiedEmailMember legt das Konto als Administrator an und markiert seine Adresse als bestätigt.
func (s *suite) newVerifiedEmailMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string) *verifiedEmailMember {
	t.Helper()
	member := &verifiedEmailMember{suite: s, fake: fake, nickname: nickname, email: strings.ToLower(nickname) + "@example.org", teamRoleID: teamRoleID}
	s.check(t, "Vorbereitung: "+member.email, "303", s.adminClient.post(t, "/admin/users", withValues(profileForm(nickname, member.email),
		"is_active", "on", "roles", teamRoleID, "password", "passwort123")).code())
	member.id = s.queryText(t, "SELECT id FROM users WHERE email = $1", member.email)
	member.subject = s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1", member.email)
	member.markConfirmed(t)
	s.check(t, "… verknüpft, auf beiden Seiten bestätigt", member.email+" true|"+member.email+" true", member.state(t))
	return member
}

// state liefert „Adresse und bestätigt in Keycloak|Adresse und bestätigt in Respawn“.
func (member *verifiedEmailMember) state(t *testing.T) string {
	keycloakUser, _ := member.fake.User(member.subject)
	return fmt.Sprintf("%s %t|", keycloakUser.Email, keycloakUser.IsEmailVerified) +
		member.suite.queryText(t, "SELECT email || ' ' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", member.id)
}

// markConfirmed drückt „Als bestätigt markieren“.
func (member *verifiedEmailMember) markConfirmed(t *testing.T) {
	member.suite.check(t, "„Als bestätigt markieren“: "+member.nickname, "/admin/users/"+member.id,
		member.suite.markEmailConfirmed(t, member.id).header("HX-Redirect"))
}

// login meldet sich mit dem Passwort passwort123 an und liefert den Status.
func (member *verifiedEmailMember) login(t *testing.T, email string) string {
	return member.suite.newClient(t).post(t, "/login", formValues("email", email, "password", "passwort123")).code()
}

// saveAsAdmin speichert das Nutzerformular mit neuer Adresse und auf Wunsch neuem Passwort.
func (member *verifiedEmailMember) saveAsAdmin(t *testing.T, email, password string) response {
	return member.suite.adminClient.saveLoaded(t, "/admin/users/"+member.id, withValues(profileForm(member.nickname, email),
		"is_active", "on", "roles", member.teamRoleID, "password", password))
}

// testKeycloakVerifiedEmail braucht die Anbindung ohne Abgleich und ohne lokale Kopien.
func (s *suite) testKeycloakVerifiedEmail(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	s.testChangedEmailUnverified(t, fake, teamRoleID)
	s.testRestoredEmailVerified(t, fake, teamRoleID)
	s.testFollowedEmail(t, fake, teamRoleID)
	s.testLoginWithOldEmail(t, fake, teamRoleID)
	s.testFreedEmail(t, fake, teamRoleID)
	s.testUnverifiedIdentityRefused(t, fake, teamRoleID)
	s.testLongSAddress(t, fake, teamRoleID)
	s.testEmailTakenMeanwhile(t, fake, teamRoleID)
	s.exec(t, "DELETE FROM users WHERE email LIKE 'kcbestaetigt%@example.org'")
}

// testChangedEmailUnverified prüft Ändern unter „Mein Konto“ und in der Nutzerverwaltung und das Bestätigen danach.
func (s *suite) testChangedEmailUnverified(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const ownEmail, adminEmail, capitalsEmail = "kcbestaetigt-eigen@example.org", "kcbestaetigt-admin@example.org", "KcBestaetigt-Admin@example.org"
	member := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt")
	owner := s.loginPlayer(t, member.email)
	changeOwn := func(email string) string {
		answer := owner.postHTMX(t, "/account/email", formValues("email", email, "email_confirm", email, "current_password", "passwort123"))
		return answer.code() + "|" + has(answer.header("HX-Trigger"), "E-Mail-Adresse ge")
	}

	s.check(t, "Eigene Adresse geändert: in Keycloak nicht mehr bestätigt, Login klappt", "200|1|"+ownEmail+" false|"+ownEmail+" false|303",
		changeOwn(ownEmail)+"|"+member.state(t)+"|"+member.login(t, ownEmail))
	member.markConfirmed(t)
	s.check(t, "… bestätigt: in Keycloak auch", ownEmail+" true|"+ownEmail+" true", member.state(t))
	s.check(t, "Admin ändert die Adresse: ebenso nicht mehr bestätigt", "200|"+adminEmail+" false|"+adminEmail+" false",
		member.saveAsAdmin(t, adminEmail, "").code()+"|"+member.state(t))
	member.markConfirmed(t)
	s.check(t, "Nur Groß- und Kleinschreibung geändert: bleibt bestätigt", "200|"+adminEmail+" true|"+capitalsEmail+" true",
		member.saveAsAdmin(t, capitalsEmail, "").code()+"|"+member.state(t))

	// Weicht die Adresse in Keycloak ab, darf „bestätigt“ nicht an der falschen landen
	fake.SetEmail(member.subject, "kcbestaetigt-fremd@example.org")
	fake.SetEmailVerified(member.subject, false)
	s.exec(t, "UPDATE users SET email = lower(email), email_confirmed_at = NULL WHERE id = $1", member.id)
	member.markConfirmed(t)
	s.check(t, "Andere Adresse in Keycloak: Bestätigen schickt die bestätigte mit", adminEmail+" true|"+adminEmail+" true", member.state(t))

	// Mit Abgleich setzt der volle Lauf „bestätigt“ nur für bestätigte Adressen
	s.saveKeycloakSyncSettings(t, fake, true)
	s.check(t, "Mit Abgleich geändert: nicht bestätigt", "200|"+ownEmail+" false|"+ownEmail+" false", member.saveAsAdmin(t, ownEmail, "").code()+"|"+member.state(t))
	s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
	s.check(t, "… auch nach dem vollen Lauf", ownEmail+" false|"+ownEmail+" false", member.state(t))
	s.saveKeycloakSyncSettings(t, fake, false)
}

// testRestoredEmailVerified prüft das Zurücksetzen, wenn Keycloak die Adresse nimmt und das Passwort ablehnt.
func (s *suite) testRestoredEmailVerified(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const newEmail = "kcbestaetigt-zurueck-neu@example.org"
	member := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt-Zurueck")
	refusePassword := func() string {
		fake.SetMinimumPasswordLength(20)
		defer fake.SetMinimumPasswordLength(0)
		answer := member.saveAsAdmin(t, newEmail, "neuespw123")
		return answer.code() + "|" + has(answer.Body, "von Keycloak abgelehnt")
	}

	s.check(t, "Passwort abgelehnt: alte Adresse zurück, weiter bestätigt", "200|1|"+member.email+" true|"+member.email+" true", refusePassword()+"|"+member.state(t))
	fake.SetEmailVerified(member.subject, false)
	s.check(t, "… war sie es dort nicht, bleibt es dabei", "200|1|"+member.email+" false|"+member.email+" true", refusePassword()+"|"+member.state(t))

	// Standen auf beiden Seiten verschiedene Adressen, sagt der Stand der einen nichts über die andere
	const keycloakEmail = "kcbestaetigt-zurueck-dort@example.org"
	fake.SetEmail(member.subject, keycloakEmail)
	fake.SetEmailVerified(member.subject, true)
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", member.id)
	s.check(t, "Andere Adresse in Keycloak bestätigt, die hier nicht: geht unbestätigt zurück",
		"200|1|"+member.email+" false|"+member.email+" false", refusePassword()+"|"+member.state(t))
	fake.SetEmail(member.subject, newEmail)
	fake.SetEmailVerified(member.subject, false)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", member.id)
	s.check(t, "Neue Adresse steht in Keycloak schon unbestätigt, die hier ist bestätigt: geht bestätigt zurück",
		"200|1|"+member.email+" true|"+member.email+" true", refusePassword()+"|"+member.state(t))

	// Ein Login zwischen Ändern und Zurücksetzen übernimmt die neue Adresse hier. Zurückgesetzt wird dann auf sie, und niemand
	// hat sie bestätigt – dass die alte es war, zählt nicht
	fake.SetEmailVerified(member.subject, true)
	loginCode := ""
	fake.BeforePasswordReset(func() { loginCode = member.login(t, newEmail) })
	refused := refusePassword()
	fake.BeforePasswordReset(nil)
	s.check(t, "Login dazwischen: neue Adresse bleibt, unbestätigt", "303|200|1|"+newEmail+" false|"+newEmail+" false", loginCode+"|"+refused+"|"+member.state(t))
	s.check(t, "… und der Login geht weiter", "303", member.login(t, newEmail))
}

// testFollowedEmail prüft den Login eines verknüpften Kontos, dessen Adresse in Keycloak eine andere ist.
func (s *suite) testFollowedEmail(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const newEmail, verifiedEmail = "kcbestaetigt-folgt-neu@example.org", "kcbestaetigt-folgt-echt@example.org"
	member := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt-Folgt")
	oldEmail := member.email
	userID := int64(mustAtoi(t, member.id))

	// Keycloak nimmt die Adresse, das Speichern hier scheitert
	outdated := s.duringChange(t, "UPDATE users SET clan = 'Nebenan', updated_at = now() WHERE id = $1", userID,
		lockSide{"Adresse ändern", func(context.Context) string { return codeAndOutdated(member.saveAsAdmin(t, newEmail, "")) }})
	s.check(t, "Speichern hier scheitert: nur Keycloak hat die neue Adresse, unbestätigt", "409|1|"+newEmail+" false|"+oldEmail+" true", outdated+"|"+member.state(t))
	changer := s.newOwnEmailChanger(t)
	authenticate := func(email string) string {
		_, err := changer.service.Authenticate(context.Background(), credentials.LoginAttempt{Email: email, Password: "passwort123"})
		return outcomeOf(err) + "|" + strings.Join(changer.reported, " ")
	}
	s.check(t, "… der nächste Login folgt und meldet die alte Adresse", "ok|"+oldEmail, authenticate(newEmail))
	s.check(t, "… hier gilt die neue als unbestätigt", newEmail+" false|"+newEmail+" false", member.state(t))
	s.check(t, "… ein weiterer Login meldet nichts mehr", "ok|"+oldEmail, authenticate(newEmail))

	fake.SetEmail(member.subject, verifiedEmail)
	fake.SetEmailVerified(member.subject, true)
	s.check(t, "In Keycloak geändert und bestätigt: folgt, meldet die vorige Adresse", "ok|"+oldEmail+" "+newEmail, authenticate(verifiedEmail))
	s.check(t, "… hier bestätigt", verifiedEmail+" true|"+verifiedEmail+" true", member.state(t))
	fake.SetEmail(member.subject, strings.ToUpper(verifiedEmail))
	s.check(t, "Nur Groß- und Kleinschreibung anders: nichts gemeldet", "ok|"+oldEmail+" "+newEmail, authenticate(verifiedEmail))
}

// testLoginWithOldEmail prüft den Login mit der alten Adresse nach einer Änderung. Keycloak nimmt sie weiter an, weil sie dort
// der Benutzername bleibt; hier gibt es sie nicht mehr. Nur der Vergleich mit der Adresse im Token weist sie ab, bevor das
// Konto über das Subject gefunden wird.
func (s *suite) testLoginWithOldEmail(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const newEmail, keycloakEmail = "kcbestaetigt-umzug-neu@example.org", "kcbestaetigt-umzug-dort@example.org"
	member := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt-Umzug")
	s.check(t, "Adresse geändert, Benutzername in Keycloak bleibt", "200|"+member.email, member.saveAsAdmin(t, newEmail, "").code()+"|"+func() string {
		keycloakUser, _ := fake.User(member.subject)
		return keycloakUser.Username
	}())
	changer := s.newOwnEmailChanger(t)
	loginWithOldEmail := func() string {
		answer := s.newClient(t).post(t, "/login", formValues("email", member.email, "password", "passwort123"))
		_, err := changer.service.Authenticate(context.Background(), credentials.LoginAttempt{Email: member.email, Password: "passwort123"})
		return answer.code() + "|" + has(answer.Body, wrongLoginText) + "|" + outcomeOf(err) + "|" + strings.Join(changer.reported, " ")
	}
	refused := "401|1|" + outcomeOf(credentials.ErrInvalidCredentials) + "|"

	s.check(t, "Login mit der alten Adresse: abgewiesen, nichts gemeldet", refused, loginWithOldEmail())
	s.check(t, "… im Log der Grund", "1", has(appLog.String(), `msg="keycloak identity without matching e-mail address" subject=`+member.subject))
	s.check(t, "… Konto unverändert", newEmail+" false|"+newEmail+" false", member.state(t))
	fake.SetEmail(member.subject, keycloakEmail)
	s.check(t, "… ebenso, wenn Keycloak inzwischen eine dritte Adresse hat", refused, loginWithOldEmail())
	s.check(t, "… Konto folgt ihr dabei nicht", keycloakEmail+" false|"+newEmail+" false", member.state(t))
	s.check(t, "Gegenprobe: mit der Adresse aus Keycloak geht es", "303", member.login(t, keycloakEmail))
}

// testFreedEmail prüft, was mit der alten Adresse geht, nachdem jemand sie abgegeben hat. In Keycloak ist sie weiter dessen
// Benutzername und damit vergeben. Wer sie hier neu hat, bekommt dort kein Konto und nie das des anderen.
func (s *suite) testFreedEmail(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const newEmail = "kcbestaetigt-abgabe-neu@example.org"
	previousOwner := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt-Abgabe")
	freedEmail := previousOwner.email
	s.check(t, "Adresse abgegeben", "200", previousOwner.saveAsAdmin(t, newEmail, "").code())
	previousOwner.markConfirmed(t)

	refused := s.adminClient.postHTMX(t, "/admin/users", withValues(profileForm("KcBestaetigt-Erbe", freedEmail),
		"is_active", "on", "roles", teamRoleID, "password", "passwort456"))
	s.check(t, "Neues Team-Konto mit ihr: abgelehnt mit Meldung, nichts angelegt", "200|1|0", refused.code()+"|"+
		has(refused.Body, "Diese E-Mail-Adresse wird bereits verwendet.")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", freedEmail))

	// Ein Teilnehmer braucht Keycloak nicht und darf sie haben; auch im Team bleibt er dann unverknüpft
	s.registerPlayer(t, "KcBestaetigt-Erbe", freedEmail)
	s.giveRole(t, freedEmail, teamRoleID)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", freedEmail)
	login := func() string {
		return s.newClient(t).post(t, "/login", formValues("email", freedEmail, "password", "passwort123")).code()
	}
	s.check(t, "Teilnehmer mit ihr kommt ins Team: Login geht, nicht verknüpft", "303|true|true", login()+"|"+s.keycloakAccess(t, freedEmail))
	s.saveKeycloakSyncSettings(t, fake, true)
	s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
	s.check(t, "… auch nach dem vollen Lauf, der ihn als Problem nennt", "303|true|true|1", login()+"|"+s.keycloakAccess(t, freedEmail)+"|"+
		has(s.adminClient.get(t, "/admin/settings/keycloak").Body, "Das Konto "+freedEmail+" konnte in Keycloak nicht verknüpft oder gelöst werden"))
	s.check(t, "Der vorige Besitzer bleibt, wie er ist", newEmail+" true|"+newEmail+" true|303", previousOwner.state(t)+"|"+previousOwner.login(t, newEmail))
	s.saveKeycloakSyncSettings(t, fake, false)
}

// testUnverifiedIdentityRefused prüft, dass eine in Keycloak unbestätigte Adresse weder ein Konto anlegt noch eines verknüpft
// noch an ein fremdes heranführt. Die Antwort ist die eines falschen Passworts.
func (s *suite) testUnverifiedIdentityRefused(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const strangerEmail, memberEmail = "kcbestaetigt-niemand@example.org", "kcbestaetigt-frei@example.org"
	login := func(email, password string) string {
		answer := s.newClient(t).post(t, "/login", formValues("email", email, "password", password))
		return answer.code() + "|" + has(answer.Body, wrongLoginText)
	}
	fake.AddUser(keycloaktest.User{Email: strangerEmail, Password: "keycloak123", IsEnabled: true})
	s.check(t, "Unbestätigt, kein Konto hier: abgewiesen, keines angelegt", "401|1|0",
		login(strangerEmail, "keycloak123")+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", strangerEmail))

	s.registerPlayer(t, "KcBestaetigtFrei", memberEmail)
	s.giveRole(t, memberEmail, teamRoleID)
	s.exec(t, "UPDATE users SET password_hash = NULL, email_confirmed_at = now() WHERE email = $1", memberEmail)
	fake.AddUser(keycloaktest.User{Email: memberEmail, Password: "keycloak123", IsEnabled: true})
	s.check(t, "Unbestätigt, unverknüpftes Team-Mitglied: abgewiesen, nicht verknüpft", "401|1|true|false",
		login(memberEmail, "keycloak123")+"|"+s.keycloakAccess(t, memberEmail))

	victim := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcBestaetigt-Opfer")
	fake.SetEmail(victim.subject, "kcbestaetigt-opfer-weg@example.org")
	fake.AddUser(keycloaktest.User{Email: victim.email, Password: "angreifer123", IsEnabled: true})
	s.check(t, "Unbestätigt, Konto mit anderem Keycloak-Nutzer verknüpft: abgewiesen, Verknüpfung bleibt", "401|1|"+victim.subject,
		login(victim.email, "angreifer123")+"|"+s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", victim.id))

	// Ein lokales Team-Mitglied tritt bei, die Adresse ist in Keycloak unbestätigt: Ohne Abgleich steht das nur im Log
	const joiningEmail = "kcbestaetigt-beitritt@example.org"
	fake.AddUser(keycloaktest.User{Email: joiningEmail, IsEnabled: true})
	s.registerPlayer(t, "KcBestaetigtBeitritt", joiningEmail)
	joiningID := s.queryText(t, "SELECT id FROM users WHERE email = $1", joiningEmail)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", joiningID)
	logLengthBefore := len(appLog.String())
	saved := s.adminClient.saveLoaded(t, "/admin/users/"+joiningID, withValues(profileForm("KcBestaetigtBeitritt", joiningEmail), "is_active", "on", "roles", teamRoleID))
	logged := appLog.String()[logLengthBefore:]
	s.check(t, "Beitritt abgelehnt: nicht verknüpft, Warnung mit Konto, ohne Adresse", "200|true|true|1|0", saved.code()+"|"+s.keycloakAccess(t, joiningEmail)+"|"+
		has(logged, `level=WARN msg="keycloak sync: team member not linked" user_id=`+joiningID+" ")+"|"+has(logged, joiningEmail))
}

// testFollowedAddressNotice prüft an der laufenden App, dass die alte Adresse eine Mail bekommt, wenn ein Login einer in Keycloak
// geänderten folgt. Der Mailserver muss an sein.
func (s *suite) testFollowedAddressNotice(t *testing.T, waitForMails func(recipient string, count int) []mailtest.Message) {
	fake := s.newKeycloakFake(t)
	defer fake.Close()
	s.saveKeycloakSettings(t, fake, true, false)
	defer s.saveKeycloakSettings(t, fake, false, false)
	teamRoleID := s.createTeamRole(t, "KcAdresseFolgt", false)
	defer s.deleteRole(t, teamRoleID)
	const newEmail = "kcmail-neu@example.org"
	member := s.newVerifiedEmailMember(t, fake, teamRoleID, "KcMail")
	fake.SetEmail(member.subject, newEmail)
	fake.SetEmailVerified(member.subject, false)

	s.check(t, "Login folgt einer unbestätigten Adresse in Keycloak", "303|"+newEmail+" false|"+newEmail+" false", member.login(t, newEmail)+"|"+member.state(t))
	received := waitForMails(member.email, 1)
	content := ""
	if len(received) > 0 {
		content = received[0].Header("Subject") + received[0].Text()
	}
	s.check(t, "… Mail an die alte Adresse, ohne die neue", "1|1|0|0", strconv.Itoa(len(received))+"|"+
		has(content, "Die E-Mail-Adresse deines Kontos bei ")+"|"+has(content, newEmail)+"|"+strconv.Itoa(len(waitForMails(newEmail, 0))))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
}
