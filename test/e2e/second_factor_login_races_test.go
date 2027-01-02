//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/totp"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: Der Code ändert sich zwischen der Prüfung und der Sitzung. Verbraucht wird er erst mit ihr. Den Fall,
// dass jemand genau zwischen dem Vermerk der Anmeldung und der Sitzung einrichtet, prüft testSetUpBeforeSession bei den verknüpften Konten: Nur
// dort lässt sich dieser Moment anhalten.

// loggingIn ist die Anmeldung als eine Seite; das Ergebnis ist „Status|loginPage“.
func (owner *codeOwner) loggingIn(t *testing.T, name, code string) lockSide {
	return lockSide{name, func(context.Context) string {
		answer := owner.sendLogin(t, owner.area.newClient(t), owner.password, code)
		return answer.code() + "|" + loginPage(answer)
	}}
}

// testLoginRaces lässt Anmeldungen und Änderungen am Code zusammentreffen.
func (area *secondFactorArea) testLoginRaces(t *testing.T) {
	area.testSameCodeTogether(t)
	area.testChangedDuringLogin(t)

	// Einrichten beendet alle anderen Sitzungen: Wer zuerst drankommt, ist egal, die alte Anmeldung ist danach nirgends mehr angemeldet
	owner := area.newOwner(t, area.managementRoleID)
	first, second := area.crossLocks(t, owner.heldAccount(), owner.loggingIn(t, "Anmelden ohne Code", ""),
		posting(t, "Einrichten", owner.browser, secondFactorPath, owner.openSetup(t), setUpDone))
	area.check(t, "Anmelden und Einrichten zugleich: übrig bleibt nur die Sitzung mit Beleg", "200|1|1|10|app_code", second+"|"+owner.state(t))
	if first != "303|0" && first != "200|Code" {
		area.check(t, "… die Anmeldung war vorher drin oder braucht jetzt den Code", "303|0 oder 200|Code", first)
	}

	owner = area.newOwner(t, area.managementRoleID)
	owner.giveCode(t)
	area.check(t, "Konto währenddessen gelöscht: wie eine unbekannte Adresse", "401|1|keine", area.duringDeletion(t, "DELETE FROM users WHERE id = $1", owner.numericID(t),
		owner.loggingIn(t, "Anmelden", owner.codeAt(0)))+"|"+area.queryText(t, "SELECT CASE count(*) WHEN 0 THEN 'keine' ELSE 'Sitzung' END FROM sessions WHERE user_id = $1", owner.id))
}

// testSameCodeTogether meldet zweimal zugleich mit demselben Code an. Zwei Sitzungen wären ein Fehler.
func (area *secondFactorArea) testSameCodeTogether(t *testing.T) {
	for name, table := range map[string]string{"Code der App": "user_second_factors WHERE user_id = $1",
		"Ersatzcode": "user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)"} {
		owner := area.newOwner(t, area.managementRoleID)
		owner.giveCode(t)
		owner.keepRecoveryCodes(t, 1)
		code, want := owner.codeAt(0), "Sitzung app_code, Schritt, Anmeldezeit"
		if name == "Ersatzcode" {
			code, want = owner.recoveryCodes[0], "Sitzung recovery_code, Ersatzcodes 1→0, Anmeldezeit"
		}
		before := owner.storedValues(t)
		first, second := area.crossLocks(t, heldRow{"SELECT 1 FROM " + table + " FOR UPDATE", []any{owner.id}}, owner.loggingIn(t, "Anmelden", code), owner.loggingIn(t, "Anmelden mit demselben "+name, code))
		if first == "401|Code falsch" {
			first, second = second, first
		}
		area.check(t, "Zweimal zugleich mit demselben "+name+": genau eine Sitzung", "303|0 401|Code falsch|"+want, first+" "+second+"|"+owner.changesSince(t, before))
	}
}

// testChangedDuringLogin ändert den Code, während die Anmeldung mit dem geprüften auf das Konto wartet. Sie prüft dann noch einmal.
func (area *secondFactorArea) testChangedDuringLogin(t *testing.T) {
	const holdAccount = "UPDATE users SET updated_at = updated_at WHERE id = $1"
	replacement := &codeOwner{area: area, secret: totp.NewSecret()}
	for _, testCase := range []struct {
		name      string
		hasCode   bool
		meanwhile func(owner *codeOwner)
		// wantApp und wantRecovery sind das Ergebnis mit einem Code der App und mit einem Ersatzcode, was sich danach geändert hat eingeschlossen
		wantApp, wantRecovery string
	}{
		// „Ersatzcode“ heißt hier: nichts getippt, denn es gab noch keinen
		{"eingerichtet", false, func(owner *codeOwner) { owner.giveCode(t) }, "401|Code falsch|1|10|0|nur die alte", "200|Code|1|10|0|nur die alte"},
		{"entfernt", true, func(owner *codeOwner) { area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", owner.id) },
			"303|0|0|0|-|nicht belegt", "303|0|0|0|-|nicht belegt"},
		{"durch einen neuen ersetzt", true, func(owner *codeOwner) { owner.giveCode(t) }, "401|Code falsch|1|10|0|nur die alte", "401|Code falsch|1|10|0|nur die alte"},
		{"von jemand anderem benutzt", true, func(owner *codeOwner) {
			area.exec(t, "UPDATE user_second_factors SET last_used_step = 99999999999 WHERE user_id = $1", owner.id)
			area.exec(t, "DELETE FROM user_recovery_codes WHERE factor_id = (SELECT id FROM user_second_factors WHERE user_id = $1)", owner.id)
		}, "401|Code falsch|1|0|99999999999|nur die alte", "401|Code falsch|1|0|99999999999|nur die alte"},
	} {
		for kind, want := range map[string]string{"Code der App": testCase.wantApp, "Ersatzcode": testCase.wantRecovery} {
			owner, code := area.newOwner(t, area.managementRoleID), ""
			switch {
			case testCase.hasCode && kind == "Ersatzcode":
				owner.giveCode(t)
				code = owner.recoveryCodes[0]
			case testCase.hasCode:
				owner.giveCode(t)
				code = owner.codeAt(0)
			case kind == "Code der App":
				code = replacement.codeAt(0) // irgendeiner; ohne eingerichteten zählt er nicht
			}
			result := area.duringChangeAnd(t, holdAccount, owner.numericID(t), func() { testCase.meanwhile(owner) }, owner.loggingIn(t, "Anmelden", code))
			area.check(t, "Während der Anmeldung "+testCase.name+", "+kind, want, result+"|"+owner.stored(t)+"|"+
				area.queryText(t, `SELECT coalesce((SELECT last_used_step::text FROM user_second_factors WHERE user_id = $1), '-') || '|' ||
					CASE count(*) WHEN 1 THEN 'nur die alte' ELSE (SELECT coalesce(second_factor, 'nicht belegt') FROM sessions WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1) END
					FROM sessions WHERE user_id = $1`, owner.id))
		}
	}
}
