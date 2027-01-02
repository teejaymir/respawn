//go:build e2e

package e2e

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/readablecode"
	"respawn/internal/totp"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: Die Anmeldung verlangt den eigenen Code. Hier ohne Keycloak, verknüpfte Konten stehen in
// second_factor_login_keycloak_test.go, Grenze und Gleichzeitigkeit in second_factor_login_limit_test.go und second_factor_login_races_test.go.

// giveCode richtet dem Konto direkt in der Datenbank einen Code ein, auch wo die Seite es nicht zuließe. Sitzungen bleiben, wie sie sind.
func (owner *codeOwner) giveCode(t *testing.T) {
	t.Helper()
	owner.secret, owner.recoveryCodes = totp.NewSecret(), nil
	ciphertext, err := owner.area.lockSecretBox(t).Encrypt(string(owner.secret))
	if err != nil {
		t.Fatalf("geheimnis verschlüsseln: %v", err)
	}
	var hashes [][]byte
	for range 10 {
		code := readablecode.New()
		hash := sha256.Sum256([]byte(readablecode.Normalize(code)))
		owner.recoveryCodes, hashes = append(owner.recoveryCodes, code), append(hashes, hash[:])
	}
	owner.area.secrets = append(owner.area.secrets, owner.recoveryCodes...)
	owner.area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", owner.id)
	owner.area.exec(t, `WITH factor AS (INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step) VALUES ($1, $2, 0) RETURNING id)
		INSERT INTO user_recovery_codes (factor_id, code_hash) SELECT factor.id, unnest($3::bytea[]) FROM factor`, owner.id, ciphertext, hashes)
}

// keepRecoveryCodes lässt nur die ersten count Ersatzcodes gültig.
func (owner *codeOwner) keepRecoveryCodes(t *testing.T, count int) {
	t.Helper()
	var hashes [][]byte
	for _, code := range owner.recoveryCodes[:count] {
		hash := sha256.Sum256([]byte(readablecode.Normalize(code)))
		hashes = append(hashes, hash[:])
	}
	owner.recoveryCodes = owner.recoveryCodes[:count]
	owner.area.exec(t, `DELETE FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1) AND code_hash <> ALL($2::bytea[])`, owner.id, hashes)
}

// loginNetwork liefert ein Netz, das noch keine Fehlversuche hat.
func (area *secondFactorArea) loginNetwork() string {
	area.networkCount++
	return fmt.Sprintf("198.18.%d.%d", 50+area.networkCount/250, area.networkCount%250+1)
}

// loginForm ist das Formular der Anmeldung.
func (owner *codeOwner) loginForm(password, code string) url.Values {
	return formValues("email", owner.email, "password", password, "code", code)
}

// sendLogin schickt die Anmeldung aus einem frischen Netz ab.
func (owner *codeOwner) sendLogin(t *testing.T, browser *client, password, code string) response {
	t.Helper()
	return browser.postWithHeader(t, "/login", owner.loginForm(password, code), "X-Forwarded-For", owner.area.loginNetwork())
}

// wrongCodeText steht im zweiten Schritt der Anmeldung, wenn der Code nicht stimmt.
const wrongCodeText = "Dieser Code stimmt nicht oder wurde schon benutzt."

// loginPage nennt, was eine Anmeldung zeigt: „Code“ = den zweiten Schritt, „Code falsch“ = ihn mit dieser Meldung, „1“ = die erste Seite mit der
// Meldung, dass Adresse oder Passwort falsch ist, „0“ = etwas anderes.
func loginPage(answer response) string {
	switch {
	case !strings.Contains(answer.Body, `name="login_step"`):
		return has(answer.Body, wrongLoginText)
	case strings.Contains(answer.Body, wrongCodeText):
		return "Code falsch"
	}
	return "Code"
}

// logIn meldet sich mit dem richtigen Passwort in einem neuen Browser an und liefert „Status|loginPage|Hashes|was sich geändert hat“,
// z. B. „303|0|1|Sitzung app_code, Schritt, Anmeldezeit“. Adresse, Passwort und Code gehen in einer Anfrage hinaus; den Weg über beide Seiten
// prüft second_factor_login_step_test.go.
func (owner *codeOwner) logIn(t *testing.T, code string) string {
	t.Helper()
	return owner.logInWith(t, owner.password, code)
}

// Ergebnisse von logIn, wenn ein lokales Passwort geprüft wurde. loginRefused heißt: Auch wenn das Passwort stimmt, steht das nirgends.
const (
	loginRefused         = "401|1|1|nichts"
	codeMissing          = "200|Code|1|nichts"
	codeWrong            = "401|Code falsch|1|nichts"
	loggedInUnproven     = "303|0|1|Sitzung nicht belegt, Anmeldezeit"
	loggedInWithApp      = "303|0|1|Sitzung app_code, Schritt, Anmeldezeit"
	loggedInWithRecovery = "303|0|1|Sitzung recovery_code, Ersatzcodes 10→9, Anmeldezeit"
)

