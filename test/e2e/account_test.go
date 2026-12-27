//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"testing"
)

// testAccount prüft die Registrierung (legt gast@example.org an, Nickname danach
// "Gast Gustav") und die Konto-Seite: Profil, E-Mail-Adresse und Passwort ändern.
func (s *suite) testAccount(t *testing.T) {
	anonymous := s.anonymous
	s.gastClient = s.newClient(t)
	gast := s.gastClient
	gastPassword := formValues("password", "gast12345", "password_confirm", "gast12345")

	// ---------- Registrierung ----------
	s.check(t, "Registrieren-Formular", "200", anonymous.get(t, "/register").code())
	s.check(t, "Registrieren: Pflichtangaben fehlen", "1",
		has(anonymous.register(t, gastPassword).Body, "Bitte den Vornamen angeben"))
	s.check(t, "Registrieren", "303",
		gast.register(t, withValues(profileForm("Gast", "gast@example.org"), "password", "gast12345", "password_confirm", "gast12345")).code())
	s.check(t, "… Standardrolle Teilnehmer", "Teilnehmer",
		s.queryText(t, "SELECT r.name FROM users u JOIN user_roles ur ON ur.user_id=u.id JOIN roles r ON r.id=ur.role_id WHERE u.email='gast@example.org'"))

	wrongEmailConfirm := withValues(profileForm("Gast3", "gast3@example.org"), "password", "gast12345", "password_confirm", "gast12345")
	wrongEmailConfirm.Set("email_confirm", "gast4@example.org")
	s.check(t, "Registrieren: E-Mail-Wiederholung falsch", "1",
		has(anonymous.register(t, wrongEmailConfirm).Body, "E-Mail-Adressen stimmen nicht überein"))
	missingEmailConfirm := withValues(profileForm("Gast3", "gast3@example.org"), "password", "gast12345", "password_confirm", "gast12345")
	missingEmailConfirm.Del("email_confirm")
	s.check(t, "Registrieren: E-Mail-Wiederholung fehlt", "1",
		has(anonymous.register(t, missingEmailConfirm).Body, "E-Mail-Adressen stimmen nicht überein"))
	s.check(t, "… E-Mail doppelt", "1",
		has(anonymous.register(t, withValues(profileForm("Gast2", "GAST@example.org"), "password", "gast12345", "password_confirm", "gast12345")).Body, "wird bereits verwendet"))
	s.check(t, "… Nickname doppelt (Groß/klein egal)", "1",
		has(anonymous.register(t, withValues(profileForm("GAST", "gast2@example.org"), "password", "gast12345", "password_confirm", "gast12345")).Body, "Nickname ist bereits vergeben"))
	s.check(t, "… Profil gespeichert", "Max Muster|49074 Osnabrueck|1995-04-12|",
		s.queryText(t, "SELECT first_name||' '||last_name||'|'||postal_code||' '||city||'|'||birth_date||'|'||clan FROM users WHERE email='gast@example.org'"))
	s.check(t, "Teilnehmer: Admin verboten", "403", gast.get(t, "/admin").code())

	// ---------- Profil ----------
	s.check(t, "Konto-Seite", "200", gast.get(t, "/account").code())
	profileResponse := gast.postHTMX(t, "/account/profile", withValues(profileForm("Gast Gustav", "gast@example.org"), "clan", "Pixelpiraten"))
	s.check(t, "Profil speichern (Toast)", "1", countLines(profileResponse.header("HX-Trigger"), "Profil gespeichert"))
	s.check(t, "… gespeichert", "Gast Gustav|gast@example.org|Pixelpiraten",
		s.queryText(t, "SELECT nickname||'|'||email||'|'||clan FROM users WHERE email='gast@example.org'"))
	futureBirthDate := profileForm("Gast", "gast@example.org")
	futureBirthDate.Set("birth_date", "2999-01-01")
	s.check(t, "Profil: Geburtsdatum in der Zukunft", "1",
		has(gast.postHTMX(t, "/account/profile", futureBirthDate).Body, "liegt in der Zukunft"))
	gast.postHTMX(t, "/account/profile", withValues(profileForm("Gast Gustav", "anders@example.org"), "clan", "Pixelpiraten"))
	s.check(t, "Profil ändert E-Mail nicht", "gast@example.org",
		s.queryText(t, "SELECT email FROM users WHERE nickname='Gast Gustav'"))

	// ---------- E-Mail-Adresse ändern ----------
	s.check(t, "Konto-Seite: Formular E-Mail ändern", "1", has(gast.get(t, "/account").Body, `name="email_confirm"`))
	s.check(t, "E-Mail ändern: Wiederholung falsch", "1",
		has(gast.postHTMX(t, "/account/email", formValues("email", "gast-neu@example.org", "email_confirm", "gast-neu@example.com", "current_password", "gast12345")).Body, "E-Mail-Adressen stimmen nicht überein"))
	s.check(t, "E-Mail ändern: ungültig", "1",
		has(gast.postHTMX(t, "/account/email", formValues("email", "kaputt", "email_confirm", "kaputt", "current_password", "gast12345")).Body, "Ungültige E-Mail-Adresse"))
	s.check(t, "E-Mail ändern: unverändert", "1",
		has(gast.postHTMX(t, "/account/email", formValues("email", "GAST@example.org", "email_confirm", "gast@example.org", "current_password", "gast12345")).Body, "bereits deine E-Mail-Adresse"))
	s.check(t, "E-Mail ändern: vergeben", "1",
		has(gast.postHTMX(t, "/account/email", formValues("email", "chef@example.org", "email_confirm", "chef@example.org", "current_password", "gast12345")).Body, "wird bereits verwendet"))
	s.check(t, "E-Mail ändern: Fehler ohne HTMX 422", "422",
		gast.post(t, "/account/email", formValues("email", "a@example.org", "email_confirm", "b@example.org", "current_password", "gast12345")).code())
	emailResponse := gast.postHTMX(t, "/account/email", formValues("email", "gast-neu@example.org", "email_confirm", "Gast-Neu@example.org", "current_password", "gast12345"))
	s.check(t, "E-Mail ändern (Toast)", "1", countLines(emailResponse.header("HX-Trigger"), "E-Mail-Adresse ge"))
	s.check(t, "… gespeichert", "1", s.queryText(t, "SELECT count(*) FROM users WHERE email='gast-neu@example.org'"))
	s.check(t, "… Login mit neuer Adresse", "303",
		anonymous.post(t, "/login", formValues("email", "gast-neu@example.org", "password", "gast12345")).code())
	s.check(t, "… alte Adresse geht nicht mehr", "401",
		anonymous.post(t, "/login", formValues("email", "gast@example.org", "password", "gast12345")).code())
	gast.postHTMX(t, "/account/email", formValues("email", "gast@example.org", "email_confirm", "gast@example.org", "current_password", "gast12345"))
	s.check(t, "… und zurück", "1", s.queryText(t, "SELECT count(*) FROM users WHERE email='gast@example.org'"))
	s.check(t, "Kopfzeile zeigt Nickname", "1", has(gast.get(t, "/account").Body, ">Gast Gustav</a>"))

	// ---------- Passwort ändern ----------
	s.check(t, "Passwort: aktuelles falsch", "1",
		has(gast.postHTMX(t, "/account/password", formValues("current_password", "falsch", "password", "neuespw123", "password_confirm", "neuespw123")).Body, "aktuelle Passwort ist falsch"))
	passwordResponse := gast.postHTMX(t, "/account/password", formValues("current_password", "gast12345", "password", "neuespw123", "password_confirm", "neuespw123"))
	s.check(t, "Passwort ändern", "1", countLines(passwordResponse.header("HX-Trigger"), "Passwort ge"))
	s.check(t, "Login mit neuem Passwort", "303",
		gast.post(t, "/login", formValues("email", "gast@example.org", "password", "neuespw123")).code())

	// ---------- Erneuter Login ersetzt die alte Sitzung ----------
	gastSessionsQuery := "SELECT count(*) FROM sessions s JOIN users u ON u.id=s.user_id WHERE u.email='gast@example.org'"
	sessionsBefore := s.queryText(t, gastSessionsQuery)
	s.check(t, "Erneuter Login im selben Browser", "303",
		gast.post(t, "/login", formValues("email", "gast@example.org", "password", "neuespw123")).code())
	s.check(t, "… alte Sitzung gelöscht, keine zusätzliche", sessionsBefore, s.queryText(t, gastSessionsQuery))
	s.check(t, "… neue Sitzung gilt", "200", gast.get(t, "/account").code())

	s.testLoginUserAgent(t)
	s.testProfileKeepsNewAddress(t)
	s.testParallelLogins(t)
	s.testOwnPasswordLimit(t)
	s.testReplacedPassword(t)
}

