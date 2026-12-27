//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: was geschieht, wenn beim neuen Passwort für ein unverknüpftes Team-Mitglied etwas scheitert (siehe
// keycloak_new_password_test.go). Lehnt Keycloak ab oder fehlt es, ändert sich hier nichts. Hat Keycloak das Passwort schon, enden die Links.

// Der Anfang der Meldungen, die eine Ablehnung nennen.
const (
	adminRejectedMessage    = "Dieses Passwort wird von Keycloak abgelehnt."
	adminUnavailableMessage = "Keycloak ist gerade nicht erreichbar."
	resetRejectedMessage    = "Dieses Passwort ist nicht erlaubt."
	resetUnavailableMessage = "Das Passwort konnte gerade nicht geändert werden."
	resetForbiddenMessage   = "Für dieses Konto kann das Passwort nicht über einen Link geändert werden."
	resetAddressMessage     = "Die E-Mail-Adresse des Kontos wurde inzwischen geändert"
)

// codeAndMessage liefert „Status|Meldung steht da“.
func codeAndMessage(answer response, message string) string {
	return answer.code() + "|" + has(answer.Body, message)
}

// stored beschreibt alles, was ein Speichern hier ändern könnte.
func (member *returningMember) stored(t *testing.T) string {
	return member.suite.queryText(t, `SELECT concat_ws('|', password_hash, updated_at, email, email_confirmed_at IS NOT NULL, keycloak_subject,
		(SELECT string_agg(role_id::text, ',' ORDER BY role_id) FROM user_roles WHERE user_id = id)) FROM users WHERE id = $1`, member.id)
}

// passwordInKeycloak liefert das Passwort des Keycloak-Kontos.
func (member *returningMember) passwordInKeycloak() string {
	user, _ := member.fake.User(member.subject)
	return user.Password
}

