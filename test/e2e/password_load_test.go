//go:build e2e

package e2e

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/keycloak/keycloaktest"
)

// passwordBusyMessage ist der Anfang der Meldung, wenn der Server gerade zu viele Passwörter auf einmal prüft.
const passwordBusyMessage = "Gerade melden sich sehr viele Personen gleichzeitig an."

// whileBusy führt action aus, während alle Plätze für bcrypt belegt sind, und liefert die Antwort als
// "503|1": Statuscode und ob die Meldung dabeisteht.
func whileBusy(action func() response) string {
	release := auth.OccupyPasswordChecks(20 * time.Millisecond)
	defer release()
	answer := action()
	return answer.code() + "|" + has(answer.Body, passwordBusyMessage)
}

// testPasswordChecksBusy prüft, was unter Volllast passiert: Jeder Weg, der ein Passwort prüft oder hasht, antwortet
// mit 503 statt mit 500, ändert nichts und verrät nicht, ob es die Adresse gibt. Danach geht derselbe Weg wieder.
func (s *suite) testPasswordChecksBusy(t *testing.T) {
	admin := s.adminClient
	const email, password = "volllast@example.org", "passwort123"
	s.registerPlayer(t, "Volllast", email)
	player := s.loginPlayer(t, email)
	playerID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
	requireID(t, "Konto volllast", playerID)
	storedHash := func() string { return s.queryText(t, "SELECT password_hash FROM users WHERE id=$1", playerID) }
	hashBefore := storedHash()
	login := func(email, password string) response {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", password))
	}

	// ---------- Login ----------
	s.check(t, "Volllast: Login mit richtigem Passwort → 503", "503|1", whileBusy(func() response { return login(email, password) }))
	s.check(t, "… unbekannte Adresse antwortet gleich", "503|1",
		whileBusy(func() response { return login("niemand-volllast@example.org", password) }))
	for range 6 {
		whileBusy(func() response { return login(email, "falsch1234") })
	}
	s.check(t, "… zählt nicht als Fehlversuch, danach geht der Login", "303", login(email, password).code())

	// ---------- Registrierung ----------
	const clientAddress = "203.0.113.61"
	registration := withValues(profileForm("Volllast Neu", "volllast-neu@example.org"), "password", password, "password_confirm", password)
	register := func() response { return s.newClient(t).registerFrom(t, clientAddress, registration) }
	for range 11 {
		if answer := whileBusy(register); answer != "503|1" {
			s.check(t, "Volllast: Registrieren → 503", "503|1", answer)
			break
		}
	}
	s.check(t, "Volllast: elf abgewiesene Registrierungen verbrauchen die Grenze je Anschluss nicht", "303", register().code())

	// Vergebene Werte brauchen keinen Platz: Sonst hielte jeder Versuch mit einer bekannten Adresse den Server auf
	for _, taken := range []struct{ nickname, email, message string }{
		{"Volllast Frei", strings.ToUpper(email), "Diese E-Mail-Adresse wird bereits verwendet."},
		{"VOLLLAST", "volllast-frei@example.org", "Dieser Nickname ist bereits vergeben."},
	} {
		form := withValues(profileForm(taken.nickname, taken.email), "password", password, "password_confirm", password, "is_active", "on")
		describe := func(answer response) string { return answer.code() + "|" + has(answer.Body, taken.message) }
		var registered, created response
		whileBusy(func() response { registered = s.newClient(t).registerFrom(t, clientAddress, form); return registered })
		whileBusy(func() response { created = admin.post(t, "/admin/users", form); return created })
		s.check(t, "Volllast: Registrieren und Anlegen mit vergebenem Wert → Feldfehler ohne Hashen, "+taken.message, "422|1 422|1",
			describe(registered)+" "+describe(created))
	}

	// ---------- Passwort ändern und Nutzerverwaltung ----------
	s.check(t, "Volllast: eigenes Passwort ändern → 503", "503|1", whileBusy(func() response {
		return player.post(t, "/account/password", formValues("current_password", password, "password", "neuespw123", "password_confirm", "neuespw123"))
	}))
	s.check(t, "Volllast: Admin legt Nutzer an → 503", "503|1", whileBusy(func() response {
		return admin.post(t, "/admin/users", withValues(profileForm("Volllast Admin", "volllast-admin@example.org"), "password", password, "is_active", "on"))
	}))
	s.check(t, "… kein Konto", "0", s.queryText(t, "SELECT count(*) FROM users WHERE email='volllast-admin@example.org'"))
	s.check(t, "Volllast: Admin setzt Passwort und Nickname → 503", "503|1", whileBusy(func() response {
		return admin.saveLoadedPage(t, "/admin/users/"+playerID, withValues(profileForm("Volllast Anders", email), "password", "neuespw123", "is_active", "on"))
	}))
	s.check(t, "… nichts davon gespeichert", hashBefore+"|Volllast", storedHash()+"|"+s.queryText(t, "SELECT nickname FROM users WHERE id=$1", playerID))
	s.exec(t, "DELETE FROM users WHERE email LIKE 'volllast%@example.org'")
}

