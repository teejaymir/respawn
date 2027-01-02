//go:build e2e

package e2e

// Bereich „Geänderte E-Mail-Adresse“: Mit dem Schalter „E-Mail-Adressen müssen bestätigt werden“ ist eine neue Adresse unter „Mein Konto“
// nur vorgemerkt, bis der Link in der Mail dorthin bestätigt ist (Issue #291). Hier steht alles ohne Keycloak, das verknüpfte Konto in
// email_change_keycloak_test.go, die Sperren in lock_order_email_change_test.go.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
)

// noteWaiting ist der Anfang des Hinweises unter „Mein Konto“, solange eine Adresse vorgemerkt ist.
const noteWaiting = "Vorgemerkt: <strong>"

// Betreffzeilen, an denen die Tests die Mails auseinanderhalten.
const (
	changeSubject  = "Bestätige deine neue E-Mail-Adresse"
	changedSubject = "Die E-Mail-Adresse deines Kontos"
)

// emailChangeArea hält, was alle Prüfungen des Bereichs brauchen: den Mailserver, der Schalter ist an.
type emailChangeArea struct {
	suite *suite
	mails *mailtest.Server
}

// emailChanger ist ein Konto mit dem Passwort passwort123 und bestätigter Adresse, angemeldet in owner.
type emailChanger struct {
	area                *emailChangeArea
	id, nickname, email string
	owner               *client
}

// testEmailChange schaltet Mailserver, öffentliche Adresse und Bestätigung ein und am Ende wieder aus.
func (s *suite) testEmailChange(t *testing.T) {
	if s.adminClient == nil || s.anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()
	area := &emailChangeArea{suite: s, mails: fake}
	area.setPublicURL(t, confirmationPublicURL)
	area.saveMailSettings(t, true, true)

	t.Run("Vormerken und bestätigen", area.testConfirmed)
	t.Run("Bis dahin gilt die alte", area.testOldAddressStays)
	t.Run("Was sie beendet", area.testEnds)
	t.Run("Neues Passwort", area.testNewPassword)
	t.Run("Knöpfe", area.testButtons)
	t.Run("Mails", area.testMails)
	t.Run("Zwei Links", area.testUsedOnce)
	t.Run("Schon eingetragen", area.testAlreadyThere)
	t.Run("Zwei Konten", area.testRivals)
	t.Run("Währenddessen geändert", area.testChangedMeanwhile)
	t.Run("Zugriff", area.testAccess)
	t.Run("Mit Keycloak", area.testLinkedAccounts)
	t.Run("Sperren", area.testLocks)

	area.saveMailSettings(t, false, false)
	area.setPublicURL(t, discordPublicURL)
	s.exec(t, "DELETE FROM users WHERE email LIKE 'wechsel-%@example.org'")
}

// ---------- Helfer ----------

// setPublicURL setzt die öffentliche Adresse, aus der die Links in den Mails entstehen.
func (area *emailChangeArea) setPublicURL(t *testing.T, publicURL string) {
	t.Helper()
	area.suite.adminClient.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", publicURL))
}

