//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
)

// waitForPasswordChecks wartet, bis genau count Anfragen auf einen Platz zum Hashen warten, und liefert ihre Reihen
// (auth.WaitingPasswordChecks). Vorher hält der Test die Plätze mit auth.HoldPasswordChecks.
func waitForPasswordChecks(t *testing.T, count int) []string {
	t.Helper()
	for deadline := time.Now().Add(lockWaitTimeout); ; time.Sleep(lockPollInterval) {
		lines := auth.WaitingPasswordChecks()
		if len(lines) == count {
			return lines
		}
		if time.Now().After(deadline) {
			t.Errorf("%d Anfragen warten aufs Hashen, erwartet %d: %v", len(lines), count, lines)
			return lines
		}
	}
}

// lineWhileWaiting führt send aus, während alle Plätze belegt sind, und liefert „Reihe → Statuscode nach dem Freigeben“.
func lineWhileWaiting(t *testing.T, send func() response) string {
	t.Helper()
	release := auth.HoldPasswordChecks()
	answered := make(chan response, 1)
	go func() { answered <- send() }()
	lines := waitForPasswordChecks(t, 1)
	release()
	return strings.Join(lines, " ") + " → " + (<-answered).code()
}

// allLinesUntilAnswer ist lineWhileWaiting, nennt aber auch die Reihe, in der die Anfrage danach noch einmal wartet: Braucht sie nur einen
// Platz, steht dort eine.
func allLinesUntilAnswer(t *testing.T, send func() response) string {
	t.Helper()
	releaseFirst := auth.HoldPasswordChecks()
	answered := make(chan response, 1)
	go func() { answered <- send() }()
	lines := waitForPasswordChecks(t, 1)
	releaseLater := auth.HoldPasswordChecks()
	releaseFirst()
	for {
		select {
		case answer := <-answered:
			releaseLater()
			return strings.Join(lines, " ") + " → " + answer.code()
		case <-time.After(time.Millisecond):
		}
		if later := auth.WaitingPasswordChecks(); len(later) > 0 {
			releaseLater()
			return strings.Join(append(lines, later...), " ") + " → " + (<-answered).code()
		}
	}
}

// testPasswordCheckLines prüft für jeden Weg, auf dem der Server ein Passwort prüft oder hasht, in welcher Reihe er wartet: Anschluss,
// Netz und Konto. Nur /setup fehlt, dort steht der Einrichtungscode davor. Wer wann drankommt, prüfen die Unit-Tests in internal/auth. Fehlte ein Weg hier, stünden dort alle aus einem Netz
// in einer gemeinsamen Reihe, und wer sie füllt, hielte die ganze Halle auf.
func (s *suite) testPasswordCheckLines(t *testing.T) {
	const email, password = "warteschlange@example.org", "passwort123"
	const address, line = "198.18.86.1", "198.18.86.1|198.18.86.1|"
	s.registerPlayer(t, "Warteschlange", email)
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	requireID(t, "Konto warteschlange", userID)
	player := s.loginPlayer(t, email)
	from := func(sender *client, address, path string, pairs ...string) func() response {
		return func() response {
			return sender.postWithHeader(t, path, formValues(pairs...), "X-Forwarded-For", address)
		}
	}

	// ---------- Login ----------
	s.check(t, "Login: Reihe der eingetippten Adresse", line+"typed "+email+" → 303",
		lineWhileWaiting(t, from(s.newClient(t), address, "/login", "email", " WarteSchlange@Example.org ", "password", password)))
	s.check(t, "… eine Adresse ohne Konto wartet genauso", line+"typed niemand-warteschlange@example.org → 401",
		lineWhileWaiting(t, from(s.newClient(t), address, "/login", "email", "niemand-warteschlange@example.org", "password", password)))
	s.check(t, "… ein bekanntes Gerät in einer eigenen Reihe", line+"known "+email+" → 303",
		lineWhileWaiting(t, from(player, address, "/login", "email", email, "password", password)))
	s.check(t, "… IPv6: Anschluss je /48, Netz je /64", "2001:db8:86::/48|2001:db8:86:1::/64|typed "+email+" → 303",
		lineWhileWaiting(t, from(s.newClient(t), "2001:db8:86:1::5", "/login", "email", email, "password", password)))

	// ---------- Registrierung und Passwort-Link ----------
	const newEmail = "warteschlange-neu@example.org"
	s.check(t, "Registrierung: Reihe der neuen Adresse", line+"typed "+newEmail+" → 303", lineWhileWaiting(t, func() response {
		return s.newClient(t).registerFrom(t, address, registrationOf("WarteschlangeNeu", newEmail))
	}))
	token := s.openResetLink(t, userID, "", email)
	s.check(t, "Passwort-Link: Reihe der Adresse, an die er ging", line+"typed "+email+" → 200",
		lineWhileWaiting(t, from(s.newClient(t), address, "/account/reset-password", "token", token, "password", password, "password_confirm", password)))

	// ---------- Angemeldet ----------
	player = s.loginPlayer(t, email) // der Link hat alle Sitzungen beendet
	s.check(t, "Passwort ändern: Reihe des angemeldeten Kontos, dieselbe wie auf seinem bekannten Gerät", line+"known "+email+" → 303",
		lineWhileWaiting(t, from(player, address, "/account/password", "current_password", password, "password", password, "password_confirm", password)))
	const changedEmail = "warteschlange-anders@example.org"
	s.check(t, "E-Mail ändern: ebenso, nicht die neue Adresse", line+"known "+email+" → 303",
		lineWhileWaiting(t, from(player, address, "/account/email", "email", changedEmail, "email_confirm", changedEmail, "current_password", password)))

	adminEmail := s.queryText(t, "SELECT lower(email) FROM users WHERE is_first_admin")
	const adminLine = "127.0.0.1|127.0.0.1|known "
	form := func(nickname, email string) func() response {
		return func() response {
			return s.adminClient.post(t, "/admin/users", withValues(profileForm(nickname, email), "password", password, "is_active", "on"))
		}
	}
	s.check(t, "Admin legt ein Konto an: Reihe des Admins", adminLine+adminEmail+" → 303",
		lineWhileWaiting(t, form("WarteschlangeAdmin", "warteschlange-admin@example.org")))
	page := "/admin/users/" + userID
	version := s.adminClient.formVersion(t, page) // eine eigene Anfrage, die nicht wartet
	s.check(t, "Admin setzt ein Passwort: ebenso", adminLine+adminEmail+" → 303", lineWhileWaiting(t, func() response {
		return s.adminClient.post(t, page, withValues(profileForm("Warteschlange", changedEmail), "password", password, "is_active", "on", "form_version", version))
	}))
	s.exec(t, "DELETE FROM users WHERE email LIKE 'warteschlange%@example.org'")
}
