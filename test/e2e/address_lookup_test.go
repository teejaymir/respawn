//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/auth"
)

// Teil der Bereiche „Registrierung“ und „Mein Konto“: die Grenze für Auskünfte darüber, ob es zu einer E-Mail-Adresse ein Konto gibt.

// Die Texte, an denen die Tests die Antworten auseinanderhalten, die Grenze und das Konto, nach dem sie fragen.
const (
	emailTakenText         = "Diese E-Mail-Adresse wird bereits verwendet."
	nicknameTakenText      = "Dieser Nickname ist bereits vergeben."
	tooManyLookupsText     = "Von diesem Anschluss wurden gerade zu viele E-Mail-Adressen ausprobiert. Bitte versuche es später noch einmal."
	allowedLookupsPerHour  = 30
	addressBookNickname    = "Adressbuch"
	addressBookEmail       = "adressbuch@example.org"
	addressLookupBlockName = "E-Mail-Adressen abfragen"
)

// testAddressLookupLimit prüft, dass ein Netz nur 30-mal in der Stunde erfährt, ob es eine Adresse gibt: welche Antworten zählen, dass
// ein Abbruch die Grenze nicht umgeht, was frei bleibt, und die Sperre unter Admin → Sicherheit. Eigene Testadressen 198.18.28.x.
func (s *suite) testAddressLookupLimit(t *testing.T) {
	if s.adminClient == nil {
		t.Fatalf("admin-sitzung fehlt – vorige bereiche fehlgeschlagen")
	}
	s.registerPlayer(t, addressBookNickname, addressBookEmail)
	owner := s.loginPlayer(t, addressBookEmail)
	defer s.exec(t, "DELETE FROM users WHERE email LIKE 'adressbuch%@example.org'")

	s.testLookupsByRegistration(t, owner)
	s.testLookupsByEmailChange(t, owner)
	s.testAbortedLookups(t, owner)
	s.testOrdinaryRegistrations(t)
}

// registrationOf liefert ein vollständiges Registrierungsformular.
func registrationOf(nickname, email string) url.Values {
	return withValues(profileForm(nickname, email), "password", "passwort123", "password_confirm", "passwort123")
}

// lookUpAddress fragt per Registrierung mit vergebenem Nickname nach einer Adresse und liefert Status und Auskunft: „422 vergeben“,
// „422 frei“ oder „429 gesperrt“.
func (s *suite) lookUpAddress(t *testing.T, address, email string) string {
	t.Helper()
	return lookupAnswer(s.newClient(t).registerFrom(t, address, registrationOf(addressBookNickname, email)))
}

// lookupAnswer übersetzt die Antwort auf eine Registrierung in Status und Auskunft.
func lookupAnswer(answer response) string {
	var told []string
	for _, known := range []struct{ text, meaning string }{{emailTakenText, "vergeben"}, {nicknameTakenText, "frei"}, {tooManyLookupsText, "gesperrt"}} {
		if strings.Contains(answer.Body, known.text) {
			told = append(told, known.meaning)
		}
	}
	return answer.code() + " " + strings.Join(told, "+")
}

// useUpLookups stellt count Abfragen von address, abwechselnd nach einer vergebenen und einer freien Adresse, und liefert, wie viele
// davon beantwortet wurden.
func (s *suite) useUpLookups(t *testing.T, address string, count int) string {
	t.Helper()
	answered := 0
	for number := range count {
		email, want := addressBookEmail, "422 vergeben"
		if number%2 == 1 {
			email, want = fmt.Sprintf("adressbuch-frei%d@example.org", number), "422 frei"
		}
		if answer := s.lookUpAddress(t, address, email); answer == want {
			answered++
		} else {
			t.Logf("abfrage %d von %s: %s statt %s", number+1, address, answer, want)
		}
	}
	return strconv.Itoa(answered)
}

