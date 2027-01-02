//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/url"
	"testing"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: Was bei der Anmeldung zählt. Ein falscher Code zählt zweimal, bei der Grenze für Codes (zehn je
// Konto und Stunde) und als Fehlversuch der Anmeldung (fünf je Konto und Netz). Fehlt er nur, zählt das nirgends. Alles andere zählt höchstens als
// Fehlversuch.

// Die Namen der beiden Grenzen unter Admin → Sicherheit. codeLimiterName ist der Anfang von beiden.
const (
	codeLimiterName    = "Codes der Zwei-Faktor-Anmeldung"
	strangeDeviceCodes = codeLimiterName + ", fremde Geräte"
	knownDeviceCodes   = codeLimiterName + ", bekannte Geräte"
)

// countedFailures misst, wie viele Fehlversuche die Anmeldung im Netz address schon gezählt hat: Es fehlen so viele bis zur Sperre weniger.
func (owner *codeOwner) countedFailures(t *testing.T, address string) int {
	t.Helper()
	for sent := range allowedFailures + 1 {
		if owner.sendLoginFrom(t, owner.area.newClient(t), address, "falsch1234", "").code() == "429" {
			return allowedFailures - sent
		}
	}
	return -1
}

// countedCodes misst, wie viele falsche Codes schon gezählt sind: Es fehlen so viele bis zur Sperre weniger. Danach ist gesperrt.
func (owner *codeOwner) countedCodes(t *testing.T, browser *client) int {
	t.Helper()
	const allowedCodes = 10
	for sent := range allowedCodes + 1 {
		if owner.area.hasBlock(t, owner.area.adminClient, codeLimiterName, owner.nickname) == "1" {
			return allowedCodes - sent
		}
		owner.sendLogin(t, browser, owner.password, owner.wrongCode())
	}
	return -1
}

// sendLoginFrom ist sendLogin aus einem bestimmten Netz.
func (owner *codeOwner) sendLoginFrom(t *testing.T, browser *client, address, password, code string) response {
	t.Helper()
	return browser.postWithHeader(t, "/login", owner.loginForm(password, code), "X-Forwarded-For", address)
}

// abortWhileComparing meldet sich an und legt auf, sobald das Passwort stimmt und Respawn den Code nachschlägt.
func (owner *codeOwner) abortWhileComparing(t *testing.T, address, code string) {
	t.Helper()
	owner.abortForm(t, address, owner.loginForm(owner.password, code))
}

// abortForm ist abortWhileComparing mit einem bestimmten Formular.
func (owner *codeOwner) abortForm(t *testing.T, address string, form url.Values) {
	t.Helper()
	abortNow, hasEnded := make(chan func(), 1), false
	owner.area.whileHeld(t, heldRow{"LOCK TABLE user_second_factors IN ACCESS EXCLUSIVE MODE", nil}, func() { (<-abortNow)(); hasEnded = true },
		lockSide{"Anmelden mit Auflegen", func(context.Context) string {
			owner.area.abortRequestFrom(owner.area.newClient(t), address, "/login", form, func(abort func()) { abortNow <- abort }, "HX-Request", "true")
			return ""
		}})
	owner.area.check(t, "… aufgelegt, während der Code verglichen wird", "true", fmt.Sprint(hasEnded))
}

// testLoginLimit prüft die Tabelle „Was zählt wo?“ und die Sperre selbst.
func (area *secondFactorArea) testLoginLimit(t *testing.T) {
	// ---------- Was zählt ----------
	counting, notCounting := area.newOwner(t, area.managementRoleID), area.newOwner(t, area.managementRoleID)
	counting.giveCode(t)
	notCounting.giveCode(t)
	used := counting.recoveryCodes[0]
	area.check(t, "Vorbereitung: Ersatzcode benutzt", loggedInWithRecovery, counting.logIn(t, used))
	for _, testCase := range []struct {
		name         string
		owner        *codeOwner
		send         func(address string) string
		want         string
		failureCount int
	}{
		{"falscher Code", counting, func(address string) string {
			return counting.sendLoginFrom(t, area.newClient(t), address, counting.password, counting.wrongCode()).code()
		}, "401", 1},
		{"schon benutzter Code", counting, func(address string) string {
			return counting.sendLoginFrom(t, area.newClient(t), address, counting.password, used).code()
		}, "401", 1},
		{"aufgelegt mit falschem Code", counting, func(address string) string {
			counting.abortWhileComparing(t, address, counting.wrongCode())
			return ""
		}, "", 1},
		{"zweiter Schritt, falscher Code", counting, func(address string) string {
			return area.sendStep(t, area.newClient(t), address, counting.openStep(t), counting.wrongCode()).code()
		}, "401", 1},
		{"zweiter Schritt, aufgelegt mit falschem Code", counting, func(address string) string {
			counting.abortForm(t, address, withValues(counting.openStep(t), "code", counting.wrongCode()))
			return ""
		}, "", 1},
		{"zweiter Schritt, kein Code", notCounting, func(address string) string {
			return area.sendStep(t, area.newClient(t), address, notCounting.openStep(t), "").code()
		}, "422", 0},
		{"kein Code", notCounting, func(address string) string {
			return notCounting.sendLoginFrom(t, area.newClient(t), address, notCounting.password, "").code()
		}, "200", 0},
		{"Unsinn", notCounting, func(address string) string {
			return notCounting.sendLoginFrom(t, area.newClient(t), address, notCounting.password, "12345").code()
		}, "401", 1},
		{"falsches Passwort mit falschem Code", notCounting, func(address string) string {
			return notCounting.sendLoginFrom(t, area.newClient(t), address, "falsch1234", notCounting.wrongCode()).code()
		}, "401", 1},
		{"kein Platz fürs Hashen", notCounting, func(address string) string {
			return whileBusy(func() response {
				return notCounting.sendLoginFrom(t, area.newClient(t), address, notCounting.password, notCounting.wrongCode())
			})
		}, "503|1", 0},
		{"aufgelegt ohne Code", notCounting, func(address string) string {
			notCounting.abortWhileComparing(t, address, "")
			return ""
		}, "", 0},
		{"aufgelegt mit richtigem Code", notCounting, func(address string) string {
			notCounting.abortWhileComparing(t, address, notCounting.codeAt(0))
			return ""
		}, "", 0},
	} {
		address, before := area.loginNetwork(), testCase.owner.storedValues(t)
		area.check(t, "Zählung, "+testCase.name+": Antwort", testCase.want, testCase.send(address))
		area.check(t, "… so viele Fehlversuche der Anmeldung, nichts geändert", fmt.Sprintf("%d|nichts", testCase.failureCount), fmt.Sprintf("%d|%s", testCase.owner.countedFailures(t, address),
			testCase.owner.changesSince(t, before)))
	}
	area.check(t, "Bei der Grenze für Codes zählen genau die fünf falschen und keiner der anderen", "5|0", fmt.Sprintf("%d|%d", counting.countedCodes(t, area.newClient(t)),
		notCounting.countedCodes(t, area.newClient(t))))

	area.testBlockedCodes(t)
}

// testBlockedCodes prüft die Sperre nach zehn falschen Codes. Das bekannte Gerät und alle anderen haben je zehn eigene.
func (area *secondFactorArea) testBlockedCodes(t *testing.T) {
	owner := area.newOwner(t, area.managementRoleID) // owner.browser ist danach ein bekanntes Gerät
	owner.giveCode(t)
	incidentCount := func() string {
		return area.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind = 'second_factor_blocked' AND user_id = $1", owner.id)
	}
	const right, refused = "303|0", "401|Code falsch"
	send := func(browser *client, code string) string {
		answer := owner.sendLogin(t, browser, owner.password, code)
		return answer.code() + "|" + loginPage(answer)
	}
	area.check(t, "Fremdes Gerät: genau zehn falsche Codes bis zur Sperre", "0", fmt.Sprint(owner.countedCodes(t, area.newClient(t))))
	address := area.loginNetwork()
	blocked := owner.sendLoginFrom(t, area.newClient(t), address, owner.password, owner.freshCode(t))
	area.check(t, "… danach gilt auch der richtige als falsch und zählt als Fehlversuch, ebenso ein Ersatzcode", refused+"|1 "+refused,
		blocked.code()+"|"+loginPage(blocked)+"|"+fmt.Sprint(owner.countedFailures(t, address))+" "+send(area.newClient(t), owner.recoveryCodes[0]))
	area.check(t, "… ein Vorfall, und das bekannte Gerät kommt hinein", "1|"+right, incidentCount()+"|"+send(owner.browser, owner.freshCode(t)))
	area.adminClient.postHTMX(t, area.unblockURL(t, area.adminClient, strangeDeviceCodes, owner.nickname), nil)
	area.check(t, "… nach dem Aufheben geht es überall", right, send(area.newClient(t), owner.freshCode(t)))

	known := area.newOwner(t, area.managementRoleID)
	known.giveCode(t)
	owner = known
	area.check(t, "Bekanntes Gerät: genau zehn eigene falsche Codes bis zur Sperre", "0", fmt.Sprint(owner.countedCodes(t, owner.browser)))
	area.check(t, "… dort gilt der richtige als falsch, auf einem fremden kommt man hinein", refused+" "+right+"|1", send(owner.browser, owner.freshCode(t))+" "+send(area.newClient(t), owner.freshCode(t))+
		"|"+incidentCount())
	area.adminClient.postHTMX(t, area.unblockURL(t, area.adminClient, knownDeviceCodes, owner.nickname), nil)
	area.check(t, "… nach dem Aufheben geht es auch dort", right, send(owner.browser, owner.freshCode(t)))

	// Ohne eingerichteten Code hat die Sperre keine Bedeutung, auch wenn sie noch gilt
	owner.countedCodes(t, area.newClient(t))
	area.exec(t, "DELETE FROM user_second_factors WHERE user_id = $1", owner.id)
	area.check(t, "Gesperrt, und die Orga hat den Code entfernt: hinein", loggedInUnproven, owner.logIn(t, ""))
}