// testNewPasswordRefused lässt Keycloak ablehnen oder ausfallen, bevor es das Passwort hat.
func (s *suite) testNewPasswordRefused(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.removeReturningMembers(t)
	// newPair legt je ein Konto für die Nutzerverwaltung (kehrt gerade zurück) und für den Passwort-Link an
	newPair := func(nickname string) (saved, redeemed *returningMember) {
		saved = s.newReturningMember(t, fake, teamRoleID, nickname+"Admin", true, false)
		saved.leaveTeam(t)
		return saved, s.newReturningMember(t, fake, teamRoleID, nickname+"Link", false, true)
	}

	// ---------- Richtlinie ----------
	saved, redeemed := newPair("KcNeuRegel")
	ofAccount, ofKeycloakUser := saved.openLinks(t)
	savedBefore, redeemedBefore := saved.stored(t), redeemed.stored(t)
	fake.SetMinimumPasswordLength(20)
	s.check(t, "Richtlinie lehnt ab, Nutzerverwaltung: Feldfehler, hier und dort nichts geändert, Links bleiben offen",
		"422|1|true|"+returnerKeycloakPassword+"|offen|offen", codeAndMessage(saved.saveNewPassword(t), adminRejectedMessage)+
			fmt.Sprintf("|%t|%s|", saved.stored(t) == savedBefore, saved.passwordInKeycloak())+s.linkStates(t, ofAccount, ofKeycloakUser))
	for _, isOfKeycloakUser := range []bool{false, true} {
		token, sibling := redeemed.openLinks(t)
		if isOfKeycloakUser {
			token, sibling = sibling, token
		}
		s.check(t, fmt.Sprintf("… Passwort-Link (des Keycloak-Nutzers: %t): er gilt weiter, die Adresse bleibt unbestätigt", isOfKeycloakUser),
			"422|1|true|"+returnerKeycloakPassword+"|offen|offen", codeAndMessage(redeemed.redeem(t, token), resetRejectedMessage)+
				fmt.Sprintf("|%t|%s|", redeemed.stored(t) == redeemedBefore, redeemed.passwordInKeycloak())+s.linkStates(t, token, sibling))
	}
	fake.SetMinimumPasswordLength(0)

	// ---------- Ausfall ----------
	for number, outage := range []struct{ name, method, pathSuffix, wantLinks string }{
		{"die Suche nach dem Konto scheitert", http.MethodGet, "/users", "offen|offen"},
		{"die Frage nach einem Passwort scheitert", http.MethodGet, "/credentials", "offen|offen"},
		{"Keycloak fällt aus, bevor es das Passwort nimmt", http.MethodPut, "/reset-password", "benutzt|benutzt"}, // die Antwort könnte nur fehlen
	} {
		saved, redeemed := newPair(fmt.Sprintf("KcNeuAusfall%d", number))
		savedBefore, redeemedBefore := saved.stored(t), redeemed.stored(t)
		ofAccount, ofKeycloakUser := saved.openLinks(t)
		interruption.set(outage.method, outage.pathSuffix, false, func() { fake.SetUnavailable(true) })
		answer := saved.saveNewPassword(t)
		fake.SetUnavailable(false)
		s.check(t, "Nutzerverwaltung, "+outage.name+": Meldung, hier und dort nichts geändert", "422|1|true|"+returnerKeycloakPassword+"|"+outage.wantLinks,
			codeAndMessage(answer, adminUnavailableMessage)+fmt.Sprintf("|%t|%s|", saved.stored(t) == savedBefore, saved.passwordInKeycloak())+
				s.linkStates(t, ofAccount, ofKeycloakUser))
		s.check(t, "… noch einmal gespeichert: gilt", "303|"+onlyNewIsValid, saved.saveNewPassword(t).code()+"|"+saved.logins(t))

		token, sibling := redeemed.openLinks(t)
		interruption.set(outage.method, outage.pathSuffix, false, func() { fake.SetUnavailable(true) })
		answer = redeemed.redeem(t, token)
		fake.SetUnavailable(false)
		s.check(t, "Passwort-Link, "+outage.name+": Meldung, hier und dort nichts geändert, der Link ist verbraucht",
			"503|1|true|"+returnerKeycloakPassword+"|benutzt|"+strings.Split(outage.wantLinks, "|")[0], codeAndMessage(answer, resetUnavailableMessage)+
				fmt.Sprintf("|%t|%s|", redeemed.stored(t) == redeemedBefore, redeemed.passwordInKeycloak())+s.linkStates(t, token, sibling))
		token, _ = redeemed.openLinks(t)
		s.check(t, "… ein neuer Link: gilt", "200|"+onlyNewIsValid, redeemed.redeem(t, token).code()+"|"+redeemed.logins(t))
	}
}

// testKeycloakUserLinkFailures lässt beim Link eines Keycloak-Nutzers Keycloak ausfallen oder seine Antwort verloren gehen. Das Konto hat
// noch ein lokales Passwort, der Link ändert also beide Seiten.
func (s *suite) testKeycloakUserLinkFailures(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.removeReturningMembers(t)
	fail := func() { fake.SetUnavailable(true) }
	for number, failure := range []struct {
		name, method, pathSuffix string // pathSuffix "" = der Keycloak-Nutzer selbst
		start                    func()
		wantPassword, wantLink   string
	}{
		{"das Laden des Keycloak-Nutzers scheitert", http.MethodGet, "", fail, returnerKeycloakPassword, "offen"},
		{"die Frage nach einem Passwort scheitert", http.MethodGet, "/credentials", fail, returnerKeycloakPassword, "offen"},
		{"Keycloak fällt aus, bevor es das Passwort nimmt", http.MethodPut, "/reset-password", fail, returnerKeycloakPassword, "benutzt"},
		{"Antwort verloren", http.MethodPut, "/reset-password", func() { fake.SetLosesPasswordAnswers(true) }, returnerNewPassword, "benutzt"},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuLinkAusfall%d", number), false, true)
		before := member.stored(t)
		ofAccount, ofKeycloakUser := member.openLinks(t)
		pathSuffix := failure.pathSuffix
		if pathSuffix == "" {
			pathSuffix = "/users/" + member.subject
		}
		interruption.set(failure.method, pathSuffix, false, failure.start)
		answer := member.redeem(t, ofKeycloakUser)
		fake.SetUnavailable(false)
		fake.SetLosesPasswordAnswers(false)
		s.check(t, "Link des Keycloak-Nutzers, "+failure.name+": Meldung, hier nichts geändert, der Link ist verbraucht",
			"503|1|true|"+failure.wantPassword+"|benutzt|"+failure.wantLink, codeAndMessage(answer, resetUnavailableMessage)+
				fmt.Sprintf("|%t|%s|", member.stored(t) == before, member.passwordInKeycloak())+s.linkStates(t, ofKeycloakUser, ofAccount))
		_, ofKeycloakUser = member.openLinks(t)
		s.check(t, "… ein neuer Link: gilt", "200|"+onlyNewIsValid, member.redeem(t, ofKeycloakUser).code()+"|"+member.logins(t))
	}
}

