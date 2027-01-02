//go:build e2e

package e2e

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Ein neues Keycloak-Konto gilt dort nur dann als bestätigt, wenn die Adresse hier bestätigt ist (#245). Sonst trüge
// jemand eine fremde Adresse ein, bekäme eine Team-Rolle, und andere Apps hielten ihn für deren Besitzer. Was dann hier bestätigt
// wird, muss dort auch ankommen, wenn es genau beim Anlegen oder während eines Ausfalls geschieht.

// newAccountMember ist ein Team-Mitglied, dessen Keycloak-Konto erst entsteht.
type newAccountMember struct {
	*movingMember
}

// emailState liefert „verknüpft|Adresse und bestätigt in Keycloak|dort eingeschaltet|hier bestätigt“.
func (member *newAccountMember) emailState(t *testing.T) string {
	keycloakUser, isFound := fakeUserByEmail(member.fake, member.email)
	if !isFound {
		return "nicht in Keycloak"
	}
	return member.suite.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text FROM users WHERE id = $1", member.id) +
		fmt.Sprintf("|%s %t|%t|", keycloakUser.Email, keycloakUser.IsEmailVerified, keycloakUser.IsEnabled) +
		member.suite.queryText(t, "SELECT (email_confirmed_at IS NOT NULL)::text FROM users WHERE id = $1", member.id)
}

// path ist die Seite des Kontos in der Nutzerverwaltung.
func (member *newAccountMember) path() string {
	return "/admin/users/" + strconv.FormatInt(member.id, 10)
}

// markConfirmed drückt „Als bestätigt markieren“.
func (member *newAccountMember) markConfirmed(t *testing.T) {
	member.suite.check(t, "„Als bestätigt markieren“: "+member.nickname, member.path(),
		member.suite.markEmailConfirmed(t, strconv.FormatInt(member.id, 10)).header("HX-Redirect"))
}

// removeNewAccountMembers löscht die Konten hier; ihre Keycloak-Nutzer bleiben, jeder Test nimmt eine eigene Adresse.
func (s *suite) removeNewAccountMembers(t *testing.T) {
	s.exec(t, "DELETE FROM users WHERE email LIKE '%kcneukonto%@example.org'")
}

// testNewAccountEmail braucht die Anbindung ohne Abgleich und ohne lokale Kopien: Was hier nicht ankommt, holt niemand nach.
func (s *suite) testNewAccountEmail(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeNewAccountMembers(t)
	newMember := func(nickname string, isConfirmed bool) *newAccountMember {
		return &newAccountMember{s.newMovingMember(t, fake, teamRoleID, "KcNeuKonto"+nickname, isConfirmed)}
	}
	s.testNewAccountWays(t, newMember)
	s.testNewAccountFromForms(t, fake, teamRoleID)
	s.testConfirmedWhileCreated(t, fake, newMember)
	s.testConfirmedDuringOutage(t, fake, newMember)
	s.testReturnUnconfirmed(t, fake, newMember)
	s.testCreationHalfDone(t, fake, teamRoleID)
}

// testNewAccountWays geht die Wege, die für ein vorhandenes Konto eines in Keycloak anlegen.
func (s *suite) testNewAccountWays(t *testing.T, newMember func(nickname string, isConfirmed bool) *newAccountMember) {
	for number, way := range []struct {
		name string
		join func(member *newAccountMember)
	}{
		{"Speichern mit Team-Rolle", func(member *newAccountMember) { member.saveAsAdmin(t, "") }},
		{"Übertragen", func(*newAccountMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }},
		{"Login", func(member *newAccountMember) { member.login(t, "passwort123") }},
	} {
		confirmed := newMember("Ja"+strconv.Itoa(number), true)
		way.join(confirmed)
		s.check(t, way.name+", hier bestätigt: neues Keycloak-Konto bestätigt", "true|"+confirmed.email+" true|true|true", confirmed.emailState(t))

		// Die Person hat ihre Adresse unter „Mein Konto“ gegen eine fremde getauscht und nie bestätigt
		foreign := newMember("Nein"+strconv.Itoa(number), true)
		foreignEmail := "fremd-" + foreign.email
		changed := s.loginLocally(t, foreign, func() response {
			owner := s.loginPlayer(t, foreign.email)
			return owner.postHTMX(t, "/account/email", formValues("email", foreignEmail, "email_confirm", foreignEmail, "current_password", "passwort123"))
		})
		s.check(t, way.name+", vorher: fremde Adresse eingetragen", "200|1", changed.code()+"|"+has(changed.header("HX-Trigger"), "E-Mail-Adresse ge"))
		foreign.email = foreignEmail
		way.join(foreign)
		s.check(t, way.name+", hier unbestätigt: verknüpft, in Keycloak unbestätigt", "true|"+foreignEmail+" false|true|false", foreign.emailState(t))
		s.check(t, "… Login bei Respawn klappt, bestätigt ist dadurch nichts", "303|303|true|"+foreignEmail+" false|true|false",
			foreign.login(t, "passwort123")+"|"+foreign.login(t, "passwort123")+"|"+foreign.emailState(t))
		foreign.markConfirmed(t)
		s.check(t, "… hier bestätigt: in Keycloak auch", "true|"+foreignEmail+" true|true|true", foreign.emailState(t))
	}
}

// loginLocally nimmt dem Mitglied für action die Team-Rolle: Mit ihr zöge das Konto schon beim Login um.
func (s *suite) loginLocally(t *testing.T, member *newAccountMember, action func() response) response {
	t.Helper()
	s.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2::bigint", member.id, member.teamRoleID)
	answer := action()
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2::bigint)", member.id, member.teamRoleID)
	return answer
}

