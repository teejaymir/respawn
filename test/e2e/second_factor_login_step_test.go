//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/readablecode"
	"respawn/internal/secrets"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: der Weg über beide Seiten, so wie ihn der Browser geht. Die zweite trägt Adresse und Passwort
// verschlüsselt im Feld login_step und schickt sie mit dem Code noch einmal ab.

// firstStepForm ist das Formular der ersten Seite: Nach einem Code fragt sie nicht.
func (owner *codeOwner) firstStepForm(password string) url.Values {
	return formValues("email", owner.email, "password", password, "return_to", "/account")
}

// readStep liest das Formular des zweiten Schritts aus der Seite; „code“ fehlt darin. Im Log darf es später nirgends stehen.
func (area *secondFactorArea) readStep(t *testing.T, page string) url.Values {
	t.Helper()
	form := hiddenFieldsIn(t, page, "/login")
	if form.Get("login_step") == "" {
		t.Fatalf("FAIL [%s] die seite ist nicht der zweite schritt", area.section)
	}
	area.secrets = append(area.secrets, form.Get("login_step"))
	return form
}

// openStep geht den ersten Schritt mit dem richtigen Passwort und liefert das Formular des zweiten.
func (owner *codeOwner) openStep(t *testing.T) url.Values {
	t.Helper()
	answer := owner.area.newClient(t).postWithHeader(t, "/login", owner.firstStepForm(owner.password), "X-Forwarded-For", owner.area.loginNetwork())
	return owner.area.readStep(t, answer.Body)
}

// sendStep schickt den zweiten Schritt ab.
func (area *secondFactorArea) sendStep(t *testing.T, browser *client, address string, form url.Values, code string) response {
	t.Helper()
	return browser.postWithHeader(t, "/login", withValues(form, "code", code), "X-Forwarded-For", address)
}

// logInBySteps geht beide Schritte mit dem richtigen Passwort in einem neuen Browser und liefert „Ergebnis des ersten → Ergebnis des zweiten“, beide
// wie logIn.
func (owner *codeOwner) logInBySteps(t *testing.T, code string) string {
	t.Helper()
	area, browser, address := owner.area, owner.area.newClient(t), owner.area.loginNetwork()
	before := owner.storedValues(t)
	first, firstHashes := countHashes(t, func() response {
		return browser.postWithHeader(t, "/login", owner.firstStepForm(owner.password), "X-Forwarded-For", address)
	})
	result := fmt.Sprintf("%s|%s|%d|%s", first.code(), loginPage(first), firstHashes, owner.changesSince(t, before))
	if loginPage(first) != "Code" {
		return result
	}
	form := area.readStep(t, first.Body)
	before = owner.storedValues(t)
	second, secondHashes := countHashes(t, func() response { return area.sendStep(t, browser, address, form, code) })
	return fmt.Sprintf("%s → %s|%s|%d|%s", result, second.code(), loginPage(second), secondHashes, owner.changesSince(t, before))
}

// testLoginSteps prüft beide Seiten und das Feld dazwischen.
func (area *secondFactorArea) testLoginSteps(t *testing.T) {
	linked := area.newOwner(t, area.managementRoleID)
	area.exec(t, "UPDATE users SET keycloak_subject = 'zweitcode-schritte' WHERE id = $1", linked.id)
	for name, owner := range map[string]*codeOwner{"erster Administrator": area.firstAdmin(t), "Teilnehmer": area.newOwner(t, ""), "Team": area.newOwner(t, area.managementRoleID),
		"verknüpft, Keycloak aus": linked} {
		area.check(t, name+" ohne eigenen Code: der erste Schritt genügt", loggedInUnproven, owner.logInBySteps(t, ""))
		owner.giveCode(t)
		for _, testCase := range []struct{ name, code, want string }{{"falscher Code", owner.wrongCode(), codeWrong}, {"Unsinn", "abcdef", codeWrong},
			{"Code der App", owner.codeAt(0), loggedInWithApp}, {"derselbe noch einmal", owner.codeAt(0), codeWrong}, {"Ersatzcode", owner.recoveryCodes[4], loggedInWithRecovery}} {
			area.check(t, name+", beide Schritte, "+testCase.name, codeMissing+" → "+testCase.want, owner.logInBySteps(t, testCase.code))
		}
	}
	admin := area.firstAdmin(t)
	area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", admin.id)
	area.exec(t, "UPDATE sessions SET second_factor = NULL WHERE user_id = $1", admin.id)

	area.testStepPages(t)
	area.testStepStays(t)
	area.testStepMeanwhile(t)
	area.testForgedStep(t)
	area.testStepReturnPath(t)
}

