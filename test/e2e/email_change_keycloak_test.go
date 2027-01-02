//go:build e2e

package e2e

// Teil des Bereichs „Geänderte E-Mail-Adresse“: ein mit Keycloak verknüpftes Konto. Keycloak bekommt die neue Adresse erst mit dem Klick,
// noch vor Respawn, und jeder Ausgang dazwischen führt entweder zum Link zurück oder zur alten Adresse auf beiden Seiten.

import (
	"net/http"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// linkedChanger ist ein verknüpftes Team-Mitglied, angemeldet in owner.
type linkedChanger struct {
	*verifiedEmailMember
	area     *emailChangeArea
	owner    *client
	newEmail string
}

// linkedChangeArea hält den Fake von Keycloak und was davor steht.
type linkedChangeArea struct {
	*emailChangeArea
	fake         *keycloaktest.Server
	interruption *keycloakInterruption
	teamRoleID   string
}

// testLinkedAccounts schaltet Keycloak für diese Prüfungen ein, ohne lokale Kopien der Passwörter.
func (area *emailChangeArea) testLinkedAccounts(t *testing.T) {
	s := area.suite
	fake := s.newKeycloakFake(t)
	defer fake.Close()
	s.saveKeycloakSettings(t, fake, true, false)
	defer s.saveKeycloakSettings(t, fake, false, false)
	teamRoleID := s.createTeamRole(t, "KcAdresswechsel", false)
	defer s.deleteRole(t, teamRoleID)
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	linked := &linkedChangeArea{emailChangeArea: area, fake: fake, interruption: interruption, teamRoleID: teamRoleID}

	linked.testReplaced(t)
	linked.testRefusals(t)
	linked.testOutages(t)
	linked.testTakenHere(t)
	linked.testLinkedMeanwhile(t)
	linked.testChangedInKeycloak(t)
	s.exec(t, "DELETE FROM users WHERE email LIKE 'kcwechsel-%@example.org'")
}

// newLinked legt ein verknüpftes Konto mit bestätigter Adresse an und meldet es an.
func (linked *linkedChangeArea) newLinked(t *testing.T, name string) *linkedChanger {
	t.Helper()
	member := &linkedChanger{verifiedEmailMember: linked.suite.newVerifiedEmailMember(t, linked.fake, linked.teamRoleID, "KcWechsel-"+name), area: linked.emailChangeArea}
	member.newEmail = "kcwechsel-" + strings.ToLower(name) + "-neu@example.org"
	member.owner = linked.suite.loginPlayer(t, member.email)
	return member
}

// note merkt die neue Adresse vor und liefert den Token.
func (member *linkedChanger) note(t *testing.T) string {
	t.Helper()
	answer := member.owner.postHTMX(t, "/account/email", changeForm(member.newEmail))
	member.area.suite.check(t, "Verknüpft, vormerken: "+member.newEmail, "200|"+member.newEmail, answer.code()+"|"+notedIn(answer.Body))
	return member.area.latestToken(t, member.newEmail)
}

// both ist der Stand, wenn beide Seiten email haben, dort und hier (nicht) bestätigt.
func both(email string, isVerified, isConfirmed string) string {
	return email + " " + isVerified + "|" + email + " " + isConfirmed
}

// ---------- Fälle ----------

// testReplaced geht den ganzen Weg, auch wenn der Browser mittendrin abbricht.
func (linked *linkedChangeArea) testReplaced(t *testing.T) {
	s := linked.suite
	member := linked.newLinked(t, "Weg")
	token := member.note(t)
	s.check(t, "Bis zum Klick haben beide Seiten die alte, bestätigt", both(member.email, "true", "true"), member.state(t))
	s.check(t, "… mit der neuen meldet sich niemand an, mit der alten schon", "401|303", member.login(t, member.newEmail)+"|"+member.login(t, member.email))
	s.check(t, "Klick ohne Anmeldung", "200|ersetzt", linked.confirm(t, s.anonymous, token))
	s.check(t, "… beide Seiten haben die neue, gleich bestätigt", both(member.newEmail, "true", "true"), member.state(t))
	s.check(t, "… Sitzung beendet, Anmelden mit der neuen, eine Mail an die alte", "303|303|1",
		member.owner.get(t, "/account").code()+"|"+member.login(t, member.newEmail)+"|"+linked.countMails(member.email, changedSubject, 1))

	for _, moment := range []struct {
		name          string
		isAfterAnswer bool
	}{{"Vor", false}, {"Nach", true}} {
		aborting := linked.newLinked(t, "Abbruch"+moment.name)
		token := aborting.note(t)
		wasReached := false
		s.abortRequestWhen(s.anonymous, "/account/confirm-email", formValues("token", token), func(abort func()) {
			linked.interruption.set(http.MethodPut, "/users/"+aborting.subject, moment.isAfterAnswer, func() {
				wasReached = true
				abort()
			})
		})
		s.check(t, "Browser bricht ab, während Keycloak die Adresse bekommt ("+moment.name+"): läuft zu Ende", "1|"+both(aborting.newEmail, "true", "true"),
			boolText(wasReached)+"|"+aborting.state(t))
	}
}

// testRefusals prüft, was endgültig scheitert: Danach gilt überall die alte Adresse, und der Link ist verbraucht.
func (linked *linkedChangeArea) testRefusals(t *testing.T) {
	s := linked.suite
	early := linked.newLinked(t, "Frueh")
	linked.fake.AddUser(keycloaktest.User{Email: early.newEmail})
	refused := early.owner.postHTMX(t, "/account/email", changeForm(early.newEmail))
	s.check(t, "Adresse gehört in Keycloak schon jemandem: Feldfehler, nichts vorgemerkt, keine Mail", "200|1|-|0",
		refused.code()+"|"+has(refused.Body, "Diese E-Mail-Adresse wird bereits verwendet.")+"|"+notedIn(refused.Body)+"|"+linked.countMails(early.newEmail, changeSubject, 0))

	taken := linked.newLinked(t, "Vergeben")
	token := taken.note(t)
	linked.fake.AddUser(keycloaktest.User{Email: taken.newEmail})
	s.check(t, "Seit dem Vormerken in Keycloak vergeben: abgelehnt, Link verbraucht", "409|vergeben|409|benutzt",
		linked.confirm(t, s.anonymous, token)+"|"+linked.confirm(t, s.anonymous, token))
	s.check(t, "… beide Seiten behalten die alte, Sitzung gilt, keine Mail an sie", both(taken.email, "true", "true")+"|200|0",
		taken.state(t)+"|"+taken.owner.get(t, "/account").code()+"|"+linked.countMails(taken.email, changedSubject, 0))

	// Keycloak nimmt das ganze Konto nicht mehr an, weil dort ein Name steht, den es inzwischen ablehnt
	unwanted := linked.newLinked(t, "Abgelehnt")
	token = unwanted.note(t)
	linked.fake.SetUserNames(unwanted.subject, "<Max>", "Muster")
	s.check(t, "Keycloak lehnt ab: an die Orga verwiesen, Link verbraucht", "422|abgelehnt|409|benutzt|"+both(unwanted.email, "true", "true"),
		linked.confirm(t, s.anonymous, token)+"|"+linked.confirm(t, s.anonymous, token)+"|"+unwanted.state(t))
}

// testOutages prüft, was nur gerade scheitert: Der Link gilt danach wieder, oder der Rest wird nachgeholt.
func (linked *linkedChangeArea) testOutages(t *testing.T) {
	s, fake := linked.suite, linked.fake
	down := linked.newLinked(t, "Ausfall")
	token := down.note(t)
	fake.SetAdminUnavailable(true)
	s.check(t, "Keycloak antwortet nicht: später noch einmal, weiter vorgemerkt", "503|ausfall|200|offen", linked.confirm(t, s.anonymous, token)+"|"+linked.open(t, token))
	fake.SetAdminUnavailable(false)
	s.check(t, "… beide Seiten haben die alte, keine Mail an sie", both(down.email, "true", "true")+"|0", down.state(t)+"|"+linked.countMails(down.email, changedSubject, 0))
	s.check(t, "… der zweite Klick klappt", "200|ersetzt|"+both(down.newEmail, "true", "true"), linked.confirm(t, s.anonymous, token)+"|"+down.state(t))

	// Keycloak hat die Adresse, aber Respawn erfährt es nicht. Wer sich dann mit der neuen anmeldet, bringt sie unbestätigt mit. Mit
	// „Edit username“, weil sonst erst die zweite Anfrage die Adresse speichert
	fake.SetAllowsUsernameChanges(true)
	for _, logsIn := range []bool{false, true} {
		lost := linked.newLinked(t, "Verloren"+map[bool]string{false: "Klick", true: "Login"}[logsIn])
		token := lost.note(t)
		linked.interruption.loseAnswer(http.MethodPut, "/users/"+lost.subject)
		s.check(t, "Antwort von Keycloak verloren: neue Adresse steht dort unbestätigt, hier gilt die alte", "503|ausfall|"+lost.newEmail+" false|"+lost.email+" true",
			linked.confirm(t, s.anonymous, token)+"|"+lost.state(t))
		outcome := "ersetzt"
		if logsIn {
			outcome = "bestätigt" // das Konto hat sie dann schon
			s.check(t, "… Login mit der neuen übernimmt sie unbestätigt", "303|"+both(lost.newEmail, "false", "false"), lost.login(t, lost.newEmail)+"|"+lost.state(t))
		}
		s.check(t, "… der zweite Klick bestätigt sie auf beiden Seiten", "200|"+outcome+"|"+both(lost.newEmail, "true", "true"), linked.confirm(t, s.anonymous, token)+"|"+lost.state(t))
		s.check(t, "… der dritte nicht mehr", "409|benutzt", linked.confirm(t, s.anonymous, token))
	}

	fake.SetAllowsUsernameChanges(false)

	// Erst das Bestätigen in Keycloak scheitert: Die Adresse gilt, der nächste Login holt es nach
	unverified := linked.newLinked(t, "Schritt4")
	token = unverified.note(t)
	linked.interruption.onceStoredInKeycloak(fake, unverified.subject, unverified.newEmail, func() { fake.SetAdminUnavailable(true) })
	page := s.anonymous.post(t, "/account/confirm-email", formValues("token", token))
	fake.SetAdminUnavailable(false)
	s.check(t, "Keycloak fällt danach aus: ersetzt, Anmelden kann noch dauern", "200|ersetzt|1|"+both(unverified.newEmail, "false", "true"),
		describeLinkAnswer(page)+"|"+has(page.Body, "noch ein paar Minuten dauern")+"|"+unverified.state(t))
	s.check(t, "… der nächste Login holt es nach", "303|"+both(unverified.newEmail, "true", "true"), unverified.login(t, unverified.newEmail)+"|"+unverified.state(t))

	// Datenbankfehler, nachdem Keycloak die Adresse schon hat
	broken := linked.newLinked(t, "Dbfehler")
	token = broken.note(t)
	s.check(t, "Datenbankfehler: hier gilt die alte", failedSave+"|"+broken.newEmail+" false|"+broken.email+" true",
		s.confirmWhileRefused(t, token, broken.newEmail)+"|"+broken.state(t))
	s.check(t, "… der zweite Klick klappt", "200|ersetzt|"+both(broken.newEmail, "true", "true"), linked.confirm(t, s.anonymous, token)+"|"+broken.state(t))

	// Während des Klicks verworfen: Der Ausfall öffnet den Link nicht wieder
	discarded := linked.newLinked(t, "Verworfen")
	token = discarded.note(t)
	discardAnswer := ""
	linked.interruption.set(http.MethodPut, "/users/"+discarded.subject, false, func() {
		discardAnswer = discarded.owner.postHTMX(t, "/account/email-change/discard", nil).code()
		fake.SetAdminUnavailable(true)
	})
	answer := linked.confirm(t, s.anonymous, token)
	fake.SetAdminUnavailable(false)
	s.check(t, "Verworfen, während ein Klick am Ausfall scheitert: Link bleibt zu", "409|503|ausfall|410|abgelaufen|-|"+both(discarded.email, "true", "true"),
		discardAnswer+"|"+answer+"|"+linked.confirm(t, s.anonymous, token)+"|"+notedIn(discarded.owner.get(t, "/account").Body)+"|"+discarded.state(t))
}

// testChangedInKeycloak prüft, dass eine Adresse aus Keycloak die vorgemerkte beendet.
func (linked *linkedChangeArea) testChangedInKeycloak(t *testing.T) {
	s := linked.suite
	member := linked.newLinked(t, "Dort")
	token := member.note(t)
	const direct = "kcwechsel-dort-direkt@example.org"
	linked.fake.SetEmail(member.subject, direct)
	s.check(t, "Andere Adresse in Keycloak eingetragen: der Login übernimmt sie, nichts mehr vorgemerkt", "303|"+direct+"|-",
		member.login(t, direct)+"|"+s.queryText(t, "SELECT email FROM users WHERE id = $1", member.id)+"|"+notedIn(s.loginPlayer(t, direct).get(t, "/account").Body))
	s.check(t, "… der Link gilt nicht mehr", "409|geändert|"+direct, linked.confirm(t, s.anonymous, token)+"|"+s.queryText(t, "SELECT email FROM users WHERE id = $1", member.id))
}

// testTakenHere prüft, was die Datenbank erst ablehnt, wenn Keycloak die neue Adresse schon hat: Keycloak bekommt die alte zurück. Mit
// „Edit username“ käme das Mitglied sonst nicht mehr hinein (testEmailTakenMeanwhile prüft dasselbe ohne den Haken).
func (linked *linkedChangeArea) testTakenHere(t *testing.T) {
	s, fake := linked.suite, linked.fake
	defer fake.SetAllowsUsernameChanges(false)
	for _, meanwhile := range []struct {
		name, change, wantAnswer, wantLogin string
		allowsUsernameChanges               bool
	}{
		{"Vergeben1", "UPDATE users SET email = $1 WHERE nickname = 'KcWechselRivale'", "409|vergeben", "303", false},
		{"Vergeben2", "UPDATE users SET email = $1 WHERE nickname = 'KcWechselRivale'", "409|vergeben", "303", true},
		{"Gesperrt", "UPDATE users SET is_active = false WHERE email = replace($1, '-neu@', '@')", "403|gesperrt", "401", true},
	} {
		fake.SetAllowsUsernameChanges(meanwhile.allowsUsernameChanges)
		s.registerPlayer(t, "KcWechselRivale", "kcwechsel-rivale@example.org")
		member := linked.newLinked(t, meanwhile.name)
		token := member.note(t)
		wasReached := false
		linked.interruption.onceStoredInKeycloak(fake, member.subject, member.newEmail, func() {
			s.exec(t, meanwhile.change, member.newEmail)
			wasReached = true
		})
		s.check(t, meanwhile.name+", während Keycloak die Adresse schon hat: abgelehnt, Link verbraucht", meanwhile.wantAnswer+"|1|409|benutzt",
			linked.confirm(t, s.anonymous, token)+"|"+boolText(wasReached)+"|"+linked.confirm(t, s.anonymous, token))
		s.check(t, "… beide Seiten haben wieder die alte, bestätigt, keine Mail an sie", both(member.email, "true", "true")+"|0",
			member.state(t)+"|"+linked.countMails(member.email, changedSubject, 0))
		s.check(t, "… Login mit der alten", meanwhile.wantLogin, member.login(t, member.email))
		s.exec(t, "DELETE FROM users WHERE nickname = 'KcWechselRivale'")
	}
}