// testNewPasswordAccountDeleted löscht das Konto, nachdem Keycloak das neue Passwort bekommen hat und bevor es hier gespeichert ist.
func (s *suite) testNewPasswordAccountDeleted(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeReturningMembers(t)
	for number, way := range []struct {
		name, want, message string
		change              func(*returningMember) response
	}{
		{"Nutzerverwaltung", "404", "Nicht gefunden", func(member *returningMember) response { return member.saveNewPassword(t) }},
		{"Passwort-Link", "403", resetForbiddenMessage, func(member *returningMember) response {
			token, _ := member.openLinks(t)
			return member.redeem(t, token)
		}},
		{"Link des Keycloak-Nutzers", "403", resetForbiddenMessage, func(member *returningMember) response {
			_, token := member.openLinks(t)
			return member.redeem(t, token)
		}},
	} {
		member := s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuGeloescht%d", number), true, true)
		logLengthBefore := len(appLog.String())
		result := countPasswordResets(fake, func() { s.exec(t, "DELETE FROM users WHERE id = $1", member.id) },
			func() string { return codeAndMessage(way.change(member), way.message) })
		s.check(t, way.name+", das Konto wird gelöscht, nachdem Keycloak das Passwort hat: Meldung, kein neues Konto, Warnung im Log",
			way.want+"|1|1|"+returnerNewPassword+"|0|1", result+"|"+member.passwordInKeycloak()+"|"+
				s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", member.email)+"|"+
				has(appLog.String()[logLengthBefore:], "keycloak has the new password but saving it here failed"))
	}
}

