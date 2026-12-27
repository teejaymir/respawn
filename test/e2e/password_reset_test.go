//go:build e2e

package e2e

// Bereich „Passwort vergessen“: neues Passwort über einen einmaligen Link per Mail
// (internal/passwordreset) gegen einen Fake-SMTP-Server und einen Fake-Keycloak. Gutfall lokal
// (GET ändert nichts, POST setzt das Passwort, alte Sitzung endet, Hinweismail), benutzte,
// abgelaufene, unsinnige Links und geänderte Adresse, gleiche Antwort für unbekannte Adressen,
// gesperrte Konten und den ersten Admin, Grenzen je Adresse und je Client, Übernahme gesperrt,
// Mailserver aus, unbestätigte Registrierung, verknüpfte und reine Keycloak-Konten, Passwortregel
// von Keycloak, und kein Token im Log. Nie ein echter Mailserver.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/linktoken"
	"respawn/internal/mail/mailtest"
)

// resetPublicURL ist die öffentliche Adresse in diesem Bereich; die Links in den Mails müssen
// mit ihr beginnen (nie mit der Adresse des Testservers aus dem Host-Header).
const resetPublicURL = "https://lan-reset-e2e.example.org"

// resetNeutralAnswer ist die Antwort auf jede Anfrage, ob es ein Konto gibt oder nicht.
const resetNeutralAnswer = "Wenn ein Konto mit dieser Adresse ein neues Passwort bekommen kann"