// testProfileKeepsNewAddress prüft, dass „Profil speichern“ nur die eigenen Angaben schreibt: Wechselt gleichzeitig jemand
// die E-Mail-Adresse, bleibt die neue mitsamt ihrer Bestätigung stehen. Das Formular kennt nur die von vorher.
func (s *suite) testProfileKeepsNewAddress(t *testing.T) {
	const oldEmail, newEmail = "profil-alt@example.org", "profil-neu@example.org"
	s.registerPlayer(t, "ProfilAlt", oldEmail)
	player := s.loginPlayer(t, oldEmail)
	userID := s.lockID(t, "SELECT id FROM users WHERE email = $1", oldEmail)
	saveProfile := lockSide{"Profil speichern", func(context.Context) string {
		return player.post(t, "/account/profile", profileForm("ProfilNeu", oldEmail)).code()
	}}
	s.check(t, "Profil speichern, während die Adresse wechselt", "303",
		s.duringChange(t, "UPDATE users SET email = '"+newEmail+"', email_confirmed_at = now() WHERE id = $1", userID, saveProfile))
	s.check(t, "… Profil gespeichert, die neue Adresse bleibt bestätigt", "ProfilNeu|"+newEmail+"|t",
		s.queryText(t, "SELECT nickname, email, email_confirmed_at IS NOT NULL FROM users WHERE id = $1", userID))
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}

