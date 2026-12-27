//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Ein abgelehntes Passwort, ein abgelehnter Name und ein Ausfall sind dreierlei (#256). Dazu Austritt
// und Löschen, wenn Keycloak den Namen nicht mehr nimmt, den es selbst gespeichert hat, der Stand nach einem gescheiterten Löschen und
// die Handaktionen mit einem Konto, zu dem Keycloak einen Fehler meldet.

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Meldungen dieses Teils.
const (
	nameRefusedMessage       = "Keycloak nimmt diesen Namen nicht an"
	ownNameRefusedMessage    = "Dieser Name enthält Zeichen, die nicht erlaubt sind"
	changeRefusedMessage     = "Keycloak nimmt diese Angaben nicht an"
	ownChangeRefusedMessage  = "Diese Änderung wird nicht angenommen."
	ownPasswordRefused       = "Dieses Passwort wird nicht akzeptiert."
	transferReasonName       = " – Keycloak nimmt den Namen nicht an"
	transferReasonFailed     = " – Fehler, Details stehen im Log"
	storedRefusedName        = "Alt (Orga)"
	refusedNameInBoth        = "Muster (Orga)"
	refusedNameWithoutBraces = "Muster Orga"
)

// refusalsTest nutzt die Helfer von refusedAccountTest für eigene Mitglieder.
type refusalsTest struct{ *refusedAccountTest }

// testKeycloakRefusals prüft alles davon, meist ohne Steuerung: So hilft kein Abgleich nach. Steuerung danach aus.
func (s *suite) testKeycloakRefusals(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	refusals := &refusalsTest{&refusedAccountTest{suite: s, fake: fake, teamRoleID: teamRoleID,
		participantRoleID: s.queryText(t, "SELECT id FROM roles WHERE name = 'Teilnehmer'")}}
	defer fake.FailAdminRequests(nil)
	s.saveKeycloakSyncSettings(t, fake, false)

	refusals.checkRefusedNameOfNewAccount(t)
	refusals.checkRefusedRegistration(t)
	refusals.checkRefusedAddressChange(t)
	refusals.checkLeavingWithRefusedName(t)
	refusals.checkFailedDeletion(t)
	refusals.checkTransferWithFailingAccount(t)
	refusals.checkImportWithFailingAccount(t)
	refusals.checkCopiesWithFailingAccount(t)

	fake.FailAdminRequests(nil)
	s.saveKeycloakSyncSettings(t, fake, false)
	s.exec(t, "DELETE FROM users WHERE email LIKE 'kc-absage-%'")
}

// messageAt liefert die Meldung direkt am Feld field eines Formulars, leer ohne eine.
func messageAt(body, field string) string {
	match := regexp.MustCompile(`name="` + field + `"[^>]*>\s*<p class="field__error">([^<]*)</p>`).FindStringSubmatch(body)
	if match == nil {
		return ""
	}
	return match[1]
}

// nameMessages sagt, ob message am Vornamen und am Nachnamen steht: „1|0“.
func nameMessages(body, message string) string {
	return has(messageAt(body, "first_name"), message) + "|" + has(messageAt(body, "last_name"), message)
}

// existsAnywhere sagt, ob es zu einer Adresse ein Konto in Respawn und eins in Keycloak gibt.
func (r *refusalsTest) existsAnywhere(t *testing.T, email string) string {
	t.Helper()
	return r.queryText(t, "SELECT count(*) FROM users WHERE email = $1", email) + "|" + isInFake(r.fake, email)
}

