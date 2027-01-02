//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: die Pflicht zum zweiten Faktor bei Konten, die ihren Code dort haben, und wie die Zahlen unter Admin → Zwei-Faktor-Anmeldung
// sie zählen.

// testRequiredWithKeycloak lässt beide Schalter und die Verbindung zu Keycloak zurück, wie sie waren.
func (s *suite) testRequiredWithKeycloak(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	logins := &codeLogins{suite: s, fake: fake, interruption: interruption, teamRoleID: teamRoleID}
	area := s.newSecondFactorArea(t)
	defer area.remove(t)
	defer logins.removeAccounts(t)
	fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	defer fake.SetMethodsClaim(nil)
	requirement := s.newRequirementSwitch(t)
	defer requirement.off(t)

	logins.testRequiredLogin(t, area, requirement)
	requirement.off(t)
	logins.testAccountNumbers(t, area, requirement)
}

// testRequiredLogin prüft, wann ein Code aus Keycloak den Bereich öffnet und was jemand liest, wenn nicht.
func (logins *codeLogins) testRequiredLogin(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	const page = "/management"
	owner := logins.owner(t, area, codeAccountState{codePassword, []string{"111111", "222222"}}, false)
	requirement.set(t, false, true)
	hints := func() string {
		body := owner.browser.get(t, toManagementSetup).Body
		return has(body, managementNeedsFactor) + "|" + has(body, elsewhereHint) + "|" + has(body, "zählt er in Respawn noch nicht: Frag die Orga.")
	}
	area.check(t, "Verknüpft, ohne Code angemeldet: zu, mit dem Hinweis auf die gemeinsame Anmeldung", area.ledTo(toManagementSetup)+"|1|1|1", owner.browser.reach(t, page)+"|"+hints())

	// logIn meldet in einem neuen Browser an; 403 heißt: im Bereich, nur ohne Fachrecht
	logIn := func(code string) string {
		owner.browser = area.newClient(t)
		return owner.sendLogin(t, owner.browser, codePassword, code).code() + "|" + owner.browser.get(t, page).codeAndRedirect()
	}
	area.check(t, "Mit Code aus Keycloak angemeldet: offen", "303|403 ", logIn("111111"))
	logins.fake.SetMethodsClaim(nil)
	area.check(t, "Keycloak nennt den Code nicht: wieder zu", "303|303 "+toManagementSetup, logIn("222222"))
	area.check(t, "… mit demselben Hinweis", "1|1|1", hints())
	logins.fake.SetMethodsClaim(keycloaktest.MethodsClaim)

	// Einen eigenen einzurichten lehnt Respawn ab, solange dort einer liegt
	area.check(t, "… einen eigenen einrichten geht nicht", `422|1|[""]|1|0|0`, owner.setUpWith(t, codePassword, codeElsewhere))

	// Codes auf beiden Seiten: Wer hier schon einen hat, liest nicht, er solle keinen einrichten
	owner.giveCode(t)
	body := owner.browser.get(t, toManagementSetup).Body
	area.check(t, "… beide Codes: der aus der gemeinsamen Anmeldung", "1|1|0|0", has(body, "Deinen Code hast du schon eingerichtet")+"|"+
		has(body, "Hast du in der gemeinsamen Anmeldung auch einen Code? Dann nimm diesen.")+"|"+has(body, elsewhereHint)+"|"+has(body, "Dann richte hier keinen ein"))
}

// accountNumbers sind die Zahlen der Verwaltung und die Erklärungen darunter.
type accountNumbers struct {
	all, withoutCode, uncertain      int
	explainsUnproven, explainsOutage bool
}

var (
	withoutCodePattern = regexp.MustCompile(`^Verwaltung:(\d+) von (\d+) Konten `)
	uncertainPattern   = regexp.MustCompile(` Bei (einem|\d+) weiteren ist es unsicher\.$`)
)

// readAccountNumbers liest sie aus der Seite. Im Bereich „Keycloak“ hat immer jemand keinen Code, also steht dort immer „x von y Konten“.
func readAccountNumbers(t *testing.T, page string) accountNumbers {
	t.Helper()
	lines := areaSummaries(page)
	if len(lines) != 2 {
		t.Fatalf("zwei Zeilen erwartet: %q", lines)
	}
	counted := withoutCodePattern.FindStringSubmatch(lines[1])
	if counted == nil {
		t.Fatalf("keine Zahlen in %q", lines[1])
	}
	numbers := accountNumbers{explainsUnproven: strings.Contains(page, "Unsicher, weil ein Code noch nicht gezählt hat:"), explainsOutage: strings.Contains(page, "Unsicher, weil Keycloak keine Auskunft gab:")}
	numbers.withoutCode, _ = strconv.Atoi(counted[1])
	numbers.all, _ = strconv.Atoi(counted[2])
	if further := uncertainPattern.FindStringSubmatch(lines[1]); further != nil {
		numbers.uncertain = 1
		if further[1] != "einem" {
			numbers.uncertain, _ = strconv.Atoi(further[1])
		}
	}
	return numbers
}

