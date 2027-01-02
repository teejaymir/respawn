//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: der Code unter „Mein Konto“ und das Aussehen einer Anmeldung, bei der nur er fehlt (#283).

// wrongPasswordOrCodeText steht unter „Mein Konto“ bei einem falschen Passwort, wenn das Konto einen Code brauchen kann.
const wrongPasswordOrCodeText = "Das aktuelle Passwort ist falsch, oder es fehlt ein gültiger Code."

// loggedIn liefert einen Client, der ohne Anmeldung an Keycloak vorbei eine Sitzung für das Konto hat.
func (logins *codeLogins) loggedIn(t *testing.T, email string) *client {
	t.Helper()
	s, asked := logins.suite, len(logins.fake.LoginCodes())
	logins.fake.SetAsksCodeOnlyInBrowser(true)
	defer logins.fake.SetAsksCodeOnlyInBrowser(false)
	member := s.newClient(t)
	s.check(t, "Vorbereitung: angemeldet, eine Frage", "303|1",
		member.postWithHeader(t, "/login", formValues("email", email, "password", codePassword), "X-Forwarded-For", logins.loginNetwork()).code()+
			fmt.Sprintf("|%d", len(logins.fake.LoginCodes())-asked))
	return member
}

// passwordChangeForm und emailChangeForm sind die beiden Formulare unter „Mein Konto“.
func passwordChangeForm(current, code, next string) url.Values {
	return formValues("current_password", current, "code", code, "password", next, "password_confirm", next)
}

func emailChangeForm(current, code, email string) url.Values {
	return formValues("current_password", current, "code", code, "email", email, "email_confirm", email)
}

// testUnderAccount prüft beide Formulare: Der Code geht mit dem aktuellen Passwort hinaus, und das Feld sieht nur, wer eins brauchen kann.
func (logins *codeLogins) testUnderAccount(t *testing.T) {
	s, fake := logins.suite, logins.fake
	email, subject := logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222", "333333", "444444"}}, false)
	member := logins.loggedIn(t, email)
	page := member.get(t, "/account").Body
	s.check(t, "Mein Konto: Code-Feld in beiden Formularen mit eigener id, ohne das Wort Keycloak", "1|1|0",
		has(page, `id="email-one-time-code"`)+"|"+has(page, `id="password-one-time-code"`)+"|"+has(page, "Keycloak"))
	s.check(t, "… jedes Feld nennt seinen eigenen Hinweis", "11|11", has(page, `aria-describedby="email-one-time-code-hint"`)+has(page, `id="email-one-time-code-hint"`)+"|"+
		has(page, `aria-describedby="password-one-time-code-hint"`)+has(page, `id="password-one-time-code-hint"`))

	// send schickt das Formular und liefert „Status|Meldung falsch|Codes|Fehlversuche dort|Passwort und Adresse dort“
	send := func(path string, form url.Values) string {
		outcome := logins.during(subject, func() string { return codeAndMessage(member.post(t, path, form), wrongPasswordOrCodeText) })
		user, _ := fake.User(subject)
		return outcome + "|" + user.Password + "|" + user.Email
	}
	newEmail := logins.address()
	s.check(t, "Passwort ändern ohne Code", `422|1|[""]|1|passwort123|`+email, send("/account/password", passwordChangeForm(codePassword, "", "neues12345")))
	s.check(t, "Passwort ändern mit falschem Code", `422|1|["999999"]|1|passwort123|`+email, send("/account/password", passwordChangeForm(codePassword, "999999", "neues12345")))
	s.check(t, "Passwort ändern mit Code", `303|0|["111111"]|0|neues12345|`+email, send("/account/password", passwordChangeForm(codePassword, "11 11 11", "neues12345")))
	s.check(t, "Adresse ändern mit demselben Code noch einmal", `422|1|["111111"]|1|neues12345|`+email, send("/account/email", emailChangeForm("neues12345", "111111", newEmail)))
	s.check(t, "Adresse ändern mit dem nächsten", `303|0|["222222"]|0|neues12345|`+newEmail, send("/account/email", emailChangeForm("neues12345", "222222", newEmail)))
	answer := member.postHTMX(t, "/account/password", passwordChangeForm("falsch1234", "987654", "nochmal123"))
	s.check(t, "Mit HTMX: Meldung und Feld bleiben, der Code kommt nicht zurück", "200|1|1|0",
		codeAndMessage(answer, wrongPasswordOrCodeText)+"|"+has(answer.Body, `id="password-one-time-code"`)+"|"+has(answer.Body, "987654"))

	// Der Weg, bei dem die neue Adresse nur vorgemerkt wird
	changer := s.newOwnEmailChanger(t)
	user, err := changer.accounts.FindUserByEmail(context.Background(), newEmail)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}
	checkNewEmail := func(code string) string {
		return logins.during(subject, func() string {
			_, err := changer.service.CheckNewEmail(context.Background(), user, credentials.CurrentPassword{Password: "neues12345", Code: code}, logins.address())
			return outcomeOf(err)
		})
	}
	s.check(t, "Neue Adresse vormerken ohne Code", outcomeOf(credentials.ErrInvalidCredentials)+`|[""]|1`, checkNewEmail(""))
	s.check(t, "Neue Adresse vormerken mit Code", `ok|["333333"]|0`, checkNewEmail("333333"))

	logins.testWaitingUnderAccount(t)
	logins.testCopyUnderAccount(t)

	// Ein Teilnehmer hat kein Feld und liest die alte Meldung
	participant := logins.address()
	s.registerPlayer(t, fmt.Sprintf("KcCode%d", logins.accountCount), participant)
	local := s.loginPlayer(t, participant)
	s.check(t, "Teilnehmer: kein Code-Feld, die Meldung nennt keinen Code", "0|422|1", has(local.get(t, "/account").Body, `name="code"`)+"|"+
		codeAndMessage(local.post(t, "/account/password", passwordChangeForm("falsch1234", "", "neues12345")), "Das aktuelle Passwort ist falsch."))
}

