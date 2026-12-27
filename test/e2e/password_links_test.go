//go:build e2e

package e2e

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/linktoken"
	"respawn/internal/passwordreset"
)

// Offene Links „Passwort vergessen?“ enden, sobald das Passwort auf irgendeinem Weg neu ist. Wer ein Postfach mitliest,
// käme sonst mit einem alten Link wieder in ein Konto, dessen Passwort gerade deshalb geändert wurde.

// openResetLink legt einen offenen Link ohne Mail an und liefert seinen Token: für ein Konto (userID) oder für einen
// Keycloak-Nutzer aus der Zeit vor seinem Konto (subject), der andere Wert ist leer.
func (s *suite) openResetLink(t *testing.T, userID, subject, email string) string {
	t.Helper()
	token, tokenHash, err := linktoken.New()
	if err != nil {
		t.Fatalf("token erzeugen: %v", err)
	}
	s.exec(t, `INSERT INTO password_reset_tokens (token_hash, user_id, keycloak_subject, email, expires_at)
		VALUES ($1, NULLIF($2, '')::bigint, NULLIF($3, ''), $4, now() + interval '1 hour')`, tokenHash, userID, subject, email)
	return token
}

// linkStates beschreibt die Seiten hinter den Links: „offen“, „benutzt“ oder Statuscode, durch | getrennt.
func (s *suite) linkStates(t *testing.T, tokens ...string) string {
	t.Helper()
	states := make([]string, 0, len(tokens))
	for _, token := range tokens {
		page := s.anonymous.get(t, "/account/reset-password?token="+token)
		switch {
		case page.code() == "200" && has(page.Body, `name="token"`) == "1":
			states = append(states, "offen")
		case page.code() == "409" && has(page.Body, "schon benutzt") == "1":
			states = append(states, "benutzt")
		default:
			states = append(states, page.code())
		}
	}
	return strings.Join(states, "|")
}

// redeemLink löst einen Link mit einem neuen Passwort ein und liefert den Statuscode.
func (s *suite) redeemLink(t *testing.T, token, newPassword string) string {
	t.Helper()
	return s.anonymous.post(t, "/account/reset-password", formValues("token", token, "password", newPassword, "password_confirm", newPassword)).code()
}

// newPasswordForm ist das Formular „Passwort ändern“ unter Mein Konto.
func newPasswordForm(currentPassword, newPassword string) url.Values {
	return formValues("current_password", currentPassword, "password", newPassword, "password_confirm", newPassword)
}