// checkRefusedNameOfNewAccount: Legt die Nutzerverwaltung ein Team-Konto mit einem abgelehnten Namen an, steht die Meldung am Namen.
func (r *refusalsTest) checkRefusedNameOfNewAccount(t *testing.T) {
	const email = "kc-absage-neu@example.org"
	create := func(firstName, lastName, password string) response {
		form := withValues(profileForm("KcAbsageNeu", email), "password", password, "is_active", "on", "roles", r.teamRoleID)
		form.Set("first_name", firstName)
		form.Set("last_name", lastName)
		return r.adminClient.post(t, "/admin/users", form)
	}
	for _, testCase := range []struct{ name, firstName, lastName, want string }{
		{"Nachname", "Max", refusedNameInBoth, "0|1"},
		{"Vorname", "Max & Moritz", "Muster", "1|0"},
		{"beide Namen", "Max & Moritz", refusedNameInBoth, "1|1"},
	} {
		answer := create(testCase.firstName, testCase.lastName, "passwort123")
		r.check(t, "Team-Konto anlegen, abgelehnt: "+testCase.name+". Meldung nur dort, nichts über Passwort oder Ausfall, kein Konto",
			"422|"+testCase.want+"|0|0|0|false", answer.code()+"|"+nameMessages(answer.Body, nameRefusedMessage)+"|"+
				has(answer.Body, adminRejectedMessage)+"|"+has(answer.Body, adminUnavailableMessage)+"|"+r.existsAnywhere(t, email))
	}

	r.fake.SetMinimumPasswordLength(20)
	weak := create("Max", "Muster", "passwort123")
	r.fake.SetMinimumPasswordLength(0)
	r.check(t, "Gegenprobe: Passwort zu schwach, Name in Ordnung", "422|0|0|1|0|false",
		weak.code()+"|"+nameMessages(weak.Body, nameRefusedMessage)+"|"+has(messageAt(weak.Body, "password"), adminRejectedMessage)+"|"+r.existsAnywhere(t, email))

	// Eine Störung von Keycloak ist keine Absage: Der Status 400 allein sagt noch nichts
	r.fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodPost && apiPath == "/users" {
			return http.StatusBadRequest
		}
		return 0
	})
	outage := create("Max", "Muster", "passwort123")
	r.fake.FailAdminRequests(nil)
	r.check(t, "Gegenprobe: 400 ohne Angabe eines Feldes gilt als Ausfall", "422|0|0|1|0|false",
		outage.code()+"|"+nameMessages(outage.Body, nameRefusedMessage)+"|"+has(outage.Body, adminUnavailableMessage)+"|"+r.existsAnywhere(t, email))
	r.check(t, "Gegenprobe: Bindestrich, Apostroph und Umlaute gehen", "303", create("Jörg-Uwe", "O'Näil", "passwort123").code())
}

// checkRefusedRegistration: Gehört eine Standardrolle zum Team, geht die Registrierung über Keycloak. Die Meldungen nennen es nicht.
func (r *refusalsTest) checkRefusedRegistration(t *testing.T) {
	const email = "kc-absage-registrierung@example.org"
	defaultTeamRoleID := r.createTeamRole(t, "KcAbsageTeam", true)
	defer r.deleteRole(t, defaultTeamRoleID)
	register := func(lastName string) response {
		form := withValues(profileForm("KcAbsageReg", email), "password", "respawn123", "password_confirm", "respawn123")
		form.Set("last_name", lastName)
		return r.newClient(t).register(t, form)
	}
	refused := register(refusedNameInBoth)
	r.check(t, "Registrierung, Name abgelehnt: Meldung am Nachnamen ohne das Wort Keycloak, kein Konto", "422|0|1|0|0|0|false",
		refused.code()+"|"+nameMessages(refused.Body, ownNameRefusedMessage)+"|"+has(refused.Body, "Keycloak")+"|"+
			has(refused.Body, ownPasswordRefused)+"|"+r.existsAnywhere(t, email))
	r.fake.SetMinimumPasswordLength(20)
	weak := register("Muster")
	r.fake.SetMinimumPasswordLength(0)
	r.check(t, "Registrierung, Passwort zu schwach: Meldung am Passwort ohne das Wort Keycloak, kein Konto", "422|0|0|1|0|0|false",
		weak.code()+"|"+nameMessages(weak.Body, ownNameRefusedMessage)+"|"+has(messageAt(weak.Body, "password"), ownPasswordRefused)+"|"+
			has(weak.Body, "Keycloak")+"|"+r.existsAnywhere(t, email))
	r.check(t, "… mit gültigen Angaben klappt es", "303|1|true", register("Muster").code()+"|"+r.existsAnywhere(t, email))
}