// testNewAccountFromForms prüft Konten, die hier und in Keycloak zugleich entstehen. Bestätigt hat ihre Adresse noch niemand.
func (s *suite) testNewAccountFromForms(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	memberWith := func(nickname, email string) *newAccountMember {
		return &newAccountMember{&movingMember{suite: s, fake: fake, nickname: nickname, email: email, teamRoleID: teamRoleID,
			id: s.lockID(t, "SELECT id FROM users WHERE email = $1", email)}}
	}
	const adminEmail, registeredEmail = "kcneukonto-admin@example.org", "kcneukonto-registriert@example.org"
	s.check(t, "Admin legt ein Team-Mitglied an", "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcNeuKontoAdmin", adminEmail), "is_active", "on", "roles", teamRoleID, "password", "passwort123")).code())
	created := memberWith("KcNeuKontoAdmin", adminEmail)
	s.check(t, "… in Keycloak unbestätigt wie hier, Login klappt", "true|"+adminEmail+" false|true|false|303", created.emailState(t)+"|"+created.login(t, "passwort123"))
	created.markConfirmed(t)
	s.check(t, "… bestätigt: in Keycloak auch", "true|"+adminEmail+" true|true|true", created.emailState(t))

	defaultTeamRoleID := s.createTeamRole(t, "KcNeuKontoStandard", true)
	defer s.deleteRole(t, defaultTeamRoleID)
	s.registerPlayer(t, "KcNeuKontoRegistriert", registeredEmail)
	registered := memberWith("KcNeuKontoRegistriert", registeredEmail)
	s.check(t, "Registrierung mit Team-Standardrolle, ohne Bestätigungspflicht: in Keycloak unbestätigt, Login klappt",
		"true|"+registeredEmail+" false|true|false|303", registered.emailState(t)+"|"+registered.login(t, "passwort123"))
}

// testConfirmedWhileCreated bestätigt die Adresse, nachdem Keycloak das Konto angelegt hat und bevor es hier verknüpft ist. Das Konto wurde vorher
// gelesen, damals war sie unbestätigt.
func (s *suite) testConfirmedWhileCreated(t *testing.T, fake *keycloaktest.Server, newMember func(nickname string, isConfirmed bool) *newAccountMember) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	for number, way := range []struct {
		name string
		join func(member *newAccountMember)
		// isAwaiting: Die Registrierung wartet noch auf die Bestätigung, das Keycloak-Konto entsteht deshalb gesperrt
		isAwaiting bool
	}{
		{"Speichern mit Team-Rolle", func(member *newAccountMember) { member.saveAsAdmin(t, "") }, false},
		{"Login", func(member *newAccountMember) { member.login(t, "passwort123") }, false},
		{"Übertragen einer wartenden Registrierung", func(*newAccountMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }, true},
	} {
		member := newMember("Mitten"+strconv.Itoa(number), false)
		if way.isAwaiting {
			s.exec(t, "UPDATE users SET requires_email_confirmation = true WHERE id = $1", member.id)
		}
		interruption.set(http.MethodPost, "/users", true, func() { member.markConfirmed(t) })
		way.join(member)
		s.check(t, way.name+", währenddessen bestätigt: in Keycloak bestätigt und eingeschaltet", "true|"+member.email+" true|true|true", member.emailState(t))
	}
}

