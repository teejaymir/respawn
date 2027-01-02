//go:build e2e

package e2e

// Bereich „E-Mail-Bestätigung“: Bestätigung von Adressen über einmalige Links
// (internal/emailconfirm) gegen einen Fake-SMTP-Server im Prozess. Registrierung ohne und mit
// Bestätigungspflicht, Login-Sperre mit „erneut senden“, Seite hinter dem Link (GET bestätigt
// nichts, Token nur im versteckten Feld), POST bestätigt, ungültige, abgelaufene, benutzte und
// fremde Links, Grenzen (5 Minuten, 10 je Tag und Konto, 10 je Tag und Adresse),
// Adresswechsel setzt zurück, „Bestätigung senden“ unter Mein Konto, Admin → Nutzer „Als
// bestätigt markieren“ mit Rechteprüfung, Übernahme gesperrt, fehlende öffentliche Adresse,
// Mailserver aus, und kein Token im Log. Nie ein echter Mailserver.

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
)

// confirmationPublicURL ist die öffentliche Adresse in diesem Bereich; die Links in den Mails
// müssen mit ihr beginnen (nie mit der Adresse des Testservers aus dem Host-Header).
const confirmationPublicURL = "https://lan-confirm-e2e.example.org"

// testEmailConfirmation prüft die Bestätigung von E-Mail-Adressen.
func (s *suite) testEmailConfirmation(t *testing.T) {
	admin, orga, gast, anonymous := s.adminClient, s.orgaClient, s.gastClient, s.anonymous
	if admin == nil || orga == nil || gast == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const password = "bestaetigen123"

	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()

	// mailForm schaltet den Mailserver auf den Fake; requiresConfirmation setzt den Schalter
	// „E-Mail-Adressen müssen bestätigt werden“
	mailForm := func(isEnabled, requiresConfirmation bool) url.Values {
		form := formValues("host", fake.Host(), "port", strconv.Itoa(fake.Port()), "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		if requiresConfirmation {
			form.Set("requires_confirmed_addresses", "on")
		}
		return form
	}
	registerForm := func(nickname, email string) url.Values {
		return withValues(profileForm(nickname, email), "password", password, "password_confirm", password)
	}
	// waitForMails wartet, bis beim Fake count Mails an recipient liegen (der Versand über das
	// Formular der Anmeldung läuft im Hintergrund), und liefert sie
	waitForMails := func(recipient string, count int) []mailtest.Message {
		deadline := time.Now().Add(5 * time.Second)
		for {
			received := fake.MessagesTo(recipient)
			if len(received) >= count || time.Now().After(deadline) {
				return received
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	var seenTokens []string
	// tokenFromMail holt den Token aus dem Link der Mail und prüft, dass Text und HTML
	// denselben absoluten Link mit der öffentlichen Adresse enthalten
	tokenFromMail := func(name string, message mailtest.Message) string {
		textLinks := submatches(message.Text(), `(https?://\S+/account/confirm-email\?token=[A-Za-z0-9_-]+)`)
		if len(textLinks) != 1 {
			t.Errorf("FAIL [%s] %s: %d Bestätigungslinks im Text", s.section, name, len(textLinks))
			return ""
		}
		link := textLinks[0]
		s.check(t, name+": Link mit der öffentlichen Adresse, auch im HTML", "1|1",
			boolText(strings.HasPrefix(link, confirmationPublicURL+"/account/confirm-email?token="))+"|"+
				has(message.HTML(), `href="`+link+`"`))
		token := submatches(link, `token=([A-Za-z0-9_-]+)$`)[0]
		seenTokens = append(seenTokens, token)
		return token
	}
	userIDFor := func(email string) string {
		return s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	}
	confirmationState := func(email string) string {
		return s.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text||'|'||requires_email_confirmation::text FROM users WHERE email = $1", email)
	}

	// ---------- Registrierung ohne Bestätigungspflicht bleibt wie bisher ----------
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", confirmationPublicURL))
	s.check(t, "Mailserver an, ohne Bestätigungspflicht", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false)).header("HX-Redirect"))
	plain := s.newClient(t)
	s.check(t, "Registrierung ohne Pflicht: angemeldet weiter zur Startseite", "303 /",
		plain.register(t, registerForm("Ohnebest", "ohne-bestaetigung@example.org")).codeAndRedirect())
	s.check(t, "… Konto nicht bestätigt, aber nicht gesperrt; keine Mail", "false|false|0",
		confirmationState("ohne-bestaetigung@example.org")+"|"+strconv.Itoa(len(fake.MessagesTo("ohne-bestaetigung@example.org"))))
	s.check(t, "… Mein Konto erreichbar, Status „nicht bestätigt“ mit Knopf", "200|1|1",
		plain.get(t, "/account").code()+"|"+has(plain.get(t, "/account").Body, "E-Mail-Adresse nicht bestätigt")+"|"+
			has(plain.get(t, "/account").Body, `form="confirm-email-form"`))

	// ---------- Fehlende öffentliche Adresse ----------
	s.check(t, "Bestätigungspflicht einschalten", "/admin/settings/mail",
		admin.postHTMX(t, "/admin/settings/mail", mailForm(true, true)).header("HX-Redirect"))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", ""))
	withoutURL := anonymous.register(t, registerForm("Ohneadresse", "ohne-adresse@example.org"))
	s.check(t, "Ohne öffentliche Adresse: Registrierung 503 mit Hinweis auf Admin → Darstellung, kein Konto", "503|1|0",
		withoutURL.code()+"|"+has(withoutURL.Body, "Admin → Darstellung")+"|"+
			s.queryText(t, "SELECT count(*) FROM users WHERE email = 'ohne-adresse@example.org'"))
	s.check(t, "… Mein Konto: Bestätigung senden 503", "503|1",
		plain.postHTMX(t, "/account/confirm-email/resend", nil).code()+"|"+
			has(plain.postHTMX(t, "/account/confirm-email/resend", nil).Body, "Admin → Darstellung"))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", confirmationPublicURL))

	// ---------- Registrierung mit Bestätigungspflicht ----------
	const firstEmail = "bestaetigung1@example.org"
	first := s.newClient(t)
	registered := first.register(t, registerForm("Bestaetigt1", firstEmail))
	s.check(t, "Registrierung mit Pflicht: Seite „Bitte bestätige“ statt Anmeldung", "200|1|1|1",
		registered.code()+"|"+has(registered.Body, "Bitte bestätige deine E-Mail-Adresse")+"|"+has(registered.Body, firstEmail)+"|"+
			has(registered.Body, `action="/account/confirm-email/request"`))
	s.check(t, "… noch keine Anmeldung, also kein bekanntes Gerät", "", setCookieOf(registered, knownDevicesCookieName))
	s.check(t, "… nicht angemeldet", "1", has(first.get(t, "/account").redirectURL(), "/login"))
	s.check(t, "… Konto gesperrt bis zur Bestätigung", "false|true", confirmationState(firstEmail))
	firstID := userIDFor(firstEmail)
	firstMails := fake.MessagesTo(firstEmail)
	s.check(t, "… genau eine Mail beim Fake", "1", strconv.Itoa(len(firstMails)))
	if len(firstMails) != 1 {
		t.Fatalf("keine bestätigungsmail – abbruch")
	}
	s.check(t, "… Betreff und Text der Registrierung", "1|1|1",
		has(firstMails[0].Header("Subject"), "Bitte bestätige deine E-Mail-Adresse")+"|"+
			has(firstMails[0].Text(), "erst dann kannst du dich anmelden")+"|"+has(firstMails[0].Text(), "48 Stunden"))
	firstToken := tokenFromMail("Registrierung", firstMails[0])
	s.check(t, "… nur der Hash gespeichert, Zweck registration", "1|0|registration",
		s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1", firstID)+"|"+
			s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE token_hash = $1", firstToken)+"|"+
			s.queryText(t, "SELECT purpose FROM email_confirmation_tokens WHERE user_id = $1", firstID))

	// ---------- Login vorher gesperrt ----------
	refused := first.post(t, "/login", formValues("email", firstEmail, "password", password))
	s.check(t, "Login vor der Bestätigung: 403 mit Hinweis und Formular", "403|1|1",
		refused.code()+"|"+has(refused.Body, "Bitte bestätige zuerst deine E-Mail-Adresse")+"|"+
			has(refused.Body, `action="/account/confirm-email/request"`))
	wrongPassword := first.post(t, "/login", formValues("email", firstEmail, "password", "falsch12345"))
	s.check(t, "… falsches Passwort verrät nichts (401, kein Hinweis)", "401|0",
		wrongPassword.code()+"|"+has(wrongPassword.Body, "Bitte bestätige zuerst"))

	// ---------- Seite hinter dem Link: GET bestätigt nichts ----------
	linkPage := anonymous.get(t, "/account/confirm-email?token="+firstToken)
	s.check(t, "GET: Seite mit Knopf und gekürzter Adresse", "200|1|1|0",
		linkPage.code()+"|"+has(linkPage.Body, "Adresse bestätigen</button>")+"|"+has(linkPage.Body, "b***@example.org")+"|"+
			has(linkPage.Body, firstEmail))
	s.check(t, "… Token nur im versteckten Feld", "1|1",
		strconv.Itoa(strings.Count(linkPage.Body, firstToken))+"|"+has(linkPage.Body, `name="token" value="`+firstToken+`"`))
	s.check(t, "… kein Referer, kein Cache", "no-referrer|no-store", linkPage.header("Referrer-Policy")+"|"+linkPage.header("Cache-Control"))
	anonymous.get(t, "/account/confirm-email?token="+firstToken)
	s.check(t, "… GET (zweimal) ändert nichts", "false|true|0",
		confirmationState(firstEmail)+"|"+s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NOT NULL", firstID))

	// ---------- Falsche Tokens ----------
	s.check(t, "GET ohne Token 404", "404", anonymous.get(t, "/account/confirm-email").code())
	s.check(t, "GET mit Unsinn 404 ohne Formular", "404|0",
		anonymous.get(t, "/account/confirm-email?token=abc").code()+"|"+has(anonymous.get(t, "/account/confirm-email?token=abc").Body, `name="token"`))
	unknownToken := strings.Repeat("A", 43)
	s.check(t, "POST mit unbekanntem, wohlgeformtem Token 404", "404|1",
		anonymous.post(t, "/account/confirm-email", formValues("token", unknownToken)).code()+"|"+
			has(anonymous.post(t, "/account/confirm-email", formValues("token", unknownToken)).Body, "Bestätigungslink ist ungültig"))
	s.check(t, "POST mit verändertem Token 404", "404",
		anonymous.post(t, "/account/confirm-email", formValues("token", firstToken[:42]+"x")).code())
	s.check(t, "POST mit Token und Zeilenumbruch 404", "404",
		anonymous.post(t, "/account/confirm-email", formValues("token", firstToken[:42]+"\n")).code())
	s.check(t, "… alles ohne Wirkung", "false|true", confirmationState(firstEmail))

	// ---------- POST bestätigt ----------
	confirmed := anonymous.post(t, "/account/confirm-email", formValues("token", firstToken))
	s.check(t, "POST: bestätigt, Link zur Anmeldung", "200|1|1|0",
		confirmed.code()+"|"+has(confirmed.Body, "Deine E-Mail-Adresse ist bestätigt")+"|"+has(confirmed.Body, `href="/login"`)+"|"+
			has(confirmed.Body, firstToken))
	s.check(t, "… bestätigt und entsperrt, Token benutzt", "true|false|1",
		confirmationState(firstEmail)+"|"+s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NOT NULL", firstID))
	usedAgain := anonymous.post(t, "/account/confirm-email", formValues("token", firstToken))
	s.check(t, "Zweites POST: 409 schon benutzt", "409|1", usedAgain.code()+"|"+has(usedAgain.Body, "schon benutzt"))
	s.check(t, "GET nach Benutzung: 409 ohne Formular", "409|0",
		anonymous.get(t, "/account/confirm-email?token="+firstToken).code()+"|"+
			has(anonymous.get(t, "/account/confirm-email?token="+firstToken).Body, `name="token"`))
	s.check(t, "Login nach der Bestätigung", "303 /", first.post(t, "/login", formValues("email", firstEmail, "password", password)).codeAndRedirect())
	page := first.get(t, "/account").Body
	s.check(t, "Mein Konto: „bestätigt“, kein Knopf", "1|0",
		has(page, "E-Mail-Adresse bestätigt")+"|"+has(page, `form="confirm-email-form"`))
	s.check(t, "Bestätigte Adresse: erneut senden 409", "409", first.postHTMX(t, "/account/confirm-email/resend", nil).code())

	// ---------- Adresswechsel setzt zurück, „Bestätigung senden“, fremde Adresse ----------
	// Ohne den Schalter gilt eine neue Adresse sofort, nur unbestätigt; mit ihm ist sie erst vorgemerkt (Bereich „Geänderte E-Mail-Adresse“)
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false))
	const changedEmail = "bestaetigung1-neu@example.org"
	changedForm := first.postHTMX(t, "/account/email", formValues("email", changedEmail, "email_confirm", changedEmail, "current_password", password))
	s.check(t, "Adresse ändern", "200", changedForm.code())
	s.checkEmailFormButtons(t, first, changedForm.Body)
	s.check(t, "… nicht mehr bestätigt, Anmelden bleibt erlaubt", "false|false", confirmationState(changedEmail))
	// Die Registrierungsmail ist keine 5 Minuten alt – zurückdatieren, damit die nächste geht
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = sent_at - interval '6 minutes' WHERE user_id = $1", firstID)
	sentForm := first.postHTMX(t, "/account/confirm-email/resend", nil)
	s.check(t, "Mein Konto: Bestätigung senden (Toast)", "200|1",
		sentForm.code()+"|"+has(sentForm.header("HX-Trigger"), " an "+changedEmail+" gesendet"))
	changedMails := fake.MessagesTo(changedEmail)
	s.check(t, "… Mail für Benachrichtigungen an die neue Adresse", "1|1|notifications", strconv.Itoa(len(changedMails))+"|"+
		boolText(len(changedMails) == 1 && strings.Contains(changedMails[0].Header("Subject"), "Benachrichtigungen"))+"|"+
		s.queryText(t, "SELECT purpose FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NULL", firstID))
	tooSoon := first.postHTMX(t, "/account/confirm-email/resend", nil)
	s.check(t, "Sofort noch einmal: 429 (5 Minuten)", "429|1|1",
		tooSoon.code()+"|"+has(tooSoon.Body, "5 Minuten")+"|"+strconv.Itoa(len(fake.MessagesTo(changedEmail))))
	s.check(t, "Ohne HTMX: Fehlerseite", "429", first.post(t, "/account/confirm-email/resend", nil).code())
	var foreignToken string
	if len(changedMails) == 1 {
		foreignToken = tokenFromMail("Benachrichtigungen", changedMails[0])
	}
	const thirdEmail = "bestaetigung1-dritte@example.org"
	first.postHTMX(t, "/account/email", formValues("email", thirdEmail, "email_confirm", thirdEmail, "current_password", password))
	foreign := anonymous.get(t, "/account/confirm-email?token="+foreignToken)
	s.check(t, "Link an die alte Adresse: 409 Adresse geändert", "409|1", foreign.code()+"|"+has(foreign.Body, "inzwischen geändert"))
	s.check(t, "… POST ebenso, nichts bestätigt", "409|false",
		anonymous.post(t, "/account/confirm-email", formValues("token", foreignToken)).code()+"|"+
			s.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", firstID))

	admin.postHTMX(t, "/admin/settings/mail", mailForm(true, true))

	// ---------- Grenzen ----------
	// Die letzte Mail fünf Minuten zurückdatieren: dann geht die nächste
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = sent_at - interval '6 minutes' WHERE user_id = $1", firstID)
	s.check(t, "Nach 5 Minuten: senden erlaubt", "200|1",
		first.postHTMX(t, "/account/confirm-email/resend", nil).code()+"|"+strconv.Itoa(len(fake.MessagesTo(thirdEmail))))
	// Zehn Mails heute (die eben gesendete und neun ältere): Tageslimit je Konto
	s.exec(t, `INSERT INTO email_confirmation_sends (user_id, email, sent_at)
		SELECT $1, 'irgendwo@example.org', now() - interval '1 hour' FROM generate_series(1, 9)`, firstID)
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = now() - interval '10 minutes' WHERE user_id = $1", firstID)
	accountLimit := first.postHTMX(t, "/account/confirm-email/resend", nil)
	s.check(t, "10 Mails des Kontos heute: 429 Tageslimit", "429|1|1",
		accountLimit.code()+"|"+has(accountLimit.Body, "zu viele Bestätigungsmails")+"|"+strconv.Itoa(len(fake.MessagesTo(thirdEmail))))
	// Mails von gestern zählen nicht mehr
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = now() - interval '25 hours' WHERE user_id = $1", firstID)
	s.check(t, "Mails von gestern zählen nicht", "200|2",
		first.postHTMX(t, "/account/confirm-email/resend", nil).code()+"|"+strconv.Itoa(len(fake.MessagesTo(thirdEmail))))
	s.application.RunNotificationTasks(context.Background(), s.appLogger)
	s.check(t, "… alte Zeilen im Ticker aufgeräumt", "1", s.queryText(t, "SELECT count(*) FROM email_confirmation_sends WHERE user_id = $1", firstID))
	// Zehn Mails an die Adresse von anderen Konten: Tageslimit je Adresse
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = now() - interval '10 minutes' WHERE user_id = $1", firstID)
	s.exec(t, `INSERT INTO email_confirmation_sends (user_id, email, sent_at)
		SELECT $1, upper($2), now() - interval '1 hour' FROM generate_series(1, 9)`, s.gastID, thirdEmail)
	addressLimit := first.postHTMX(t, "/account/confirm-email/resend", nil)
	s.check(t, "10 Mails an die Adresse heute (auch von anderen Konten, Groß/klein egal): 429", "429|2",
		addressLimit.code()+"|"+strconv.Itoa(len(fake.MessagesTo(thirdEmail))))
	s.exec(t, "DELETE FROM email_confirmation_sends WHERE user_id = $1", s.gastID)

	// ---------- Abgelaufener Link und „erneut senden“ bei der Anmeldung ----------
	const secondEmail = "bestaetigung2@example.org"
	second := s.newClient(t)
	second.register(t, registerForm("Bestaetigt2", secondEmail))
	secondID := userIDFor(secondEmail)
	secondMails := fake.MessagesTo(secondEmail)
	var expiredToken string
	if len(secondMails) == 1 {
		expiredToken = tokenFromMail("Zweite Registrierung", secondMails[0])
	}
	s.exec(t, "UPDATE email_confirmation_tokens SET expires_at = now() - interval '1 minute' WHERE user_id = $1", secondID)
	s.check(t, "Abgelaufener Link: GET und POST 410", "410|410|1",
		anonymous.get(t, "/account/confirm-email?token="+expiredToken).code()+"|"+
			anonymous.post(t, "/account/confirm-email", formValues("token", expiredToken)).code()+"|"+
			has(anonymous.get(t, "/account/confirm-email?token="+expiredToken).Body, "abgelaufen"))
	s.check(t, "… nichts bestätigt", "false|true", confirmationState(secondEmail))

	requestTooSoon := anonymous.post(t, "/account/confirm-email/request", formValues("email", secondEmail))
	unknownRequest := anonymous.post(t, "/account/confirm-email/request", formValues("email", "niemand@example.org"))
	confirmedRequest := anonymous.post(t, "/account/confirm-email/request", formValues("email", thirdEmail))
	const neutralAnswer = "Wenn ein Konto mit dieser Adresse auf die Bestätigung wartet"
	s.check(t, "Erneut senden (Anmeldung): immer dieselbe Antwort", "200|1|200|1|200|1",
		requestTooSoon.code()+"|"+has(requestTooSoon.Body, neutralAnswer)+"|"+unknownRequest.code()+"|"+has(unknownRequest.Body, neutralAnswer)+"|"+
			confirmedRequest.code()+"|"+has(confirmedRequest.Body, neutralAnswer))
	time.Sleep(300 * time.Millisecond)
	s.check(t, "… innerhalb von 5 Minuten keine weitere Mail, unbekannte Adresse keine", "1|0",
		strconv.Itoa(len(fake.MessagesTo(secondEmail)))+"|"+strconv.Itoa(len(fake.MessagesTo("niemand@example.org"))))
	s.exec(t, "UPDATE email_confirmation_sends SET sent_at = sent_at - interval '6 minutes' WHERE user_id = $1", secondID)
	anonymous.post(t, "/account/confirm-email/request", formValues("email", strings.ToUpper(secondEmail)))
	secondMails = waitForMails(secondEmail, 2)
	s.check(t, "… nach 5 Minuten: neue Mail (Groß/klein egal)", "2", strconv.Itoa(len(secondMails)))
	if len(secondMails) == 2 {
		freshToken := tokenFromMail("Erneut gesendet", secondMails[1])
		// Die Bestätigung macht alle offenen Links des Kontos ungültig, also gilt der alte danach als benutzt
		s.check(t, "… neuer Link bestätigt, der alte gilt danach als benutzt", "200|true|false|409",
			anonymous.post(t, "/account/confirm-email", formValues("token", freshToken)).code()+"|"+
				strings.Split(confirmationState(secondEmail), "|")[0]+"|"+strings.Split(confirmationState(secondEmail), "|")[1]+"|"+
				anonymous.get(t, "/account/confirm-email?token="+expiredToken).code())
	}

	// ---------- Admin → Nutzer: Status und „Als bestätigt markieren“ ----------
	const thirdAccountEmail = "bestaetigung3@example.org"
	third := s.newClient(t)
	third.register(t, registerForm("Bestaetigt3", thirdAccountEmail))
	thirdID := userIDFor(thirdAccountEmail)
	requireID(t, "drittes konto", thirdID)
	markURL := "/admin/users/" + thirdID + "/email-confirmed"
	userPage := admin.get(t, "/admin/users/"+thirdID).Body
	s.check(t, "Admin: „nicht bestätigt“, Anmeldung gesperrt, Knopf", "1|1|1",
		has(userPage, "nicht bestätigt")+"|"+has(userPage, "Anmelden erst nach der Bestätigung")+"|"+has(userPage, `hx-post="`+markURL+`"`))
	s.check(t, "Orga (nur users.view): kein Knopf, POST 403", "0|403",
		has(orga.get(t, "/admin/users/"+thirdID).Body, `hx-post="`+markURL+`"`)+"|"+orga.postHTMX(t, markURL, nil).code())
	s.check(t, "Teilnehmer: 403", "403", gast.postHTMX(t, markURL, nil).code())
	s.check(t, "Anonym: zur Anmeldung", "1", has(anonymous.post(t, markURL, nil).redirectURL(), "/login"))
	s.check(t, "Unbekanntes Konto 404", "404", admin.postHTMX(t, "/admin/users/999999/email-confirmed", nil).code())
	s.check(t, "… nichts geändert", "false|true", confirmationState(thirdAccountEmail))
	// Bestätigt wird nur, was auf der Seite stand: Der Nutzer kann die Adresse inzwischen geändert haben
	const thirdChangedEmail = "bestaetigung3-neu@example.org"
	const formOutdatedMessage = "Der Eintrag wurde inzwischen geändert"
	shownForm := formValues("email", shownUnconfirmedEmail(userPage))
	s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", thirdID, thirdChangedEmail)
	outdated := admin.postHTMX(t, markURL, shownForm)
	s.check(t, "Adresse seit dem Laden der Seite geändert: 409, nichts bestätigt", "409|1|false|true",
		outdated.code()+"|"+has(outdated.Body, formOutdatedMessage)+"|"+confirmationState(thirdChangedEmail))
	s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", thirdID, thirdAccountEmail)
	withoutEmail := admin.postHTMX(t, markURL, nil)
	s.check(t, "… ohne Adresse ebenso", "409|1|false|true", withoutEmail.code()+"|"+has(withoutEmail.Body, formOutdatedMessage)+"|"+confirmationState(thirdAccountEmail))
	unstorable := make([]string, 0, 2)
	for _, email := range []string{thirdAccountEmail + "\x00", thirdAccountEmail + "\xff"} {
		refused := admin.postHTMX(t, markURL, formValues("email", email))
		unstorable = append(unstorable, refused.code()+" "+has(refused.Body, formOutdatedMessage))
	}
	s.check(t, "… mit NUL oder kaputtem UTF-8 ebenso", "409 1|409 1|false|true", strings.Join(unstorable, "|")+"|"+confirmationState(thirdAccountEmail))

	// Adresse korrigieren, speichern und auf derselben Seite gleich bestätigen: Die Antwort des Formulars bringt die neue Statuszeile mit
	const correctedEmail = "bestaetigung3-korrigiert@example.org"
	saveEmail := func(email string) response {
		return admin.saveLoaded(t, "/admin/users/"+thirdID, withValues(profileForm("Bestaetigt3", email), "is_active", "on", "password", ""))
	}
	corrected := saveEmail(correctedEmail)
	s.check(t, "Adresse korrigiert: Antwort ersetzt die Statuszeile, mit der neuen Adresse", "200|1|"+correctedEmail,
		corrected.code()+"|"+has(corrected.Body, `id="user-email-status" hx-swap-oob="true"`)+"|"+shownUnconfirmedEmail(corrected.Body))
	s.check(t, "… sofort bestätigen, ohne neu zu laden", "/admin/users/"+thirdID+"|true",
		admin.postHTMX(t, markURL, formValues("email", shownUnconfirmedEmail(corrected.Body))).header("HX-Redirect")+"|"+strings.Split(confirmationState(correctedEmail), "|")[0])
	s.exec(t, "UPDATE users SET email = $2, email_confirmed_at = NULL, requires_email_confirmation = true WHERE id = $1", thirdID, thirdAccountEmail)
	s.check(t, "Feldfehler: die Statuszeile bleibt, wie sie ist", "200|0",
		saveEmail("keine-adresse").code()+"|"+has(saveEmail("keine-adresse").Body, "user-email-status"))
	s.check(t, "Admin markiert als bestätigt", "/admin/users/"+thirdID, s.markEmailConfirmed(t, thirdID).header("HX-Redirect"))
	s.check(t, "… bestätigt, entsperrt, offene Links ungültig", "true|false|0",
		confirmationState(thirdAccountEmail)+"|"+s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NULL", thirdID))
	userPage = admin.get(t, "/admin/users/"+thirdID).Body
	s.check(t, "… Seite: „bestätigt am“, kein Knopf", "1|0", has(userPage, "bestätigt am")+"|"+has(userPage, `hx-post="`+markURL+`"`))
	s.check(t, "… Login möglich", "303 /", third.post(t, "/login", formValues("email", thirdAccountEmail, "password", password)).codeAndRedirect())
	s.check(t, "Ins Log geschrieben, wer es war", "1", has(appLog.String(), `msg="e-mail address marked as confirmed" user_id=`+thirdID))

	// ---------- Übernahme: kein Bestätigen und kein Senden für das übernommene Konto ----------
	impersonator := s.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	plainID := userIDFor("ohne-bestaetigung@example.org")
	s.check(t, "Übernahme starten", "/", impersonator.postHTMX(t, "/admin/users/"+plainID+"/impersonate", nil).header("HX-Redirect"))
	s.check(t, "… Bestätigung senden 403", "403", impersonator.postHTMX(t, "/account/confirm-email/resend", nil).code())
	s.check(t, "… Link bestätigen 403", "403", impersonator.post(t, "/account/confirm-email", formValues("token", unknownToken)).code())
	s.check(t, "… erneut senden (Anmeldung) 403", "403", impersonator.post(t, "/account/confirm-email/request", formValues("email", secondEmail)).code())
	s.check(t, "… keine Mail an das übernommene Konto", "0", strconv.Itoa(len(fake.MessagesTo("ohne-bestaetigung@example.org"))))
	impersonator.post(t, "/impersonation/end", nil)
	impersonator.post(t, "/logout", nil)

	admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false)) // sonst warten neue Konten auf ihre Bestätigung
	s.testAccountDeletedMeanwhile(t)
	s.testOwnEmailChange(t, mailForm, waitForMails)

	// ---------- Mailserver aus ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false, true))
	s.check(t, "Mailserver aus: Knopf weg, senden 503", "0|503",
		has(plain.get(t, "/account").Body, `form="confirm-email-form"`)+"|"+plain.postHTMX(t, "/account/confirm-email/resend", nil).code())
	plainAgain := s.newClient(t)
	s.check(t, "… Schalter wirkt nicht ohne Mailserver: Registrierung wie bisher", "303 /",
		plainAgain.register(t, registerForm("Ohnebest2", "ohne-bestaetigung2@example.org")).codeAndRedirect())

	// ---------- Aufräumen alter Zeilen im Ticker, für alle Konten ----------
	s.exec(t, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, created_at, expires_at, used_at)
		VALUES (repeat('a', 64), $1, $2, 'registration', now() - interval '4 days', now() - interval '2 days', now() - interval '3 days'),
		       (repeat('b', 64), $1, $2, 'registration', now() - interval '60 hours', now() - interval '12 hours', NULL)`, firstID, firstEmail)
	s.exec(t, `INSERT INTO email_confirmation_sends (user_id, email, sent_at)
		VALUES ($1, $2, now() - interval '25 hours'), ($1, $2, now() - interval '23 hours')`, firstID, firstEmail)
	s.application.RunNotificationTasks(context.Background(), s.appLogger)
	s.check(t, "Ticker löscht alte Tokens und Versandzeilen, jüngere bleiben", "0|1|0|1", strings.Join([]string{
		s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE token_hash = repeat('a', 64)"),
		s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE token_hash = repeat('b', 64)"),
		s.queryText(t, "SELECT count(*) FROM email_confirmation_sends WHERE sent_at < now() - interval '1 day'"),
		s.queryText(t, "SELECT count(*) FROM email_confirmation_sends WHERE user_id = $1 AND sent_at BETWEEN now() - interval '24 hours' AND now() - interval '22 hours'", firstID)}, "|"))

	// ---------- Kein Token im Log ----------
	logText := appLog.String()
	leakedTokens := 0
	for _, token := range seenTokens {
		if token != "" && strings.Contains(logText, token) {
			leakedTokens++
		}
	}
	s.check(t, "Tokens gesehen, keiner im Log, Request-Log ohne Query-String", "1|0|0",
		boolText(len(seenTokens) >= 4)+"|"+strconv.Itoa(leakedTokens)+"|"+has(logText, "confirm-email?token"))

	// ---------- Aufräumen: Schalter aus, öffentliche Adresse wie vorher ----------
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false, false))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
	s.check(t, "… Mailserver aus, Schalter aus", "false|false",
		s.queryText(t, "SELECT is_enabled::text||'|'||requires_confirmed_addresses::text FROM mail_settings WHERE id=1"))
}

// checkEmailFormButtons prüft „E-Mail ändern“ bei unbestätigter Adresse und eingeschaltetem Mailserver; changedForm ist die
// Antwort auf den Wechsel. Enter in einem Feld drückt den ersten Absende-Knopf des Formulars: Wäre das „Bestätigung senden“,
// ginge das getippte Passwort dorthin. Der Knopf gehört deshalb zu einem eigenen Formular der Seite. HTMX tauscht nur
// „E-Mail ändern“ aus, also darf das andere nicht im Fragment stehen.
func (s *suite) checkEmailFormButtons(t *testing.T, owner *client, changedForm string) {
	t.Helper()
	const ownForm = `<form id="confirm-email-form" action="/account/confirm-email/resend" method="post"`
	describe := func(body string) string {
		_, rest, _ := strings.Cut(body, `<form id="email-form"`)
		emailForm, _, _ := strings.Cut(rest, "</form>")
		var ownButtons, otherButtons int
		for _, button := range strings.Split(emailForm, "<button")[1:] {
			tag, _, _ := strings.Cut(button, ">")
			if strings.Contains(tag, ` form="confirm-email-form"`) {
				otherButtons++
			} else {
				ownButtons++
			}
		}
		return fmt.Sprintf("%d|%d|%d", ownButtons, otherButtons, strings.Count(body, ownForm))
	}
	page := owner.get(t, "/account").Body
	s.check(t, "Seite: „E-Mail ändern“ hat einen eigenen Knopf, „Bestätigung senden“ gehört zum anderen Formular", "1|1|1", describe(page))
	s.check(t, "… das andere steht davor, nicht darin", "1", appearsBefore(page, ownForm, `<form id="email-form"`))
	s.check(t, "Nach dem Wechsel per HTMX: beide Knöpfe, das andere Formular nicht doppelt", "1|1|0", describe(changedForm))
	withError := owner.postHTMX(t, "/account/email", formValues("email", "x", "email_confirm", "y", "current_password", ""))
	s.check(t, "Nach einem Feldfehler per HTMX: genauso", "200|1|1|0", withError.code()+"|"+describe(withError.Body))
}

// shownUnconfirmedEmail liefert die Adresse, die der Knopf „Als bestätigt markieren“ der Nutzerseite mitschickt.
func shownUnconfirmedEmail(userPage string) string {
	matches := submatches(userPage, `id="unconfirmed-email" name="email" value="([^"]*)"`)
	if len(matches) == 0 {
		return ""
	}
	return html.UnescapeString(matches[0])
}

// markEmailConfirmed lädt die Seite eines Kontos als Admin und drückt „Als bestätigt markieren“.
func (s *suite) markEmailConfirmed(t *testing.T, userID string) response {
	t.Helper()
	userPath := "/admin/users/" + userID
	return s.adminClient.postHTMX(t, userPath+"/email-confirmed", formValues("email", shownUnconfirmedEmail(s.adminClient.get(t, userPath).Body)))
}