// checkRefusedAddressChange: Steht in Keycloak ein ungültiger Name, lehnt es auch eine neue Adresse ab. Das ist kein Ausfall, und das
// Namensfeld im Formular ist nicht schuld.
func (r *refusalsTest) checkRefusedAddressChange(t *testing.T) {
	const newEmail = "kc-absage-adresse2@example.org"
	member := r.createMember(t, "KcAbsageAdresse", "kc-absage-adresse@example.org")
	account := r.loginPlayer(t, member.email)
	r.fake.SetUserNames(member.subject, "Max", storedRefusedName)
	stored := func() string {
		user, _ := r.fake.User(member.subject)
		return r.queryText(t, "SELECT email FROM users WHERE keycloak_subject = $1", member.subject) + "|" + user.Email
	}

	form := withValues(profileForm(member.nickname, newEmail), "is_active", "on", "roles", r.participantRoleID, "roles", r.teamRoleID)
	byAdmin := r.adminClient.saveLoadedPage(t, member.path, form)
	r.check(t, "Ungültiger Name in Keycloak, Verwaltung ändert die Adresse: eigene Meldung, nicht am Namen, nichts gespeichert",
		"422|1|0|0|0|"+member.email+"|"+member.email, byAdmin.code()+"|"+has(byAdmin.Body, changeRefusedMessage)+"|"+
			nameMessages(byAdmin.Body, nameRefusedMessage)+"|"+has(byAdmin.Body, adminUnavailableMessage)+"|"+stored())
	byOwner := account.post(t, "/account/email", formValues("email", newEmail, "email_confirm", newEmail, "current_password", "passwort123"))
	r.check(t, "… die Person selbst: Meldung ohne das Wort Keycloak, nichts gespeichert", "422|1|0|"+member.email+"|"+member.email,
		byOwner.code()+"|"+has(byOwner.Body, ownChangeRefusedMessage)+"|"+has(byOwner.Body, "Keycloak")+"|"+stored())
	r.fake.SetUserNames(member.subject, "Max", "Muster")
	r.check(t, "… Name dort berichtigt: klappt", "303|"+newEmail+"|"+newEmail,
		account.post(t, "/account/email", formValues("email", newEmail, "email_confirm", newEmail, "current_password", "passwort123")).code()+"|"+stored())
}

// checkLeavingWithRefusedName: Austritt und Löschen sperren das Konto in Keycloak auch dann, wenn dort ein ungültiger Name steht –
// mit dem Namen aus Respawn, notfalls ohne die Zeichen, die Keycloak nicht nimmt.
func (r *refusalsTest) checkLeavingWithRefusedName(t *testing.T) {
	for number, testCase := range []struct{ name, nameInRespawn, wantName string }{
		{"nur in Keycloak", "Muster", "Max Muster"},
		{"auf beiden Seiten", refusedNameInBoth, "Max " + refusedNameWithoutBraces},
	} {
		prepare := func(purpose string) refusedMember {
			member := r.createMember(t, fmt.Sprintf("KcAbsage%s%d", purpose, number), fmt.Sprintf("kc-absage-%s%d@example.org", strings.ToLower(purpose), number))
			r.fake.SetUserNames(member.subject, "Max", storedRefusedName)
			r.exec(t, "UPDATE users SET last_name = $2 WHERE email = $1", member.email, testCase.nameInRespawn)
			return member
		}
		leaving := prepare("Austritt")
		form := withValues(profileForm(leaving.nickname, leaving.email), "is_active", "on", "roles", r.participantRoleID)
		form.Set("last_name", testCase.nameInRespawn)
		r.check(t, "Name ungültig "+testCase.name+", Austritt: gespeichert, gesperrt und gelöst, Name in Respawn unverändert",
			"303|"+testCase.wantName+"|false|true|"+testCase.nameInRespawn, r.adminClient.saveLoadedPage(t, leaving.path, form).code()+"|"+r.state(leaving)+"|"+
				r.queryText(t, "SELECT (keycloak_subject IS NULL)::text || '|' || last_name FROM users WHERE email = $1", leaving.email))

		deleted := prepare("Weg")
		answer := r.adminClient.deleteHTMX(t, deleted.path)
		r.check(t, "Name ungültig "+testCase.name+", Löschen: gelöscht und gesperrt", "200|/admin/users|0|"+testCase.wantName+"|false",
			answer.code()+"|"+answer.header("HX-Redirect")+"|"+r.queryText(t, "SELECT count(*) FROM users WHERE email = $1", deleted.email)+"|"+r.state(deleted))
	}
}

