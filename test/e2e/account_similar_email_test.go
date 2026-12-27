//go:build e2e

package e2e

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/linktoken"
	"respawn/internal/mail/mailtest"
)

// Adressen mit Buchstaben, die nur aussehen wie ein anderer (#245): Das Kelvin-Zeichen (U+212A) sieht aus wie ein K, für einen Mailserver
// ist es ein anderes Postfach. PostgreSQL und Keycloak machen daraus beim Kleinschreiben aber ein k. Neue Adressen damit lehnt
// jedes Formular ab, ein Konto aus der Zeit davor bleibt benutzbar. Alle elf Zeichen prüft der Unit-Test in internal/auth.

// kelvinSign ist das Zeichen, mit dem die Tests arbeiten; kelvinMessage ist die Meldung dazu.
const (
	kelvinSign    = "\u212A"
	kelvinMessage = "Das Zeichen „" + kelvinSign + "“ geht in E-Mail-Adressen nicht."
)

// testSimilarEmail prüft die Formulare und das vorhandene Konto.
func (s *suite) testSimilarEmail(t *testing.T) {
	s.testSimilarEmailRefused(t)
	s.testSimilarEmailExisting(t)
}

// testSimilarEmailRefused prüft jedes Formular mit einer Adresse. Die Gegenprobe mit Umlaut, ß und Großbuchstaben geht durch.
func (s *suite) testSimilarEmailRefused(t *testing.T) {
	const refusedEmail, allowedEmail = "aehnlich-" + kelvinSign + "@example.org", "Ähnlich-Straße-GROSS@example.org"
	withPassword := func(form url.Values) url.Values {
		return withValues(form, "password", "passwort123", "password_confirm", "passwort123", "is_active", "on")
	}
	created := func() string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE nickname LIKE 'Aehnlich%' OR email LIKE '%'||$1||'%'", kelvinSign)
	}

	registered := s.newClient(t).register(t, withPassword(profileForm("Aehnlich1", refusedEmail)))
	s.check(t, "Registrieren mit Kelvin-Zeichen: Feldfehler, kein Konto", "422|1|0", registered.code()+"|"+has(registered.Body, kelvinMessage)+"|"+created())
	byAdmin := s.adminClient.postHTMX(t, "/admin/users", withPassword(profileForm("Aehnlich2", refusedEmail)))
	s.check(t, "Nutzer anlegen: ebenso", "200|1|0", byAdmin.code()+"|"+has(byAdmin.Body, kelvinMessage)+"|"+created())
	sponsor := s.adminClient.postHTMX(t, "/management/sponsors", formValues("name", "Aehnlich Sponsor", "email", refusedEmail))
	s.check(t, "Sponsor anlegen: ebenso", "200|1|0", sponsor.code()+"|"+has(sponsor.Body, kelvinMessage)+"|"+
		s.queryText(t, "SELECT count(*) FROM sponsors WHERE name = 'Aehnlich Sponsor'"))

	// Leerzeichen um die Adresse zählen nicht, in beiden Feldern
	s.newClient(t).register(t, withPassword(withValues(profileForm("Aehnlich3", " "+allowedEmail), "email_confirm", allowedEmail+"  ")))
	s.check(t, "Registrieren mit Umlaut, ß, Großbuchstaben und Leerzeichen um die Adresse: Konto entsteht", "1",
		s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", allowedEmail))
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", allowedEmail)
	requireID(t, "Konto mit Umlaut, ß und Großbuchstaben", userID)
	owner := s.loginPlayer(t, allowedEmail)
	own := owner.postHTMX(t, "/account/email", formValues("email", refusedEmail, "email_confirm", refusedEmail, "current_password", "passwort123"))
	s.check(t, "Eigene Adresse ändern: Feldfehler, nichts geändert", "200|1|"+allowedEmail, own.code()+"|"+has(own.Body, kelvinMessage)+"|"+
		s.queryText(t, "SELECT email FROM users WHERE id = $1", userID))
	changed := s.adminClient.saveLoaded(t, "/admin/users/"+userID, withValues(profileForm("Aehnlich3", refusedEmail), "is_active", "on"))
	s.check(t, "Nutzer ändern: ebenso", "200|1|"+allowedEmail, changed.code()+"|"+has(changed.Body, kelvinMessage)+"|"+
		s.queryText(t, "SELECT email FROM users WHERE id = $1", userID))
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}