// testPasswordChangeEndsLinks prüft die Links lokaler Konten (Keycloak ist aus).
func (s *suite) testPasswordChangeEndsLinks(t *testing.T) {
	const email, otherEmail, movedEmail = "links-konto@example.org", "links-andere@example.org", "links-umzug@example.org"
	s.registerPlayer(t, "LinksKonto", email)
	s.registerPlayer(t, "LinksAndere", otherEmail)
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	requireID(t, "Konto links-konto", userID)
	otherLink := s.openResetLink(t, s.queryText(t, "SELECT id FROM users WHERE email = $1", otherEmail), "", otherEmail)
	player := s.loginPlayer(t, email)
	// openLinks öffnet einen Link des Kontos und einen an dieselbe Adresse aus der Zeit vor dem Konto
	openLinks := func(address string) []string {
		return []string{s.openResetLink(t, userID, "", email), s.openResetLink(t, "", "links-vorher", strings.ToUpper(address))}
	}
	adminForm := func(address, password string) url.Values {
		return withValues(profileForm("LinksKonto", address), "is_active", "on", "password", password)
	}

	links := openLinks(email)
	s.check(t, "Vorbereitung: beide Links offen", "offen|offen", s.linkStates(t, links...))
	s.check(t, "Mein Konto, aktuelles Passwort falsch: Links bleiben offen", "422|offen|offen",
		player.post(t, "/account/password", newPasswordForm("falsch1234", "neuespw123")).code()+"|"+s.linkStates(t, links...))
	s.check(t, "Passwort unter Mein Konto geändert: kein Link gilt mehr", "303|benutzt|benutzt",
		player.post(t, "/account/password", newPasswordForm("passwort123", "neuespw123")).code()+"|"+s.linkStates(t, links...))

	links = openLinks(email)
	s.check(t, "Orga speichert ohne neues Passwort: Links bleiben offen", "303|offen|offen",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, adminForm(email, "")).code()+"|"+s.linkStates(t, links...))
	s.check(t, "Orga setzt ein neues Passwort: kein Link gilt mehr", "303|benutzt|benutzt",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, adminForm(email, "neuespw456")).code()+"|"+s.linkStates(t, links...))

	links = openLinks(movedEmail)
	s.check(t, "Orga setzt Passwort und Adresse: auch ein Link an die neue Adresse gilt nicht mehr", "303|benutzt|benutzt",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, adminForm(movedEmail, "neuespw789")).code()+"|"+s.linkStates(t, links...))
	s.check(t, "Der Link eines anderen Kontos bleibt offen", "offen", s.linkStates(t, otherLink))

	redeemed, sibling := s.openResetLink(t, userID, "", movedEmail), s.openResetLink(t, "", "links-vorher", movedEmail)
	s.check(t, "Link eingelöst: die übrigen gelten nicht mehr", "200|benutzt|benutzt",
		s.redeemLink(t, redeemed, "neuespw000")+"|"+s.linkStates(t, redeemed, sibling))
	s.exec(t, "DELETE FROM password_reset_tokens WHERE keycloak_subject = 'links-vorher'")
	s.exec(t, "DELETE FROM users WHERE email IN ($1, $2)", movedEmail, otherEmail)
}

