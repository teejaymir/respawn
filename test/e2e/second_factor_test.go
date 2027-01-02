//go:build e2e

package e2e

import (
	"encoding/base32"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"respawn/internal/mail/mailtest"
	"respawn/internal/totp"
)

// Bereich „Zwei-Faktor-Anmeldung“: Codes, die Respawn selbst prüft (#283). Codes aus Keycloak stehen in keycloak_code_test.go, eigene Codes
// verknüpfter Konten in second_factor_keycloak_test.go.
//
// Kein Test wartet auf den nächsten Code: Codes rechnet er selbst, und freshCode erlaubt vorher den jetzigen wieder.

const (
	secondFactorPath        = "/account/second-factor"
	newRecoveryCodesPath    = secondFactorPath + "/recovery-codes"
	removeSecondFactorPath  = secondFactorPath + "/remove"
	wrongPasswordOrFactor   = "Das Passwort oder der Code ist falsch."
	secondFactorMissing     = "Für dein Konto ist kein Code eingerichtet."
	secondFactorExists      = "Für dein Konto ist schon ein Code eingerichtet."
	secondFactorChanged     = "Dein Code hat sich gerade geändert"
	secondFactorNotOffered  = "nur für Konten mit Zugang zu Admin oder Verwaltung"
	expiredSetup            = "Dieser QR-Code gilt nicht mehr."
	wrongNewCode            = "Dieser Code stimmt nicht."
	tooManyAttempts         = "Zu viele Fehlversuche"
	lockedWhileImpersonated = "Während einer Übernahme nicht möglich."
	accountIsGone           = "Dieses Konto gibt es nicht (mehr)."
)

// secondFactorArea hält, was alle Prüfungen des Bereichs brauchen.
type secondFactorArea struct {
	*suite
	mails *emailChangeArea
	// Rollen, die je nur einen der beiden Bereiche öffnen; mit adminRoleID auch Nutzer verwalten
	managementRoleID, adminRoleID string
	accountCount, networkCount    int
	// secrets sind alle Schlüssel und Ersatzcodes, codes alle Codes der App, die der Bereich gesehen hat. Keiner darf im Log stehen
	secrets, codes []string
}

// codeOwner ist ein Konto mit dem Passwort passwort123, angemeldet in browser. secret und recoveryCodes gehören zur App, die es zuletzt eingerichtet hat.
type codeOwner struct {
	area                          *secondFactorArea
	id, nickname, email, password string
	browser                       *client
	secret                        []byte
	recoveryCodes                 []string
}

// testSecondFactor prüft den eigenen Code eines Kontos von der Einrichtung bis zum Entfernen.
func (s *suite) testSecondFactor(t *testing.T) {
	s.check(t, "Ausgangslage: niemand hat einen eigenen Code", "0", s.queryText(t, "SELECT count(*) FROM user_second_factors"))
	fake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer fake.Close()
	area := s.newSecondFactorArea(t)
	area.mails = &emailChangeArea{suite: s, mails: fake}

	t.Run("Einrichten", area.testSetUp)
	t.Run("Passwort beim Einrichten", area.testSetUpPassword)
	t.Run("Formularwert", area.testSetupToken)
	t.Run("Neue Ersatzcodes und Entfernen", area.testChanges)
	t.Run("Falsche Codes", area.testWrongCodes)
	t.Run("Grenze", area.testCodeLimit)
	t.Run("Anmelden", area.testLogin)
	t.Run("Anmelden, Grenze", area.testLoginLimit)
	t.Run("Anmelden, zugleich", area.testLoginRaces)
	t.Run("Anderer Schlüssel", area.testOtherSecretKey)
	t.Run("Zugriff", area.testAccess)
	t.Run("Für andere entfernen", area.testRemovedByOrga)
	t.Run("Mails", area.testMails)
	t.Run("Zugleich", area.testRaces)
	t.Run("Währenddessen gelöscht", area.testDeletedMeanwhile)
	area.checkNothingLogged(t)
	area.remove(t)
}

// newSecondFactorArea legt die beiden Rollen an.
func (s *suite) newSecondFactorArea(t *testing.T) *secondFactorArea {
	t.Helper()
	newRole := func(name string, permissions ...string) string {
		roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", name)
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest($2::text[])", roleID, permissions)
		return roleID
	}
	return &secondFactorArea{suite: s, managementRoleID: newRole("Zweitcode Verwaltung", "management.access"),
		adminRoleID: newRole("Zweitcode Admin", "admin.access", "users.view", "users.manage")}
}

