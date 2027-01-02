//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/readablecode"
	"respawn/internal/totp"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: einen Code einrichten.

// serverTimePattern findet die Uhrzeit des Servers mit Sekunden: Bei einem Code, der alle 30 Sekunden wechselt, sagt die Minute zu wenig.
var serverTimePattern = regexp.MustCompile(`Beim Laden dieser Seite war es auf dem Server <time datetime="[^"]+">\d\d:\d\d:\d\d\x{a0}Uhr</time>`)

// testSetUp prüft den ganzen Weg: Karte, Seite, Ersatzcodes, was in der Datenbank steht und was mit den Sitzungen geschieht.
func (area *secondFactorArea) testSetUp(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	card := owner.browser.get(t, "/account").Body
	area.check(t, "Mein Konto: Karte sagt „nicht eingerichtet“ und führt auf die Seite", "1|1", has(card, `nicht eingerichtet</span>`)+"|"+has(card, `href="`+secondFactorPath+`"`))

	// Öffnen speichert nichts, und jedes Mal ist es ein neues Geheimnis
	page := owner.browser.get(t, secondFactorPath)
	firstKey := owner.readKey(t, page.Body)
	area.check(t, "Seite: Status, QR-Code mit Beschriftung, Uhrzeit des Servers, nirgends gespeichert", "200|1|1|no-store", strings.Join([]string{page.code(),
		has(page.Body, `role="img" aria-label="QR-Code für die Authenticator-App"`), boolText(serverTimePattern.MatchString(page.Body)), page.header("Cache-Control")}, "|"))
	area.check(t, "Öffnen speichert nichts", "0|0|nicht belegt", owner.state(t))
	form := owner.openSetup(t)
	area.check(t, "Noch einmal öffnen: neues Geheimnis", "false", fmt.Sprint(firstKey == owner.key()))

	// Tippfehler: derselbe QR-Code kommt wieder, ohne dass jemand neu scannen muss
	key, token := owner.key(), form.Get("setup_token")
	for _, typo := range []struct{ name, field, value, message string }{
		{"falscher Code", "new_code", owner.wrongCode(), wrongNewCode},
		{"kein Code", "new_code", "", wrongNewCode},
		{"fünf Ziffern", "new_code", "12345", wrongNewCode},
		{"Buchstaben", "new_code", "abcdef", wrongNewCode},
		{"überlanger Code", "new_code", strings.Repeat("1", 1<<20), wrongNewCode},
		{"falsches Passwort", "current_password", "falsch1234", currentPasswordWrongMessage},
		{"kein Passwort", "current_password", "", currentPasswordWrongMessage},
	} {
		wrong := withValues(form)
		wrong.Set(typo.field, typo.value)
		answer := owner.browser.post(t, secondFactorPath, wrong)
		area.check(t, "Einrichten, "+typo.name+": Meldung, derselbe Schlüssel und Formularwert", "422|1|1|true", codeAndMessage(answer, typo.message)+"|"+
			has(answer.Body, `value="`+key+`"`)+"|"+fmt.Sprint(hiddenFieldsIn(t, answer.Body, secondFactorPath).Get("setup_token") == token))
	}
	withHTMX := withValues(form)
	withHTMX.Set("new_code", owner.wrongCode())
	partial := owner.browser.postHTMX(t, secondFactorPath, withHTMX)
	area.check(t, "… mit HTMX nur der Inhalt, mit 200", "200|1|0", codeAndMessage(partial, wrongNewCode)+"|"+has(partial.Body, "<html"))
	area.check(t, "… gespeichert ist nichts", "0|0|nicht belegt", owner.state(t))

	// Einrichten: Die anderen Geräte sind draußen, das eigene bleibt
	otherBrowser := area.loginPlayer(t, owner.email)
	firstCode := owner.codeAt(0)
	form.Set("new_code", firstCode[:3]+" "+firstCode[3:])
	done := owner.browser.post(t, secondFactorPath, form)
	area.check(t, "Eingerichtet: zehn verschiedene Ersatzcodes, nur einmal zu sehen", "200|10|10|1", fmt.Sprintf("%s|%d|%d|%s", done.code(), owner.readRecoveryCodes(done.Body),
		distinctCount(owner.recoveryCodes), has(done.Body, "Du siehst sie nur dieses eine Mal.")))
	area.check(t, "… der Schlüssel steht nicht mehr da", "0", has(done.Body, key))
	area.check(t, "… ein Code, zehn Ersatzcodes, nur noch die eigene Sitzung, mit Beleg", "1|10|app_code", owner.state(t))
	area.check(t, "… das andere Gerät ist abgemeldet, das eigene nicht", "/login|200", strings.TrimSuffix(otherBrowser.get(t, "/account").redirectURL(), "?return_to=%2Faccount")+"|"+
		owner.browser.get(t, "/account").code())
	area.checkStored(t, owner)

	page = owner.browser.get(t, secondFactorPath)
	area.check(t, "Danach: Stand statt QR-Code, keine Ersatzcodes mehr", "200|1|1|0|0", strings.Join([]string{page.code(), has(page.Body, "eingerichtet am "),
		has(page.Body, "Noch 10 Ersatzcodes übrig."), has(page.Body, "second-factor__qr-code"), fmt.Sprint(len(recoveryCodePattern.FindAllString(page.Body, -1)))}, "|"))
	area.check(t, "Mein Konto: Karte sagt „eingerichtet“", "1", has(owner.browser.get(t, "/account").Body, "eingerichtet am "))
	form.Set("new_code", owner.codeAt(1))
	area.check(t, "Dasselbe Formular noch einmal: schon eingerichtet", "409|1|1|10|app_code", codeAndMessage(owner.browser.post(t, secondFactorPath, form), secondFactorExists)+"|"+owner.state(t))

	area.testKeptEvidence(t)
	area.testDumpedSetup(t)
}