// testStepPages prüft, was auf den beiden Seiten steht und was nicht.
func (area *secondFactorArea) testStepPages(t *testing.T) {
	owner, without := area.newOwner(t, area.managementRoleID), area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	area.check(t, "Anmeldeseite: kein Feld für einen Code", "0|0", has(area.anonymous.get(t, "/login").Body, `name="code"`)+"|"+has(area.anonymous.get(t, "/login").Body, "Code"))

	// Mit falschem Passwort sieht die Seite gleich aus, ob das Konto einen Code hat, keinen hat oder fehlt
	pageFor := func(email, code string) string {
		answer := area.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", "falsch1234", "code", code), "X-Forwarded-For", area.loginNetwork())
		return answer.code() + strings.ReplaceAll(answer.Body, email, "ADRESSE")
	}
	wrongPassword := pageFor(owner.email, "")
	area.check(t, "Falsches Passwort: erste Seite ohne Code-Feld, die Meldung nennt keinen Code", "1|0", has(wrongPassword, wrongLoginText+".</p>")+"|"+has(wrongPassword, `name="code"`))
	area.check(t, "… dieselbe Seite mit richtigem Code, ohne eingerichteten Code und ohne Konto", "true|true|true", fmt.Sprintf("%t|%t|%t", wrongPassword == pageFor(owner.email, owner.codeAt(0)),
		wrongPassword == pageFor(without.email, ""), wrongPassword == pageFor("zweitcode-niemand@example.org", "")))

	const field = `<input id="one-time-code" name="code" type="text" autocomplete="one-time-code" autocapitalize="none" spellcheck="false" maxlength="64" aria-describedby="one-time-code-hint" required autofocus>`
	step := area.newClient(t).postWithHeader(t, "/login", owner.firstStepForm(owner.password), "X-Forwarded-For", area.loginNetwork())
	area.check(t, "Zweiter Schritt: Feld ohne Zifferntastatur, Beschriftung, Adresse, Rückweg", "1|1|1|1", has(step.Body, field)+"|"+has(step.Body, "Code aus der App oder ein Ersatzcode")+"|"+
		has(step.Body, "<strong>"+owner.email+"</strong>")+"|"+has(step.Body, `<a href="/login?return_to=%2faccount">Zurück zur Anmeldung</a>`))
	area.check(t, "… das Passwort steht nirgends, der Browser hebt nichts auf", "0|no-store", has(step.Body, owner.password)+"|"+step.header("Cache-Control"))
	form := area.readStep(t, step.Body)
	typed := readablecode.New()
	wrong := area.sendStep(t, area.newClient(t), area.loginNetwork(), form, typed)
	area.check(t, "… nach einem falschen Code: dasselbe Feld, damit verlängert er die Zeit nicht; der Code kommt nicht zurück", "401|Code falsch|true|0|no-store", wrong.code()+"|"+loginPage(wrong)+"|"+
		fmt.Sprint(area.readStep(t, wrong.Body).Get("login_step") == form.Get("login_step"))+"|"+has(wrong.Body, typed)+"|"+wrong.header("Cache-Control"))

	// Eine Adresse, die aussieht wie HTML
	area.exec(t, "UPDATE users SET email = 'zweitcode-<script>alert(1)</script>@example.org' WHERE id = $1", owner.id)
	owner.email = "zweitcode-<script>alert(1)</script>@example.org"
	for name, password := range map[string]string{"erster Schritt": "falsch1234", "zweiter Schritt": owner.password} {
		answer := area.newClient(t).postWithHeader(t, "/login", owner.firstStepForm(password), "X-Forwarded-For", area.loginNetwork())
		area.check(t, "Adresse mit Skript, "+name+": nur als Text", "0|1", has(answer.Body, "<script>alert(1)")+"|"+has(answer.Body, "zweitcode-&lt;script&gt;alert(1)&lt;/script&gt;@example.org"))
	}
}