// testSimilarEmailExisting prüft ein Konto aus der Zeit vor der Prüfung: Es meldet sich an und speichert alles andere, ohne dass
// die Adresse stört. Beim eigenen Konto zeigt die Nutzerverwaltung das Feld gar nicht, ein Fehler dort bliebe unsichtbar.
func (s *suite) testSimilarEmailExisting(t *testing.T) {
	const oldEmail = "altbestand-" + kelvinSign + "@example.org"
	s.registerPlayer(t, "Altbestand", "altbestand@example.org")
	userID := s.queryText(t, "SELECT id FROM users WHERE email = 'altbestand@example.org'")
	requireID(t, "Konto Altbestand", userID)
	defer s.exec(t, "DELETE FROM users WHERE id = $1", userID)
	s.exec(t, "UPDATE users SET email = $2, email_confirmed_at = now() WHERE id = $1", userID, oldEmail)
	state := func() string {
		return s.queryText(t, "SELECT nickname || ' ' || city || ' ' || (email = $2)::text || ' ' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1",
			userID, oldEmail)
	}
	inCity := func(nickname, city string, changes ...string) url.Values {
		form := withValues(profileForm(nickname, oldEmail), changes...)
		form.Set("city", city)
		return form
	}

	owner := s.newClient(t)
	s.check(t, "Vorhandene Adresse mit Kelvin-Zeichen: Login", "303", owner.post(t, "/login", formValues("email", oldEmail, "password", "passwort123")).code())
	s.check(t, "… Profil speichern", "303|Altbestand Bremen true true", owner.post(t, "/account/profile", inCity("Altbestand", "Bremen")).code()+"|"+state())
	userPath := "/admin/users/" + userID
	s.check(t, "… die Orga speichert", "303|Altbestand Hannover true true",
		s.adminClient.saveLoadedPage(t, userPath, inCity("Altbestand", "Hannover", "is_active", "on")).code()+"|"+state())
	refused := s.adminClient.saveLoadedPage(t, userPath, inCity("Altbestand", "", "is_active", "on"))
	s.check(t, "… nur die leere Stadt wird beanstandet", "422|0", refused.code()+"|"+has(refused.Body, kelvinMessage))

	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT $1::bigint, id FROM roles WHERE is_superuser ON CONFLICT DO NOTHING", userID)
	s.check(t, "… als Administrator das eigene Konto in der Nutzerverwaltung", "303|Altbestand Kiel true true",
		owner.saveLoadedPage(t, userPath, inCity("Altbestand", "Kiel")).code()+"|"+state())
}