// distinctCount zählt die verschiedenen Texte.
func distinctCount(texts []string) int {
	known := map[string]bool{}
	for _, text := range texts {
		known[text] = true
	}
	return len(known)
}

// key liefert den Schlüssel zum Abtippen.
func (owner *codeOwner) key() string { return readablecode.Group(totp.EncodeSecret(owner.secret)) }

// checkStored prüft, dass in der Datenbank weder das Geheimnis noch ein Ersatzcode lesbar ist und der erste Code als benutzt gilt.
func (area *secondFactorArea) checkStored(t *testing.T, owner *codeOwner) {
	t.Helper()
	stored := area.queryText(t, `SELECT factor::text || (SELECT string_agg(code::text, ' ') FROM user_recovery_codes code WHERE factor_id = factor.id)
		FROM user_second_factors factor WHERE user_id = $1`, owner.id)
	readable := has(stored, totp.EncodeSecret(owner.secret)) + has(stored, string(owner.secret)) + has(stored, fmt.Sprintf("%x", owner.secret))
	for _, code := range owner.recoveryCodes {
		readable += has(stored, code) + has(stored, strings.ReplaceAll(code, "-", ""))
	}
	area.check(t, "In der Datenbank: nichts lesbar", strings.Repeat("0", 23), readable)
	area.check(t, "… der Schlüssel ist mit APP_SECRET_KEY verschlüsselt", string(owner.secret), func() string {
		secret, err := area.lockSecretBox(t).Decrypt(area.queryText(t, "SELECT secret_ciphertext FROM user_second_factors WHERE user_id = $1", owner.id))
		return map[bool]string{true: secret, false: "nicht lesbar"}[err == nil]
	}())
	area.check(t, "… der Code vom Einrichten gilt als benutzt", "t", area.queryText(t,
		"SELECT last_used_step >= $2::bigint - 1 FROM user_second_factors WHERE user_id = $1", owner.id, fmt.Sprint(time.Now().Unix()/30)))
}

// testKeptEvidence prüft eine Sitzung, die Keycloak belegt hat: Das bleibt beim Einrichten und beim Entfernen stehen.
func (area *secondFactorArea) testKeptEvidence(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	area.exec(t, "UPDATE sessions SET second_factor = 'keycloak' WHERE user_id = $1", owner.id)
	owner.setUp(t)
	area.check(t, "Beleg aus Keycloak bleibt beim Einrichten", "1|10|keycloak", owner.state(t))
	area.check(t, "… und beim Entfernen", "303|0|0|keycloak", owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t))).code()+"|"+owner.state(t))
}

// testDumpedSetup prüft, dass {{dump .}} weder den Schlüssel noch die Ersatzcodes zeigt.
func (area *secondFactorArea) testDumpedSetup(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	onDumpApp, dumpLog := area.startDumpApp(t)
	form := owner.openSetup(t)
	dumpBrowser := onDumpApp(owner.browser)
	wrong := withValues(form)
	wrong.Set("new_code", owner.wrongCode())
	sameSetup := dumpBrowser.post(t, secondFactorPath, wrong)
	area.check(t, "Dump derselben Einrichtung: Daten ja, Schlüssel nein", "422|1|0|0", sameSetup.code()+"|"+has(sameSetup.Body, "account.secondFactorData")+"|"+
		has(sameSetup.Body, owner.key())+"|"+has(sameSetup.Body, totp.EncodeSecret(owner.secret)))
	done := dumpBrowser.post(t, secondFactorPath, form)
	area.check(t, "Dump der Ersatzcodes: Daten ja, Codes nein, eingerichtet", "200|1|0|1|10|app_code", fmt.Sprintf("%s|%s|%d|%s", done.code(), has(done.Body, "RecoveryCodes"),
		len(submatches(done.Body, `\b([0-9A-Z]{4}(?:-[0-9A-Z]{4}){3})\b`)), owner.state(t)))
	area.check(t, "… und nichts im Log dieser App", "0|0", has(dumpLog.String(), totp.EncodeSecret(owner.secret))+"|"+has(dumpLog.String(), "level=ERROR"))
}