// saveMailSettings schaltet den Mailserver (Fake) und die Bestätigung.
func (area *emailChangeArea) saveMailSettings(t *testing.T, isEnabled, requiresConfirmation bool) {
	t.Helper()
	form := formValues("host", area.mails.Host(), "port", strconv.Itoa(area.mails.Port()), "encryption", "none",
		"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
	if isEnabled {
		form.Set("is_enabled", "on")
	}
	if requiresConfirmation {
		form.Set("requires_confirmed_addresses", "on")
	}
	area.suite.check(t, "Mailserver speichern", "/admin/settings/mail", area.suite.adminClient.postHTMX(t, "/admin/settings/mail", form).header("HX-Redirect"))
}

// newMember registriert ein Konto, bestätigt seine Adresse und meldet es an. Alle Adressen des Bereichs beginnen mit „wechsel-“.
func (area *emailChangeArea) newMember(t *testing.T, nickname string) *emailChanger {
	t.Helper()
	member := &emailChanger{area: area, nickname: nickname, email: "wechsel-" + strings.ToLower(nickname) + "@example.org"}
	area.suite.registerPlayer(t, nickname, member.email)
	area.suite.exec(t, "UPDATE users SET email_confirmed_at = now(), requires_email_confirmation = false WHERE email = $1", member.email)
	member.id = area.suite.queryText(t, "SELECT id FROM users WHERE email = $1", member.email)
	requireID(t, "Konto "+nickname, member.id)
	member.owner = area.suite.loginPlayer(t, member.email)
	return member
}

// change schickt das Formular „E-Mail ändern“ mit dem richtigen Passwort ab.
func (member *emailChanger) change(t *testing.T, newEmail string) response {
	t.Helper()
	return member.owner.postHTMX(t, "/account/email", changeForm(newEmail))
}

// changeForm ist das Formular „E-Mail ändern“ mit dem Passwort passwort123.
func changeForm(newEmail string) url.Values {
	return formValues("email", newEmail, "email_confirm", newEmail, "current_password", "passwort123")
}

// note merkt newEmail vor und liefert den Token aus der Mail dorthin.
func (member *emailChanger) note(t *testing.T, newEmail string) string {
	t.Helper()
	answer := member.change(t, newEmail)
	member.area.suite.check(t, "Adresse vormerken: "+newEmail, "200|"+newEmail, answer.code()+"|"+notedIn(answer.Body))
	return member.area.latestToken(t, newEmail)
}

// notedIn liefert die vorgemerkte Adresse aus „E-Mail ändern“, „-“ ohne.
func notedIn(body string) string {
	_, rest, isNoted := strings.Cut(body, noteWaiting)
	if !isNoted {
		return "-"
	}
	noted, _, _ := strings.Cut(rest, "</strong>")
	return noted
}

// noted liefert die vorgemerkte Adresse, die „Mein Konto“ zeigt, „-“ ohne.
func (member *emailChanger) noted(t *testing.T) string {
	t.Helper()
	return notedIn(member.owner.get(t, "/account").Body)
}

// state liefert „Adresse|bestätigt“ des Kontos.
func (member *emailChanger) state(t *testing.T) string {
	t.Helper()
	return member.area.suite.queryText(t, "SELECT email || '|' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", member.id)
}

// login meldet sich in einem neuen Browser an und liefert den Status.
func (area *emailChangeArea) login(t *testing.T, email, password string) string {
	t.Helper()
	return area.suite.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code()
}

// mailsTo liefert die Mails an recipient, deren Betreff mit subject beginnt, sobald es count sind (höchstens fünf Sekunden später).
func (area *emailChangeArea) mailsTo(recipient, subject string, count int) []mailtest.Message {
	deadline := time.Now().Add(5 * time.Second)
	for {
		var found []mailtest.Message
		for _, message := range area.mails.MessagesTo(recipient) {
			if strings.HasPrefix(message.Header("Subject"), subject) {
				found = append(found, message)
			}
		}
		if len(found) >= count || time.Now().After(deadline) {
			return found
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// countMails liefert, wie viele solche Mails da sind, sobald es mindestens count sind.
func (area *emailChangeArea) countMails(recipient, subject string, count int) string {
	return strconv.Itoa(len(area.mailsTo(recipient, subject, count)))
}

// mailTo liefert die erste Mail an recipient, deren Betreff mit subject beginnt. Ohne eine bricht der Test ab.
func (area *emailChangeArea) mailTo(t *testing.T, recipient, subject string) mailtest.Message {
	t.Helper()
	received := area.mailsTo(recipient, subject, 1)
	if len(received) == 0 {
		t.Fatalf("FAIL [%s] keine mail „%s“ an %s", area.suite.section, subject, recipient)
	}
	return received[0]
}

// latestToken liefert den Token aus der neuesten Mail „neue Adresse bestätigen“ an recipient.
func (area *emailChangeArea) latestToken(t *testing.T, recipient string) string {
	t.Helper()
	received := area.mailsTo(recipient, changeSubject, 1)
	if len(received) == 0 {
		t.Fatalf("FAIL [%s] keine mail an %s", area.suite.section, recipient)
	}
	tokens := submatches(received[len(received)-1].Text(), `/account/confirm-email\?token=([A-Za-z0-9_-]+)`)
	if len(tokens) != 1 {
		t.Fatalf("FAIL [%s] %d links in der mail an %s", area.suite.section, len(tokens), recipient)
	}
	return tokens[0]
}

// confirm drückt den Knopf hinter dem Link und liefert „Status|Text der Seite“, der Text ist einer aus linkAnswers.
func (area *emailChangeArea) confirm(t *testing.T, sender *client, token string) string {
	t.Helper()
	return describeLinkAnswer(sender.post(t, "/account/confirm-email", formValues("token", token)))
}

// open öffnet die Seite hinter dem Link, ohne etwas zu bestätigen. Liefert dasselbe wie confirm.
func (area *emailChangeArea) open(t *testing.T, token string) string {
	t.Helper()
	return describeLinkAnswer(area.suite.anonymous.get(t, "/account/confirm-email?token="+token))
}

// linkAnswers sind die Texte der Seite hinter dem Link, jeder steht für genau einen Ausgang. „ersetzt“ und „offen“ gehören zu einer Adresse,
// die die alte wirklich noch ersetzt und andere Geräte abmeldet.
var linkAnswers = map[string]string{
	"Danke! Deine neue E-Mail-Adresse ist bestätigt.":                     "ersetzt",
	"Danke! Deine E-Mail-Adresse ist bestätigt.":                          "bestätigt",
	"Sie ersetzt dann die bisherige Adresse deines Kontos":                "offen",
	"Dieser Bestätigungslink wurde schon benutzt oder gilt nicht mehr.":   "benutzt",
	"Dieser Bestätigungslink ist abgelaufen. Trag die neue Adresse":       "abgelaufen",
	"Die E-Mail-Adresse des Kontos wurde inzwischen geändert":             "geändert",
	"Dieses Konto ist gesperrt":                                           "gesperrt",
	"Diese E-Mail-Adresse gehört inzwischen zu einem anderen Konto.":      "vergeben",
	"Diese E-Mail-Adresse wird nicht angenommen. Bitte wende dich":        "abgelehnt",
	"Die Adresse kann gerade nicht geändert werden. Bitte öffne den Link": "ausfall",
	"Dieser Bestätigungslink ist ungültig.":                               "ungültig",
}

// describeLinkAnswer liefert „Status|Ausgang“, mit mehreren oder keinem Ausgang fällt der Vergleich auf.
func describeLinkAnswer(answer response) string {
	var outcomes []string
	for text, outcome := range linkAnswers {
		if strings.Contains(answer.Body, text) {
			outcomes = append(outcomes, outcome)
		}
	}
	return answer.code() + "|" + strings.Join(outcomes, "+")
}

// saveAsAdmin speichert Adresse und „aktiv“ des Kontos unter Admin → Nutzer und liefert „1“, wenn es gespeichert ist.
func (area *emailChangeArea) saveAsAdmin(t *testing.T, member *emailChanger, email string, isActive bool) string {
	t.Helper()
	form := withValues(profileForm(member.nickname, email), "password", "")
	if isActive {
		form.Set("is_active", "on")
	}
	return has(area.suite.adminClient.saveLoaded(t, "/admin/users/"+member.id, form).header("HX-Trigger"), "gespeichert")
}

// makeMailsOlder schiebt die Mails des Kontos sechs Minuten zurück, damit die Pause von fünf Minuten vorbei ist.
func (member *emailChanger) makeMailsOlder(t *testing.T) {
	t.Helper()
	member.area.suite.exec(t, "UPDATE email_confirmation_sends SET sent_at = sent_at - interval '6 minutes' WHERE user_id = $1", member.id)
}

// failedSave ist der Fehler von confirmWhileRefused.
const failedSave = "ERROR: test failure (SQLSTATE P0001)"

// confirmWhileRefused bestätigt den Link, während die Datenbank das Speichern der Adresse email mit einem Fehler beendet, den niemand erwartet.
// Der Dienst wird direkt aufgerufen, weil am Ende des ganzen Laufs kein Fehler im Log der App stehen darf.
func (s *suite) confirmWhileRefused(t *testing.T, token, email string) string {
	t.Helper()
	changer := s.newOwnEmailChanger(t)
	changer.confirmation.SetAddressChanger(changer.service.ReplaceWithConfirmedEmail)
	s.exec(t, "CREATE FUNCTION refuse_email() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$")
	s.exec(t, "CREATE TRIGGER refuse_email BEFORE UPDATE OF email ON users FOR EACH ROW WHEN (NEW.email = '"+email+"') EXECUTE FUNCTION refuse_email()")
	_, err := changer.confirmation.Confirm(context.Background(), token, "")
	s.exec(t, "DROP TRIGGER refuse_email ON users")
	s.exec(t, "DROP FUNCTION refuse_email()")
	return outcomeOf(err)
}

// ---------- Vormerken und bestätigen ----------

// testConfirmed geht den ganzen Weg, einmal im eigenen Browser und einmal auf einem anderen Gerät ohne Anmeldung.
func (area *emailChangeArea) testConfirmed(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Eigen")
	const newEmail = "wechsel-eigen-neu@example.org"
	elsewhere := s.loginPlayer(t, member.email)
	s.check(t, "Formular kündigt die Mail an", "1", has(member.owner.get(t, "/account").Body, "Bis du den Link darin bestätigst, gilt die bisherige."))

	answer := member.change(t, newEmail)
	s.check(t, "Adresse ändern: nur vorgemerkt, Meldung nennt die Mail", "200|"+newEmail+"|1",
		answer.code()+"|"+notedIn(answer.Body)+"|"+has(answer.header("HX-Trigger"), "Wir haben eine Mail an "+newEmail+" geschickt."))
	s.check(t, "… das Konto hat weiter die alte, bestätigt", member.email+"|true", member.state(t))
	s.check(t, "… Mein Konto zeigt beides nach dem Neuladen", newEmail+"|1|1", member.noted(t)+"|"+
		has(member.owner.get(t, "/account").Body, "Aktuell: <strong>"+member.email+"</strong>")+"|"+has(member.owner.get(t, "/account").Body, "E-Mail-Adresse bestätigt"))
	s.check(t, "… mit der neuen meldet sich niemand an, mit der alten schon", "401|303", area.login(t, newEmail, "passwort123")+"|"+area.login(t, member.email, "passwort123"))
	s.check(t, "… beide Sitzungen gelten, die alte Adresse hat keine Mail", "200|200|0",
		member.owner.get(t, "/account").code()+"|"+elsewhere.get(t, "/account").code()+"|"+area.countMails(member.email, changedSubject, 0))

	token := area.latestToken(t, newEmail)
	s.check(t, "Seite hinter dem Link: warnt vor dem Abmelden, ändert nichts", "200|offen|1|"+member.email+"|true",
		area.open(t, token)+"|"+has(s.anonymous.get(t, "/account/confirm-email?token="+token).Body, "auf allen anderen Geräten abgemeldet")+"|"+member.state(t))
	s.check(t, "… zeigt die Adresse nur gekürzt", "1|0", has(s.anonymous.get(t, "/account/confirm-email?token="+token).Body, "w***@example.org")+"|"+
		has(s.anonymous.get(t, "/account/confirm-email?token="+token).Body, newEmail))
	s.check(t, "Bestätigen im eigenen Browser", "200|ersetzt", area.confirm(t, member.owner, token))
	s.check(t, "… die neue gilt, gleich bestätigt, nichts mehr vorgemerkt", newEmail+"|true|-", member.state(t)+"|"+member.noted(t))
	s.check(t, "… diese Sitzung bleibt, die andere ist zu Ende", "200|303", member.owner.get(t, "/account").code()+"|"+elsewhere.get(t, "/account").code())
	s.check(t, "… Anmelden nur noch mit der neuen", "401|303", area.login(t, member.email, "passwort123")+"|"+area.login(t, newEmail, "passwort123"))
	s.check(t, "… die alte Adresse hat genau eine Mail, ohne die neue", "1|0", area.countMails(member.email, changedSubject, 1)+"|"+
		has(area.mailTo(t, member.email, changedSubject).Text(), newEmail))
	s.check(t, "Der Link noch einmal", "409|benutzt|409|benutzt", area.confirm(t, member.owner, token)+"|"+area.open(t, token))

	// Auf dem Handy ohne Anmeldung: Dann endet auch die Sitzung, in der geändert wurde. Eine fremde Sitzung im selben Browser bleibt.
	phone, stranger := area.newMember(t, "Handy"), area.newMember(t, "Fremd")
	token = phone.note(t, "wechsel-handy-neu@example.org")
	s.check(t, "Bestätigen in einem Browser, in dem jemand anderes angemeldet ist", "200|ersetzt", area.confirm(t, stranger.owner, token))
	s.check(t, "… ändert nur das Konto des Links", "wechsel-handy-neu@example.org|true|"+stranger.email+"|true", phone.state(t)+"|"+stranger.state(t))
	s.check(t, "… dessen Sitzung endet, die fremde bleibt", "303|200", phone.owner.get(t, "/account").code()+"|"+stranger.owner.get(t, "/account").code())

	// Auch eine unbestätigte Adresse lässt sich ersetzen, die neue ist danach bestätigt
	unconfirmed := area.newMember(t, "Unbestaetigt")
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", unconfirmed.id)
	token = unconfirmed.note(t, "wechsel-unbestaetigt-neu@example.org")
	s.check(t, "Bisherige Adresse unbestätigt: die neue ist danach bestätigt", "200|ersetzt|wechsel-unbestaetigt-neu@example.org|true",
		area.confirm(t, s.anonymous, token)+"|"+unconfirmed.state(t))
	s.check(t, "Log: vorgemerkt und bestätigt, ohne Adresse und Token", "1|0|0",
		has(appLog.String(), `msg="e-mail address confirmed" user_id=`+unconfirmed.id+" purpose=change")+"|"+
			has(appLog.String(), "wechsel-unbestaetigt-neu@example.org")+"|"+has(appLog.String(), token))
}

// testOldAddressStays prüft, was bis zur Bestätigung an die alte Adresse geht und dass das Aufräumen das Konto nicht anfasst.
func (area *emailChangeArea) testOldAddressStays(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Alt")
	const newEmail = "wechsel-alt-neu@example.org"
	s.exec(t, "UPDATE users SET created_at = now() - interval '30 days' WHERE id = $1", member.id)
	member.note(t, newEmail)
	s.application.RunNotificationTasks(context.Background(), s.appLogger)
	s.check(t, "Konto älter als 7 Tage: überlebt das Aufräumen, weiter vorgemerkt", member.email+"|true|"+newEmail, member.state(t)+"|"+member.noted(t))

	s.anonymous.post(t, "/account/forgot-password", formValues("email", newEmail))
	s.anonymous.post(t, "/account/forgot-password", formValues("email", member.email))
	s.check(t, "„Passwort vergessen?“ geht an die alte Adresse, nicht an die neue", "1|1",
		area.countMails(member.email, "Neues Passwort", 1)+"|"+strconv.Itoa(len(area.mails.MessagesTo(newEmail))))
}

// ---------- Was sie beendet ----------

// testEnds prüft je Ereignis außer dem Passwort, was aus der vorgemerkten Adresse und dem Link wird.
func (area *emailChangeArea) testEnds(t *testing.T) {
	s, admin := area.suite, area.suite.adminClient
	moved := area.newMember(t, "Orga")
	token := moved.note(t, "wechsel-orga-neu@example.org")
	s.check(t, "Orga trägt eine andere Adresse ein: gilt sofort, nichts mehr vorgemerkt", "1|wechsel-orga-direkt@example.org|false|-",
		area.saveAsAdmin(t, moved, "wechsel-orga-direkt@example.org", true)+"|"+moved.state(t)+"|"+moved.noted(t))
	s.check(t, "… Link: Adresse inzwischen geändert", "409|geändert|409|geändert", area.open(t, token)+"|"+area.confirm(t, s.anonymous, token))
	s.check(t, "… nichts geändert", "wechsel-orga-direkt@example.org|false", moved.state(t))

	locked := area.newMember(t, "Gesperrt")
	token = locked.note(t, "wechsel-gesperrt-neu@example.org")
	s.check(t, "Konto gesperrt: Link abgelehnt", "1|403|gesperrt|403|gesperrt",
		area.saveAsAdmin(t, locked, locked.email, false)+"|"+area.open(t, token)+"|"+area.confirm(t, s.anonymous, token))
	s.check(t, "… die Seite schickt niemanden zu „Mein Konto“, wo er nicht hineinkommt", "0",
		has(s.anonymous.get(t, "/account/confirm-email?token="+token).Body, "Welche Adresse für dein Konto gilt"))
	s.check(t, "… und ruht nur: nach dem Entsperren gilt er wieder", "1|200|ersetzt|wechsel-gesperrt-neu@example.org|true",
		area.saveAsAdmin(t, locked, locked.email, true)+"|"+area.confirm(t, s.anonymous, token)+"|"+locked.state(t))

	marked := area.newMember(t, "Markiert")
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", marked.id)
	token = marked.note(t, "wechsel-markiert-neu@example.org")
	s.check(t, "„Als bestätigt markieren“ meint die alte Adresse, die neue bleibt vorgemerkt", "/admin/users/"+marked.id+"|"+marked.email+"|true|wechsel-markiert-neu@example.org",
		s.markEmailConfirmed(t, marked.id).header("HX-Redirect")+"|"+marked.state(t)+"|"+marked.noted(t))
	// Ebenso der Link für die alte Adresse
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", marked.id)
	s.check(t, "… ebenso der Link an die alte", "200|bestätigt|wechsel-markiert-neu@example.org",
		area.confirm(t, s.anonymous, s.openConfirmationLink(t, marked.id, marked.email))+"|"+marked.noted(t))
	s.check(t, "… der Link an die neue gilt weiter", "200|ersetzt", area.confirm(t, s.anonymous, token))

	expired := area.newMember(t, "Abgelaufen")
	token = expired.note(t, "wechsel-abgelaufen-neu@example.org")
	s.exec(t, "UPDATE email_confirmation_tokens SET expires_at = now() - interval '1 minute' WHERE user_id = $1", expired.id)
	s.check(t, "Nach 48 Stunden: nichts mehr vorgemerkt, Link abgelaufen", "-|410|abgelaufen|410|abgelaufen",
		expired.noted(t)+"|"+area.open(t, token)+"|"+area.confirm(t, s.anonymous, token))

	deleted := area.newMember(t, "Geloescht")
	token = deleted.note(t, "wechsel-geloescht-neu@example.org")
	admin.deleteHTMX(t, "/admin/users/"+deleted.id)
	s.check(t, "Konto gelöscht: Link ungültig", "404|ungültig|404|ungültig", area.open(t, token)+"|"+area.confirm(t, s.anonymous, token))

	// Schalter aus: Was vorgemerkt ist, gilt weiter; eine neue Änderung wirkt sofort und macht den Link ungültig
	switched := area.newMember(t, "Schalter")
	token = switched.note(t, "wechsel-schalter-neu@example.org")
	stillValid := area.newMember(t, "Schalteroffen")
	validToken := stillValid.note(t, "wechsel-schalteroffen-neu@example.org")
	area.saveMailSettings(t, true, false)
	page := switched.owner.get(t, "/account").Body
	s.check(t, "Schalter aus: weiter vorgemerkt, das Formular kündigt keine Mail mehr an", "wechsel-schalter-neu@example.org|0", notedIn(page)+"|"+has(page, "gilt die bisherige."))
	direct := switched.change(t, "wechsel-schalter-direkt@example.org")
	s.check(t, "… eine neue Änderung wirkt sofort, wie bisher unbestätigt", "200|1|-|wechsel-schalter-direkt@example.org|false",
		direct.code()+"|"+has(direct.header("HX-Trigger"), "Andere Sitzungen wurden abgemeldet.")+"|"+notedIn(direct.Body)+"|"+switched.state(t))
	s.check(t, "… der alte Link gilt nicht mehr, der andere schon", "409|geändert|200|ersetzt", area.confirm(t, s.anonymous, token)+"|"+area.confirm(t, s.anonymous, validToken))
	area.saveMailSettings(t, true, true)
}

// testNewPassword prüft jeden Weg zu einem neuen Passwort: Eine Vormerkung, die noch mit dem alten entstand, endet mit ihm.
func (area *emailChangeArea) testNewPassword(t *testing.T) {
	s := area.suite
	for number, way := range []struct {
		name string
		// set setzt das neue Passwort neuespw123 und liefert den Status
		set      func(member *emailChanger) string
		wantCode string
	}{
		{"selbst geändert", func(member *emailChanger) string {
			return member.owner.postHTMX(t, "/account/password", formValues("current_password", "passwort123", "password", "neuespw123", "password_confirm", "neuespw123")).code()
		}, "200"},
		{"„Passwort vergessen?“", func(member *emailChanger) string {
			return s.redeemLink(t, s.openResetLink(t, member.id, "", member.email), "neuespw123")
		}, "200"},
		{"von der Orga gesetzt", func(member *emailChanger) string {
			return s.adminClient.saveLoaded(t, "/admin/users/"+member.id,
				withValues(profileForm(member.nickname, member.email), "is_active", "on", "password", "neuespw123")).code()
		}, "200"},
	} {
		member := area.newMember(t, "Passwort"+strconv.Itoa(number))
		newEmail := "wechsel-passwort-neu" + strconv.Itoa(number) + "@example.org"
		token := member.note(t, newEmail)
		s.check(t, "Neues Passwort, "+way.name, way.wantCode, way.set(member))
		member.owner.post(t, "/login", formValues("email", member.email, "password", "neuespw123"))
		s.check(t, "… nichts mehr vorgemerkt, Link geschlossen, alte Adresse gilt", "-|409|benutzt|409|benutzt|"+member.email+"|true",
			member.noted(t)+"|"+area.open(t, token)+"|"+area.confirm(t, s.anonymous, token)+"|"+member.state(t))
		s.check(t, "… „erneut senden“ belebt sie nicht", "409|1", func() string {
			answer := member.owner.postHTMX(t, "/account/email-change/resend", nil)
			return answer.code() + "|" + has(answer.Body, "Es ist keine neue E-Mail-Adresse mehr vorgemerkt.")
		}())
	}

	// Kennt der Hook nur den Keycloak-Nutzer, findet er das Konto über ihn
	member := area.newMember(t, "Subject")
	token := member.note(t, "wechsel-subject-neu@example.org")
	s.exec(t, "UPDATE users SET keycloak_subject = 'wechsel-subject' WHERE id = $1", member.id)
	service := s.newOwnEmailChanger(t).confirmation
	s.check(t, "Neues Passwort eines unbekannten Keycloak-Nutzers: beendet nichts", "ok|wechsel-subject-neu@example.org",
		outcomeOf(service.EndAddressChange(context.Background(), 0, "gibt-es-nicht"))+"|"+member.noted(t))
	s.check(t, "… ohne jede Angabe ebenso", "ok|wechsel-subject-neu@example.org", outcomeOf(service.EndAddressChange(context.Background(), 0, ""))+"|"+member.noted(t))
	s.check(t, "… des eigenen: beendet", "ok|-|409|benutzt",
		outcomeOf(service.EndAddressChange(context.Background(), 0, "wechsel-subject"))+"|"+member.noted(t)+"|"+area.confirm(t, s.anonymous, token))
	s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", member.id)

	// Das Passwort wird neu, während jemand mit dem alten vormerkt: Der Nachweis gilt dann nicht mehr
	late := area.newMember(t, "Spaet")
	const lateEmail = "wechsel-spaet-neu@example.org"
	result := s.duringChange(t, "UPDATE users SET password_hash = password_hash || 'x' WHERE id = $1", s.lockID(t, "SELECT id FROM users WHERE id = $1", late.id),
		lockSide{"Vormerken", func(context.Context) string {
			answer := late.change(t, lateEmail)
			return answer.code() + "|" + has(answer.Body, "Das aktuelle Passwort ist falsch.") + "|" + notedIn(answer.Body)
		}})
	s.check(t, "Neues Passwort während des Vormerkens: abgelehnt, nichts vorgemerkt, keine Mail", "200|1|-|-|0",
		result+"|"+late.noted(t)+"|"+area.countMails(lateEmail, changeSubject, 0))
}

// ---------- Knöpfe, Mails und Grenzen ----------

// testButtons prüft „erneut senden“, „verwerfen“ und eine zweite Adresse, mit und ohne HTMX.
func (area *emailChangeArea) testButtons(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Knopf")
	const firstEmail, secondEmail = "wechsel-knopf-eins@example.org", "wechsel-knopf-zwei@example.org"
	firstToken := member.note(t, firstEmail)

	tooSoon := member.owner.postHTMX(t, "/account/email-change/resend", nil)
	s.check(t, "Erneut senden nach Sekunden: 429, weiter vorgemerkt", "429|1|"+firstEmail+"|1",
		tooSoon.code()+"|"+has(tooSoon.Body, "noch keine 5 Minuten alt")+"|"+member.noted(t)+"|"+area.countMails(firstEmail, changeSubject, 1))
	member.makeMailsOlder(t)
	s.exec(t, "UPDATE email_confirmation_tokens SET expires_at = now() + interval '1 hour' WHERE user_id = $1", member.id)
	again := member.owner.postHTMX(t, "/account/email-change/resend", nil)
	s.check(t, "… nach fünf Minuten: zweite Mail, Block mit Adresse, wieder 48 Stunden", "200|"+firstEmail+"|2|true",
		again.code()+"|"+notedIn(again.Body)+"|"+area.countMails(firstEmail, changeSubject, 2)+"|"+
			s.queryText(t, "SELECT (max(expires_at) > now() + interval '47 hours')::text FROM email_confirmation_tokens WHERE user_id = $1", member.id))
	s.check(t, "… beide Links gelten", "200|offen|200|offen", area.open(t, firstToken)+"|"+area.open(t, area.latestToken(t, firstEmail)))
	member.makeMailsOlder(t)
	s.check(t, "… ohne HTMX: Weiterleitung", "303 /account", member.owner.post(t, "/account/email-change/resend", nil).codeAndRedirect())

	secondToken := member.note(t, secondEmail)
	s.check(t, "Zweite Adresse ohne Pause vorgemerkt, sie ersetzt die erste", secondEmail+"|409|benutzt|200|offen",
		member.noted(t)+"|"+area.confirm(t, s.anonymous, firstToken)+"|"+area.open(t, secondToken))
	member.makeMailsOlder(t)
	s.check(t, "Dieselbe Adresse noch einmal eingetragen: wie erneut senden", "200|"+secondEmail+"|200|offen",
		member.change(t, secondEmail).code()+"|"+member.noted(t)+"|"+area.open(t, secondToken))

	discarded := member.owner.postHTMX(t, "/account/email-change/discard", nil)
	s.check(t, "Verwerfen: Block ohne Vormerkung, Meldung", "200|-|1", discarded.code()+"|"+notedIn(discarded.Body)+"|"+has(discarded.header("HX-Trigger"), "deine bisherige gilt weiter"))
	s.check(t, "… beide Links geschlossen, alte Adresse gilt", "409|benutzt|409|benutzt|"+member.email+"|true",
		area.confirm(t, s.anonymous, secondToken)+"|"+area.confirm(t, s.anonymous, area.latestToken(t, secondEmail))+"|"+member.state(t))
	for _, path := range []string{"/account/email-change/discard", "/account/email-change/resend"} {
		refused := member.owner.postHTMX(t, path, nil)
		s.check(t, "Nichts mehr vorgemerkt: "+path, "409|1", refused.code()+"|"+has(refused.Body, "Es ist keine neue E-Mail-Adresse mehr vorgemerkt."))
	}
	member.makeMailsOlder(t)
	member.note(t, firstEmail)
	s.check(t, "Verwerfen ohne HTMX: Weiterleitung, nichts mehr vorgemerkt", "303 /account|-", member.owner.post(t, "/account/email-change/discard", nil).codeAndRedirect()+"|"+member.noted(t))

	// Feldfehler: Die Vormerkung bleibt zu sehen, mit und ohne HTMX
	member.makeMailsOlder(t)
	member.note(t, firstEmail)
	wrong := formValues("email", "x", "email_confirm", "y", "current_password", "")
	s.check(t, "Feldfehler zeigt die Vormerkung weiter", "200|"+firstEmail+"|422|"+firstEmail, func() string {
		withHTMX, withoutHTMX := member.owner.postHTMX(t, "/account/email", wrong), member.owner.post(t, "/account/email", wrong)
		return withHTMX.code() + "|" + notedIn(withHTMX.Body) + "|" + withoutHTMX.code() + "|" + notedIn(withoutHTMX.Body)
	}())
	page := member.owner.get(t, "/account").Body
	for _, form := range []string{"email-change-resend-form", "email-change-discard-form"} {
		s.check(t, "Knopf gehört zu einem eigenen Formular vor „E-Mail ändern“: "+form, "1|1",
			has(page, `type="submit" form="`+form+`"`)+"|"+appearsBefore(page, `<form id="`+form+`"`, `<form id="email-form"`))
	}
}

// testMails prüft die Mail selbst, die Grenzen und was gilt, wenn sie nicht hinausgeht.
func (area *emailChangeArea) testMails(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Mailinhalt")
	const newEmail, brokenEmail = "wechsel-mail-neu@example.org", "wechsel-mail-kaputt@example.org"
	token := member.note(t, newEmail)
	message := area.mailTo(t, newEmail, changeSubject)
	link := confirmationPublicURL + "/account/confirm-email?token=" + token
	s.check(t, "Mail an die neue Adresse: Link in Text und HTML, 48 Stunden, was Fremde tun sollen", "1|1|1|1",
		has(message.Text(), link)+"|"+has(message.HTML(), `href="`+link+`"`)+"|"+has(message.Text(), "48 Stunden")+"|"+has(message.Text(), "bestätige nichts"))
	content := message.Header("Subject") + message.Text() + message.HTML()
	s.check(t, "… nennt weder das Konto noch die alte Adresse", "0|0", has(content, member.nickname)+"|"+has(content, member.email))

	// Der Mailserver lehnt ab: beim Ersetzen ist danach nichts mehr vorgemerkt, beim erneuten Senden bleibt der alte Link
	area.mails.FailRecipient(newEmail)
	member.makeMailsOlder(t)
	failed := member.owner.postHTMX(t, "/account/email-change/resend", nil)
	s.check(t, "Erneut senden scheitert: 502, der alte Link gilt weiter", "502|1|"+newEmail+"|200|offen",
		failed.code()+"|"+has(failed.Body, "konnte nicht gesendet werden")+"|"+member.noted(t)+"|"+area.open(t, token))
	area.mails.FailRecipient(brokenEmail)
	failed = member.change(t, brokenEmail)
	s.check(t, "Andere Adresse, Mail scheitert: 502, nichts mehr vorgemerkt, auch nicht die erste", "502|1|-|409|benutzt|"+member.email+"|true",
		failed.code()+"|"+has(failed.Body, "konnte nicht gesendet werden")+"|"+member.noted(t)+"|"+area.open(t, token)+"|"+member.state(t))
	area.mails.AcceptRecipient(brokenEmail)
	s.check(t, "… der gescheiterte Versuch zählt nicht: gleich noch einmal klappt es", "200|"+brokenEmail, member.change(t, brokenEmail).code()+"|"+member.noted(t))

	// Zehn Mails am Tag, je Konto und je Adresse
	s.exec(t, `INSERT INTO email_confirmation_sends (user_id, email, sent_at)
		SELECT $1, 'irgendwo@example.org', now() - interval '1 hour' FROM generate_series(1, 9)`, member.id)
	limited := member.change(t, "wechsel-mail-elfte@example.org")
	s.check(t, "Zehn Mails des Kontos heute: 429, die Vormerkung bleibt, keine Mail", "429|1|"+brokenEmail+"|0",
		limited.code()+"|"+has(limited.Body, "zu viele Bestätigungsmails")+"|"+member.noted(t)+"|"+area.countMails("wechsel-mail-elfte@example.org", changeSubject, 0))
	flooder := area.newMember(t, "Flut")
	s.exec(t, `INSERT INTO email_confirmation_sends (user_id, email, sent_at)
		SELECT $1, 'WECHSEL-flut-opfer@example.org', now() - interval '1 hour' FROM generate_series(1, 10)`, member.id)
	limited = flooder.change(t, "wechsel-flut-opfer@example.org")
	s.check(t, "Zehn Mails an die Adresse heute, von einem anderen Konto: 429", "429|1|-", limited.code()+"|"+has(limited.Body, "zu viele Bestätigungsmails")+"|"+flooder.noted(t))

	// Ohne öffentliche Adresse gäbe es keinen Link: abgelehnt, bevor etwas geprüft wird
	area.setPublicURL(t, "")
	withoutPassword := changeForm("wechsel-flut-neu@example.org")
	withoutPassword.Set("current_password", "falsch1234")
	withoutURL := flooder.owner.postHTMX(t, "/account/email", withoutPassword)
	s.check(t, "Öffentliche Adresse fehlt: 503 mit Hinweis, nichts geändert", "503|1|-|"+flooder.email+"|true",
		withoutURL.code()+"|"+has(withoutURL.Body, "Die öffentliche Adresse fehlt (Admin → Darstellung).")+"|"+flooder.noted(t)+"|"+flooder.state(t))
	area.setPublicURL(t, confirmationPublicURL)
}

// ---------- Andere Konten und Zugriff ----------

// testRivals prüft vergebene Adressen: gleich beim Vormerken und wenn erst danach jemand anderes sie bekommt.
func (area *emailChangeArea) testRivals(t *testing.T) {
	s := area.suite
	first, second := area.newMember(t, "Erster"), area.newMember(t, "Zweiter")
	taken := first.change(t, second.email)
	s.check(t, "Vergebene Adresse: Feldfehler wie bisher, nichts vorgemerkt, keine Mail", "200|1|-|0",
		taken.code()+"|"+has(taken.Body, "Diese E-Mail-Adresse wird bereits verwendet.")+"|"+notedIn(taken.Body)+"|"+area.countMails(second.email, changeSubject, 0))
	wrongForm := changeForm(second.email)
	wrongForm.Set("current_password", "falsch1234")
	wrong := first.owner.postHTMX(t, "/account/email", wrongForm)
	s.check(t, "… mit falschem Passwort verrät sie nichts", "200|1|0",
		wrong.code()+"|"+has(wrong.Body, "Das aktuelle Passwort ist falsch.")+"|"+has(wrong.Body, "wird bereits verwendet"))
	s.check(t, "… mit Tags: abgelehnt", "200|1|-", func() string {
		answer := first.change(t, "<script>alert(1)</script>@example.org")
		return answer.code() + "|" + has(answer.Body, "Ungültige E-Mail-Adresse") + "|" + notedIn(answer.Body)
	}())

	const wantedEmail = "wechsel-begehrt@example.org"
	firstToken, secondToken := first.note(t, wantedEmail), second.note(t, wantedEmail)
	s.check(t, "Zwei Konten merken dieselbe Adresse vor: wer zuerst bestätigt, bekommt sie", "200|ersetzt|409|vergeben",
		area.confirm(t, s.anonymous, secondToken)+"|"+area.confirm(t, s.anonymous, firstToken))
	s.check(t, "… der andere behält seine und kann den Link nicht mehr nutzen", wantedEmail+"|true|"+first.email+"|true|409|benutzt|-",
		second.state(t)+"|"+first.state(t)+"|"+area.confirm(t, s.anonymous, firstToken)+"|"+first.noted(t))
	s.check(t, "… niemand meldet dessen alter Adresse einen Wechsel, seine Sitzung gilt", "0|200",
		area.countMails(first.email, changedSubject, 0)+"|"+first.owner.get(t, "/account").code())

	// Die Datenbank fällt beim Speichern aus: Der Link gilt danach wieder
	failing := area.newMember(t, "Dbfehler")
	token := failing.note(t, "wechsel-dbfehler-neu@example.org")
	s.check(t, "Datenbankfehler beim Speichern: alte Adresse gilt, weiter vorgemerkt", failedSave+"|"+failing.email+"|true|wechsel-dbfehler-neu@example.org",
		s.confirmWhileRefused(t, token, "wechsel-dbfehler-neu@example.org")+"|"+failing.state(t)+"|"+failing.noted(t))
	s.check(t, "… der zweite Klick klappt", "200|ersetzt", area.confirm(t, s.anonymous, token))
}

// testAccess prüft die neuen Routen ohne Anmeldung und während einer Übernahme.
func (area *emailChangeArea) testAccess(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Uebernommen")
	const newEmail = "wechsel-uebernommen-neu@example.org"
	token := member.note(t, newEmail)
	paths := []string{"/account/email-change/resend", "/account/email-change/discard"}
	for _, path := range paths {
		s.check(t, "Ohne Anmeldung: "+path, "1", has(s.anonymous.post(t, path, nil).redirectURL(), "/login"))
	}
	impersonator := s.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	s.check(t, "Übernahme starten", "/", impersonator.postHTMX(t, "/admin/users/"+member.id+"/impersonate", nil).header("HX-Redirect"))
	for _, path := range paths {
		refused := impersonator.postHTMX(t, path, nil)
		s.check(t, "Während einer Übernahme: "+path, "403|1", refused.code()+"|"+has(refused.Body, "Während einer Übernahme nicht möglich."))
	}
	s.check(t, "… der Link ebenso, die Seite zeigt die Vormerkung nicht", "403|0", impersonator.post(t, "/account/confirm-email", formValues("token", token)).code()+"|"+
		has(impersonator.get(t, "/account").Body, newEmail))
	impersonator.post(t, "/impersonation/end", nil)
	s.check(t, "… sie ist unverändert", newEmail+"|"+member.email+"|true", member.noted(t)+"|"+member.state(t))
}