// testSimilarEmailCorrected berichtigt so eine Adresse: Bewiesen war das andere Postfach, die Bestätigung und jeder offene Link gelten
// also nicht mehr. Läuft bei der E-Mail-Bestätigung, waitForMails wartet auf Mails.
func (s *suite) testSimilarEmailCorrected(t *testing.T, waitForMails func(recipient string, count int) []mailtest.Message) {
	for number, way := range []struct {
		name string
		// save ändert die Adresse und liefert „ok“, wenn sie gespeichert ist; owner ist der Client des Kontos
		save func(owner *client, userID, nickname, email string) string
		// mailCount ist die Zahl der Mails an die alte Adresse: Nur die eigene Änderung meldet sie
		mailCount int
	}{
		{"unter „Mein Konto“", func(owner *client, _, _, email string) string {
			answer := owner.postHTMX(t, "/account/email", formValues("email", email, "email_confirm", email, "current_password", "passwort123"))
			return has(answer.header("HX-Trigger"), "E-Mail-Adresse ge")
		}, 1},
		{"in der Nutzerverwaltung", func(_ *client, userID, nickname, email string) string {
			answer := s.adminClient.saveLoaded(t, "/admin/users/"+userID, withValues(profileForm(nickname, email), "is_active", "on"))
			return has(answer.header("HX-Trigger"), "gespeichert")
		}, 0},
	} {
		nickname := "Berichtigt" + strconv.Itoa(number)
		newEmail := "berichtigt-k" + strconv.Itoa(number) + "@example.org"
		oldEmail := strings.Replace(newEmail, "k", kelvinSign, 1)
		s.registerPlayer(t, nickname, newEmail)
		userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", newEmail)
		requireID(t, nickname, userID)
		s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", userID, oldEmail)
		owner := s.loginPlayer(t, oldEmail)
		shownEmail := shownUnconfirmedEmail(s.adminClient.get(t, "/admin/users/"+userID).Body)
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", userID)
		resetToken, confirmToken := s.openResetLink(t, userID, "", oldEmail), s.openConfirmationLink(t, userID, oldEmail)
		isConfirmed := func() string {
			return s.queryText(t, "SELECT email || ' ' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", userID)
		}
		linkCodes := func() string {
			return s.anonymous.get(t, "/account/reset-password?token="+resetToken).code() + "|" + s.anonymous.get(t, "/account/confirm-email?token="+confirmToken).code()
		}

		s.check(t, "Adresse mit Kelvin-Zeichen, vorher: bestätigt, beide Links offen", oldEmail+" true|200|200", isConfirmed()+"|"+linkCodes())
		s.check(t, "… "+way.name+" berichtigt: gespeichert, nicht mehr bestätigt", "1|"+newEmail+" false", way.save(owner, userID, nickname, newEmail)+"|"+isConfirmed())
		s.check(t, "… beide Links gelten nicht mehr", "409|409", linkCodes())
		s.check(t, "… auch nicht beim Einlösen", "409|409|"+newEmail+" false", s.anonymous.post(t, "/account/reset-password",
			formValues("token", resetToken, "password", "neuespw123", "password_confirm", "neuespw123")).code()+"|"+
			s.anonymous.post(t, "/account/confirm-email", formValues("token", confirmToken)).code()+"|"+isConfirmed())
		s.check(t, "… „Als bestätigt markieren“ auf einer Seite von vorher: 409, nichts bestätigt", oldEmail+"|409|"+newEmail+" false",
			shownEmail+"|"+s.adminClient.postHTMX(t, "/admin/users/"+userID+"/email-confirmed", formValues("email", shownEmail)).code()+"|"+isConfirmed())
		s.check(t, "… Mails an die alte Adresse", strconv.Itoa(way.mailCount), strconv.Itoa(len(waitForMails(oldEmail, way.mailCount))))
		s.exec(t, "DELETE FROM users WHERE id = $1", userID)
	}

	// Das große ẞ und vier Digraphen haben in PostgreSQL auch einen passenden Großbuchstaben, sie brauchen eine eigene Bedingung
	const sharpEmail, normalEmail = "stra\u1E9Ee-berichtigt@example.org", "straße-berichtigt@example.org"
	s.registerPlayer(t, "Berichtigt-Eszett", normalEmail)
	sharpID := s.queryText(t, "SELECT id FROM users WHERE email = $1", normalEmail)
	requireID(t, "Konto mit ß", sharpID)
	s.exec(t, "UPDATE users SET email = $2, email_confirmed_at = now() WHERE id = $1", sharpID, sharpEmail)
	for _, step := range []struct{ name, email, want string }{
		{"unverändert gespeichert: bleibt bestätigt", sharpEmail, "1|" + sharpEmail + " true"},
		{"auf ß berichtigt: nicht mehr bestätigt", normalEmail, "1|" + normalEmail + " false"},
	} {
		saved := s.adminClient.saveLoaded(t, "/admin/users/"+sharpID, withValues(profileForm("Berichtigt-Eszett", step.email), "is_active", "on"))
		s.check(t, "Adresse mit großem ẞ, "+step.name, step.want, has(saved.header("HX-Trigger"), "gespeichert")+"|"+
			s.queryText(t, "SELECT email || ' ' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", sharpID))
	}
	s.exec(t, "DELETE FROM users WHERE id = $1", sharpID)

	// Gegenprobe: Groß- und Kleinschreibung nimmt auch mit Umlauten keine Bestätigung weg
	const smallEmail, capitalEmail = "ümlaut-straße@example.org", "ÜMLAUT-Straße@Example.org"
	s.registerPlayer(t, "Umlautadresse", smallEmail)
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", smallEmail)
	requireID(t, "Konto mit Umlaut", userID)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", userID)
	saved := s.adminClient.saveLoaded(t, "/admin/users/"+userID, withValues(profileForm("Umlautadresse", capitalEmail), "is_active", "on"))
	s.check(t, "Nur Groß- und Kleinschreibung geändert, mit Umlaut und ß: bleibt bestätigt", "1|"+capitalEmail+" true", has(saved.header("HX-Trigger"), "gespeichert")+"|"+
		s.queryText(t, "SELECT email || ' ' || (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", userID))
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}

// openConfirmationLink öffnet einen Bestätigungslink ohne Mail und liefert den Token.
func (s *suite) openConfirmationLink(t *testing.T, userID, email string) string {
	t.Helper()
	token, tokenHash, err := linktoken.New()
	if err != nil {
		t.Fatalf("token erzeugen: %v", err)
	}
	s.exec(t, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, expires_at)
		VALUES ($1, $2, $3, 'registration', now() + interval '1 hour')`, tokenHash, userID, email)
	return token
}