// testStepStays prüft, wann jemand im zweiten Schritt bleibt: immer, wenn nichts gegen das Passwort spricht. Danach geht es mit demselben Formular weiter.
func (area *secondFactorArea) testStepStays(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	form, browser, address := owner.openStep(t), area.newClient(t), area.loginNetwork()
	for _, empty := range []string{"", "   "} {
		answer, hashCount := countHashes(t, func() response { return area.sendStep(t, browser, address, form, empty) })
		area.check(t, fmt.Sprintf("Leerer Code %q: bleibt, nichts wird geprüft", empty), "422|Code|1|0", answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, "Bitte gib den Code ein.")+"|"+fmt.Sprint(hashCount))
	}
	var busy response
	area.check(t, "Kein Platz fürs Hashen: bleibt", "503|1|Code", whileBusy(func() response {
		busy = area.sendStep(t, browser, address, form, owner.codeAt(0))
		return busy
	})+"|"+loginPage(busy))
	for range allowedFailures {
		area.sendStep(t, browser, address, form, owner.wrongCode())
	}
	blocked := area.sendStep(t, browser, address, form, owner.codeAt(0))
	area.check(t, "Zu viele Fehlversuche: bleibt, auch mit dem richtigen Code", "429|Code|1", blocked.code()+"|"+loginPage(blocked)+"|"+has(blocked.Body, tooManyAttempts))
	again := browser.postWithHeader(t, "/login", owner.firstStepForm(owner.password), "X-Forwarded-For", address)
	area.check(t, "… der erste Schritt ist damit auch gesperrt: erste Seite", "429|0|1", again.code()+"|"+loginPage(again)+"|"+has(again.Body, tooManyAttempts))
	entered := area.sendStep(t, browser, area.loginNetwork(), form, owner.codeAt(0))
	area.check(t, "Aus einem anderen Netz mit demselben Formular: hinein, weiter zum Ziel", "303|/account", entered.code()+"|"+entered.header("Location"))
	area.check(t, "… der Browser ist jetzt ein bekanntes Gerät", "true", fmt.Sprint(knownDevicesCookiePattern.MatchString(setCookieOf(entered, knownDevicesCookieName))))
	area.check(t, "Dasselbe Formular und derselbe Code noch einmal: nicht hinein", "401|Code falsch", func() string {
		answer := area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0))
		return answer.code() + "|" + loginPage(answer)
	}())
}

// testStepMeanwhile ändert das Konto zwischen den Schritten: Der zweite prüft alles noch einmal.
func (area *secondFactorArea) testStepMeanwhile(t *testing.T) {
	for _, testCase := range []struct {
		name, change, want, text string
	}{
		{"neues Passwort", "UPDATE users SET password_hash = (SELECT password_hash FROM users WHERE is_first_admin) WHERE id = $1", "401|1|1", ""},
		{"gesperrt", "UPDATE users SET is_active = false WHERE id = $1", "401|0|1", "Dieses Konto ist gesperrt."},
		{"nicht mehr bestätigt", "UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL WHERE id = $1", "403|0|1", "Bitte bestätige zuerst deine E-Mail-Adresse"},
		{"gelöscht", "DELETE FROM users WHERE id = $1", "401|1|1", ""},
		{"Code entfernt: hinein, der getippte zählt nicht", "DELETE FROM user_second_factors WHERE user_id = $1", "303|0|1", ""},
	} {
		owner := area.newOwner(t, area.managementRoleID)
		owner.giveCode(t)
		form := owner.openStep(t)
		area.exec(t, testCase.change, owner.id)
		answer := area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0))
		area.check(t, "Zwischen den Schritten "+testCase.name, testCase.want, answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, testCase.text))
		if answer.Status != 303 {
			area.check(t, "… erste Seite mit der Adresse", "1", has(answer.Body, `type="email" value="`+owner.email+`"`))
		}
	}
	owner := area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	form := owner.openStep(t)
	owner.giveCode(t)
	area.check(t, "Zwischen den Schritten durch eine neue App ersetzt: ihr Code gilt", "303", area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0)).code())

	owner = area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	form = owner.openStep(t)
	before := owner.storedValues(t)
	first, second := area.crossLocks(t, heldRow{"SELECT 1 FROM user_second_factors WHERE user_id = $1 FOR UPDATE", []any{owner.id}}, owner.sendingStep(t, "Abschicken", form), owner.sendingStep(t, "Abschicken im anderen Tab", form))
	if first != "303|0" {
		first, second = second, first
	}
	area.check(t, "Zwei Tabs schicken denselben Schritt ab: eine Sitzung", "303|0 401|Code falsch|Sitzung app_code, Schritt, Anmeldezeit", first+" "+second+"|"+owner.changesSince(t, before))
}

// sendingStep ist der zweite Schritt als eine Seite, mit dem Code von jetzt.
func (owner *codeOwner) sendingStep(t *testing.T, name string, form url.Values) lockSide {
	code := owner.codeAt(0)
	return lockSide{name, func(context.Context) string {
		answer := owner.area.sendStep(t, owner.area.newClient(t), owner.area.loginNetwork(), form, code)
		return answer.code() + "|" + loginPage(answer)
	}}
}