// logInWith ist logIn mit einem beliebigen Passwort.
func (owner *codeOwner) logInWith(t *testing.T, password, code string) string {
	t.Helper()
	before := owner.storedValues(t)
	answer, hashCount := countHashes(t, func() response { return owner.sendLogin(t, owner.area.newClient(t), password, code) })
	return fmt.Sprintf("%s|%s|%d|%s", answer.code(), loginPage(answer), hashCount, owner.changesSince(t, before))
}

// storedValueNames sind die Werte von storedValues in ihrer Reihenfolge.
var storedValueNames = []string{"Sitzung", "Schritt", "Ersatzcodes", "Faktor", "Anmeldezeit", "lokales Passwort", "Verknüpfung", "Adresse"}

// storedValues liest alles, was eine Anmeldung am Konto ändern kann.
func (owner *codeOwner) storedValues(t *testing.T) []string {
	t.Helper()
	return strings.Split(owner.area.queryText(t, `SELECT (SELECT count(*) FROM sessions WHERE user_id = users.id) || '|' || coalesce(factor.last_used_step::text, '-') || '|' ||
		(SELECT count(*) FROM user_recovery_codes WHERE factor_id = factor.id) || '|' || coalesce(factor.id::text, '-') || '|' || coalesce(users.last_login_at::text, '-') || '|' ||
		coalesce(users.password_hash, '-') || '|' || coalesce(users.keycloak_subject, '-') || '|' || users.email
		FROM users LEFT JOIN user_second_factors factor ON factor.user_id = users.id WHERE users.id = $1`, owner.id), "|")
}

// changesSince nennt, was sich seit before geändert hat, bei einer neuen Sitzung mit ihrem Beleg. „nichts“ = gar nichts.
func (owner *codeOwner) changesSince(t *testing.T, before []string) string {
	t.Helper()
	after := owner.storedValues(t)
	var changes []string
	for index, name := range storedValueNames {
		switch {
		case before[index] == after[index]:
		case name == "Sitzung" && mustAtoi(t, after[index]) == mustAtoi(t, before[index])+1:
			changes = append(changes, "Sitzung "+owner.area.queryText(t, "SELECT coalesce(second_factor, 'nicht belegt') FROM sessions WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1", owner.id))
		case name == "Sitzung", name == "Ersatzcodes":
			changes = append(changes, name+" "+before[index]+"→"+after[index])
		default:
			changes = append(changes, name)
		}
	}
	if len(changes) == 0 {
		return "nichts"
	}
	return strings.Join(changes, ", ")
}

// countHashes schickt eine Anfrage ab und zählt, wie oft sie auf einen Platz zum Hashen wartet.
func countHashes(t *testing.T, send func() response) (answer response, hashCount int) {
	t.Helper()
	releases := []func(){auth.HoldPasswordChecks()}
	answered := make(chan response, 1)
	go func() { answered <- send() }()
	for deadline := time.Now().Add(lockWaitTimeout); ; {
		select {
		case answer = <-answered:
			releases[len(releases)-1]()
			return answer, hashCount
		case <-time.After(time.Millisecond):
		}
		if len(auth.WaitingPasswordChecks()) > 0 {
			hashCount++
			releases = append(releases, auth.HoldPasswordChecks()) // hält auf, was danach kommt
			releases[len(releases)-2]()
		}
		if time.Now().After(deadline) {
			t.Fatal("die anfrage endet nicht")
		}
	}
}