// testWaitingUnderAccount prüft ein Konto, für das Keycloak seit der Anmeldung erst einen Code eingerichtet haben will.
func (logins *codeLogins) testWaitingUnderAccount(t *testing.T) {
	s := logins.suite
	email, subject := logins.linked(t, codeAccountState{password: codePassword}, false)
	member := logins.loggedIn(t, email)
	waitingID := logins.fake.AddUser(keycloaktest.User{Username: email, Email: email, Password: codePassword, IsEnabled: true, RequiredActions: []string{"CONFIGURE_TOTP"}})
	logins.fake.RemoveUser(subject)
	s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE email = $1", email, waitingID)
	const notReady = "Dein Konto braucht noch einen Schritt, der hier nicht geht. Frag bitte die Orga."
	for path, form := range map[string]url.Values{"/account/password": passwordChangeForm(codePassword, "", "neues12345"),
		"/account/email": emailChangeForm(codePassword, "", logins.address())} {
		s.check(t, "Code dort erst einzurichten, "+path+": eigener Hinweis", `403|1|[""]|0`,
			logins.during(waitingID, func() string { return codeAndMessage(member.post(t, path, form), notReady) }))
	}
}

// testCopyUnderAccount prüft ein Konto mit lokaler Kopie: Nach dem Nein von Keycloak gelten dieselben Zeilen wie bei der Anmeldung.
func (logins *codeLogins) testCopyUnderAccount(t *testing.T) {
	s := logins.suite
	for _, testCase := range []struct {
		name  string
		state codeAccountState
		want  string
	}{
		{"Code dort, Kopie stimmt: das erste Nein gilt", codeAccountState{codePassword, []string{"222222"}}, `422|1|["111111"]|1`},
		{"kein Passwort dort: es wird gesetzt", codeAccountState{"", []string{"222222"}}, `303|0|["111111"]|1`},
		{"anderes Passwort dort, kein Code: zweite Frage ohne Code", codeAccountState{password: "anders12345"}, `422|1|["111111" ""]|2`},
	} {
		_, subject, member := logins.loggedInWithCopy(t, testCase.state)
		s.check(t, "Mein Konto mit lokaler Kopie, "+testCase.name, testCase.want, logins.during(subject, func() string {
			return codeAndMessage(member.post(t, "/account/password", passwordChangeForm(codePassword, "111111", "neues12345")), wrongPasswordOrCodeText)
		}))
	}
}

// loggedInWithCopy legt ein verknüpftes Konto mit lokaler Kopie an, das schon angemeldet ist. Die Sitzung entsteht, solange es noch nicht zum Team
// gehört, also ohne Keycloak.
func (logins *codeLogins) loggedInWithCopy(t *testing.T, state codeAccountState) (email, subject string, member *client) {
	t.Helper()
	s := logins.suite
	email, subject = logins.unlinked(t, state)
	s.exec(t, "DELETE FROM user_roles WHERE user_id = (SELECT id FROM users WHERE email = $1)", email)
	member = s.loginPlayer(t, email)
	s.giveRole(t, email, logins.teamRoleID)
	s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE email = $1", email, subject)
	return email, subject, member
}