// checkFailedDeletion: Scheitert das Löschen in Respawn, ist das Konto in Keycloak danach wieder so aktiv oder gesperrt wie davor.
func (r *refusalsTest) checkFailedDeletion(t *testing.T) {
	const otherEmail, takenEmail = "kc-absage-dort@example.org", "kc-absage-vergeben@example.org"
	member := r.createMember(t, "KcAbsageBleibt", "kc-absage-bleibt@example.org")
	// Der Trigger überspringt das DELETE. Für Respawn ist das Konto dann schon weg (404), und die Transaktion wird zurückgerollt
	r.exec(t, `CREATE FUNCTION skip_user_deletion() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`)
	r.exec(t, `CREATE TRIGGER skip_user_deletion BEFORE DELETE ON users FOR EACH ROW
		WHEN (OLD.nickname = 'KcAbsageBleibt') EXECUTE FUNCTION skip_user_deletion()`)
	defer r.exec(t, "DROP FUNCTION skip_user_deletion() CASCADE")
	// deleteAndCompare löscht vergeblich und beschreibt das Konto in Keycloak danach: „Status|Adresse|aktiv“
	deleteAndCompare := func() string {
		answer := r.adminClient.deleteHTMX(t, member.path)
		user, _ := r.fake.User(member.subject)
		return answer.code() + "|" + user.Email + "|" + fmt.Sprint(user.IsEnabled)
	}

	r.check(t, "Löschen scheitert, vorher aktiv: wieder aktiv", "404|"+member.email+"|true", deleteAndCompare())
	r.fake.SetUserEnabled(member.subject, false)
	r.check(t, "… vorher von Hand gesperrt: bleibt gesperrt", "404|"+member.email+"|false", deleteAndCompare())

	// Eine unbestätigte Registrierung sperrt Respawn dort selbst. Bestätigt sie jemand, während das Löschen sie gerade sperren will,
	// muss sie danach aktiv sein: Das Bestätigen wartet nicht auf das Löschen
	r.exec(t, "UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL WHERE email = $1", member.email)
	r.check(t, "… vorher gesperrt, weil die Adresse unbestätigt ist: bleibt gesperrt", "404|"+member.email+"|false", deleteAndCompare())
	var reads atomic.Int32
	r.fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodGet && apiPath == "/users/"+member.subject && reads.Add(1) == 2 {
			r.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", member.email)
			r.fake.SetUserEnabled(member.subject, true)
		}
		return 0
	})
	confirmedMeanwhile := deleteAndCompare()
	r.fake.FailAdminRequests(nil)
	r.check(t, "… während des Löschens bestätigt: aktiv", "404|"+member.email+"|true", confirmedMeanwhile)
	r.exec(t, "UPDATE users SET requires_email_confirmation = false WHERE email = $1", member.email)

	r.fake.SetUserEnabled(member.subject, true)
	r.fake.SetEmail(member.subject, otherEmail)
	r.check(t, "… vorher aktiv mit anderer Adresse, ohne Steuerung: wieder aktiv, die Adresse dort bleibt", "404|"+otherEmail+"|true", deleteAndCompare())

	// Mit Steuerung ist ein Konto gesperrt geblieben, weil seine neue Adresse in Keycloak vergeben ist
	otherID := r.fake.AddUser(keycloaktest.User{Email: takenEmail, IsEnabled: true, IsEmailVerified: true})
	r.exec(t, "UPDATE users SET email = $2 WHERE keycloak_subject = $1", member.subject, takenEmail)
	r.fake.SetUserEnabled(member.subject, false)
	r.saveKeycloakSyncSettings(t, r.fake, true)
	r.check(t, "Mit Steuerung, Adresse vergeben, vorher gesperrt: bleibt gesperrt, sonst wäre es mit fremder Adresse aktiv",
		"404|"+otherEmail+"|false", deleteAndCompare())
	r.fake.SetUserEnabled(member.subject, true)
	r.check(t, "… vorher aktiv: wieder aktiv, sonst käme die Person wegen eines gescheiterten Löschens nicht mehr herein",
		"404|"+otherEmail+"|true", deleteAndCompare())
	r.fake.RemoveUser(otherID)
	r.exec(t, "UPDATE users SET email = $2 WHERE keycloak_subject = $1", member.subject, member.email)
	r.saveKeycloakSyncSettings(t, r.fake, false)
}