// testLogin prüft jede Zeile der Anmelderegel für Konten, deren Passwort Respawn prüft.
func (area *secondFactorArea) testLogin(t *testing.T) {
	linked := area.newOwner(t, area.managementRoleID)
	area.exec(t, "UPDATE users SET keycloak_subject = 'zweitcode-anmelden' WHERE id = $1", linked.id)
	kinds := map[string]*codeOwner{"erster Administrator": area.firstAdmin(t), "Teilnehmer": area.newOwner(t, ""), "Team": area.newOwner(t, area.managementRoleID),
		"verknüpft, Keycloak aus": linked}
	for name, owner := range kinds {
		area.check(t, name+", kein Code eingerichtet: hinein, nicht belegt", loggedInUnproven+" "+loggedInUnproven, owner.logIn(t, "")+" "+owner.logIn(t, "123456"))
		owner.giveCode(t)
		area.check(t, name+", falsches Passwort mit richtigem Code", loginRefused, owner.logInWith(t, "falsch1234", owner.codeAt(0)))
		area.check(t, name+", falsches Passwort ohne Code: kein zweiter Schritt", loginRefused, owner.logInWith(t, "falsch1234", ""))
		for _, wrong := range []struct{ name, code, want string }{{"kein Code", "", codeMissing}, {"nur Leerzeichen", "  ", codeMissing}, {"falscher Code", owner.wrongCode(), codeWrong},
			{"Unsinn", "abcdef", codeWrong}} {
			area.check(t, name+", "+wrong.name+": der zweite Schritt, nichts geändert", wrong.want, owner.logIn(t, wrong.code))
		}
		code := owner.codeAt(0)
		area.check(t, name+", richtiger Code: hinein, belegt", loggedInWithApp, owner.logIn(t, " "+code[:3]+" "+code[3:]))
		area.check(t, name+", derselbe Code noch einmal", codeWrong, owner.logIn(t, code))
		area.check(t, name+", der nächste: hinein", loggedInWithApp, owner.logIn(t, owner.codeAt(1)))
		area.check(t, name+", danach der jetzige nicht mehr", codeWrong, owner.logIn(t, owner.codeAt(0)))
		area.check(t, name+", Ersatzcode, klein und ohne Striche: hinein, der Schritt der App bleibt", loggedInWithRecovery, owner.logIn(t, strings.ToLower(strings.ReplaceAll(owner.recoveryCodes[4], "-", " "))))
		area.check(t, name+", derselbe Ersatzcode noch einmal", codeWrong, owner.logIn(t, owner.recoveryCodes[4]))
	}
	admin := area.firstAdmin(t)
	area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", admin.id)
	area.exec(t, "UPDATE sessions SET second_factor = NULL WHERE user_id = $1", admin.id)

	area.testUsedStep(t)
	area.testRefusedAccounts(t)
	area.testLoginSteps(t)
	area.testRecoveryCodeMessage(t)
	area.testResetKeepsCode(t)
	area.testImpersonatedOwner(t)
}

// testUsedStep prüft, dass sich Respawn genau den Schritt des benutzten Codes merkt, auch wenn die Uhr der App etwas vorgeht.
func (area *secondFactorArea) testUsedStep(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	for _, distance := range []int64{-1, 0, 1} {
		area.waitForFreshStep()
		step := totp.StepAt(time.Now()) + distance
		area.check(t, fmt.Sprintf("Code von %d Schritten daneben: gemerkt wird sein Schritt", distance), loggedInWithApp+"|"+fmt.Sprint(step),
			owner.logIn(t, owner.codeAt(distance))+"|"+area.queryText(t, "SELECT last_used_step FROM user_second_factors WHERE user_id = $1", owner.id))
	}
	owner.giveCode(t)
	area.waitForFreshStep()
	area.check(t, "Zwei Schritte daneben: abgelehnt", codeWrong+" "+codeWrong, owner.logIn(t, owner.codeAt(-2))+" "+owner.logIn(t, owner.codeAt(2)))
}

// waitForFreshStep wartet nur dann, wenn der jetzige Schritt in den nächsten Sekunden endet: Sonst wechselte er zwischen Rechnen und Anmelden.
func (area *secondFactorArea) waitForFreshStep() {
	const enough = 4 * time.Second
	if remaining := 30*time.Second - time.Duration(time.Now().UnixNano()%int64(30*time.Second)); remaining < enough {
		time.Sleep(remaining)
	}
}

// testRefusedAccounts prüft Konten, die auch mit Passwort nicht hineinkommen: Ihren Zustand nennt die Anmeldung erst nach dem Code.
func (area *secondFactorArea) testRefusedAccounts(t *testing.T) {
	for _, testCase := range []struct{ name, change, status, text string }{
		{"gesperrt", "is_active = false", "401", "Dieses Konto ist gesperrt."},
		{"nicht bestätigt", "requires_email_confirmation = true, email_confirmed_at = NULL", "403", "Bitte bestätige zuerst deine E-Mail-Adresse"},
	} {
		owner := area.newOwner(t, area.managementRoleID)
		owner.giveCode(t)
		area.exec(t, "UPDATE users SET "+testCase.change+" WHERE id = $1", owner.id)
		before := owner.storedValues(t)
		for _, refused := range []struct{ name, code, want string }{{"kein Code", "", "200|Code|0"}, {"falscher Code", owner.wrongCode(), "401|Code falsch|0"}} {
			answer := owner.sendLogin(t, area.newClient(t), owner.password, refused.code)
			area.check(t, "Konto "+testCase.name+", "+refused.name+": nur der zweite Schritt", refused.want, answer.code()+"|"+loginPage(answer)+"|"+has(answer.Body, testCase.text))
		}
		for name, code := range map[string]string{"Code der App": owner.codeAt(0), "Ersatzcode": owner.recoveryCodes[0]} {
			answer := owner.sendLogin(t, area.newClient(t), owner.password, code)
			area.check(t, "Konto "+testCase.name+", "+name+": der eigene Text", testCase.status+"|1|0", codeAndMessage(answer, testCase.text)+"|"+has(answer.Body, wrongLoginText))
		}
		area.check(t, "… nichts geändert, der Code ist nicht verbraucht", "nichts", owner.changesSince(t, before))
	}
}