// testConfirmedDuringOutage bestätigt, während Keycloak ausgefallen ist. Der nächste Login holt es nach, aber nur für genau diese Adresse.
func (s *suite) testConfirmedDuringOutage(t *testing.T, fake *keycloaktest.Server, newMember func(nickname string, isConfirmed bool) *newAccountMember) {
	// Beim ersten Login ist das Passwort noch hier, Keycloak lehnt ihn ab, und er zieht es um
	first := newMember("ErsterLogin", false)
	first.saveAsAdmin(t, "")
	fake.SetUnavailable(true)
	first.markConfirmed(t)
	fake.SetUnavailable(false)
	s.check(t, "Beim Bestätigen war Keycloak weg, das Passwort ist noch nicht umgezogen: Der erste Login holt es nach", "303|true|"+first.email+" true|true|true",
		first.login(t, "passwort123")+"|"+first.emailState(t))

	member := newMember("Ausfall", false)
	member.saveAsAdmin(t, "")
	member.login(t, "passwort123") // das Passwort zieht um
	fake.SetUnavailable(true)
	member.markConfirmed(t)
	fake.SetUnavailable(false)
	s.check(t, "Beim Bestätigen war Keycloak weg: nur hier bestätigt", "true|"+member.email+" false|true|true", member.emailState(t))
	s.check(t, "… der nächste Login holt es nach", "303|true|"+member.email+" true|true|true", member.login(t, "passwort123")+"|"+member.emailState(t))

	// Keycloak nimmt den Login an, die Änderung aber nicht: Hereinkommen muss die Person trotzdem
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", member.id)
	fake.SetEmailVerified(subject, false)
	fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodPut && apiPath == "/users/"+subject {
			return http.StatusInternalServerError
		}
		return 0
	})
	loginCode := member.login(t, "passwort123")
	fake.FailAdminRequests(nil)
	s.check(t, "… scheitert das Nachholen: Login klappt trotzdem", "303|true|"+member.email+" false|true|true", loginCode+"|"+member.emailState(t))

	// Bewiesen ist hier das Postfach mit dem Kelvin-Zeichen, in Keycloak steht das andere
	s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", member.id, strings.Replace(member.email, "k", kelvinSign, 1))
	s.check(t, "… hier nur eine ähnliche Adresse: dort bleibt sie unbestätigt", "303|true|"+member.email+" false|true|true",
		member.login(t, "passwort123")+"|"+member.emailState(t))
}

// testReturnUnconfirmed geht den Weg aus dem Wiki („Rückkehr ins Team mit unbestätigter Adresse“): Wer nie bestätigt hat, wird nach dem Austritt nicht von selbst
// wieder verknüpft. Wer vor dem Austritt bestätigt hat, schon.
func (s *suite) testReturnUnconfirmed(t *testing.T, fake *keycloaktest.Server, newMember func(nickname string, isConfirmed bool) *newAccountMember) {
	leave := func(member *newAccountMember) {
		saved := s.adminClient.saveLoaded(t, member.path(), withValues(profileForm(member.nickname, member.email), "is_active", "on"))
		s.check(t, member.nickname+": aus dem Team", "1", has(saved.header("HX-Trigger"), "gespeichert"))
	}
	member := newMember("Rueckkehr", false)
	member.saveAsAdmin(t, "")
	leave(member)
	member.saveAsAdmin(t, "")
	member.markConfirmed(t)
	s.check(t, "Nie bestätigt, ausgetreten, zurück, dann bestätigt: nicht verknüpft, in Keycloak unbestätigt und gesperrt",
		"false|"+member.email+" false|false|true", member.emailState(t))
	s.check(t, "… bei Respawn geht der Login", "303|false", member.login(t, "passwort123")+"|"+strings.Split(member.emailState(t), "|")[0])
	fake.SetEmailVerified(fake.UserIDByEmail(member.email), true)
	member.saveAsAdmin(t, "")
	s.check(t, "… „Email verified“ von Hand und noch einmal gespeichert: verknüpft und eingeschaltet", "true|"+member.email+" true|true|true", member.emailState(t))

	inTime := newMember("Rechtzeitig", false)
	inTime.saveAsAdmin(t, "")
	inTime.markConfirmed(t)
	leave(inTime)
	inTime.saveAsAdmin(t, "")
	s.check(t, "Vor dem Austritt bestätigt: Rückkehr verknüpft von selbst", "true|"+inTime.email+" true|true|true", inTime.emailState(t))
}