// testAbortedChange legt auf, während Keycloak das aktuelle Passwort mit dem Code prüft. Nichts ändert sich, der Code ist verbraucht.
func (logins *codeLogins) testAbortedChange(t *testing.T) {
	s := logins.suite
	email, subject := logins.linked(t, codeAccountState{codePassword, []string{"111111", "222222", "333333"}}, false)
	member := logins.loggedIn(t, email)
	abort := func(path string, form url.Values) string {
		outcome := logins.during(subject, func() string {
			s.abortRequestFrom(member, nextRegistrationAddress(), path, form, func(abort func()) {
				logins.interruption.set(http.MethodPost, "/token", false, abort)
			}, "HX-Request", "true")
			return ""
		})
		user, _ := logins.fake.User(subject)
		return outcome + "|" + user.Password + "|" + user.Email + "|" + s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", email)
	}
	unchanged := "|passwort123|" + email + "|1"
	s.check(t, "Aufgelegt beim Passwort, Code richtig", `|["111111"]|0`+unchanged, abort("/account/password", passwordChangeForm(codePassword, "111111", "neues12345")))
	s.check(t, "Aufgelegt bei der Adresse, Code richtig", `|["222222"]|0`+unchanged, abort("/account/email", emailChangeForm(codePassword, "222222", logins.address())))
	s.check(t, "Aufgelegt beim Passwort, Code schon verbraucht", `|["222222"]|1`+unchanged, abort("/account/password", passwordChangeForm(codePassword, "222222", "neues12345")))
	s.check(t, "… mit dem nächsten Code geht es", `303|["333333"]|0`, logins.during(subject, func() string {
		return member.post(t, "/account/password", passwordChangeForm(codePassword, "333333", "neues12345")).code()
	}))

	// Mit lokaler Kopie sagt erst eine zweite Abfrage, dass dort ein Code eingerichtet ist. Auch sie darf der Abbruch nicht sparen
	_, subject, member = logins.loggedInWithCopy(t, codeAccountState{codePassword, []string{"111111"}})
	for range allowedFailures {
		s.check(t, "Aufgelegt ohne Code, Passwort stimmt mit der Kopie überein", `|[""]|1`, logins.during(subject, func() string {
			s.abortRequestFrom(member, nextRegistrationAddress(), "/account/password", passwordChangeForm(codePassword, "", "neues12345"), func(abort func()) {
				logins.interruption.set(http.MethodPost, "/token", false, abort)
			}, "HX-Request", "true")
			return ""
		}))
	}
	s.check(t, "… alle fünf zählen", "429|1", codeAndMessage(member.post(t, "/account/password", passwordChangeForm(codePassword, "111111", "neues12345")), "Zu viele Fehlversuche"))
}

// testMissingCodeLooksAlike prüft Konten, bei denen nur der Code fehlt oder falsch ist: Die Anmeldung sieht aus wie jede andere falsche und zählt
// genauso, auch nach einem Abbruch. Sonst wüsste man, dass das Passwort stimmt und wer einen Code eingerichtet hat.
func (s *suite) testMissingCodeLooksAlike(t *testing.T, fake *keycloaktest.Server, teamRoleID string, attemptsOf func(email, password string) *loginAttempts) {
	const password = "passwort123"
	address := func(name string) string { return "kc-gleich-code-" + name + "@example.org" }
	for _, name := range []string{"verknuepft", "kopie"} {
		s.registerPlayer(t, "KcGleich-code-"+name, address(name))
		s.giveRole(t, address(name), teamRoleID)
	}
	for _, name := range []string{"verknuepft", "kopie", "unbekannt"} {
		subject := fake.AddUser(keycloaktest.User{Email: address(name), Password: password, IsEnabled: true, IsEmailVerified: true})
		fake.SetUpCode(subject, "111111")
		s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE email = $1", address(name), subject)
	}
	s.exec(t, "UPDATE users SET password_hash = NULL WHERE email = $1", address("verknuepft"))

	for _, kind := range []loginKind{{"Team, verknüpft, Code eingerichtet", address("verknuepft"), true}, {"Team mit lokaler Kopie, Code eingerichtet", address("kopie"), true},
		{"nur in Keycloak, Code eingerichtet", address("unbekannt"), true}} {
		for _, typed := range []struct{ name, password, code string }{{"kein Code", password, ""}, {"falscher Code", password, "999999"},
			{"falsches Passwort", "falsch1234", "111111"}, {"überlanges Passwort ohne Code", overlong(password), ""}} {
			name := kind.name + ", " + typed.name
			attempts := attemptsOf(kind.email, typed.password)
			attempts.code = typed.code
			s.check(t, name+": Meldung wie bei jedem falschen Passwort", "401|1", codeAndMessage(attempts.send(t), wrongLoginText))
			attempts.checkTakesPlace(t, name)
		}
		for _, abort := range []func(attempts *loginAttempts) string{
			func(attempts *loginAttempts) string { return attempts.abort(t, nil) },
			func(attempts *loginAttempts) string { return attempts.abortWithoutPlace(t) },
		} {
			attempts := attemptsOf(kind.email, password)
			for range allowedFailures {
				s.check(t, "Abbruch ohne Code, "+kind.name+": eine Frage", "abgebrochen 401|1", abort(attempts))
			}
			s.check(t, "… alle fünf zählen", "429|1", codeAndMessage(attempts.send(t), "Zu viele Fehlversuche"))
		}
	}
}