// testNewPasswordHalfSaved lässt den zweiten Schritt scheitern: Keycloak hat das neue Passwort, hier wird nichts gespeichert.
func (s *suite) testNewPasswordHalfSaved(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeReturningMembers(t)
	defer fake.BeforePasswordReset(nil)

	// ---------- Die Antwort von Keycloak geht verloren ----------
	lost := s.newReturningMember(t, fake, teamRoleID, "KcNeuAntwortAdmin", true, false)
	before := lost.stored(t)
	ofAccount, ofKeycloakUser := lost.openLinks(t)
	fake.SetLosesPasswordAnswers(true)
	s.check(t, "Nutzerverwaltung, Antwort verloren: hier nichts gespeichert, alle Links enden", "422|1|true|"+returnerNewPassword+"|benutzt|benutzt",
		codeAndMessage(lost.saveNewPassword(t), adminUnavailableMessage)+fmt.Sprintf("|%t|%s|", lost.stored(t) == before, lost.passwordInKeycloak())+
			s.linkStates(t, ofAccount, ofKeycloakUser))
	fake.SetLosesPasswordAnswers(false)
	s.check(t, "… noch einmal gespeichert: gilt", "303|"+onlyNewIsValid, lost.saveNewPassword(t).code()+"|"+lost.logins(t))

	lost = s.newReturningMember(t, fake, teamRoleID, "KcNeuAntwortLink", false, true)
	before = lost.stored(t)
	ofAccount, ofKeycloakUser = lost.openLinks(t)
	fake.SetLosesPasswordAnswers(true)
	s.check(t, "Passwort-Link, Antwort verloren: hier nichts gespeichert, alle Links enden", "503|1|true|"+returnerNewPassword+"|benutzt|benutzt",
		codeAndMessage(lost.redeem(t, ofAccount), resetUnavailableMessage)+fmt.Sprintf("|%t|%s|", lost.stored(t) == before, lost.passwordInKeycloak())+
			s.linkStates(t, ofAccount, ofKeycloakUser))
	fake.SetLosesPasswordAnswers(false)

	// ---------- Das Speichern hier wird abgelehnt ----------
	hashOf := func(member *returningMember) string {
		return s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", member.id)
	}
	refused := s.newReturningMember(t, fake, teamRoleID, "KcNeuHalbAdmin", true, false)
	hashBefore, logLengthBefore := hashOf(refused), len(appLog.String())
	ofAccount, ofKeycloakUser = refused.openLinks(t)
	fake.BeforePasswordReset(func() {
		s.exec(t, "UPDATE users SET updated_at = now() + interval '1 second' WHERE id = $1", refused.id)
	})
	answer := refused.saveNewPassword(t)
	fake.BeforePasswordReset(nil)
	s.check(t, "Nutzerverwaltung, das Konto wurde inzwischen gespeichert: 409, Keycloak hat das neue, alle Links enden",
		"409|1|true|"+returnerNewPassword+"|benutzt|benutzt", codeAndOutdated(answer)+
			fmt.Sprintf("|%t|%s|", hashOf(refused) == hashBefore, refused.passwordInKeycloak())+s.linkStates(t, ofAccount, ofKeycloakUser))
	s.check(t, "… mit Warnung im Log, ohne Passwort", "1|0", hasRegexp(appLog.String()[logLengthBefore:], fmt.Sprintf(
		`level=WARN msg="keycloak has the new password but saving it here failed" user_id=%d subject=%s `, refused.id, refused.subject))+
		"|"+has(appLog.String()[logLengthBefore:], returnerNewPassword))

	refused = s.newReturningMember(t, fake, teamRoleID, "KcNeuHalbLink", false, true)
	hashBefore = hashOf(refused)
	ofAccount, ofKeycloakUser = refused.openLinks(t)
	fake.BeforePasswordReset(func() { s.exec(t, "UPDATE users SET email = 'neu-' || email WHERE id = $1", refused.id) })
	answer = refused.redeem(t, ofAccount)
	fake.BeforePasswordReset(nil)
	s.check(t, "Passwort-Link, die Adresse wechselt inzwischen: 409, Keycloak hat das neue, alle Links enden",
		"409|1|true|"+returnerNewPassword+"|benutzt|benutzt", codeAndMessage(answer, resetAddressMessage)+
			fmt.Sprintf("|%t|%s|", hashOf(refused) == hashBefore, refused.passwordInKeycloak())+s.linkStates(t, ofAccount, ofKeycloakUser))

	// ---------- Der Browser bricht ab ----------
	aborted := s.newReturningMember(t, fake, teamRoleID, "KcNeuAbbruch", true, false)
	aborted.leaveTeam(t)
	s.abortDuringPasswordReset(t, fake, s.adminClient, aborted.adminPath(), withValues(profileForm(aborted.nickname, aborted.email), "is_active", "on",
		"roles", teamRoleID, "password", returnerNewPassword, "form_version", s.adminClient.formVersion(t, aborted.adminPath())))
	s.check(t, "Browser bricht ab, während Keycloak das Passwort nimmt: trotzdem gespeichert und verknüpft",
		"true|true|"+returnerNewPassword+"|true|0|"+onlyNewIsValid, aborted.state(t)+"|"+aborted.sessionCount(t)+"|"+aborted.logins(t))
}

