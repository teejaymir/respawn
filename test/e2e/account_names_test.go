//go:build e2e

package e2e

import "testing"

// testNamesWithInvisibleCharacters prüft Namen, Adressen und Rollennamen mit Zeichen, die PostgreSQL ablehnt (früher
// ein 500), und mit solchen, die niemand sieht (früher ein zweiter gleich aussehender Name). Ein Konto aus der Zeit
// davor kommt weiter hinein und lässt sich sperren.
func (s *suite) testNamesWithInvisibleCharacters(t *testing.T) {
	admin := s.adminClient
	withPassword := func(nickname, email string) []string {
		return []string{"nickname", nickname, "email", email, "email_confirm", email, "password", "passwort123", "password_confirm", "passwort123"}
	}

	// ---------- Registrierung und Mein Konto ----------
	for _, testCase := range []struct{ name, nickname, email string }{
		{"NUL im Nickname", "Zeichen\x00", "zeichen1@example.org"},
		{"Leerzeichen ohne Breite im Nickname", "Lisa\u200B Muster", "zeichen2@example.org"},
		{"Zeilentrenner in der Adresse", "Zeichen3", "zei\u2028chen3@example.org"},
	} {
		refused := s.newClient(t).register(t, withValues(profileForm(testCase.nickname, testCase.email), withPassword(testCase.nickname, testCase.email)...))
		s.check(t, "Registrieren, "+testCase.name+": Feldfehler", "422|1", refused.code()+"|"+has(refused.Body, invalidCharactersMessage))
	}
	s.check(t, "… kein Konto", "0", s.queryText(t, "SELECT count(*) FROM users WHERE email LIKE 'zei%'"))
	brokenStreetForm := profileForm("Gast Gustav", "gast@example.org")
	brokenStreetForm.Set("street", "Hauptstraße \xff1")
	brokenStreet := s.gastClient.post(t, "/account/profile", brokenStreetForm)
	s.check(t, "Mein Konto, kaputtes UTF-8 in der Straße: Feldfehler", "422|1", brokenStreet.code()+"|"+has(brokenStreet.Body, invalidCharactersMessage))

	// ---------- Adresse beim Login ----------
	unknown := s.newClient(t).post(t, "/login", formValues("email", "gast\x00@example.org", "password", "passwort123"))
	s.check(t, "Login, nicht speicherbare Adresse: wie unbekannt", "401|1", unknown.code()+"|"+has(unknown.Body, "E-Mail-Adresse oder Passwort ist falsch."))

	// ---------- Rollen ----------
	for name, form := range map[string][]string{
		"unsichtbares Zeichen im Namen": {"name", "Or\u200Bga", "color", "#336699"},
		"NUL in der Beschreibung":       {"name", "Zeichenrolle", "color", "#336699", "description", "a\x00b"},
	} {
		refused := admin.post(t, "/admin/roles", formValues(form...))
		s.check(t, "Rolle anlegen, "+name+": Feldfehler", "422|1", refused.code()+"|"+has(refused.Body, invalidCharactersMessage))
	}

	// ---------- Konto aus der Zeit davor ----------
	s.registerPlayer(t, "Altname", "altname@example.org")
	s.exec(t, "UPDATE users SET nickname=$1 WHERE email='altname@example.org'", "Alt\u200Bname")
	oldNameID := s.queryText(t, "SELECT id FROM users WHERE email='altname@example.org'")
	requireID(t, "Konto altname", oldNameID)
	oldName := s.newClient(t)
	login := formValues("email", "altname@example.org", "password", "passwort123")
	s.check(t, "Alter Nickname: Login geht weiter", "303", oldName.post(t, "/login", login).code())
	oldProfile := profileForm("Alt\u200Bname", "altname@example.org")
	oldProfile.Set("city", "Bremen")
	refused := oldName.post(t, "/account/profile", oldProfile)
	s.check(t, "… beim nächsten Speichern des Profils beanstandet", "422|1", refused.code()+"|"+has(refused.Body, invalidCharactersMessage))
	unchanged := profileForm("Alt\u200Bname", "altname@example.org")
	s.check(t, "… die Orga kann das Konto trotzdem sperren", "303|f",
		admin.saveLoadedPage(t, "/admin/users/"+oldNameID, withValues(unchanged, "roles", s.participantRoleID)).code()+"|"+
			s.queryText(t, "SELECT is_active FROM users WHERE id=$1", oldNameID))
	s.exec(t, "DELETE FROM users WHERE id=$1", oldNameID)
}