// testPasswordReset prüft „Passwort vergessen?“.
func (s *suite) testPasswordReset(t *testing.T) {
	admin, anonymous := s.adminClient, s.anonymous
	if admin == nil || anonymous == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const newPassword = "neuesPasswort123"

	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()

	// mailForm schaltet den Mailserver auf den Fake; requiresConfirmation setzt den Schalter
	// „Neue Konten müssen ihre E-Mail-Adresse bestätigen“
	mailForm := func(isEnabled, requiresConfirmation bool) url.Values {
		form := formValues("host", fake.Host(), "port", strconv.Itoa(fake.Port()), "encryption", "none",
			"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		if requiresConfirmation {
			form.Set("requires_registration_confirmation", "on")
		}
		return form
	}
	// Aufräumen auch nach einem Abbruch: Mailserver aus, öffentliche Adresse wie vorher
	defer func() {
		admin.postHTMX(t, "/admin/settings/mail", mailForm(false, false))
		admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL))
	}()

	// requestReset schickt das Formular „Passwort vergessen?“. Jede Anfrage kommt über den
	// vertrauenswürdigen Proxy (127.0.0.1) von einer eigenen Client-Adresse, damit die Grenze je
	// Client (20 je Stunde) nur dort greift, wo dieser Bereich sie prüft.
	clientNumber := 0
	requestReset := func(email string) response {
		clientNumber++
		return anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", email),
			"X-Forwarded-For", "198.51.100."+strconv.Itoa(clientNumber))
	}
	// resetMails liefert die Reset-Mails an recipient (ohne Bestätigungs- und Hinweismails)
	resetMails := func(recipient string) []mailtest.Message {
		var found []mailtest.Message
		for _, message := range fake.MessagesTo(recipient) {
			if strings.Contains(message.Text(), "/account/reset-password?token=") {
				found = append(found, message)
			}
		}
		return found
	}
	// waitForResetMails wartet, bis count Reset-Mails an recipient liegen (der Versand läuft im
	// Hintergrund), und liefert sie
	waitForResetMails := func(recipient string, count int) []mailtest.Message {
		deadline := time.Now().Add(5 * time.Second)
		for {
			received := resetMails(recipient)
			if len(received) >= count || time.Now().After(deadline) {
				return received
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// settle gibt dem Versand im Hintergrund Zeit, bevor geprüft wird, dass keine Mail kam
	settle := func() { time.Sleep(400 * time.Millisecond) }
	var seenTokens []string
	// tokenFromMail holt den Token aus dem Link der Mail und prüft, dass Text und HTML denselben
	// absoluten Link mit der öffentlichen Adresse enthalten
	tokenFromMail := func(name string, message mailtest.Message) string {
		textLinks := submatches(message.Text(), `(https?://\S+/account/reset-password\?token=[A-Za-z0-9_-]+)`)
		if len(textLinks) != 1 {
			t.Errorf("FAIL [%s] %s: %d Reset-Links im Text", s.section, name, len(textLinks))
			return ""
		}
		link := textLinks[0]
		s.check(t, name+": Link mit der öffentlichen Adresse, auch im HTML", "1|1",
			boolText(strings.HasPrefix(link, resetPublicURL+"/account/reset-password?token="))+"|"+
				has(message.HTML(), `href="`+link+`"`))
		token := submatches(link, `token=([A-Za-z0-9_-]+)$`)[0]
		seenTokens = append(seenTokens, token)
		return token
	}
	// requestToken fordert einen Link für email an und liefert den Token der count-ten Mail
	requestToken := func(name, email string, count int) string {
		answer := requestReset(email)
		s.check(t, name+": neutrale Antwort", "200|1", answer.code()+"|"+has(answer.Body, resetNeutralAnswer))
		received := waitForResetMails(email, count)
		if len(received) != count {
			t.Errorf("FAIL [%s] %s: %d statt %d Reset-Mails", s.section, name, len(received), count)
			return ""
		}
		return tokenFromMail(name, received[count-1])
	}
	resetForm := func(token, password string) url.Values {
		return formValues("token", token, "password", password, "password_confirm", password)
	}
	userIDFor := func(email string) string {
		return s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	}

	// ---------- Mailserver aus: kein Link, Seite mit Hinweis ----------
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", resetPublicURL))
	admin.postHTMX(t, "/admin/settings/mail", mailForm(false, false))
	s.check(t, "Mailserver aus: Login ohne Link", "200|0",
		anonymous.get(t, "/login").code()+"|"+has(anonymous.get(t, "/login").Body, `href="/account/forgot-password"`))
	offPage := anonymous.get(t, "/account/forgot-password")
	s.check(t, "… Seite mit Hinweis statt Formular", "200|1|0",
		offPage.code()+"|"+has(offPage.Body, "gerade nicht möglich")+"|"+has(offPage.Body, `name="email"`))
	s.check(t, "Mailserver an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false)).header("HX-Redirect"))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", ""))
	s.check(t, "Ohne öffentliche Adresse: Login ohne Link, Seite mit Hinweis", "0|1",
		has(anonymous.get(t, "/login").Body, `href="/account/forgot-password"`)+"|"+
			has(anonymous.get(t, "/account/forgot-password").Body, "gerade nicht möglich"))
	admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", resetPublicURL))
	s.check(t, "Mailserver an: Login mit Link, Seite mit Formular", "1|1",
		has(anonymous.get(t, "/login").Body, `href="/account/forgot-password"`)+"|"+
			has(anonymous.get(t, "/account/forgot-password").Body, `action="/account/forgot-password"`))

	// ---------- Nur site.manage: öffentliche Adresse gesperrt, der Rest der Darstellung nicht ----------
	// Wer die Adresse umstellt, bekommt die Token der Links aus den Mails. Dass sie trotz des Versuchs
	// die alte Adresse behalten, prüft danach der Gutfall (tokenFromMail).
	siteManager := s.createSettingsManager(t, "SeitenPflege", "site-manager@example.org", "site.manage")
	appearancePage := siteManager.client.get(t, "/admin/settings/appearance")
	s.check(t, "Nur site.manage: Adresse gesperrt mit Hinweis, übrige Formulare offen", "200|1|1|1",
		appearancePage.code()+"|"+has(appearancePage.Body, "Die öffentliche Adresse kann nur ein Administrator ändern.")+"|"+
			hasRegexp(appearancePage.Body, `<input id="site-public-url"[^>]* disabled>`)+"|"+has(appearancePage.Body, ">Speichern</button>"))
	s.check(t, "Administrator: Adresse ohne Hinweis", "0",
		has(admin.get(t, "/admin/settings/appearance").Body, "kann nur ein Administrator ändern"))
	const publicURLQuery = "SELECT value FROM site_settings WHERE key='site.public_url'"
	s.checkAdministratorsOnly(t, siteManager, "/admin/settings/appearance/public-url", formValues("public_url", "https://lan-anders-e2e.example.org"))
	s.check(t, "… Adresse unverändert", resetPublicURL, s.queryText(t, publicURLQuery))
	const altTextQuery = "SELECT coalesce((SELECT value FROM site_settings WHERE key='banner.alt_text'), '')"
	altTextBefore := s.queryText(t, altTextQuery)
	s.check(t, "… Banner weiter änderbar (ein mitgeschicktes public_url zählt nicht)", "200|Banner von der Seitenpflege|"+resetPublicURL,
		siteManager.client.postHTMX(t, "/admin/settings/appearance/banner/alt-text",
			formValues("alt_text", "Banner von der Seitenpflege", "public_url", "https://lan-anders-e2e.example.org")).code()+"|"+
			s.queryText(t, altTextQuery)+"|"+s.queryText(t, publicURLQuery))
	siteManager.client.postHTMX(t, "/admin/settings/appearance/banner/alt-text", formValues("alt_text", altTextBefore))
	s.deleteSettingsManager(t, siteManager)
	s.check(t, "Protokoll: wer die Adresse geändert hat", "1",
		hasRegexp(appLog.String(), `(?m)msg="public address saved" by=`+s.chefID+` public_url=`+resetPublicURL+`$`))

	// ---------- Gutfall lokal ----------
	const happyEmail = "reset-gut@example.org"
	happy, registered := s.registerLocally(t, "ResetGut", happyEmail)
	s.check(t, "Vorbereitung: Konto angelegt und angemeldet", "303|200", registered.code()+"|"+happy.get(t, "/account").code())
	happyID := userIDFor(happyEmail)
	requireID(t, "reset-gut", happyID)
	happyToken := requestToken("Gutfall", happyEmail, 1)
	if happyToken == "" {
		t.Fatalf("keine reset-mail – abbruch")
	}
	happyMail := resetMails(happyEmail)[0]
	s.check(t, "… Betreff und Gültigkeit in der Mail", "1|1",
		has(happyMail.Header("Subject"), "Neues Passwort für")+"|"+has(happyMail.Text(), "60"))
	s.check(t, "… nur der Hash gespeichert, gebunden an Konto und Adresse", "1|0|"+happyEmail,
		s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE user_id = $1", happyID)+"|"+
			s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE token_hash = $1", happyToken)+"|"+
			s.queryText(t, "SELECT email FROM password_reset_tokens WHERE user_id = $1", happyID))
	passwordHashBefore := s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", happyID)

	// Grenze je Adresse: sofort noch einmal anfordern gibt dieselbe Antwort, aber keine Mail
	again := requestReset(happyEmail)
	settle()
	s.check(t, "Zweite Anfrage innerhalb von 5 Minuten: gleiche Antwort, keine Mail", "200|1|1",
		again.code()+"|"+has(again.Body, resetNeutralAnswer)+"|"+strconv.Itoa(len(resetMails(happyEmail))))

	// GET ändert nichts
	linkPage := anonymous.get(t, "/account/reset-password?token="+happyToken)
	s.check(t, "GET: Formular mit gekürzter Adresse", "200|1|1|0",
		linkPage.code()+"|"+has(linkPage.Body, "Passwort speichern</button>")+"|"+has(linkPage.Body, "r***@example.org")+"|"+
			has(linkPage.Body, happyEmail))
	s.check(t, "… Token nur im versteckten Feld", "1|1",
		strconv.Itoa(strings.Count(linkPage.Body, happyToken))+"|"+has(linkPage.Body, `name="token" value="`+happyToken+`"`))
	s.check(t, "… kein Referer, kein Cache", "no-referrer|no-store", linkPage.header("Referrer-Policy")+"|"+linkPage.header("Cache-Control"))
	anonymous.get(t, "/account/reset-password?token="+happyToken)
	s.check(t, "… GET (zweimal) ändert nichts", "0|1|200",
		s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE user_id = $1 AND used_at IS NOT NULL", happyID)+"|"+
			boolText(s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", happyID) == passwordHashBefore)+"|"+
			happy.get(t, "/account").code())

	// Formularfehler verbrauchen den Link nicht
	tooShort := anonymous.post(t, "/account/reset-password", resetForm(happyToken, "kurz"))
	s.check(t, "Zu kurzes Passwort: 422, Formular wieder da", "422|1",
		tooShort.code()+"|"+has(tooShort.Body, `name="token" value="`+happyToken+`"`))
	differing := anonymous.postHTMX(t, "/account/reset-password",
		formValues("token", happyToken, "password", newPassword, "password_confirm", newPassword+"x"))
	s.check(t, "Wiederholung weicht ab (HTMX): 200 mit Feldfehler", "200|1",
		differing.code()+"|"+has(differing.Body, "Die Passwörter stimmen nicht überein."))
	s.check(t, "… Link noch unbenutzt", "0",
		s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE user_id = $1 AND used_at IS NOT NULL", happyID))

	// POST setzt das Passwort
	resetDone := anonymous.post(t, "/account/reset-password", resetForm(happyToken, newPassword))
	s.check(t, "POST: gespeichert, Link zur Anmeldung, kein Token in der Seite", "200|1|1|0",
		resetDone.code()+"|"+has(resetDone.Body, "Dein neues Passwort ist gespeichert")+"|"+has(resetDone.Body, `href="/login"`)+"|"+
			has(resetDone.Body, happyToken))
	s.check(t, "… alte Sitzung beendet", "1", has(happy.get(t, "/account").redirectURL(), "/login"))
	s.check(t, "… Login mit dem alten Passwort scheitert", "401",
		s.newClient(t).post(t, "/login", formValues("email", happyEmail, "password", "respawn123")).code())
	s.check(t, "… Login mit dem neuen Passwort", "303 /",
		s.newClient(t).post(t, "/login", formValues("email", happyEmail, "password", newPassword)).codeAndRedirect())
	changedMails := fake.MessagesTo(happyEmail)
	s.check(t, "… Hinweismail „geändert“ mit Link zur Anmeldung", "1|1",
		has(changedMails[len(changedMails)-1].Header("Subject"), "wurde geändert")+"|"+
			has(changedMails[len(changedMails)-1].Text(), resetPublicURL+"/login"))

	// ---------- Unbrauchbare Links ----------
	usedAgain := anonymous.post(t, "/account/reset-password", resetForm(happyToken, "nochmal12345"))
	s.check(t, "Zweites POST: 409 schon benutzt", "409|1", usedAgain.code()+"|"+has(usedAgain.Body, "schon benutzt"))
	s.check(t, "GET nach Benutzung: 409 ohne Formular", "409|0",
		anonymous.get(t, "/account/reset-password?token="+happyToken).code()+"|"+
			has(anonymous.get(t, "/account/reset-password?token="+happyToken).Body, `name="token"`))
	s.check(t, "… Passwort bleibt das neue", "303 /",
		s.newClient(t).post(t, "/login", formValues("email", happyEmail, "password", newPassword)).codeAndRedirect())

	unknownToken := strings.Repeat("A", 43)
	s.check(t, "GET ohne Token 404", "404", anonymous.get(t, "/account/reset-password").code())
	s.check(t, "GET mit Unsinn 404 ohne Formular", "404|0",
		anonymous.get(t, "/account/reset-password?token=abc").code()+"|"+
			has(anonymous.get(t, "/account/reset-password?token=abc").Body, `name="token"`))
	s.check(t, "POST mit unbekanntem, wohlgeformtem Token 404", "404|1",
		anonymous.post(t, "/account/reset-password", resetForm(unknownToken, newPassword)).code()+"|"+
			has(anonymous.post(t, "/account/reset-password", resetForm(unknownToken, newPassword)).Body, "Link ist ungültig"))
	s.check(t, "POST mit Token und Zeilenumbruch 404", "404",
		anonymous.post(t, "/account/reset-password", resetForm(happyToken[:42]+"\n", newPassword)).code())

	// Abgelaufen
	const expiredEmail = "reset-abgelaufen@example.org"
	s.registerLocally(t, "ResetAbgelaufen", expiredEmail)
	expiredID := userIDFor(expiredEmail)
	requireID(t, "reset-abgelaufen", expiredID)
	expiredToken := requestToken("Abgelaufen", expiredEmail, 1)
	s.exec(t, "UPDATE password_reset_tokens SET expires_at = now() - interval '1 minute' WHERE user_id = $1", expiredID)
	s.check(t, "Abgelaufener Link: GET und POST 410", "410|410|1",
		anonymous.get(t, "/account/reset-password?token="+expiredToken).code()+"|"+
			anonymous.post(t, "/account/reset-password", resetForm(expiredToken, newPassword)).code()+"|"+
			has(anonymous.get(t, "/account/reset-password?token="+expiredToken).Body, "abgelaufen"))
	s.check(t, "… Login mit dem alten Passwort geht weiter", "303 /",
		s.newClient(t).post(t, "/login", formValues("email", expiredEmail, "password", "respawn123")).codeAndRedirect())

	// Adresse inzwischen geändert
	const movedEmail = "reset-umzug@example.org"
	s.registerLocally(t, "ResetUmzug", movedEmail)
	movedID := userIDFor(movedEmail)
	requireID(t, "reset-umzug", movedID)
	movedToken := requestToken("Adresswechsel", movedEmail, 1)
	s.exec(t, "UPDATE users SET email = 'reset-umzug-neu@example.org' WHERE id = $1", movedID)
	moved := anonymous.get(t, "/account/reset-password?token="+movedToken)
	s.check(t, "Link an die alte Adresse: GET 409 Adresse geändert", "409|1", moved.code()+"|"+has(moved.Body, "inzwischen geändert"))
	s.check(t, "… POST ebenso, Passwort unverändert", "409|303 /",
		anonymous.post(t, "/account/reset-password", resetForm(movedToken, newPassword)).code()+"|"+
			s.newClient(t).post(t, "/login", formValues("email", "reset-umzug-neu@example.org", "password", "respawn123")).codeAndRedirect())

	// Adresse geändert, während der Link eingelöst wird: Der Link beweist nur die alte
	const racedEmail, racedNewEmail = "reset-wettlauf@example.org", "reset-wettlauf-neu@example.org"
	s.registerLocally(t, "ResetWettlauf", racedEmail)
	racedID := userIDFor(racedEmail)
	requireID(t, "reset-wettlauf", racedID)
	racedToken := requestToken("Wettlauf", racedEmail, 1)
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", racedID)
	var raced response
	s.check(t, "Adresse während des Einlösens geändert: 409, altes Passwort bleibt", "409|1|303 /",
		s.duringChange(t, "UPDATE users SET email = '"+racedNewEmail+"' WHERE id = $1", int64(mustAtoi(t, racedID)), lockSide{"Link einlösen", func(context.Context) string {
			raced = anonymous.post(t, "/account/reset-password", resetForm(racedToken, newPassword))
			return raced.code()
		}})+"|"+has(raced.Body, "inzwischen geändert")+"|"+
			s.newClient(t).post(t, "/login", formValues("email", racedNewEmail, "password", "respawn123")).codeAndRedirect())
	s.check(t, "… die neue gilt nicht als bestätigt", racedNewEmail+"|false",
		s.queryText(t, "SELECT email || '|' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", racedID))

	// ---------- Gleiche Antwort für unbekannt, gesperrt und den ersten Admin ----------
	const lockedEmail = "reset-gesperrt@example.org"
	s.registerLocally(t, "ResetGesperrt", lockedEmail)
	lockedID := userIDFor(lockedEmail)
	requireID(t, "reset-gesperrt", lockedID)
	// Erst aktiv anfordern, dann sperren: Der Link aus der Zeit davor setzt nichts mehr
	lockedToken := requestToken("Vor dem Sperren", lockedEmail, 1)
	s.exec(t, "UPDATE users SET is_active = false WHERE id = $1", lockedID)
	lockedRedeem := anonymous.post(t, "/account/reset-password", resetForm(lockedToken, newPassword))
	s.check(t, "Gesperrt nach der Anfrage: POST 403 mit Hinweis", "403|1",
		lockedRedeem.code()+"|"+has(lockedRedeem.Body, "nicht über einen Link geändert werden"))
	s.exec(t, "DELETE FROM password_reset_sends WHERE user_id = $1", lockedID)

	unknownAnswer := requestReset("niemand-reset@example.org")
	lockedAnswer := requestReset(lockedEmail)
	firstAdminAnswer := requestReset("chef@example.org")
	settle()
	s.check(t, "Unbekannt, gesperrt, erster Admin: 200 mit neutraler Antwort", "200|1|200|200",
		unknownAnswer.code()+"|"+has(unknownAnswer.Body, resetNeutralAnswer)+"|"+lockedAnswer.code()+"|"+firstAdminAnswer.code())
	s.check(t, "… alle drei Antworten gleich, Adresse nicht in der Seite", "1|1|0",
		boolText(unknownAnswer.Body == lockedAnswer.Body)+"|"+boolText(unknownAnswer.Body == firstAdminAnswer.Body)+"|"+
			has(lockedAnswer.Body, lockedEmail))
	s.check(t, "… keine Mail, keine Zeilen", "0|1|0|0|0",
		strconv.Itoa(len(fake.MessagesTo("niemand-reset@example.org")))+"|"+strconv.Itoa(len(resetMails(lockedEmail)))+"|"+
			strconv.Itoa(len(resetMails("chef@example.org")))+"|"+
			s.queryText(t, "SELECT count(*) FROM password_reset_sends WHERE lower(email) IN ('niemand-reset@example.org', 'chef@example.org')")+"|"+
			s.queryText(t, "SELECT count(*) FROM password_reset_sends WHERE user_id = $1", lockedID))
	s.check(t, "Ungültige Adresse: gleiche Antwort", "200|1",
		requestReset("keine-adresse").code()+"|"+has(requestReset("keine-adresse").Body, resetNeutralAnswer))

	// ---------- Angemeldet und Übernahme ----------
	loggedIn := s.newClient(t)
	loggedIn.post(t, "/login", formValues("email", happyEmail, "password", newPassword))
	s.check(t, "Angemeldet: Seite leitet zu Mein Konto", "303 /account", loggedIn.get(t, "/account/forgot-password").codeAndRedirect())
	impersonator := s.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	s.check(t, "Übernahme starten", "/", impersonator.postHTMX(t, "/admin/users/"+expiredID+"/impersonate", nil).header("HX-Redirect"))
	s.check(t, "… Link anfordern 403", "403",
		impersonator.post(t, "/account/forgot-password", formValues("email", expiredEmail)).code())
	s.check(t, "… Passwort setzen 403", "403",
		impersonator.post(t, "/account/reset-password", resetForm(unknownToken, newPassword)).code())
	settle()
	s.check(t, "… keine weitere Mail an das übernommene Konto", "1", strconv.Itoa(len(resetMails(expiredEmail))))
	impersonator.post(t, "/impersonation/end", nil)
	impersonator.post(t, "/logout", nil)

	// ---------- Unbestätigte Registrierung: der Reset bestätigt die Adresse ----------
	s.check(t, "Bestätigungspflicht an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm(true, true)).header("HX-Redirect"))
	const unconfirmedEmail = "reset-unbestaetigt@example.org"
	unconfirmed, registeredUnconfirmed := s.registerLocally(t, "ResetUnbestaetigt", unconfirmedEmail)
	s.check(t, "Registrierung mit Pflicht: Seite „Bitte bestätige“", "200|1",
		registeredUnconfirmed.code()+"|"+has(registeredUnconfirmed.Body, "Bitte bestätige"))
	s.check(t, "… Login gesperrt", "403", unconfirmed.post(t, "/login", formValues("email", unconfirmedEmail, "password", "respawn123")).code())
	unconfirmedToken := requestToken("Unbestätigt", unconfirmedEmail, 1)
	s.check(t, "… Reset", "200", anonymous.post(t, "/account/reset-password", resetForm(unconfirmedToken, newPassword)).code())
	s.check(t, "… Adresse bestätigt, Login frei", "true|false",
		s.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text||'|'||requires_email_confirmation::text FROM users WHERE email = $1", unconfirmedEmail))
	s.check(t, "… Login mit dem neuen Passwort", "303 /",
		unconfirmed.post(t, "/login", formValues("email", unconfirmedEmail, "password", newPassword)).codeAndRedirect())
	admin.postHTMX(t, "/admin/settings/mail", mailForm(true, false))

	// ---------- Links nach einem neuen Passwort ----------
	s.testPasswordChangeEndsLinks(t)
	s.testInvalidatedLinksLocks(t)

	// ---------- Keycloak ----------
	s.testPasswordResetKeycloak(t, requestToken, requestReset, resetMails, settle)

	// ---------- Grenze je Client (zuletzt, eigene Client-Adresse) ----------
	const limitedClient = "203.0.113.77"
	const scriptEmail = "<script>alert(1)</script>@example.org"
	allowed := 0
	for i := 0; i < 20; i++ {
		if anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", "grenze-reset@example.org"),
			"X-Forwarded-For", limitedClient).code() == "200" {
			allowed++
		}
	}
	limited := anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", scriptEmail), "X-Forwarded-For", limitedClient)
	s.check(t, "Grenze je Client: 20 erlaubt, dann 429 mit Hinweis", "20|429|1|0",
		strconv.Itoa(allowed)+"|"+limited.code()+"|"+has(limited.Body, "Zu viele Anfragen")+"|"+has(limited.Body, resetNeutralAnswer))
	s.check(t, "… Eingabe nur escaped zurück", "0|1",
		has(limited.Body, "<script>alert(1)")+"|"+has(limited.Body, "&lt;script&gt;alert(1)"))
	s.check(t, "… andere Client-Adressen nicht betroffen", "200",
		anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", "grenze-reset@example.org"),
			"X-Forwarded-For", "203.0.113.78").code())

	// ---------- Kein Token im Log ----------
	logText := appLog.String()
	leakedTokens := 0
	for _, token := range seenTokens {
		if token != "" && strings.Contains(logText, token) {
			leakedTokens++
		}
	}
	s.check(t, "Tokens gesehen, keiner im Log, Request-Log ohne Query-String", "1|0|0",
		boolText(len(seenTokens) >= 7)+"|"+strconv.Itoa(leakedTokens)+"|"+has(logText, "reset-password?token"))
}

// testPasswordResetKeycloak prüft den Reset gegen einen Fake-Keycloak: verknüpftes Konto
// (Passwort in Keycloak), Passwortregel lehnt ab (Link bleibt gültig), reines Keycloak-Konto
// (Konto entsteht erst beim POST) und „neue Nutzer“ aus (keine Mail). Danach ist Keycloak aus.
func (s *suite) testPasswordResetKeycloak(t *testing.T, requestToken func(name, email string, count int) string,
	requestReset func(email string) response, resetMails func(recipient string) []mailtest.Message, settle func()) {
	admin, anonymous := s.adminClient, s.anonymous
	const newPassword = "keycloakNeu123"
	fake := keycloaktest.NewServer()
	defer fake.Close()
	fake.SetClient("respawn", "geheim")
	// Der Fake vergibt IDs ab user-0001; frühere Bereiche haben solche Subjects schon verknüpft –
	// Platzhalter schieben die neuen IDs dahinter
	highestSubject := mustAtoi(t, s.queryText(t,
		"SELECT COALESCE(max(substring(keycloak_subject FROM 6)::int), 0) FROM users WHERE keycloak_subject ~ '^user-[0-9]+$'"))
	for i := 0; i <= highestSubject; i++ {
		fake.AddUser(keycloaktest.User{Email: "platzhalter-reset-" + strconv.Itoa(i) + "@keycloak.test"})
	}
	s.saveKeycloakSettings(t, fake, true, false)
	defer s.saveKeycloakSettings(t, fake, false, false)
	resetForm := func(token, password string) url.Values {
		return formValues("token", token, "password", password, "password_confirm", password)
	}
	fakePassword := func(email string) string {
		user, isFound := fakeUserByEmail(fake, email)
		if !isFound {
			return "fehlt"
		}
		return user.Password
	}

	// ---------- Verknüpftes Konto, Passwortregel ----------
	const linkedEmail = "reset-keycloak@example.org"
	teamRoleID := s.createTeamRole(t, "ResetTeam", false)
	defer s.deleteRole(t, teamRoleID)
	created := admin.post(t, "/admin/users", withValues(profileForm("ResetKeycloak", linkedEmail), "password", "respawn123", "is_active", "on", "roles", teamRoleID))
	s.check(t, "Verknüpftes Konto angelegt, Passwort in Keycloak", "303|respawn123", created.code()+"|"+fakePassword(linkedEmail))
	linkedToken := requestToken("Verknüpft", linkedEmail, 1)
	fake.SetMinimumPasswordLength(20)
	rejected := anonymous.post(t, "/account/reset-password", resetForm(linkedToken, newPassword))
	s.check(t, "Passwortregel lehnt ab: 422 mit Hinweis, Formular wieder da", "422|1|1",
		rejected.code()+"|"+has(rejected.Body, "Dieses Passwort ist nicht erlaubt")+"|"+has(rejected.Body, `name="token" value="`+linkedToken+`"`))
	s.check(t, "… Link noch gültig, Passwort unverändert", "200|respawn123",
		anonymous.get(t, "/account/reset-password?token="+linkedToken).code()+"|"+fakePassword(linkedEmail))
	fake.SetMinimumPasswordLength(0)
	// Mit lokalen Kopien muss der Server hashen. Findet er keinen Platz, bleiben Keycloak und Link unberührt
	s.saveKeycloakSettings(t, fake, true, true)
	s.check(t, "Volllast: 503, Passwort in Keycloak unverändert, Link noch gültig", "503|1|respawn123|200",
		whileBusy(func() response {
			return anonymous.post(t, "/account/reset-password", resetForm(linkedToken, newPassword))
		})+"|"+
			fakePassword(linkedEmail)+"|"+anonymous.get(t, "/account/reset-password?token="+linkedToken).code())
	s.check(t, "Browser weg, während der Server auf einen Platz wartet: Passwort unverändert, Link noch gültig", "respawn123|200",
		s.abortResetWhileWaiting(t, linkedToken, resetForm(linkedToken, newPassword))+fakePassword(linkedEmail)+"|"+
			anonymous.get(t, "/account/reset-password?token="+linkedToken).code())
	s.saveKeycloakSettings(t, fake, true, false)
	s.check(t, "Zweiter Versuch mit erlaubtem Passwort", "200",
		anonymous.post(t, "/account/reset-password", resetForm(linkedToken, newPassword)).code())
	s.check(t, "… Passwort in Keycloak gesetzt, Login", newPassword+"|303 /",
		fakePassword(linkedEmail)+"|"+s.newClient(t).post(t, "/login", formValues("email", linkedEmail, "password", newPassword)).codeAndRedirect())

	// Die Adresse wechselt, während jemand den Link einlöst: Keycloak bleibt unberührt
	s.exec(t, "DELETE FROM password_reset_sends WHERE lower(email) = $1", linkedEmail)
	racedToken := requestToken("Verknüpft, Adresswechsel", linkedEmail, 2)
	// Der Link wird beansprucht, während die Änderung läuft: Er wartet auf seine Zeile und sieht daneben noch die alte Adresse
	var raced response
	racedCode := s.duringChange(t, "WITH moved AS (UPDATE users SET email = 'reset-keycloak-neu@example.org' WHERE id = $1) UPDATE password_reset_tokens SET expires_at = expires_at WHERE user_id = $1",
		s.lockID(t, "SELECT id FROM users WHERE email = $1", linkedEmail), lockSide{"Link einlösen", func(context.Context) string {
			raced = anonymous.post(t, "/account/reset-password", resetForm(racedToken, "keycloakZuSpaet1"))
			return raced.code()
		}})
	s.exec(t, "UPDATE users SET email = $1 WHERE email = 'reset-keycloak-neu@example.org'", linkedEmail)
	s.check(t, "Verknüpft, Adresse während des Einlösens geändert: 409, Passwort in Keycloak unverändert", "409|1|"+newPassword,
		racedCode+"|"+has(raced.Body, "inzwischen geändert")+"|"+fakePassword(linkedEmail))

	s.testPasswordChangeEndsKeycloakLinks(t, fake, teamRoleID)

	// ---------- Nur in Keycloak ----------
	const keycloakOnlyEmail = "reset-nur-keycloak@example.org"
	keycloakOnlyID := fake.AddUser(keycloaktest.User{Email: keycloakOnlyEmail, Password: "altesPasswort1", FirstName: "Kira",
		LastName: "Kloak", IsEnabled: true, IsEmailVerified: true})
	keycloakOnlyToken := requestToken("Nur Keycloak", keycloakOnlyEmail, 1)
	s.check(t, "… nach der Anfrage kein Konto, Token am Keycloak-Nutzer", "0|"+keycloakOnlyID,
		s.queryText(t, "SELECT count(*) FROM users WHERE lower(email) = $1", keycloakOnlyEmail)+"|"+
			s.queryText(t, "SELECT keycloak_subject FROM password_reset_tokens WHERE email = $1", keycloakOnlyEmail))
	s.check(t, "… Volllast: 503, kein Konto, Link noch gültig", "503|1|0|200",
		whileBusy(func() response {
			return anonymous.post(t, "/account/reset-password", resetForm(keycloakOnlyToken, newPassword))
		})+"|"+
			s.queryText(t, "SELECT count(*) FROM users WHERE lower(email) = $1", keycloakOnlyEmail)+"|"+
			anonymous.get(t, "/account/reset-password?token="+keycloakOnlyToken).code())
	s.check(t, "… POST", "200", anonymous.post(t, "/account/reset-password", resetForm(keycloakOnlyToken, newPassword)).code())
	s.check(t, "… danach unverknüpftes Konto mit lokalem Passwort, Keycloak unverändert", "true|true|altesPasswort1",
		s.keycloakAccess(t, keycloakOnlyEmail)+"|"+fakePassword(keycloakOnlyEmail))
	s.check(t, "… Login mit dem neuen Passwort", "303 /account/complete",
		s.newClient(t).post(t, "/login", formValues("email", keycloakOnlyEmail, "password", newPassword)).codeAndRedirect())

	// Das Konto entsteht erst zwischen Anfrage und Einlösen: nur sein lokales Passwort ändert sich
	const meanwhileEmail = "reset-inzwischen@example.org"
	fake.AddUser(keycloaktest.User{Email: meanwhileEmail, Password: "altesPasswort1", IsEnabled: true, IsEmailVerified: true})
	meanwhileToken := requestToken("Inzwischen registriert", meanwhileEmail, 1)
	_, registeredMeanwhile := s.registerLocally(t, "ResetInzwischen", meanwhileEmail)
	s.check(t, "Registrierung vor dem Einlösen, dann POST", "303|200", registeredMeanwhile.code()+"|"+
		anonymous.post(t, "/account/reset-password", resetForm(meanwhileToken, newPassword)).code())
	s.check(t, "… lokales Passwort neu, unverknüpft, Keycloak unverändert", "303|true|true|altesPasswort1",
		s.newClient(t).post(t, "/login", formValues("email", meanwhileEmail, "password", newPassword)).code()+"|"+
			s.keycloakAccess(t, meanwhileEmail)+"|"+fakePassword(meanwhileEmail))

	// Die Adresse dieses Kontos wechselt, während jemand einen Link des Keycloak-Nutzers einlöst: Er beweist nur die alte
	const movedMeanwhile = "reset-inzwischen-neu@example.org"
	meanwhileUserID := s.lockID(t, "SELECT id FROM users WHERE email = $1", meanwhileEmail)
	movedToken := s.openResetLink(t, "", s.queryText(t, "SELECT keycloak_subject FROM password_reset_tokens WHERE email = $1", meanwhileEmail), meanwhileEmail)
	movedCode := s.duringChange(t, "UPDATE users SET email = '"+movedMeanwhile+"' WHERE id = $1", meanwhileUserID, lockSide{"Link einlösen", func(context.Context) string {
		raced = anonymous.post(t, "/account/reset-password", resetForm(movedToken, "keycloakZuSpaet1"))
		return raced.code()
	}})
	s.check(t, "Link des Keycloak-Nutzers, Adresse des Kontos währenddessen geändert: 409, Passwort bleibt", "409|1|401|303",
		movedCode+"|"+has(raced.Body, "inzwischen geändert")+"|"+
			s.newClient(t).post(t, "/login", formValues("email", movedMeanwhile, "password", "keycloakZuSpaet1")).code()+"|"+
			s.newClient(t).post(t, "/login", formValues("email", movedMeanwhile, "password", newPassword)).code())

	// Gehört eine Standardrolle zum Team: Passwort in Keycloak, Konto verknüpft
	defaultTeamRoleID := s.createTeamRole(t, "ResetStandardTeam", true)
	const teamOnlyEmail = "reset-nur-keycloak-team@example.org"
	teamOnlyID := fake.AddUser(keycloaktest.User{Email: teamOnlyEmail, Password: "altesPasswort1", IsEnabled: true, IsEmailVerified: true})
	teamOnlyToken := requestToken("Nur Keycloak, Team", teamOnlyEmail, 1)
	s.check(t, "Team-Standardrolle: POST", "200", anonymous.post(t, "/account/reset-password", resetForm(teamOnlyToken, newPassword)).code())
	s.check(t, "… verknüpftes Konto, Passwort in Keycloak", teamOnlyID+"|"+newPassword,
		s.queryText(t, "SELECT keycloak_subject FROM users WHERE lower(email) = $1", teamOnlyEmail)+"|"+fakePassword(teamOnlyEmail))
	s.deleteRole(t, defaultTeamRoleID)

	// Der Vergleich der Adressen setzt auch Zeichen gleich, die nur ähnlich aussehen, etwa das Kelvin-Zeichen und k. Die
	// Mail geht an die Adresse, die in Keycloak steht, nie an die getippte: Die könnte jemand anderem gehören
	const spelledEmail = "reset-kelvin@example.org"
	typedEmail := strings.Replace(spelledEmail, "kelvin", "\u212aelvin", 1)
	recipients := func() string {
		var addresses []string
		for _, message := range resetMails(spelledEmail) { // findet beide Schreibweisen
			addresses = append(addresses, message.Recipients...)
		}
		return strings.Join(addresses, ",")
	}
	spelledID := fake.AddUser(keycloaktest.User{Email: spelledEmail, Password: "altesPasswort1", IsEnabled: true, IsEmailVerified: true})
	requestReset(typedEmail)
	settle()
	s.check(t, "Andere Schreibweise: Mail an die Adresse aus Keycloak, keine an die getippte", spelledEmail, recipients())
	s.check(t, "… Link und Grenze an der Adresse aus Keycloak", spelledEmail+"|"+spelledEmail,
		s.queryText(t, "SELECT string_agg(email, ',') FROM password_reset_tokens WHERE keycloak_subject = $1", spelledID)+"|"+
			s.queryText(t, "SELECT string_agg(email, ',') FROM password_reset_sends WHERE email IN ($1, $2)", spelledEmail, typedEmail))
	requestReset(spelledEmail)
	settle()
	s.check(t, "… gleich noch einmal in der richtigen Schreibweise: dieselbe Grenze, keine zweite Mail", spelledEmail, recipients())

	// Unbestätigte Adresse in Keycloak beweist nichts: keine Mail
	const unverifiedEmail = "reset-keycloak-unbestaetigt@example.org"
	fake.AddUser(keycloaktest.User{Email: unverifiedEmail, Password: "altesPasswort1", IsEnabled: true})
	requestReset(unverifiedEmail)

	// ---------- Neue Nutzer nicht erlaubt: keine Mail ----------
	const closedEmail = "reset-keycloak-zu@example.org"
	fake.AddUser(keycloaktest.User{Email: closedEmail, Password: "altesPasswort1", IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Neue Nutzer aus", "/admin/settings/keycloak", admin.postHTMX(t, "/admin/settings/keycloak", formValues("is_enabled", "on",
		"issuer_url", fake.IssuerURL(), "client_id", "respawn", "client_secret", "geheim")).header("HX-Redirect"))
	answer := requestReset(closedEmail)
	settle()
	s.check(t, "… neutrale Antwort, keine Mail, kein Konto; unbestätigt ebenso keine Mail", "200|1|0|0|0",
		answer.code()+"|"+has(answer.Body, resetNeutralAnswer)+"|"+strconv.Itoa(len(resetMails(closedEmail)))+"|"+
			s.queryText(t, "SELECT count(*) FROM users WHERE lower(email) = $1", closedEmail)+"|"+
			strconv.Itoa(len(resetMails(unverifiedEmail))))
}

// abortResetWhileWaiting sendet das Formular, während kein Platz zum Hashen frei ist, und bricht die Anfrage ab, sobald der
// Link beansprucht ist. Der Server arbeitet ohne den Browser weiter, bis er aufgibt; danach muss der Link wieder frei sein. Es liefert "" oder, was stattdessen geschah.
func (s *suite) abortResetWhileWaiting(t *testing.T, token string, form url.Values) string {
	t.Helper()
	release := auth.OccupyPasswordChecks(time.Second)
	defer release()
	waitForUsed := func(isUsed bool) bool {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE token_hash = $1 AND used_at IS NOT NULL", linktoken.Hash(token)) == boolText(isUsed) {
				return true
			}
		}
		return false
	}
	ctx, abort := context.WithCancel(context.Background())
	defer abort()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/account/reset-password", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("anfrage bauen: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	done := make(chan error, 1)
	go func() {
		answer, err := newHTTPClient(nil).Do(request)
		if err == nil {
			_ = answer.Body.Close()
		}
		done <- err
	}()
	if !waitForUsed(true) {
		return "Link nie beansprucht: "
	}
	abort()
	if err := <-done; !errors.Is(err, context.Canceled) {
		return "Anfrage nicht abgebrochen: "
	}
	if !waitForUsed(false) {
		return "Link bleibt verbraucht: "
	}
	return ""
}