// unlinkedMember legt ein Team-Mitglied an, das noch nicht verknüpft ist. In Keycloak gibt es dazu ein gesperrtes Konto mit derselben
// bestätigten Adresse, Verknüpfen muss es also erst einschalten.
func (r *refusalsTest) unlinkedMember(t *testing.T, nickname, email string) refusedMember {
	t.Helper()
	_, registration := r.registerLocally(t, nickname, email)
	r.check(t, "Vorbereitung: "+email, "303", registration.code())
	r.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE email = $1", email)
	r.giveRole(t, email, r.teamRoleID)
	return refusedMember{nickname: nickname, email: email,
		subject: r.fake.AddUser(keycloaktest.User{Email: email, FirstName: "Max", LastName: "Muster", IsEmailVerified: true})}
}

// isLinked sagt, ob ein Mitglied mit seinem Keycloak-Konto verknüpft ist.
func (r *refusalsTest) isLinked(t *testing.T, member refusedMember) string {
	t.Helper()
	return r.queryText(t, "SELECT (keycloak_subject IS NOT DISTINCT FROM $2)::text FROM users WHERE email = $1", member.email, member.subject)
}

// failFrom lässt Keycloak ab der ersten Anfrage mit dieser Methode und diesem Pfad ganz ausfallen.
func (r *refusalsTest) failFrom(method, apiPath string) {
	var isDown atomic.Bool
	r.fake.FailAdminRequests(func(requestMethod, requestPath string) int {
		if requestMethod == method && requestPath == apiPath {
			isDown.Store(true)
		}
		if isDown.Load() {
			return http.StatusServiceUnavailable
		}
		return 0
	})
}

// runAction startet eine Handaktion unter Admin → Keycloak und liefert Antwort und Log-Zeile. Danach antwortet Keycloak wieder.
func (r *refusalsTest) runAction(t *testing.T, name, logMessage string) (response, string) {
	t.Helper()
	logLengthBefore := len(appLog.String())
	answer := r.adminClient.postHTMX(t, "/admin/settings/keycloak/"+name, url.Values{})
	r.fake.FailAdminRequests(nil)
	return answer, r.transferLogLine(logMessage, logLengthBefore)
}

// isCounted sagt mit „1“, ob eine Log-Zeile unter diesem Namen mehr als null zählt. Genaue Zahlen gäbe es nur ohne Konten anderer Bereiche.
func isCounted(line, name string) string {
	return boolText(regexp.MustCompile(`(^| )` + name + `=[1-9]`).MatchString(line))
}