// remove löscht Konten und Rollen des Bereichs.
func (area *secondFactorArea) remove(t *testing.T) {
	t.Helper()
	area.exec(t, "DELETE FROM users WHERE email LIKE 'zweitcode-%@example.org'")
	area.exec(t, "DELETE FROM roles WHERE id = ANY(ARRAY[$1, $2]::bigint[])", area.managementRoleID, area.adminRoleID)
}

// newOwner legt ein Konto mit der Rolle an und meldet es an; roleID leer = Teilnehmer.
func (area *secondFactorArea) newOwner(t *testing.T, roleID string) *codeOwner {
	t.Helper()
	area.accountCount++
	owner := &codeOwner{area: area, nickname: fmt.Sprintf("Zweitcode%d", area.accountCount), email: fmt.Sprintf("zweitcode-%d@example.org", area.accountCount), password: codePassword}
	area.registerPlayer(t, owner.nickname, owner.email)
	if roleID != "" {
		area.giveRole(t, owner.email, roleID)
	}
	owner.id = area.queryText(t, "SELECT id FROM users WHERE email = $1", owner.email)
	requireID(t, "Konto "+owner.nickname, owner.id)
	area.exec(t, "DELETE FROM sessions WHERE user_id = $1", owner.id) // die von der Registrierung
	owner.browser = area.loginPlayer(t, owner.email)
	return owner
}

// newOwnerWithCode ist newOwner mit einem eingerichteten Code. Ein Teilnehmer hatte dafür kurz Zugang zur Verwaltung, wie jemand, der das Team verlassen hat.
func (area *secondFactorArea) newOwnerWithCode(t *testing.T, roleID string) *codeOwner {
	t.Helper()
	owner := area.newOwner(t, roleID)
	if roleID == "" {
		area.giveRole(t, owner.email, area.managementRoleID)
	}
	owner.setUp(t)
	if roleID == "" {
		area.exec(t, "DELETE FROM user_roles WHERE user_id = $1", owner.id)
	}
	return owner
}

// ---------- Einrichten ----------

var (
	setupKeyPattern     = regexp.MustCompile(`id="second-factor-key" type="text" value="([A-Z2-7-]+)"`)
	recoveryCodePattern = regexp.MustCompile(`<li><code>([0-9A-Z]{4}(?:-[0-9A-Z]{4}){3})</code></li>`)
)

// readKey merkt sich das Geheimnis des Schlüssels, den die Seite zum Abtippen zeigt. "" = keiner.
func (owner *codeOwner) readKey(t *testing.T, page string) string {
	t.Helper()
	match := setupKeyPattern.FindStringSubmatch(page)
	if match == nil {
		return ""
	}
	key := strings.ReplaceAll(match[1], "-", "")
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(key)
	if err != nil {
		t.Fatalf("schlüssel %d zeichen: %v", len(key), err)
	}
	owner.secret = secret
	owner.area.secrets = append(owner.area.secrets, match[1], key)
	return match[1]
}

// openSetup öffnet die Seite und liefert ihr Formular, ausgefüllt mit Code und Passwort.
func (owner *codeOwner) openSetup(t *testing.T) url.Values {
	t.Helper()
	page := owner.browser.get(t, secondFactorPath)
	if owner.readKey(t, page.Body) == "" {
		t.Fatalf("FAIL [%s] kein schlüssel auf der seite, status %d", owner.area.section, page.Status)
	}
	form := hiddenFieldsIn(t, page.Body, secondFactorPath)
	owner.area.secrets = append(owner.area.secrets, form.Get("setup_token"))
	return withValues(form, "new_code", owner.codeAt(0), "current_password", owner.password)
}

// readRecoveryCodes merkt sich die Ersatzcodes der Antwort und liefert ihre Zahl.
func (owner *codeOwner) readRecoveryCodes(page string) int {
	owner.recoveryCodes = nil
	for _, match := range recoveryCodePattern.FindAllStringSubmatch(page, -1) {
		owner.recoveryCodes = append(owner.recoveryCodes, match[1])
	}
	owner.area.secrets = append(owner.area.secrets, owner.recoveryCodes...)
	return len(owner.recoveryCodes)
}