// changeEmailFrom ändert die eigene Adresse von der Testadresse address aus.
func (c *client) changeEmailFrom(t *testing.T, address, newEmail, password string, isHTMX bool) response {
	t.Helper()
	form := formValues("email", newEmail, "email_confirm", newEmail, "current_password", password)
	request, err := http.NewRequest(http.MethodPost, c.suite.baseURL+"/account/email", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("anfrage POST /account/email bauen: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Forwarded-For", address)
	if isHTMX {
		request.Header.Set("HX-Request", "true")
	}
	return c.do(t, request)
}

// testLookupsByRegistration füllt die Grenze über die Registrierung und prüft, was danach gesperrt ist, was nicht, und die Seite der Orga.
func (s *suite) testLookupsByRegistration(t *testing.T, owner *client) {
	const curious, bystander = "198.18.28.1", "198.18.28.2"
	storedEmail := func() string {
		return s.queryText(t, "SELECT email FROM users WHERE nickname = $1", addressBookNickname)
	}

	// ---------- Bis zur Grenze ----------
	s.check(t, "30 Abfragen nach vergebenen und freien Adressen: beantwortet", "30", s.useUpLookups(t, curious, allowedLookupsPerHour))
	s.check(t, "… noch kein Vorfall", "0", s.incidentCount(t, "registration_blocked", curious))
	s.check(t, "31. Abfrage: vergebene und freie Adresse gleich abgelehnt", "429 gesperrt|429 gesperrt",
		s.lookUpAddress(t, curious, addressBookEmail)+"|"+s.lookUpAddress(t, curious, "adressbuch-frei@example.org"))
	s.check(t, "… auch mit freiem Nickname, kein Konto", "429 gesperrt|0",
		lookupAnswer(s.newClient(t).registerFrom(t, curious, registrationOf("AdressbuchNeu", "adressbuch-neu@example.org")))+"|"+
			s.queryText(t, "SELECT count(*) FROM users WHERE email = 'adressbuch-neu@example.org'"))

	// ---------- „E-Mail ändern“ teilt sich die Grenze ----------
	plain := owner.changeEmailFrom(t, curious, "adressbuch-anders@example.org", "passwort123", false)
	s.check(t, "E-Mail ändern aus demselben Netz: 429 mit Hinweis", "429|1", plain.code()+"|"+has(plain.Body, tooManyLookupsText))
	withHTMX := owner.changeEmailFrom(t, curious, "adressbuch-html@example.org", "passwort123", true)
	s.check(t, "… mit HTMX: nur das Formular mit dem Hinweis an der Adresse", "200|1|0|1", withHTMX.code()+"|"+
		has(withHTMX.Body, `<p class="field__error">`+tooManyLookupsText+"</p>")+"|"+has(withHTMX.Body, "<html")+"|"+
		has(withHTMX.Body, `value="adressbuch-html@example.org"`))
	s.check(t, "… Adresse unverändert", addressBookEmail, storedEmail())

	// ---------- Was frei bleibt ----------
	login := s.newClient(t).postWithHeader(t, "/login", formValues("email", addressBookEmail, "password", "passwort123"), "X-Forwarded-For", curious)
	s.check(t, "Anmelden aus demselben Netz geht weiter", "303", login.code())
	s.check(t, "Ein anderes Netz ist nicht betroffen", "422 vergeben", s.lookUpAddress(t, bystander, addressBookEmail))

	// ---------- Admin → Sicherheit ----------
	s.check(t, "Ein Vorfall trotz mehrerer Ablehnungen, mit dem Zähler in den Einzelheiten", "address_lookup",
		s.queryText(t, "SELECT detail FROM security_incidents WHERE kind = 'registration_blocked' AND client_network = $1", curious))
	s.check(t, "… ohne Adresse und ohne Konto", "|",
		s.queryText(t, "SELECT coalesce(subject, '')||'|'||coalesce(user_id::text, '') FROM security_incidents WHERE client_network = $1", curious))
	blockRow := securityRow(s.adminClient.get(t, "/admin/security").Body, addressLookupBlockName, curious)
	s.check(t, "Sperre auf der Seite: Zahl und Nachfrage in Worten", "1|1", has(blockRow, "30 Abfragen")+"|"+
		has(blockRow, "welche E-Mail-Adressen ein Konto haben"))
	s.adminClient.postHTMX(t, s.unblockURL(t, s.adminClient, addressLookupBlockName, curious), nil)
	s.check(t, "… aufgehoben: geht wieder", "0|422 vergeben", s.hasBlock(t, s.adminClient, addressLookupBlockName, curious)+"|"+
		s.lookUpAddress(t, curious, addressBookEmail))
}

// testLookupsByEmailChange prüft, welche Antworten bei „E-Mail ändern“ zählen: vergeben und geändert ja, ein falsches Passwort nein.
func (s *suite) testLookupsByEmailChange(t *testing.T, owner *client) {
	const curious = "198.18.28.3"
	const otherEmail = "adressbuch-besetzt@example.org"
	s.registerPlayer(t, "AdressbuchBesetzt", otherEmail)
	taken := owner.changeEmailFrom(t, curious, otherEmail, "passwort123", false)
	s.check(t, "E-Mail ändern auf eine vergebene Adresse: zählt", "422|1", taken.code()+"|"+has(taken.Body, emailTakenText))
	changed := owner.changeEmailFrom(t, curious, "adressbuch-zwei@example.org", "passwort123", false)
	s.check(t, "E-Mail geändert: zählt auch, die Adresse war frei", "303", changed.code())
	s.exec(t, "UPDATE users SET email = $1 WHERE email = 'adressbuch-zwei@example.org'", addressBookEmail)
	wrongPassword := owner.changeEmailFrom(t, curious, "adressbuch-drei@example.org", "falsch1234", false)
	s.check(t, "Falsches Passwort: verrät nichts und zählt nicht", "422|1", wrongPassword.code()+"|"+has(wrongPassword.Body, "Das aktuelle Passwort ist falsch."))
	s.check(t, "… danach bleiben genau 28 Abfragen", "28|429 gesperrt",
		s.useUpLookups(t, curious, allowedLookupsPerHour-2)+"|"+s.lookUpAddress(t, curious, addressBookEmail))
}

// testAbortedLookups prüft den Weg an der Grenze vorbei: Eine vergebene Adresse wird sofort abgelehnt, bei einer freien rechnet zuerst
// das Hashen. Wer dann trennt, weiß Bescheid, ohne dass ein Konto entsteht. Bei „E-Mail ändern“ gilt dieselbe Regel.
func (s *suite) testAbortedLookups(t *testing.T, owner *client) {
	const curious, abortCount = "198.18.28.4", 3
	abortWhileWaiting := func(abort func()) {
		go func() {
			waitForPasswordChecks(t, 1)
			abort()
		}()
	}
	form := registrationOf("AdressbuchAbbruch", "adressbuch-abbruch@example.org")
	form.Set("form_stamp", registrationFormStampPattern.FindStringSubmatch(s.anonymous.get(t, "/register").Body)[1])
	var statuses []string
	release := auth.HoldPasswordChecks()
	for range abortCount {
		status := s.abortRequestFrom(s.newClient(t), curious, "/register", form, abortWhileWaiting)
		statuses = append(statuses, strconv.Itoa(status))
	}
	const newEmail = "adressbuch-abgebrochen@example.org"
	changeStatus := s.abortRequestFrom(owner, curious, "/account/email",
		formValues("email", newEmail, "email_confirm", newEmail, "current_password", "passwort123"), abortWhileWaiting)
	release()
	s.check(t, "Registrierung abgebrochen, während sie aufs Hashen wartet: kein Konto", "503 503 503|0", strings.Join(statuses, " ")+"|"+
		s.queryText(t, "SELECT count(*) FROM users WHERE email = 'adressbuch-abbruch@example.org'"))
	s.check(t, "E-Mail ändern abgebrochen: Adresse unverändert", "503|0", strconv.Itoa(changeStatus)+"|"+
		s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", newEmail))
	s.check(t, "… jeder Abbruch zählt: noch genau 26 Abfragen", "26|429 gesperrt",
		s.useUpLookups(t, curious, allowedLookupsPerHour-abortCount-1)+"|"+s.lookUpAddress(t, curious, addressBookEmail))
}

// testOrdinaryRegistrations prüft, dass Tippfehler und neue Konten keine Abfrage verbrauchen. Es sind neun Konten: Nach dem
// zehnten griffe schon die Grenze für neue Konten, und der Test sagte nichts über die neue.
func (s *suite) testOrdinaryRegistrations(t *testing.T) {
	const hall, typoCount, accountCount = "198.18.28.5", 35, 9
	typos := 0
	for number := range typoCount {
		form := registrationOf(fmt.Sprintf("AdressbuchTippfehler%d", number), fmt.Sprintf("adressbuch-tippfehler%d@example.org", number))
		form.Set("password_confirm", "passwort124")
		if answer := s.newClient(t).registerFrom(t, hall, form); answer.code() == "422" && strings.Contains(answer.Body, "Die Passwörter stimmen nicht überein.") {
			typos++
		}
	}
	created := 0
	for number := range accountCount {
		form := registrationOf(fmt.Sprintf("AdressbuchHalle%d", number), fmt.Sprintf("adressbuch-halle%d@example.org", number))
		if s.newClient(t).registerFrom(t, hall, form).code() == "303" {
			created++
		}
	}
	s.check(t, "35 Tippfehler und 9 neue Konten aus einem Netz", "35|9", fmt.Sprintf("%d|%d", typos, created))
	s.check(t, "… verbrauchen keine der 30 Abfragen", "30|429 gesperrt",
		s.useUpLookups(t, hall, allowedLookupsPerHour)+"|"+s.lookUpAddress(t, hall, addressBookEmail))
}