// testForgedStep prüft Werte, die nicht aus dem ersten Schritt stammen oder zu alt sind. Was daneben im Formular steht, zählt dann nicht.
func (area *secondFactorArea) testForgedStep(t *testing.T) {
	const expired = "Das hat zu lange gedauert. Bitte melde dich noch einmal an."
	owner := area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	valid := owner.openStep(t).Get("login_step")
	box, err := secrets.New(secrets.DeriveKey(testSecretKey, "login code step"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := box.Decrypt(valid)
	if err != nil {
		t.Fatalf("login_step entschlüsseln: %v", err)
	}
	// changed ist der gültige Wert mit einem anderen Feld im Umschlag
	changed := func(field string, value any) string {
		envelope := map[string]any{}
		if err := json.Unmarshal([]byte(content), &envelope); err != nil || envelope[field] == nil {
			t.Fatalf("login_step ohne %s: %v", field, err)
		}
		envelope[field] = value
		text, _ := json.Marshal(envelope)
		token, err := box.Encrypt(string(text))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	without := area.newOwner(t, area.managementRoleID)
	setupToken := without.openSetup(t).Get("setup_token")
	sessionsBefore, middle, address := owner.storedValues(t), len(valid)/2, area.loginNetwork()
	for name, step := range map[string]string{
		"abgelaufen":                    changed("expires_at", time.Now().Add(-time.Second)),
		"mit anderem Zweck":             changed("purpose", "second-factor-setup"),
		"das Feld vom Einrichten":       setupToken,
		"verändert":                     valid[:middle] + map[bool]string{true: "B", false: "A"}[valid[middle] == 'A'] + valid[middle+1:],
		"abgeschnitten":                 valid[:middle],
		"leer, sonst alles richtig":     "",
		"1 MB":                          strings.Repeat("A", 1<<20),
		"Klartext, sonst alles richtig": owner.email,
	} {
		answer, hashCount := countHashes(t, func() response {
			return area.newClient(t).postWithHeader(t, "/login", withValues(owner.loginForm(owner.password, owner.codeAt(0)), "login_step", step, "return_to", "/account"), "X-Forwarded-For", address)
		})
		area.check(t, "Feld "+name+": erste Seite, nichts wird geprüft", "422|0|1|0|1", answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, expired)+"|"+fmt.Sprint(hashCount)+"|"+
			has(answer.Body, `name="return_to" value="/account"`))
	}
	area.check(t, "… keine Sitzung, kein Fehlversuch", "nichts|0", owner.changesSince(t, sessionsBefore)+"|"+fmt.Sprint(owner.countedFailures(t, address)))

	almostExpired := formValues("login_step", changed("expires_at", time.Now().Add(time.Minute)), "email", without.email, "password", "falsch1234")
	area.check(t, "Gegenprobe: selbst verschlüsselt und noch gültig geht, Adresse und Passwort daneben zählen nicht", "303|"+owner.id, func() string {
		answer := area.sendStep(t, area.newClient(t), area.loginNetwork(), almostExpired, owner.codeAt(0))
		return answer.code() + "|" + area.queryText(t, "SELECT user_id FROM sessions ORDER BY created_at DESC LIMIT 1")
	}())

	// Umgekehrt ist der Login-Schritt kein Wert für das Einrichten
	setup := without.openSetup(t)
	setup.Set("setup_token", valid)
	area.check(t, "Der Login-Schritt beim Einrichten: neuer QR-Code, nichts eingerichtet", "422|1|0", codeAndMessage(without.browser.post(t, secondFactorPath, setup), expiredSetup)+"|"+
		area.queryText(t, "SELECT count(*) FROM user_second_factors WHERE user_id = $1", without.id))
}

// testStepReturnPath prüft, dass das Ziel in beiden Schritten nur eine eigene Seite sein kann.
func (area *secondFactorArea) testStepReturnPath(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	foreign := withValues(owner.loginForm(owner.password, ""), "return_to", "//evil.example/")
	first := area.newClient(t).postWithHeader(t, "/login", foreign, "X-Forwarded-For", area.loginNetwork())
	form := area.readStep(t, first.Body)
	area.check(t, "Fremdes Ziel im ersten Schritt: die Startseite", "/|0", form.Get("return_to")+"|"+has(first.Body, "evil.example"))
	form.Set("return_to", "https://evil.example/")
	second := area.sendStep(t, area.newClient(t), area.loginNetwork(), form, owner.codeAt(0))
	area.check(t, "… im zweiten: ebenso", "303|/", second.code()+"|"+second.header("Location"))
}