// setUp richtet einen Code ein.
func (owner *codeOwner) setUp(t *testing.T) {
	t.Helper()
	answer := owner.browser.post(t, secondFactorPath, owner.openSetup(t))
	owner.area.check(t, "Vorbereitung: Code eingerichtet für "+owner.nickname, "200|10", fmt.Sprintf("%s|%d", answer.code(), owner.readRecoveryCodes(answer.Body)))
}

// ---------- Codes ----------

// codeAt liefert den Code der App, distance Schritte nach dem jetzigen.
func (owner *codeOwner) codeAt(distance int64) string {
	code := totp.CodeAt(owner.secret, totp.StepAt(time.Now())+distance)
	owner.area.codes = append(owner.area.codes, code)
	return code
}

// freshCode liefert den jetzigen Code und vergisst vorher, welcher zuletzt benutzt wurde.
func (owner *codeOwner) freshCode(t *testing.T) string {
	t.Helper()
	owner.area.exec(t, "UPDATE user_second_factors SET last_used_step = 0 WHERE user_id = $1", owner.id)
	return owner.codeAt(0)
}

// wrongCode liefert sechs Ziffern, die auch in den nächsten Minuten kein Code der App sind.
func (owner *codeOwner) wrongCode() string {
	step := totp.StepAt(time.Now())
	for candidate := 111111; ; candidate++ {
		isValid := false
		for distance := int64(-2); distance <= 10; distance++ {
			isValid = isValid || totp.CodeAt(owner.secret, step+distance) == fmt.Sprint(candidate)
		}
		if !isValid {
			return fmt.Sprint(candidate)
		}
	}
}

// changeForm ist das Formular für neue Ersatzcodes und fürs Entfernen.
func (owner *codeOwner) changeForm(code string) url.Values {
	return formValues("current_password", owner.password, "second_factor_code", code)
}

// replace holt neue Ersatzcodes und liefert „Status|Zahl der gezeigten Codes|Meldung ‚falsch‘“.
func (owner *codeOwner) replace(t *testing.T, password, code string) string {
	t.Helper()
	answer := owner.browser.post(t, newRecoveryCodesPath, formValues("current_password", password, "second_factor_code", code))
	shown := len(recoveryCodePattern.FindAllString(answer.Body, -1))
	if shown > 0 {
		owner.readRecoveryCodes(answer.Body)
	}
	return fmt.Sprintf("%s|%d|%s", answer.code(), shown, has(answer.Body, wrongPasswordOrFactor))
}

// Ergebnisse von replace.
const (
	replaced       = "200|10|0"
	replaceRefused = "422|0|1"
)

// state liefert „eingerichtet|Ersatzcodes|Belege der Sitzungen“, z. B. „1|10|app_code“ für eine einzige Sitzung mit eigenem Code.
func (owner *codeOwner) state(t *testing.T) string {
	t.Helper()
	return owner.area.queryText(t, `SELECT (SELECT count(*) FROM user_second_factors WHERE user_id = $1) || '|' ||
		(SELECT count(*) FROM user_recovery_codes code JOIN user_second_factors factor ON factor.id = code.factor_id WHERE factor.user_id = $1) || '|' ||
		coalesce((SELECT string_agg(coalesce(second_factor, 'nicht belegt'), ',' ORDER BY created_at) FROM sessions WHERE user_id = $1), 'keine')`, owner.id)
}

// stored ist state ohne die Sitzungen: „eingerichtet|Ersatzcodes“.
func (owner *codeOwner) stored(t *testing.T) string {
	t.Helper()
	parts := strings.Split(owner.state(t), "|")
	return parts[0] + "|" + parts[1]
}

// ---------- Log ----------

// checkNothingLogged prüft, dass weder Geheimnis noch Formularwert, Ersatzcode oder Code im Log der App steht.
func (area *secondFactorArea) checkNothingLogged(t *testing.T) {
	t.Helper()
	log := appLog.String()
	loggedCount := 0
	for _, secret := range area.secrets {
		if strings.Contains(log, secret) {
			loggedCount++
		}
	}
	for _, code := range area.codes {
		// Als eigener Wert oder als Formularfeld, nicht als Teil einer Dauer
		if regexp.MustCompile(`[=" :]` + code + `(?:[" &,]|\n|$)`).MatchString(log) {
			loggedCount++
		}
	}
	area.check(t, "Log: weder Schlüssel noch Codes, verglichen wurden viele", "0|true", fmt.Sprintf("%d|%t", loggedCount, len(area.secrets) > 20 && len(area.codes) > 3))
}