// checkTransferWithFailingAccount: „Nutzer übertragen“ überspringt ein Konto, zu dem Keycloak einen Fehler meldet.
func (r *refusalsTest) checkTransferWithFailingAccount(t *testing.T) {
	first := r.unlinkedMember(t, "KcAbsageUeber1", "kc-absage-ueber1@example.org")
	second := r.unlinkedMember(t, "KcAbsageUeber2", "kc-absage-ueber2@example.org")
	third := r.unlinkedMember(t, "KcAbsageUeber3", "kc-absage-ueber3@example.org")
	r.failFrom(http.MethodPut, "/users/"+second.subject)
	outage, line := r.runAction(t, "transfer", transferLogMessage)
	r.check(t, "Übertragen, Keycloak fällt beim zweiten Konto aus: 503, das dritte nicht mehr versucht, im Log abgebrochen und das erste gezählt",
		"503|true|false|false|1|1|1", outage.code()+"|"+r.isLinked(t, first)+"|"+r.isLinked(t, second)+"|"+r.isLinked(t, third)+"|"+
			isCounted(line, "linked")+"|"+has(line, "failed=0")+"|"+has(line, "is_complete=false"))

	_, registration := r.registerLocally(t, "KcAbsageUeber4", "kc-absage-ueber4@example.org")
	r.check(t, "Vorbereitung: Konto mit abgelehntem Namen", "303", registration.code())
	r.exec(t, "UPDATE users SET last_name = $1 WHERE email = 'kc-absage-ueber4@example.org'", refusedNameInBoth)
	r.giveRole(t, "kc-absage-ueber4@example.org", r.teamRoleID)
	r.fail(http.MethodPut, "/users/"+second.subject)
	answer, line := r.runAction(t, "transfer", transferLogMessage)
	r.check(t, "Übertragen, Keycloak meldet nur zum zweiten Konto einen Fehler: das dritte wird verknüpft, der Bericht nennt das zweite", "200|false|true|1|1|1",
		answer.code()+"|"+r.isLinked(t, second)+"|"+r.isLinked(t, third)+"|"+has(answer.Body, second.email+transferReasonFailed)+"|"+
			has(line, "failed=1")+"|"+has(line, "is_complete=true"))
	r.check(t, "… ein abgelehnter Name ist übersprungen, mit Grund, und nicht verknüpft", "1|0|true|false",
		has(answer.Body, "kc-absage-ueber4@example.org"+transferReasonName)+"|"+has(answer.Body, "kc-absage-ueber4@example.org"+transferReasonFailed)+"|"+
			r.queryText(t, "SELECT (keycloak_subject IS NULL)::text FROM users WHERE email = 'kc-absage-ueber4@example.org'")+"|"+
			isInFake(r.fake, "kc-absage-ueber4@example.org"))

	// Mit Steuerung verknüpft auch der volle Lauf; er nennt denselben Grund
	r.saveKeycloakSyncSettings(t, r.fake, true)
	page := r.run(t)
	r.check(t, "Voller Lauf: Das Mitglied mit abgelehntem Namen steht mit dem Grund im Bericht", "1|0",
		has(page, "Das Team-Mitglied kc-absage-ueber4@example.org wurde nicht verknüpft: Keycloak nimmt den Namen nicht an")+"|"+
			has(page, "Das Konto kc-absage-ueber4@example.org konnte in Keycloak nicht verknüpft oder gelöst werden"))
	r.saveKeycloakSyncSettings(t, r.fake, false)
	r.exec(t, "DELETE FROM users WHERE email LIKE 'kc-absage-ueber%'")
}

