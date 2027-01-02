//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Ein Code gilt nur dann als von Keycloak geprüft, wenn dort auch einer eingerichtet ist. Stehen die Referenzwerte dort
// an den falschen Schritten, nennt Keycloak den Code sonst bei jeder Anmeldung, und sechs beliebige Ziffern ersetzten den eigenen.

// misplacedMethods ist die Angabe von Keycloak, wenn „otp“ am Schritt für das Passwort steht: Sie nennt immer einen Code.
func misplacedMethods(bool) any { return []string{"pwd", "otp"} }

// methodQuestions hängt an das Ergebnis von action, wie oft Respawn dabei fragt, was ein Konto in Keycloak eingerichtet hat. canAnswer = false:
// Diese Frage scheitert, alles andere geht.
func (logins *codeLogins) methodQuestions(canAnswer bool, action func() string) string {
	var questionCount atomic.Int32
	logins.fake.FailAdminRequests(func(method, apiPath string) int {
		if method != http.MethodGet || !strings.HasSuffix(apiPath, "/credentials") {
			return 0
		}
		questionCount.Add(1)
		if canAnswer {
			return 0
		}
		return http.StatusForbidden
	})
	defer logins.fake.FailAdminRequests(nil)
	return fmt.Sprintf("%s|%d", action(), questionCount.Load())
}

// testProofFromKeycloak prüft an verknüpften Konten, wann ein Code als von Keycloak geprüft gilt und wie oft Respawn dafür nachfragt.
func (logins *codeLogins) testProofFromKeycloak(t *testing.T, area *secondFactorArea) {
	defer logins.fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	const (
		proven, unproven = "303|0|0|Sitzung keycloak, Anmeldezeit", "303|0|0|Sitzung nicht belegt, Anmeldezeit"
		theirs           = "111111"
	)
	for _, testCase := range []struct {
		name                            string
		claim                           func(bool) any
		hasCodeThere, canAnswer, hasOwn bool
		code                            func(owner *linkedOwner) string
		want                            string
	}{
		{"Code dort, der von dort", keycloaktest.MethodsClaim, true, true, false, nil, proven + `|["CODE"]|0|1`},
		{"Code hier und dort, der von dort", keycloaktest.MethodsClaim, true, true, true, nil, proven + `|["CODE"]|0|1`},
		{"Werte falsch, kein Code, irgendeiner", misplacedMethods, false, true, false, nil, unproven + `|["CODE"]|0|1`},
		{"Werte falsch, eigener Code, irgendeiner", misplacedMethods, false, true, true, (*linkedOwner).wrongCode, codeWrongThere + `|["CODE"]|0|1`},
		{"Werte falsch, eigener Code, der eigene", misplacedMethods, false, true, true, func(owner *linkedOwner) string { return owner.codeAt(0) },
			`303|0|0|Sitzung app_code, Schritt, Anmeldezeit|["CODE"]|0|1`},
		{"Werte falsch, eigener Code, keiner getippt: keine Frage", misplacedMethods, false, true, true, func(*linkedOwner) string { return "" }, codeMissingThere + `|["CODE"]|0|0`},
		{"nicht abfragbar, Code dort, der von dort", keycloaktest.MethodsClaim, true, false, false, nil, unproven + `|["CODE"]|0|1`},
		{"nicht abfragbar, Code hier und dort, der von dort", keycloaktest.MethodsClaim, true, false, true, nil, codeWrongThere + `|["CODE"]|0|1`},
		{"Keycloak nennt keinen: keine Frage", keycloaktest.MethodsClaim, false, true, false, nil, unproven + `|["CODE"]|0|0`},
	} {
		state := codeAccountState{password: codePassword}
		if testCase.hasCodeThere {
			state.codes = []string{theirs}
		}
		owner := logins.owner(t, area, state, false)
		if testCase.hasOwn {
			owner.giveCode(t)
		}
		code := theirs
		if testCase.code != nil {
			code = testCase.code(owner)
		}
		logins.fake.SetMethodsClaim(testCase.claim)
		area.check(t, "Beleg aus Keycloak, "+testCase.name, strings.ReplaceAll(testCase.want, "CODE", code),
			logins.methodQuestions(testCase.canAnswer, func() string { return owner.logInThere(t, code) }))
	}
	area.check(t, "… im Log: nicht abfragbar, und die Werte passen nicht", "1|1", has(appLog.String(), "keycloak: checking for a one-time code failed, the login does not count as proven")+
		"|"+has(appLog.String(), "keycloak names a one-time code for an account without one, check the reference values of the login flow"))

	logins.testProofOfOthers(t, area)
	logins.testProofLimit(t, area)
}

// testProofOfOthers prüft die übrigen Wege mit falschen Werten: ein neues Konto, ein Team-Mitglied ohne lokales Passwort und das erste Verknüpfen.
func (logins *codeLogins) testProofOfOthers(t *testing.T, area *secondFactorArea) {
	logins.fake.SetMethodsClaim(misplacedMethods)
	unknown := logins.address()
	logins.inKeycloak(unknown, codeAccountState{password: codePassword})
	area.check(t, "Werte falsch, neues Konto: angelegt, nicht belegt", `303|["999999"]|0|nicht belegt|1`,
		logins.methodQuestions(true, func() string { return logins.login(t, unknown, codePassword, "999999") }))

	member, _ := logins.unlinked(t, codeAccountState{password: codePassword})
	area.check(t, "Werte falsch, erstes Verknüpfen: nicht belegt, keine zusätzliche Frage", `303|["999999"]|0|nicht belegt|1`,
		logins.methodQuestions(true, func() string { return logins.login(t, member, codePassword, "999999") }))

	owner := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	area.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", owner.id)
	wrong := owner.wrongCode()
	area.check(t, "Werte falsch, Team ohne lokales Passwort, irgendeiner: nicht verknüpft", fmt.Sprintf(`%s|[%q]|0|1`, codeWrongThere, wrong),
		logins.methodQuestions(true, func() string { return owner.logInThere(t, wrong) }))
}

// testProofLimit prüft, was bei der Grenze für Codes zählt: irgendein Code mit falschen Werten, aber nicht der richtige aus Keycloak, wenn der Browser
// während der Nachfrage auflegt.
func (logins *codeLogins) testProofLimit(t *testing.T, area *secondFactorArea) {
	guessing := logins.codeOwnerThere(t, area, codeAccountState{password: codePassword}, false)
	guessing.logIn(t, guessing.wrongCode())
	area.check(t, "Werte falsch, irgendeiner: zählt bei der Grenze für Codes", "1", fmt.Sprint(guessing.countedCodes(t, area.newClient(t))))

	logins.fake.SetMethodsClaim(keycloaktest.MethodsClaim)
	leaving := logins.codeOwnerThere(t, area, codeAccountState{codePassword, []string{"111111"}}, false)
	hasEnded := false
	area.abortRequestFrom(area.newClient(t), area.loginNetwork(), "/login", leaving.loginForm(codePassword, "111111"), func(abort func()) {
		logins.interruption.set(http.MethodGet, "/credentials", false, func() { abort(); hasEnded = true })
	}, "HX-Request", "true")
	logins.fake.SetAsksCodeOnlyInBrowser(true) // Keycloak lässt ihn jetzt ohne Code durch, gezählt wird hier
	defer logins.fake.SetAsksCodeOnlyInBrowser(false)
	area.check(t, "Während der Nachfrage aufgelegt: Der richtige aus Keycloak zählt nicht als falsch", "true|0", fmt.Sprintf("%t|%d", hasEnded, leaving.countedCodes(t, area.newClient(t))))
}