// testSetUpPassword prüft, wer mit welchem Passwort einrichten kann, solange Respawn es selbst prüft. Die verknüpften Konten stehen im Bereich „Keycloak“.
func (area *secondFactorArea) testSetUpPassword(t *testing.T) {
	// attempt schickt das Formular mit dem Passwort und liefert „Status|Meldung“
	attempt := func(owner *codeOwner, form url.Values, password, message string) string {
		form.Set("current_password", password)
		form.Set("new_code", owner.codeAt(0))
		return codeAndMessage(owner.browser.post(t, secondFactorPath, form), message)
	}

	// Ein falscher Code kostet keinen Versuch, ein falsches Passwort schon
	owner := area.newOwner(t, area.managementRoleID)
	form := owner.openSetup(t)
	for range allowedFailures + 1 {
		wrong := withValues(form)
		wrong.Set("new_code", owner.wrongCode())
		wrong.Set("current_password", "falsch1234")
		area.check(t, "Code und Passwort falsch: nur der Code wird gemeldet", "422|1|0", func() string {
			answer := owner.browser.post(t, secondFactorPath, wrong)
			return codeAndMessage(answer, wrongNewCode) + "|" + has(answer.Body, currentPasswordWrongMessage)
		}())
	}
	for range allowedFailures {
		area.check(t, "… danach fünf falsche Passwörter", "422|1", attempt(owner, form, "falsch1234", currentPasswordWrongMessage))
	}
	area.check(t, "… dann ist auch das richtige gesperrt, nichts gespeichert", "429|1|0|0|nicht belegt", attempt(owner, form, owner.password, tooManyAttempts)+"|"+owner.state(t))

	// Ohne Passwort
	withoutPassword := area.newOwner(t, area.managementRoleID)
	area.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", withoutPassword.id)
	form = withoutPassword.openSetup(t)
	for range allowedFailures + 1 {
		area.check(t, "Ohne Passwort: Hinweis, zählt nicht", "422|1", attempt(withoutPassword, form, "irgendwas12", "Für dein Konto ist kein Passwort gesetzt."))
	}

	// Verknüpft, aber Keycloak ist aus
	linked := area.newOwner(t, area.adminRoleID)
	area.exec(t, "UPDATE users SET keycloak_subject = 'zweitcode-verknuepft' WHERE id = $1", linked.id)
	linked.setUp(t)
	area.check(t, "Verknüpft, Keycloak aus, nur Zugang zum Admin-Bereich: geht", "1|10|app_code", linked.state(t))

	area.testSetUpFirstAdmin(t)
	area.testAbortedSetUp(t)
}

// firstAdmin ist der erste Administrator in seiner gemeinsamen Sitzung.
func (area *secondFactorArea) firstAdmin(t *testing.T) *codeOwner {
	t.Helper()
	return &codeOwner{area: area, nickname: "Chef", email: "chef@example.org", password: "geheim123", browser: area.adminClient,
		id: area.queryText(t, "SELECT id FROM users WHERE email = 'chef@example.org' AND is_first_admin")}
}

// testSetUpFirstAdmin richtet dem ersten Administrator einen Code ein und entfernt ihn wieder.
func (area *secondFactorArea) testSetUpFirstAdmin(t *testing.T) {
	admin := area.firstAdmin(t)
	form := admin.openSetup(t)
	form.Set("current_password", "falsch1234")
	area.check(t, "Erster Administrator, falsches Passwort", "422|1", codeAndMessage(admin.browser.post(t, secondFactorPath, form), currentPasswordWrongMessage))
	admin.setUp(t)
	area.check(t, "Erster Administrator: eingerichtet und wieder entfernt", "1|10|app_code|303|0|0|nicht belegt",
		admin.state(t)+"|"+admin.browser.post(t, removeSecondFactorPath, admin.changeForm(admin.freshCode(t))).code()+"|"+admin.state(t))
}