// testRegistrationProtection prüft Honeypot, Formular-Stempel und die Grenze je Anschluss bei
// POST /register sowie die Grenze für „Bestätigungsmail erneut anfordern“.
func (s *suite) testRegistrationProtection(t *testing.T) {
	anonymous := s.newClient(t)
	userCount := func(email string) string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE email=$1", email)
	}
	validForm := func(nickname, email string) url.Values {
		return withValues(profileForm(nickname, email), "password", "passwort123", "password_confirm", "passwort123")
	}
	stampOfForm := func() string {
		match := registrationFormStampPattern.FindStringSubmatch(anonymous.get(t, "/register").Body)
		if match == nil {
			t.Fatal("kein form_stamp im Registrierungsformular")
		}
		return match[1]
	}

	// ---------- Fallen ----------
	s.check(t, "Registrierung: Formular enthält Honeypot", "1", has(anonymous.get(t, "/register").Body, `name="website"`))
	honeypotForm := withValues(validForm("Falle1", "falle1@example.org"), "form_stamp", stampOfForm(), "website", "https://spam.example")
	honeypot := anonymous.postWithHeader(t, "/register", honeypotForm, "X-Forwarded-For", nextRegistrationAddress())
	s.check(t, "Honeypot gefüllt: 422", "422", honeypot.code())
	s.check(t, "… Hinweis, Nickname bleibt, Passwort nie", "1|1|0",
		has(honeypot.Body, "Bitte versuche es noch einmal")+"|"+has(honeypot.Body, `value="Falle1"`)+"|"+has(honeypot.Body, "passwort123"))
	s.check(t, "… kein Konto", "0", userCount("falle1@example.org"))

	noStamp := anonymous.postWithHeader(t, "/register", validForm("Falle2", "falle2@example.org"), "X-Forwarded-For", nextRegistrationAddress())
	s.check(t, "Ohne Stempel: 422, kein Konto", "422|0", noStamp.code()+"|"+userCount("falle2@example.org"))
	forged := anonymous.postWithHeader(t, "/register", withValues(validForm("Falle3", "falle3@example.org"), "form_stamp", "1700000000.AAAA"), "X-Forwarded-For", nextRegistrationAddress())
	s.check(t, "Gefälschter Stempel: 422, kein Konto", "422|0", forged.code()+"|"+userCount("falle3@example.org"))
	s.check(t, "… neuer Stempel im Formular", "1", has(forged.Body, `name="form_stamp" value="`))

	// ---------- Grenze je Anschluss ----------
	const limitedAddress = "203.0.113.7"
	taken := anonymous.registerFrom(t, limitedAddress, validForm("Gast Gustav", "grenze-doppelt@example.org"))
	s.check(t, "Feldfehler (Nickname vergeben): 422", "422", taken.code())
	for i := 1; i <= 10; i++ {
		result := s.newClient(t).registerFrom(t, limitedAddress, validForm(fmt.Sprintf("Grenze%d", i), fmt.Sprintf("grenze%d@example.org", i)))
		if result.code() != "303" {
			s.check(t, fmt.Sprintf("Konto %d von einer Adresse", i), "303", result.code())
		}
	}
	s.check(t, "10 Konten von einer Adresse (Feldfehler zählten nicht mit)", "10",
		s.queryText(t, "SELECT count(*) FROM users WHERE email LIKE 'grenze%@example.org'"))
	limited := anonymous.registerFrom(t, limitedAddress, validForm("Grenze11", "grenze11@example.org"))
	s.check(t, "11. Konto: 429 mit Hinweis", "429|1", limited.code()+"|"+has(limited.Body, "zu viele Konten angelegt"))
	s.check(t, "… kein Konto, Nickname bleibt im Formular", "0|1", userCount("grenze11@example.org")+"|"+has(limited.Body, `value="Grenze11"`))
	other := anonymous.registerFrom(t, "203.0.113.8", validForm("Grenze12", "grenze12@example.org"))
	s.check(t, "Andere Adresse unberührt", "303", other.code())

	// ---------- Grenze bei gleichzeitigen Anfragen ----------
	// Das Anlegen hasht das Passwort und dauert; würde die Grenze erst nach dem Anlegen gezählt,
	// kämen alle gleichzeitigen Anfragen vorbei. 25 gültige Registrierungen von einer Adresse
	// zugleich dürfen genau 10 Konten ergeben, der Rest bekommt 429.
	const burstAddress = "203.0.113.20"
	const burstSize = 25
	burstClients := make([]*client, burstSize)
	for i := range burstClients {
		burstClients[i] = s.newClient(t)
	}
	burstCodes := make([]string, burstSize)
	var burstDone sync.WaitGroup
	for i := range burstClients {
		burstDone.Add(1)
		go func() {
			defer burstDone.Done()
			form := validForm(fmt.Sprintf("Schwall%d", i), fmt.Sprintf("schwall%d@example.org", i))
			burstCodes[i] = burstClients[i].registerFrom(t, burstAddress, form).code()
		}()
	}
	burstDone.Wait()
	created, refused := 0, 0
	for _, code := range burstCodes {
		switch code {
		case "303":
			created++
		case "429":
			refused++
		}
	}
	s.check(t, "25 gleichzeitige Registrierungen: 10 angelegt, 15 mit 429 abgelehnt", "10|15",
		fmt.Sprintf("%d|%d", created, refused))
	s.check(t, "… in der Datenbank genau 10 Konten", "10",
		s.queryText(t, "SELECT count(*) FROM users WHERE email LIKE 'schwall%@example.org'"))

	// ---------- Bestätigungsmail erneut anfordern ----------
	const requestAddress = "203.0.113.9"
	for i := 1; i <= 20; i++ {
		answer := anonymous.postWithHeader(t, "/account/confirm-email/request", formValues("email", "niemand@example.org"), "X-Forwarded-For", requestAddress)
		if answer.code() == "429" {
			s.check(t, fmt.Sprintf("Anforderung %d noch erlaubt", i), "200", answer.code())
		}
	}
	tooMany := anonymous.postWithHeader(t, "/account/confirm-email/request", formValues("email", "niemand@example.org"), "X-Forwarded-For", requestAddress)
	s.check(t, "21. Anforderung von einer Adresse: 429 mit Hinweis", "429|1", tooMany.code()+"|"+has(tooMany.Body, "zu viele Mails angefordert"))
	otherRequest := anonymous.postWithHeader(t, "/account/confirm-email/request", formValues("email", "niemand@example.org"), "X-Forwarded-For", "203.0.113.10")
	s.check(t, "Andere Adresse unberührt", "200", otherRequest.code())
}