// since liefert „alle|ohne Code|unsicher“ als Änderung gegenüber before.
func (numbers accountNumbers) since(before accountNumbers) string {
	return fmt.Sprintf("%+d|%+d|%+d", numbers.all-before.all, numbers.withoutCode-before.withoutCode, numbers.uncertain-before.uncertain)
}

// accountCase ist ein Konto: was es hat und wie es die Zahlen ändert.
type accountCase struct {
	name                 string
	codes                []string // in Keycloak; nil = keiner
	hasOwnCode, isProven bool
	want                 string // siehe since
}

// testAccountNumbers fügt je Zustand ein Konto hinzu und prüft, welche Zahl sich ändert, dazu einen Ausfall, ein einzelnes abgelehntes Konto, das Auflegen
// und die ausgeschaltete Verbindung.
func (logins *codeLogins) testAccountNumbers(t *testing.T, area *secondFactorArea, requirement *requirementSwitch) {
	load := func() accountNumbers {
		return readAccountNumbers(t, requirement.administrator.getHTMX(t, requirementAccountsPath).Body)
	}
	cases := []accountCase{
		{"nur eigener Code", nil, true, false, "+1|+0|+0"},
		{"nur Code in Keycloak, hat gezählt", []string{"111111"}, false, true, "+1|+0|+0"},
		{"nur Code in Keycloak, hat noch nicht gezählt", []string{"111111"}, false, false, "+1|+0|+1"},
		{"beide, hat gezählt", []string{"111111"}, true, true, "+1|+0|+0"},
		{"beide, hat noch nicht gezählt", []string{"111111"}, true, false, "+1|+0|+1"},
		{"kein Code", nil, false, false, "+1|+1|+0"},
	}
	owners := make([]*linkedOwner, len(cases))
	for index, testCase := range cases {
		before := load()
		owner := logins.owner(t, area, codeAccountState{codePassword, testCase.codes}, false)
		if testCase.hasOwnCode {
			owner.giveCode(t)
		}
		if testCase.isProven {
			area.check(t, "Vorbereitung: "+testCase.name, "303", owner.sendLogin(t, area.newClient(t), codePassword, testCase.codes[0]).code())
		} else {
			// Mit dem eigenen Code belegt: Das sagt nichts über den aus Keycloak
			area.exec(t, "UPDATE sessions SET second_factor = 'app_code' WHERE user_id = $1", owner.id)
		}
		owners[index] = owner
		area.check(t, "Ein Konto mehr, "+testCase.name, testCase.want, load().since(before))
	}
	before := load()
	area.check(t, "Nicht gezählte Codes werden erklärt, ein Ausfall nicht", "true|false", fmt.Sprintf("%t|%t", before.explainsUnproven, before.explainsOutage))
	area.exec(t, "UPDATE sessions SET expires_at = now() - interval '1 second' WHERE user_id = $1 AND second_factor = 'keycloak'", owners[1].id)
	area.check(t, "Nur eine laufende Sitzung zählt als Beleg", "+0|+0|+1", load().since(before))
	before = load()

	// 1. Keycloak lehnt die Frage zu einem Konto ab: nur dieses ist unklar, nicht „ohne Code“
	logBefore := len(appLog.String())
	logins.fake.FailAdminRequests(func(method, apiPath string) int {
		if strings.HasSuffix(apiPath, "/users/"+owners[5].subject+"/credentials") {
			return http.StatusInternalServerError
		}
		return 0
	})
	refused := load()
	logins.fake.FailAdminRequests(nil)
	area.check(t, "Ein Konto nicht abfragbar, die anderen schon", "+0|-1|+1|true", refused.since(before)+"|"+fmt.Sprint(refused.explainsOutage))
	area.check(t, "… eine Warnung im Log, kein Fehler", "1|0", countLines(appLog.String()[logBefore:], "keycloak did not answer whether an account has a one-time code", "user_id="+owners[5].id)+"|"+
		has(appLog.String()[logBefore:], "level=ERROR"))

	// 2. Ausfall: alle verknüpften unklar, auch mit eigenem Code, nicht verknüpfte wie sonst, und die Seite kommt trotzdem
	area.newOwner(t, area.managementRoleID)
	// count zählt in der Datenbank, wer in die Verwaltung darf und condition erfüllt
	count := func(condition string) int {
		number, err := strconv.Atoi(area.queryText(t, `SELECT count(*) FROM users WHERE is_active AND EXISTS (SELECT 1 FROM user_roles JOIN roles ON roles.id = role_id
			LEFT JOIN role_permissions rp ON rp.role_id = roles.id AND rp.permission = 'management.access' WHERE user_id = users.id AND (roles.is_superuser OR rp.permission IS NOT NULL)) AND `+condition))
		if err != nil {
			t.Fatal(err)
		}
		return number
	}
	const isLinked, hasNoOwnCode = "keycloak_subject IS NOT NULL AND NOT is_first_admin", "NOT EXISTS (SELECT 1 FROM user_second_factors WHERE user_id = users.id)"
	wantDuringOutage := fmt.Sprintf("200 %d|%d|%d", count("true"), count("NOT ("+isLinked+") AND "+hasNoOwnCode), count(isLinked))
	logBefore = len(appLog.String())
	logins.fake.SetAdminUnavailable(true)
	answer := requirement.administrator.get(t, requirementAccountsPath)
	logins.fake.SetAdminUnavailable(false)
	outage := readAccountNumbers(t, answer.Body)
	area.check(t, "Ausfall: alle verknüpften unsicher, die anderen wie sonst", wantDuringOutage, fmt.Sprintf("%s %d|%d|%d", answer.code(), outage.all, outage.withoutCode, outage.uncertain))
	area.check(t, "… mit Erklärung, und nur mit dieser", "false|true", fmt.Sprintf("%t|%t", outage.explainsUnproven, outage.explainsOutage))
	area.check(t, "… eine Zeile im Log, kein Fehler", "1|0", countLines(appLog.String()[logBefore:], "keycloak does not answer who has a one-time code, stopped asking")+"|"+has(appLog.String()[logBefore:], "level=ERROR"))

	// 3. Der Besucher geht, während Keycloak gefragt wird: Das sagt nichts über Keycloak
	before, logBefore = load(), len(appLog.String())
	area.check(t, "Aufgelegt, während Keycloak gefragt wird", "true", logins.abortWhileAsking(t, requirement.administrator))
	area.check(t, "… kein Wort über Keycloak und kein Fehler im Log", "0|0", has(appLog.String()[logBefore:], "one-time code")+"|"+has(appLog.String()[logBefore:], "level=ERROR"))
	area.check(t, "… danach antwortet die Seite wie vorher", "+0|+0|+0", load().since(before))

	// 4. Den ersten Administrator prüft Respawn immer selbst: Ein Code dort zählte für ihn nicht, also wird auch nicht gefragt. Sonst wäre er jetzt unsicher
	firstAdministratorID := area.queryText(t, "SELECT id FROM users WHERE is_first_admin")
	area.exec(t, "UPDATE users SET keycloak_subject = 'verirrt' WHERE id = $1", firstAdministratorID)
	misled := load()
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", firstAdministratorID)
	area.check(t, "Erster Administrator, trotz Verknüpfung: Keycloak wird nicht gefragt", "+0|+0|+0", misled.since(before))

	// 5. Verbindung ausgeschaltet: Ein Code dort schützt hier keine Anmeldung
	area.saveKeycloakSettings(t, logins.fake, false, false)
	switchedOff := load()
	area.saveKeycloakSettings(t, logins.fake, true, false)
	area.check(t, "Keycloak ausgeschaltet: Codes dort zählen nicht, nichts ist unsicher", fmt.Sprintf("%d|%d|0", count("true"), count(hasNoOwnCode)),
		fmt.Sprintf("%d|%d|%d", switchedOff.all, switchedOff.withoutCode, switchedOff.uncertain))
}

// abortWhileAsking ruft die Zahlen ab und legt auf, sobald Keycloak zum ersten Konto gefragt wird. „true“, wenn dieser Moment wirklich da war.
func (logins *codeLogins) abortWhileAsking(t *testing.T, sender *client) string {
	t.Helper()
	isAborted := logins.suite.abortNumbersWhen(sender, func(abort func()) { logins.interruption.set(http.MethodGet, "/credentials", false, abort) })
	if !isAborted {
		return "nicht gefragt"
	}
	return "true"
}