// testPasswordChangeEndsKeycloakLinks prüft die Links verknüpfter Konten und reiner Keycloak-Nutzer. Lokale Kopien sind
// danach aus.
func (s *suite) testPasswordChangeEndsKeycloakLinks(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const email, password = "links-keycloak@example.org", "passwort123"
	userForm := func(password string) url.Values {
		return withValues(profileForm("LinksKeycloak", email), "is_active", "on", "roles", teamRoleID, "password", password)
	}
	s.check(t, "Vorbereitung: verknüpftes Konto", "303", s.adminClient.post(t, "/admin/users", userForm(password)).code())
	userID := s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	requireID(t, "Konto links-keycloak", userID)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", userID)
	member := s.loginPlayer(t, email)
	// openLinks öffnet einen Link des Kontos, einen seines Keycloak-Nutzers an eine frühere Adresse und einen an seine
	// Adresse, der einem anderen Keycloak-Nutzer gehörte
	openLinks := func() []string {
		return []string{s.openResetLink(t, userID, "", email), s.openResetLink(t, "", subject, "links-frueher@example.org"),
			s.openResetLink(t, "", "links-fremd", email)}
	}

	links := openLinks()
	s.check(t, "Verknüpft, Passwort unter Mein Konto geändert: kein Link gilt mehr", "303|benutzt|benutzt|benutzt",
		member.post(t, "/account/password", newPasswordForm(password, "neuespw123")).code()+"|"+s.linkStates(t, links...))
	links = openLinks()
	fake.SetMinimumPasswordLength(20)
	refused := member.post(t, "/account/password", newPasswordForm("neuespw123", "neuespw789"))
	s.check(t, "Keycloak lehnt das neue Passwort unter Mein Konto ab: Feldfehler, Links bleiben offen", "422|1|offen|offen|offen",
		refused.code()+"|"+has(messageAt(refused.Body, "password"), ownPasswordRefused)+"|"+s.linkStates(t, links...))
	fake.SetMinimumPasswordLength(0)
	s.check(t, "Verknüpft, Orga setzt ein neues Passwort: kein Link gilt mehr", "303|benutzt|benutzt|benutzt",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, userForm("neuespw456")).code()+"|"+s.linkStates(t, links...))
	links = openLinks()
	fake.SetMinimumPasswordLength(20)
	s.check(t, "Keycloak lehnt das neue Passwort ab: Links bleiben offen", "422|offen|offen|offen",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, userForm("neuespw789")).code()+"|"+s.linkStates(t, links...))
	fake.SetMinimumPasswordLength(0)

	// Keycloak nimmt das Passwort an, aber die Antwort geht verloren: Niemand weiß, ob es gilt, also gelten die Links nicht mehr
	fake.SetLosesPasswordAnswers(true)
	s.check(t, "Antwort von Keycloak verloren, Orga setzt ein neues Passwort: Feldfehler, kein Link gilt mehr", "422|benutzt|benutzt|benutzt",
		s.adminClient.saveLoadedPage(t, "/admin/users/"+userID, userForm("neuespw456")).code()+"|"+s.linkStates(t, links...))
	links = openLinks()
	s.check(t, "Antwort von Keycloak verloren, Link eingelöst: 503, auch die übrigen gelten nicht mehr", "503|benutzt|benutzt|benutzt",
		s.redeemLink(t, links[0], "neuespw456")+"|"+s.linkStates(t, links...))
	fake.SetLosesPasswordAnswers(false)

	// Keycloak hat das neue Passwort schon, danach scheitert die lokale Kopie: Das Konto wird gerade gelöscht
	s.saveKeycloakSettings(t, fake, true, true)
	member = s.newClient(t)
	s.check(t, "Vorbereitung: Login mit dem Passwort der Orga", "303", member.post(t, "/login", formValues("email", email, "password", "neuespw456")).code())
	id := s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	links = openLinks()
	s.check(t, "Passwort in Keycloak neu, Konto währenddessen gelöscht: 404", "404",
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", id, lockSide{"Passwort ändern", func(context.Context) string {
			return member.post(t, "/account/password", newPasswordForm("neuespw456", "neuespw000")).code()
		}}))
	keycloakUser, _ := fake.User(subject)
	s.check(t, "… Keycloak hat das neue Passwort, die übrigen Links gelten nicht mehr", "neuespw000|benutzt|benutzt",
		keycloakUser.Password+"|"+s.linkStates(t, links[1:]...))
	s.saveKeycloakSettings(t, fake, true, false)

	// Nur in Keycloak: Beim Einlösen entsteht das Konto, die übrigen Links enden
	for _, isTeamMember := range []bool{false, true} {
		const onlyEmail = "links-nur-keycloak@example.org"
		if isTeamMember {
			s.exec(t, "UPDATE roles SET is_default = true WHERE id = $1", teamRoleID)
		}
		onlySubject := fake.AddUser(keycloaktest.User{Email: onlyEmail, Password: password, IsEnabled: true, IsEmailVerified: true})
		redeemed, bySubject, byAddress := s.openResetLink(t, "", onlySubject, onlyEmail),
			s.openResetLink(t, "", onlySubject, "links-frueher@example.org"), s.openResetLink(t, "", "links-fremd", onlyEmail)
		s.check(t, "Nur in Keycloak, Link eingelöst: die übrigen gelten nicht mehr, Team-Mitglied "+boolText(isTeamMember), "200|benutzt|benutzt|benutzt",
			s.redeemLink(t, redeemed, "neuespw123")+"|"+s.linkStates(t, redeemed, bySubject, byAddress))
		s.exec(t, "DELETE FROM users WHERE email = $1", onlyEmail)
		fake.SetEmail(onlySubject, "links-erledigt-"+boolText(isTeamMember)+"@example.org")
	}

	// Nur in Keycloak, die Antwort geht verloren: Es entsteht kein Konto, die Links enden über Nutzer und Adresse
	const lostEmail = "links-nur-keycloak@example.org"
	lostSubject := fake.AddUser(keycloaktest.User{Email: lostEmail, Password: password, IsEnabled: true, IsEmailVerified: true})
	redeemed, bySubject, byAddress := s.openResetLink(t, "", lostSubject, lostEmail),
		s.openResetLink(t, "", lostSubject, "links-frueher@example.org"), s.openResetLink(t, "", "links-fremd", lostEmail)
	fake.SetLosesPasswordAnswers(true)
	s.check(t, "Nur in Keycloak, Antwort verloren: 503, kein Link gilt mehr", "503|benutzt|benutzt|benutzt",
		s.redeemLink(t, redeemed, "neuespw123")+"|"+s.linkStates(t, redeemed, bySubject, byAddress))
	fake.SetLosesPasswordAnswers(false)
	s.exec(t, "UPDATE roles SET is_default = false WHERE id = $1", teamRoleID)
	s.exec(t, "DELETE FROM password_reset_tokens WHERE email LIKE 'links-%'")
}