// testRecoveryCodeMessage prüft die Meldung nach einer Anmeldung mit Ersatzcode und spielt ihren Rat durch.
func (area *secondFactorArea) testRecoveryCodeMessage(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID)
	// messageAfter meldet sich mit code an und liefert den Text der nächsten Seite ab „Du hast dich“
	messageAfter := func(code string) string {
		owner.browser = area.newClient(t)
		answer := owner.sendLogin(t, owner.browser, owner.password, code)
		_, message, _ := strings.Cut(owner.browser.get(t, "/account").Body, "Du hast dich mit einem Ersatzcode angemeldet.")
		message, _, _ = strings.Cut(message, "<")
		return answer.code() + "|" + strings.TrimSpace(message)
	}
	owner.giveCode(t)
	area.check(t, "Mit dem Code der App: keine Meldung", "303|", messageAfter(owner.freshCode(t)))
	const advice = " Hol dir jetzt neue unter „Mein Konto“."
	area.check(t, "Ersatzcode, neun übrig: nur die Zahl", "303|Du hast noch 9.", messageAfter(owner.recoveryCodes[9]))
	owner.keepRecoveryCodes(t, 4)
	area.check(t, "… drei übrig: nur die Zahl", "303|Du hast noch 3.", messageAfter(owner.recoveryCodes[3]))
	area.check(t, "… zwei übrig: mit Rat", "303|Du hast noch 2."+advice, messageAfter(owner.recoveryCodes[2]))
	area.check(t, "… einer übrig: mit Rat", "303|Du hast noch einen."+advice, messageAfter(owner.recoveryCodes[1]))
	area.check(t, "… der Rat geht auch mit dem letzten Ersatzcode", replaced, owner.replace(t, owner.password, owner.recoveryCodes[0]))
	owner.keepRecoveryCodes(t, 1)
	area.check(t, "Keiner übrig: nur noch die App", "303|Das war dein letzter. Das nächste Mal kommst du nur noch mit der App hinein."+advice+
		" Hast du die App nicht mehr, kann die Orga den Code entfernen.", messageAfter(owner.recoveryCodes[0]))
	area.check(t, "… der Rat geht mit der App", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
	area.check(t, "… die Meldung steht nur einmal da", "0", has(owner.browser.get(t, "/account").Body, "Du hast dich mit einem Ersatzcode angemeldet."))
}

// testResetKeepsCode prüft „Passwort vergessen?“: Das Passwort ist neu, der Code bleibt und wird weiter verlangt.
func (area *secondFactorArea) testResetKeepsCode(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	before := owner.storedValues(t)
	area.check(t, "Passwort vergessen: neues Passwort, Code und Ersatzcodes bleiben", "200|Sitzung 1→0, lokales Passwort", area.redeemLink(t, area.openResetLink(t, owner.id, "", owner.email), "neuespw123")+"|"+
		owner.changesSince(t, before))
	area.check(t, "… altes Passwort mit Code", loginRefused, owner.logIn(t, owner.freshCode(t)))
	owner.password = "neuespw123"
	area.check(t, "… neues Passwort ohne Code, dann mit", codeMissing+" "+loggedInWithApp, owner.logIn(t, "")+" "+owner.logIn(t, owner.freshCode(t)))
}

// testImpersonatedOwner prüft, dass eine Übernahme den Code des übernommenen Kontos nicht braucht und nichts davon verbraucht.
func (area *secondFactorArea) testImpersonatedOwner(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	before := owner.storedValues(t)
	impersonator := area.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	started := impersonator.postHTMX(t, "/admin/users/"+owner.id+"/impersonate", nil)
	area.check(t, "Übernahme eines Kontos mit Code: ohne ihn, nichts verbraucht", "200|1|nichts", started.code()+"|"+has(impersonator.get(t, "/account").Body, owner.email)+"|"+owner.changesSince(t, before))
	area.check(t, "… und wieder zurück", "303", impersonator.post(t, "/impersonation/end", nil).code())
}