// checkImportWithFailingAccount: „Nutzer übernehmen“ ebenso. Ein Ausfall fällt auch auf der letzten Seite auf.
func (r *refusalsTest) checkImportWithFailingAccount(t *testing.T) {
	first := r.unlinkedMember(t, "KcAbsageNehmen1", "kc-absage-nehmen1@example.org")
	second := r.unlinkedMember(t, "KcAbsageNehmen2", "kc-absage-nehmen2@example.org")
	third := r.unlinkedMember(t, "KcAbsageNehmen3", "kc-absage-nehmen3@example.org")
	r.failFrom(http.MethodPut, "/users/"+second.subject)
	outage, line := r.runAction(t, "import", importLogMessage)
	r.check(t, "Übernehmen, Keycloak fällt beim zweiten Konto aus: 503, im Log abgebrochen und das erste gezählt", "503|true|false|false|1|1|1",
		outage.code()+"|"+r.isLinked(t, first)+"|"+r.isLinked(t, second)+"|"+r.isLinked(t, third)+"|"+
			isCounted(line, "linked")+"|"+has(line, "failed=0")+"|"+has(line, "is_complete=false"))
	r.fail(http.MethodPut, "/users/"+second.subject)
	answer, line := r.runAction(t, "import", importLogMessage)
	r.check(t, "Übernehmen, Fehler nur zum zweiten Konto: das dritte wird verknüpft, der Bericht nennt das zweite", "200|false|true|1|1|1",
		answer.code()+"|"+r.isLinked(t, second)+"|"+r.isLinked(t, third)+"|"+has(answer.Body, second.email+transferReasonFailed)+"|"+
			has(line, "failed=1")+"|"+has(line, "is_complete=true"))
	r.exec(t, "DELETE FROM users WHERE email LIKE 'kc-absage-nehmen%'")
}

// checkCopiesWithFailingAccount: „Lokale Passwort-Kopien löschen“ ebenso. Wer in Keycloak gelöscht ist, behält seine Kopie: Sie ist
// sein letztes Passwort.
func (r *refusalsTest) checkCopiesWithFailingAccount(t *testing.T) {
	r.saveKeycloakSettings(t, r.fake, true, true)
	defer r.saveKeycloakSyncSettings(t, r.fake, false)
	r.createMember(t, "KcAbsageKopie1", "kc-absage-kopie1@example.org")
	failing := r.createMember(t, "KcAbsageKopie2", "kc-absage-kopie2@example.org")
	gone := r.createMember(t, "KcAbsageKopie3", "kc-absage-kopie3@example.org")
	last := r.createMember(t, "KcAbsageKopie4", "kc-absage-kopie4@example.org")
	copies := func() string {
		return r.queryText(t, `SELECT string_agg((password_hash IS NOT NULL)::text, '|' ORDER BY email) FROM users WHERE email LIKE 'kc-absage-kopie%'`)
	}
	r.check(t, "Vorbereitung: vier Konten mit Kopie", "true|true|true|true", copies())
	r.fake.RemoveUser(gone.subject)

	r.failFrom(http.MethodGet, "/users/"+failing.subject+"/credentials")
	outage, line := r.runAction(t, "local-passwords/clear", copiesLogMessage)
	r.check(t, "Kopien löschen, Keycloak fällt beim zweiten Konto aus: 503, nur die erste ist weg, im Log abgebrochen und gezählt",
		"503|false|true|true|true|1|1|1", outage.code()+"|"+copies()+"|"+isCounted(line, "cleared")+"|"+has(line, "failed=0")+"|"+has(line, "is_complete=false"))

	r.fail(http.MethodGet, "/users/"+failing.subject+"/credentials")
	answer, line := r.runAction(t, "local-passwords/clear", copiesLogMessage)
	r.check(t, "Kopien löschen, ein Fehler und ein in Keycloak gelöschter Nutzer: nur diese zwei behalten ihre, der Bericht nennt sie",
		"200|false|true|true|false|1|1|0|1", answer.code()+"|"+copies()+"|"+has(answer.Body, failing.email+transferReasonFailed)+"|"+
			has(answer.Body, gone.email+transferReasonFailed)+"|"+has(answer.Body, last.email)+"|"+has(line, "is_complete=true"))
	r.check(t, "… und zählt sie", "true", fmt.Sprint(mustAtoi(t, reportCount(answer.Body, "Fehlgeschlagen")) >= 2))
}