// testCreationHalfDone unterbricht das Anlegen, nachdem Keycloak den Nutzer hat. Dessen Adresse ist dort unbestätigt, ein Login legt das Konto
// also nicht mehr an.
func (s *suite) testCreationHalfDone(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	const abortedEmail, takenEmail = "kcneukonto-abbruch@example.org", "kcneukonto-belegt@example.org"
	stored := func(email string) string {
		return s.queryText(t, "SELECT count(*) || '|' || count(keycloak_subject) FROM users WHERE email = $1", email)
	}

	abortDuringCreation := func(sender *client, path string, form url.Values) {
		interruption.abortRequest(s, http.MethodPost, "/users", true, sender, path, form)
	}
	form := withValues(profileForm("KcNeuKontoAbbruch", abortedEmail), "is_active", "on", "roles", teamRoleID, "password", "passwort123")
	abortDuringCreation(s.adminClient, "/admin/users", form)
	s.check(t, "Browser bricht beim Anlegen ab, Keycloak hat den Nutzer schon: Konto entsteht verknüpft, Login klappt", "1|1|303",
		stored(abortedEmail)+"|"+s.newClient(t).post(t, "/login", formValues("email", abortedEmail, "password", "passwort123")).code())

	// Ein vorhandenes, unbestätigtes Konto: Bliebe es unverknüpft, fände es der nächste Login in Keycloak unbestätigt und verknüpfte es nicht mehr
	for number, way := range []struct {
		name string
		send func(member *newAccountMember)
	}{
		{"Login", func(member *newAccountMember) { // direkt am Dienst: Der Handler schreibt eine abgebrochene Anmeldung als Fehler ins Log
			requestContext, abort := context.WithCancel(context.Background())
			defer abort()
			service := s.newOwnEmailChanger(t).service
			interruption.set(http.MethodPost, "/users", true, abort)
			if _, err := service.Authenticate(requestContext, credentials.LoginAttempt{Email: member.email, Password: "passwort123"}); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			s.check(t, "Vorbereitung: Der Login war schon abgebrochen", "context canceled", fmt.Sprint(requestContext.Err()))
		}},
		{"Übertragen", func(*newAccountMember) {
			abortDuringCreation(s.adminClient, "/admin/settings/keycloak/transfer", nil)
		}},
	} {
		member := &newAccountMember{s.newMovingMember(t, fake, teamRoleID, "KcNeuKontoAbbruch"+strconv.Itoa(number), false)}
		way.send(member)
		s.check(t, way.name+": Browser bricht ab, Keycloak hat den Nutzer schon: trotzdem verknüpft, Login klappt", "true|"+member.email+" false|true|false|303",
			member.emailState(t)+"|"+member.login(t, "passwort123"))
	}

	// Ein vorhandenes Keycloak-Konto wird vor dem Verknüpfen eingeschaltet. Unverknüpft stünde es offen, und niemand verwaltet es
	existing := &newAccountMember{s.newMovingMember(t, fake, teamRoleID, "KcNeuKontoAbbruchAlt", true)}
	subject := fake.AddUser(keycloaktest.User{Email: existing.email, IsEmailVerified: true})
	interruption.abortRequest(s, http.MethodPut, "/users/"+subject, true, s.adminClient, "/admin/settings/keycloak/transfer", nil)
	s.check(t, "Übertragen: Browser bricht ab, sobald ein vorhandenes Konto eingeschaltet ist: trotzdem verknüpft",
		"true|"+existing.email+" true|true|true", existing.emailState(t))

	// Jemand anderes bekommt den Nickname im selben Moment
	form = withValues(profileForm("KcNeuKontoBelegt", takenEmail), "is_active", "on", "roles", teamRoleID, "password", "passwort123")
	interruption.set(http.MethodPost, "/users", true, func() {
		s.registerPlayer(t, "KcNeuKontoBelegt", "kcneukonto-schneller@example.org")
	})
	refused := s.adminClient.postHTMX(t, "/admin/users", form)
	s.check(t, "Nickname im selben Moment vergeben: Feldfehler, kein Konto, in Keycloak bleibt der Nutzer stehen", "1|0|0|true",
		has(refused.Body, "Nickname ist bereits vergeben")+"|"+stored(takenEmail)+"|"+isInFake(fake, takenEmail))
	form.Set("nickname", "KcNeuKontoFrei")
	s.check(t, "… mit anderem Nickname: Adresse belegt", "1|0|0", has(s.adminClient.postHTMX(t, "/admin/users", form).Body, "wird bereits verwendet")+"|"+stored(takenEmail))
	fake.RemoveUser(fake.UserIDByEmail(takenEmail))
	s.adminClient.postHTMX(t, "/admin/users", form)
	s.check(t, "… den Nutzer in Keycloak gelöscht: Anlegen klappt", "1|1", stored(takenEmail))
}