// testKeycloakPasswordChecksBusy prüft dasselbe für verknüpfte Konten mit lokaler Kopie: Der Server hasht, bevor er
// Keycloak ändert. Sonst stünde dort schon das neue Passwort, während die Antwort „bitte noch einmal“ heißt. Ein
// Login, den Keycloak bestätigt hat, scheitert nicht daran, dass die Kopie nicht aufgefrischt werden kann.
func (s *suite) testKeycloakPasswordChecksBusy(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	admin := s.adminClient
	const email, password, newPassword = "kc-volllast@example.org", "passwort123", "neuespw123"
	s.saveKeycloakSettings(t, fake, true, true)
	defer s.saveKeycloakSettings(t, fake, true, false)
	userForm := func(nickname, email, password string) url.Values {
		return withValues(profileForm(nickname, email), "password", password, "is_active", "on", "roles", teamRoleID)
	}
	s.check(t, "Vorbereitung: kc-volllast", "303", admin.post(t, "/admin/users", userForm("KcVolllast", email, password)).code())
	userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
	requireID(t, "Konto kc-volllast", userID)
	member := s.loginPlayer(t, email)
	inKeycloak := func(email string) string {
		user, isFound := fakeUserByEmail(fake, email)
		if !isFound {
			return "fehlt"
		}
		return user.Password
	}

	s.check(t, "Volllast: Admin legt Team-Mitglied an → 503, nichts in Keycloak", "503|1|fehlt", whileBusy(func() response {
		return admin.post(t, "/admin/users", userForm("KcVolllast2", "kc-volllast2@example.org", password))
	})+"|"+inKeycloak("kc-volllast2@example.org"))
	s.check(t, "Volllast: eigenes Passwort ändern → 503, in Keycloak unverändert", "503|1|"+password, whileBusy(func() response {
		return member.post(t, "/account/password", formValues("current_password", password, "password", newPassword, "password_confirm", newPassword))
	})+"|"+inKeycloak(email))
	s.check(t, "Volllast: Admin setzt Passwort und Adresse → 503, in Keycloak beides unverändert", "503|1|"+password+"|fehlt",
		whileBusy(func() response {
			return admin.saveLoadedPage(t, "/admin/users/"+userID, userForm("KcVolllast", "kc-volllast-neu@example.org", newPassword))
		})+"|"+inKeycloak(email)+"|"+inKeycloak("kc-volllast-neu@example.org"))
	s.check(t, "Volllast: Login mit Kopie klappt, Keycloak hat ihn bestätigt", "303|0", whileBusy(func() response {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", inKeycloak(email)))
	}))
	s.check(t, "… mit Warnung im Log", "1", boolText(strings.Contains(appLog.String(), `level=WARN msg="refreshing the local password copy failed" user_id=`+userID)))

	// Eine vergebene LAN-Card fällt auf, bevor in Keycloak ein Konto entsteht
	s.exec(t, "UPDATE users SET lan_card_id = '0004199999' WHERE id=$1", userID)
	takenCard := admin.post(t, "/admin/users", withValues(userForm("KcVolllast3", "kc-volllast3@example.org", password), "lan_card_id", "0004199999"))
	s.check(t, "Admin legt Team-Mitglied mit vergebener LAN-Card an → Feldfehler, nichts in Keycloak", "422|1|fehlt",
		takenCard.code()+"|"+has(takenCard.Body, "Diese LAN-Card ist bereits einem anderen Konto zugeordnet.")+"|"+inKeycloak("kc-volllast3@example.org"))
	s.exec(t, "DELETE FROM users WHERE id=$1", userID)

	// Macht eine Standardrolle jedes neue Konto zum Team-Mitglied, bekommt es kein lokales Passwort: Der Server hasht nicht
	const newEmail = "kc-volllast-neu-im-team@example.org"
	fake.AddUser(keycloaktest.User{Email: newEmail, Password: password, FirstName: "Vera", LastName: "Voll", IsEnabled: true, IsEmailVerified: true})
	s.exec(t, "UPDATE roles SET is_default = true WHERE id=$1", teamRoleID)
	s.check(t, "Volllast: erster Login eines Keycloak-Nutzers, der ins Team kommt, braucht keinen Platz", "303|0", whileBusy(func() response {
		return s.newClient(t).post(t, "/login", formValues("email", newEmail, "password", password))
	}))
	s.exec(t, "UPDATE roles SET is_default = false WHERE id=$1", teamRoleID)
	s.check(t, "… verknüpft, ohne lokales Passwort", "1", s.queryText(t,
		"SELECT count(*) FROM users WHERE email=$1 AND keycloak_subject IS NOT NULL AND password_hash IS NULL", newEmail))
	s.exec(t, "DELETE FROM users WHERE email=$1", newEmail)
}