// abortDuringPasswordReset sendet ein Formular an der App vorbei am Netz und beendet die Anfrage, sobald Keycloak das neue Passwort
// bekommt. So ist ihr Context sofort beendet (wie in testAbortedKeycloakPasswordChange).
func (s *suite) abortDuringPasswordReset(t *testing.T, fake *keycloaktest.Server, sender *client, path string, form url.Values) {
	t.Helper()
	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	request := httptest.NewRequestWithContext(requestContext, http.MethodPost, s.baseURL+path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range sender.httpClient.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	fake.BeforePasswordReset(abort)
	defer fake.BeforePasswordReset(nil)
	s.application.Handler.ServeHTTP(httptest.NewRecorder(), request)
	s.check(t, "Vorbereitung: Die Anfrage war schon beendet", "context canceled", fmt.Sprint(requestContext.Err()))
}

// testNewPasswordHook prüft den Hook PasswordChanged: genau einmal je Wechsel, nach dem Speichern und mit dem gefundenen Keycloak-Nutzer.
func (s *suite) testNewPasswordHook(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.removeReturningMembers(t)
	defer fake.BeforePasswordReset(nil)
	changer := s.newOwnEmailChanger(t)
	var member *returningMember
	hashBefore, events := "", ""
	changer.service.PasswordChanged.Add(func(_ context.Context, change credentials.PasswordChange) error {
		events += fmt.Sprintf("%t %s %t %s;", change.UserID == member.id, strings.Replace(change.KeycloakSubject, member.subject, "gefunden", 1),
			s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", member.id) != hashBefore, member.sessionCount(t))
		return nil
	})
	roleID, err := strconv.ParseInt(teamRoleID, 10, 64)
	if err != nil {
		t.Fatalf("rolle: %v", err)
	}
	ctx := context.Background()
	update := func(user auth.User) error {
		_, err := changer.service.UpdateUser(ctx, user, user.UpdatedAt, auth.UserInput{Profile: user.Profile, IsActive: true, RoleIDs: []int64{roleID},
			Password: returnerNewPassword}, true, "")
		return err
	}
	reset := func(user auth.User) error {
		return changer.service.ResetPassword(ctx, user, user.Email, returnerNewPassword)
	}
	resetOfKeycloakUser := func(user auth.User) error {
		_, err := changer.service.ResetPasswordOfKeycloakUser(ctx, member.subject, user.Email, returnerNewPassword)
		return err
	}

	const saved, unsaved = "true gefunden true 0;", "true gefunden false 1;"
	for number, test := range []struct {
		name   string
		change func(auth.User) error
		before func() // läuft, bevor Keycloak die Anfrage beantwortet
		set    func(isOn bool)
		want   string
	}{
		{"Nutzerverwaltung", update, nil, nil, "ok|" + saved},
		{"Passwort-Link", reset, nil, nil, "ok|" + saved},
		{"Link des Keycloak-Nutzers", resetOfKeycloakUser, nil, nil, "ok|" + saved},
		{"Speichern scheitert", update, func() {
			s.exec(t, "UPDATE users SET updated_at = now() + interval '1 second' WHERE id = $1", member.id)
		}, nil,
			auth.ErrChanged.Error() + "|" + unsaved},
		{"Antwort verloren", reset, nil, fake.SetLosesPasswordAnswers, credentials.ErrUnavailable.Error() + "|" + unsaved},
		{"Richtlinie lehnt ab", reset, nil, func(isOn bool) { fake.SetMinimumPasswordLength(map[bool]int{true: 20}[isOn]) }, credentials.ErrPasswordRejected.Error() + "|"},
		{"Keycloak-Konto ohne Passwort", reset, nil, func(bool) { fake.SetPassword(member.subject, "") }, "ok|true  true 0;"},
	} {
		member = s.newReturningMember(t, fake, teamRoleID, fmt.Sprintf("KcNeuHook%d", number), true, true)
		user, err := changer.accounts.GetUser(ctx, member.id)
		if err != nil {
			t.Fatalf("konto laden: %v", err)
		}
		hashBefore, events = s.queryText(t, "SELECT password_hash FROM users WHERE id = $1", member.id), ""
		if test.set != nil {
			test.set(true)
		}
		fake.BeforePasswordReset(test.before)
		result := outcomeOf(test.change(user))
		fake.BeforePasswordReset(nil)
		if test.set != nil {
			test.set(false)
		}
		s.check(t, "Hook, "+test.name+": „Konto, Keycloak-Nutzer, gespeichert, Sitzungen“", test.want, result+"|"+events)
	}
}