// testInvalidatedLinksLocks prüft das Beenden der Links gegen zwei gleichzeitige Vorgänge: das Löschen des Kontos, das
// dieselben Links entfernt, und das Einlösen eines Links, der dabei schon beansprucht ist.
func (s *suite) testInvalidatedLinksLocks(t *testing.T) {
	links := passwordreset.NewService(s.db, auth.NewStore(s.db), nil, nil, nil, s.appLogger)
	invalidate := func(userID int64) lockSide {
		return lockSide{"Links beenden", func(ctx context.Context) string {
			return outcomeOf(links.InvalidateLinks(ctx, credentials.PasswordChange{UserID: userID}))
		}}
	}

	// Das Löschen nimmt die Links, wie sie in der Tabelle stehen (b, a), das Beenden aufsteigend (a, b)
	userID := s.lockUser(t, "SperrLinks")
	laterHash, earlierHash := strings.Repeat("b", 64), strings.Repeat("a", 64)
	for _, tokenHash := range []string{laterHash, earlierHash} {
		s.exec(t, `INSERT INTO password_reset_tokens (token_hash, user_id, email, expires_at)
			SELECT $1, id, email, now() + interval '1 hour' FROM users WHERE id = $2`, tokenHash, userID)
	}
	deleted, invalidated := s.crossLocks(t, heldRow{"SELECT 1 FROM password_reset_tokens WHERE token_hash = $1 FOR UPDATE", []any{laterHash}},
		s.deleteAccount(t, userID), invalidate(userID))
	s.check(t, "Konto löschen und seine Links beenden: beides klappt, Konto weg", "/admin/users|ok|0", deleted+"|"+invalidated+"|"+s.countUser(t, userID))

	// Das Einlösen wartet auf einen Platz zum Hashen, währenddessen bekommt das Konto ein neues Passwort. Danach gibt das
	// Einlösen seinen Link zurück; offen sein darf er nicht mehr
	const email, password = "sperrlinks2@sperren.example.org", "neuespw123"
	userID = s.lockUser(t, "SperrLinks2")
	token := s.openResetLink(t, strconv.FormatInt(userID, 10), "", email)
	release := auth.OccupyPasswordChecks(2 * time.Second)
	defer release()
	answered := make(chan string, 1)
	go func() {
		answered <- s.redeemLink(t, token, password)
	}()
	isClaimed := false
	for deadline := time.Now().Add(lockWaitTimeout); !isClaimed && time.Now().Before(deadline); time.Sleep(lockPollInterval) {
		isClaimed = s.queryText(t, "SELECT count(*) FROM password_reset_tokens WHERE token_hash = $1 AND used_at IS NOT NULL", linktoken.Hash(token)) == "1"
	}
	s.check(t, "Link beansprucht, dann bekommt das Konto ein neues Passwort", "1|ok", boolText(isClaimed)+"|"+invalidate(userID).run(context.Background()))
	s.check(t, "… das Einlösen findet keinen Platz und gibt den Link zurück, er gilt trotzdem nicht mehr", "503|0",
		<-answered+"|"+boolText(s.linkStates(t, token) == "offen"))
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}