// testSetupToken prüft den verschlüsselten Formularwert: Er gilt nur für dieses Konto, für diesen Zweck und eine halbe Stunde.
func (area *secondFactorArea) testSetupToken(t *testing.T) {
	owner, stranger := area.newOwner(t, area.managementRoleID), area.newOwner(t, area.managementRoleID)
	form := owner.openSetup(t)
	valid := form.Get("setup_token")
	box := area.lockSecretBox(t)
	content, err := box.Decrypt(valid)
	if err != nil {
		t.Fatalf("formularwert entschlüsseln: %v", err)
	}
	encrypt := func(text string) string {
		token, err := box.Encrypt(text)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	// changed ist der gültige Wert mit einem anderen Feld, im Umschlag oder in dessen Inhalt
	changed := func(field string, value any) string {
		envelope := map[string]any{}
		if err := json.Unmarshal([]byte(content), &envelope); err != nil {
			t.Fatal(err)
		}
		fields := envelope
		if inner, _ := envelope["content"].(map[string]any); fields[field] == nil {
			fields = inner
		}
		if fields[field] == nil {
			t.Fatalf("formularwert ohne %s", field)
		}
		fields[field] = value
		text, _ := json.Marshal(envelope)
		return encrypt(string(text))
	}
	middle := len(valid) / 2
	for name, token := range map[string]string{
		"von einem anderen Konto":        stranger.openSetup(t).Get("setup_token"),
		"mit der Kennung eines anderen":  changed("user_id", 1),
		"abgelaufen":                     changed("expires_at", time.Now().Add(-time.Second)),
		"mit anderem Zweck":              changed("purpose", "mail-password"),
		"Geheimnis aus den Mail-Angaben": encrypt("smtp-passwort"),
		"verändert":                      valid[:middle] + map[bool]string{true: "B", false: "A"}[valid[middle] == 'A'] + valid[middle+1:],
		"abgeschnitten":                  valid[:middle],
		"leer":                           "",
		"1 MB":                           strings.Repeat("A", 1<<20),
	} {
		// Mit falschem Passwort: Danach geht das richtige noch, keiner dieser Versuche zählt also
		answer := owner.browser.post(t, secondFactorPath, formValues("setup_token", token, "new_code", owner.codeAt(0), "current_password", "falsch1234"))
		area.check(t, "Formularwert "+name+": neuer QR-Code, das Passwort wird nicht geprüft", "422|1|0|true", codeAndMessage(answer, expiredSetup)+"|"+
			has(answer.Body, currentPasswordWrongMessage)+"|"+fmt.Sprint(setupKeyPattern.MatchString(answer.Body) && !strings.Contains(answer.Body, owner.key())))
	}
	area.check(t, "… nichts gespeichert", "0|0|nicht belegt", owner.state(t))
	almostExpired := withValues(form)
	almostExpired.Set("setup_token", changed("expires_at", time.Now().Add(time.Minute)))
	almostExpired.Set("new_code", owner.codeAt(0))
	area.check(t, "Gegenprobe: selbst verschlüsselt und noch gültig geht", "200|1|10|app_code", owner.browser.post(t, secondFactorPath, almostExpired).code()+"|"+owner.state(t))
}

// testAbortedSetUp legt auf, während das Passwort auf seinen Platz zum Prüfen wartet: Nichts wird gespeichert, denn die Ersatzcodes sähe niemand mehr.
func (area *secondFactorArea) testAbortedSetUp(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	form := owner.openSetup(t)
	for range allowedFailures + 1 {
		form.Set("new_code", owner.codeAt(0))
		area.abortWhileChecking(t, owner.browser, secondFactorPath, form)
	}
	area.check(t, "Aufgelegt beim Einrichten: nichts gespeichert", "0|0|nicht belegt", owner.state(t))
	form.Set("new_code", owner.codeAt(0))
	area.check(t, "… es zählt nicht, danach geht es", "200|1|10|app_code", owner.browser.post(t, secondFactorPath, form).code()+"|"+owner.state(t))
}

// abortWhileChecking schickt das Formular wie der Browser mit HTMX und legt auf, sobald die Prüfung des Passworts auf einen Platz wartet.
// Kommt es so weit nicht, sagt der Test das: Er hätte sonst nichts geprüft.
func (s *suite) abortWhileChecking(t *testing.T, sender *client, path string, form url.Values) {
	t.Helper()
	s.abortWhileCheckingFrom(t, sender, nextRegistrationAddress(), path, form)
}

// abortWhileCheckingFrom ist abortWhileChecking von der angegebenen Testadresse.
func (s *suite) abortWhileCheckingFrom(t *testing.T, sender *client, address, path string, form url.Values) {
	t.Helper()
	release := auth.HoldPasswordChecks()
	defer release()
	hasWaited := make(chan bool, 1)
	s.abortRequestFrom(sender, address, path, form, func(abort func()) {
		go func() {
			for deadline := time.Now().Add(lockWaitTimeout); len(auth.WaitingPasswordChecks()) == 0 && time.Now().Before(deadline); {
				time.Sleep(lockPollInterval)
			}
			hasWaited <- len(auth.WaitingPasswordChecks()) > 0
			abort()
		}()
	}, "HX-Request", "true")
	if !<-hasWaited {
		t.Errorf("FAIL [%s] %s: kein passwort hat auf einen platz gewartet, aufgelegt wurde zu spät", s.section, path)
	}
}
