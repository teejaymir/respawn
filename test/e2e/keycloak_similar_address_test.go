//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Die Suche in Keycloak und lower() in PostgreSQL setzen das Kelvin-Zeichen (U+212A) und k gleich. Es
// sind aber zwei Postfächer: Wer das eine bewiesen hat, darf nicht mit dem Keycloak-Konto des anderen verknüpft werden.

// testSimilarAddress probiert jeden Weg, der ein Team-Mitglied mit einem vorhandenen Keycloak-Konto verknüpft. Läuft nach dem
// Übertragen wie testLinkDuringEmailChange.
func (s *suite) testSimilarAddress(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.exec(t, "DELETE FROM users WHERE lower(email) LIKE '%aehnlich%@example.org'")
	const password, keycloakPassword = "passwort123", "in-keycloak1"
	run := func(action string) response {
		return s.adminClient.postHTMX(t, "/admin/settings/keycloak/"+action, nil)
	}
	refused := func(member *movingMember, report response) string {
		return report.code() + "|" + has(report.Body, member.email+" – E-Mail-Adresse in Keycloak nicht bestätigt")
	}

	for number, way := range []struct {
		name, want string
		link       func(member *movingMember) string
	}{
		{"Login", "303", func(member *movingMember) string { return member.login(t, password) }},
		{"Speichern in der Nutzerverwaltung", "", func(member *movingMember) string { member.saveAsAdmin(t, ""); return "" }},
		{"Übertragen", "200|1", func(member *movingMember) string { return refused(member, run("transfer")) }},
		{"Übernehmen", "200|1", func(member *movingMember) string { return refused(member, run("import")) }},
	} {
		member := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KelvinAehnlich%d", number), true)
		foreignEmail := member.email
		member.email = strings.Replace(foreignEmail, "k", "\u212a", 1)
		s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", member.id, member.email)
		subject := fake.AddUser(keycloaktest.User{Email: foreignEmail, IsEmailVerified: true})
		result := way.link(member)
		foreignUser, _ := fake.User(subject)
		s.check(t, way.name+", nur ähnliche Adresse in Keycloak: nicht verknüpft, das fremde Konto bleibt gesperrt und ohne Passwort",
			way.want+"|false||false", result+"|"+s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text FROM users WHERE id = $1", member.id)+
				fmt.Sprintf("|%s|%t", foreignUser.Password, foreignUser.IsEnabled))
		s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
	}

	// ---------- Umgekehrt: Der Keycloak-Nutzer meldet sich an, das ähnliche Respawn-Konto hat kein Passwort ----------
	target := s.newMovingMember(t, fake, teamRoleID, "KelvinAehnlichOhne", true)
	s.exec(t, "UPDATE users SET email = $2, password_hash = NULL WHERE id = $1", target.id, strings.Replace(target.email, "k", "\u212a", 1))
	fake.AddUser(keycloaktest.User{Email: target.email, Password: keycloakPassword, IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Login eines Keycloak-Nutzers, nur ähnliche Adresse hier: abgelehnt, das fremde Konto wird nicht verknüpft", "401|false",
		target.login(t, keycloakPassword)+"|"+s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text FROM users WHERE id = $1", target.id))

	// ---------- Umgekehrt: der Passwort-Link des Keycloak-Nutzers ----------
	defer s.removeReturningMembers(t)
	for number, similar := range []struct{ name, sql string }{
		{"Team-Mitglied ohne Passwort", "UPDATE users SET email = $2, password_hash = NULL WHERE id = $1"},
		{"Team-Mitglied mit Passwort", "UPDATE users SET email = $2 WHERE id = $1"},
		{"Teilnehmer", "WITH roles_removed AS (DELETE FROM user_roles WHERE user_id = $1) UPDATE users SET email = $2 WHERE id = $1"},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuAehnlich%d", number), true, true)
		_, token := member.openLinks(t)
		s.exec(t, similar.sql, member.id, strings.Replace(member.email, "k", "\u212a", 1))
		before := member.stored(t)
		result := countPasswordResets(fake, nil, func() string { return codeAndMessage(member.redeem(t, token), resetForbiddenMessage) })
		s.check(t, "Link eines Keycloak-Nutzers, nur ähnliche Adresse hier ("+similar.name+"): abgelehnt, hier und dort nichts geändert",
			"403|1|0|"+returnerKeycloakPassword+"|true", fmt.Sprintf("%s|%s|%t", result, member.passwordInKeycloak(), member.stored(t) == before))
	}

	// ---------- Gegenprobe: Groß- und Kleinschreibung zählt weiter nicht, auch bei Umlauten ----------
	for number, email := range []string{"KELVINAehnlichGross@Example.org", "Ümlaut-Aehnlich@Example.org"} {
		same := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KelvinAehnlichGross%d", number), true)
		same.email = email
		s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", same.id, email)
		fake.AddUser(keycloaktest.User{Email: strings.ToLower(email), IsEnabled: true, IsEmailVerified: true})
		run("transfer")
		s.check(t, "Dieselbe Adresse, anders geschrieben ("+email+"): verknüpft", "true|true||true", same.state(t))
		s.exec(t, "DELETE FROM users WHERE id = $1", same.id)
	}
	passwordless := s.newMovingMember(t, fake, teamRoleID, "KelvinAehnlichOhneGross", true)
	passwordless.email = "Ümlaut-Aehnlich-Ohne@Example.org"
	s.exec(t, "UPDATE users SET email = $2, password_hash = NULL WHERE id = $1", passwordless.id, passwordless.email)
	fake.AddUser(keycloaktest.User{Email: strings.ToLower(passwordless.email), Password: keycloakPassword, IsEnabled: true, IsEmailVerified: true})
	s.check(t, "Großer Umlaut, kein Passwort hier: Der Login mit dem aus Keycloak verknüpft", "303|true|false|"+keycloakPassword+"|true",
		passwordless.login(t, keycloakPassword)+"|"+passwordless.state(t))
}

// testLongSAddress prüft das lange ſ (U+017F). Keycloak speichert es, wie es ist, eine Berichtigung zu s muss dort also ankommen, und bestätigt ist
// die neue Adresse dann nicht. Läuft in testKeycloakVerifiedEmail, ohne Abgleich und ohne lokale Kopien.
func (s *suite) testLongSAddress(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const longS = "\u017F"
	newMember := func(nickname string) (member *verifiedEmailMember, email, longEmail string) {
		member = s.newVerifiedEmailMember(t, fake, teamRoleID, nickname)
		return member, member.email, strings.Replace(member.email, "s", longS, 1)
	}
	// store setzt die Adressen hier und in Keycloak, beide bestätigt
	store := func(member *verifiedEmailMember, hereEmail, keycloakEmail string) {
		s.exec(t, "UPDATE users SET email = $2, email_confirmed_at = now() WHERE id = $1", member.id, hereEmail)
		fake.SetEmail(member.subject, keycloakEmail)
		fake.SetEmailVerified(member.subject, true)
	}

	member, email, longEmail := newMember("KcBestaetigt-LangesS")
	store(member, longEmail, longEmail)
	s.check(t, "Langes ſ berichtigt: neue Adresse auch in Keycloak, beide unbestätigt, Login klappt", "1|"+email+" false|"+email+" false|303",
		has(member.saveAsAdmin(t, email, "").header("HX-Trigger"), "gespeichert")+"|"+member.state(t)+"|"+member.login(t, email))

	// Das Kelvin-Zeichen speichert Keycloak immer als k. Dort ändert sich an der Adresse also nichts, bewiesen war aber das andere Postfach
	store(member, strings.Replace(email, "k", kelvinSign, 1), email)
	s.check(t, "Kelvin-Zeichen zu k berichtigt: auch in Keycloak unbestätigt", "1|"+email+" false|"+email+" false",
		has(member.saveAsAdmin(t, email, "").header("HX-Trigger"), "gespeichert")+"|"+member.state(t))

	// Zwei Tabs berichtigen sie gleichzeitig, und Keycloak lehnt das Passwort des einen ab. Was es vorher als bestätigt hatte, zählt nicht mehr
	store(member, strings.Replace(email, "k", kelvinSign, 1), email)
	otherTab := ""
	fake.SetMinimumPasswordLength(20)
	fake.BeforePasswordReset(func() { otherTab = has(member.saveAsAdmin(t, email, "").header("HX-Trigger"), "gespeichert") })
	refusedTab := member.saveAsAdmin(t, email, "neuespw123")
	fake.BeforePasswordReset(nil)
	fake.SetMinimumPasswordLength(0)
	s.check(t, "… in zwei Tabs, im einen lehnt Keycloak das Passwort ab: bleibt auf beiden Seiten unbestätigt", "1|1|"+email+" false|"+email+" false",
		otherTab+"|"+has(refusedTab.Body, "von Keycloak abgelehnt")+"|"+member.state(t))

	store(member, longEmail, email)
	s.check(t, "Nur in Keycloak berichtigt: Der Login übernimmt die Adresse", "303|"+email+" true|"+email+" true", member.login(t, email)+"|"+member.state(t))

	// Scheitert das Speichern am Passwort, geht die Adresse von hier zurück. Dass die andere dort bestätigt war, zählt nicht
	store(member, email, longEmail)
	s.exec(t, "UPDATE users SET email_confirmed_at = NULL WHERE id = $1", member.id)
	fake.SetMinimumPasswordLength(20)
	refused := member.saveAsAdmin(t, "kcbestaetigt-anders@example.org", "neuespw123")
	fake.SetMinimumPasswordLength(0)
	s.check(t, "Passwort abgelehnt, in Keycloak stand das lange ſ bestätigt: unbestätigt zurück", "1|"+email+" false|"+email+" false",
		has(refused.Body, "von Keycloak abgelehnt")+"|"+member.state(t))

	// Der Passwort-Link eines Keycloak-Nutzers beweist nur die Adresse, an die er ging
	returner := s.newReturningMember(t, fake, teamRoleID, "KcNeuLangesS", true, true)
	defer s.removeReturningMembers(t)
	token := s.openResetLink(t, "", returner.subject, strings.Replace(returner.email, "s", longS, 1))
	s.check(t, "Link an das lange ſ, in Keycloak steht inzwischen s: abgelehnt, Passwort dort unverändert", "403|1|"+returnerKeycloakPassword,
		codeAndMessage(returner.redeem(t, token), resetForbiddenMessage)+"|"+returner.passwordInKeycloak())

	// Der volle Lauf gleicht das lange ſ an, das Kelvin-Zeichen lässt er in Ruhe: Keycloak speichert es immer als k
	s.saveKeycloakSyncSettings(t, fake, true)
	defer s.saveKeycloakSyncSettings(t, fake, false)
	synchronize := func() int {
		before := fake.UserUpdateRequests()
		s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
		return fake.UserUpdateRequests() - before
	}
	store(member, email, longEmail)
	synchronize()
	s.check(t, "Voller Lauf: gleicht die Adresse an", email+" true|"+email+" true", member.state(t))
	updatesOfOthers := synchronize() // ein Konto früherer Tests, das Keycloak in jedem Lauf ablehnt
	kelvinEmail := strings.Replace(email, "k", kelvinSign, 1)
	store(member, kelvinEmail, email)
	s.check(t, "… mit Kelvin-Zeichen hier und k dort: nichts zu ändern", fmt.Sprintf("%d|%s true|%s true", updatesOfOthers, email, kelvinEmail),
		fmt.Sprint(synchronize())+"|"+member.state(t))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
}
