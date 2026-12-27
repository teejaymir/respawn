//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Jemand verliert die Team-Rolle, während Respawn sein Keycloak-Konto aus einem anderen Grund ändert (#243). Jede
// Änderung liest dort das ganze Konto und schreibt es ganz zurück, auch „eingeschaltet“. Ein gelöstes Konto bliebe damit offen, und kein
// Abgleich sieht es mehr, auch nicht mit Steuerung.

// releasedMember ist ein verknüpftes Team-Mitglied, das mitten in einer anderen Änderung gelöst wird.
type releasedMember struct {
	*verifiedEmailMember
	interruption *keycloakInterruption
}

// path ist die Seite des Kontos in der Nutzerverwaltung.
func (member *releasedMember) path() string { return "/admin/users/" + member.id }

// release nimmt dem Mitglied in der Nutzerverwaltung die Team-Rolle. Danach ist das Keycloak-Konto gesperrt und die Verknüpfung weg.
func (member *releasedMember) release(t *testing.T) {
	saved := member.suite.adminClient.saveLoaded(t, member.path(), withValues(profileForm(member.nickname, member.email), "is_active", "on"))
	member.suite.check(t, member.nickname+": Admin entzieht die Team-Rolle, gelöst", "200|1|false|false",
		saved.code()+"|"+has(saved.header("HX-Trigger"), "gespeichert")+"|"+member.access(t))
}

// releaseBeforePut löst das Mitglied direkt vor der nächsten Anfrage, die sein Keycloak-Konto schreibt.
func (member *releasedMember) releaseBeforePut(t *testing.T) {
	member.interruption.set(http.MethodPut, "/users/"+member.subject, false, func() { member.release(t) })
}

// access liefert „verknüpft|in Keycloak eingeschaltet“.
func (member *releasedMember) access(t *testing.T) string {
	return member.suite.queryText(t, "SELECT (count(*) > 0)::text FROM users WHERE id = $1 AND keycloak_subject = $2", member.id, member.subject) +
		"|" + isEnabledAt(member.fake, member.subject)
}

// unconfirm nimmt die Bestätigung auf beiden Seiten zurück. Mit isAwaiting wartet das Konto noch auf sie und ist in Keycloak gesperrt.
func (member *releasedMember) unconfirm(t *testing.T, isAwaiting bool) {
	member.suite.exec(t, "UPDATE users SET email_confirmed_at = NULL, requires_email_confirmation = $2 WHERE id = $1", member.id, isAwaiting)
	member.fake.SetEmailVerified(member.subject, false)
	member.fake.SetUserEnabled(member.subject, !isAwaiting)
}

// testReleaseDuringChange braucht die Anbindung ohne Abgleich und ohne lokale Kopien.
func (s *suite) testReleaseDuringChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kcgeloest%@example.org'")
	for _, isSyncEnabled := range []bool{false, true} {
		var fields []string
		if isSyncEnabled {
			fields = []string{"is_account_sync_enabled", "on", "group_parent_name", "Respawn"}
		}
		interruption, end := s.interruptKeycloakWith(t, fake, fields...)
		number := 0
		newMember := func() *releasedMember {
			number++
			return &releasedMember{s.newVerifiedEmailMember(t, fake, teamRoleID, fmt.Sprintf("KcGeloest%t%d", isSyncEnabled, number)), interruption}
		}
		t.Run(fmt.Sprintf("Steuerung %t", isSyncEnabled), func(t *testing.T) {
			s.testReleaseDuringConfirmation(t, newMember)
			s.testReleaseDuringEmailChange(t, fake, newMember)
			s.testReleaseTiming(t, newMember)
		})
		end()
	}

	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	s.testReleaseWhileMoving(t, fake, teamRoleID, interruption)
	s.testLostEnabling(t, fake, teamRoleID, interruption)
	s.testAbortedConfirmation(t, fake, teamRoleID, interruption)
	s.testFailedCleanUp(t, fake, teamRoleID, interruption)
}

// testReleaseDuringConfirmation geht die Wege, auf denen eine Bestätigung nach Keycloak gelangt. Der über den ersten Login steht in testReleaseWhileMoving.
func (s *suite) testReleaseDuringConfirmation(t *testing.T, newMember func() *releasedMember) {
	for _, way := range []struct {
		name string
		// confirm bestätigt die Adresse und liefert den Status
		confirm  func(member *releasedMember) string
		wantCode string
	}{
		{"Link aus der Mail", func(member *releasedMember) string {
			return s.anonymous.post(t, "/account/confirm-email", formValues("token", s.openConfirmationLink(t, member.id, member.email))).code()
		}, "200"},
		{"„Als bestätigt markieren“", func(member *releasedMember) string { return s.markEmailConfirmed(t, member.id).code() }, "200"},
		{"„Passwort vergessen?“", func(member *releasedMember) string {
			return s.anonymous.post(t, "/account/reset-password", formValues("token", s.openResetLink(t, member.id, "", member.email),
				"password", "neuespw123", "password_confirm", "neuespw123")).code()
		}, "200"},
		{"Nachholen beim Login", func(member *releasedMember) string {
			s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", member.id)
			return member.login(t, member.email)
		}, "303"},
	} {
		member := newMember()
		member.unconfirm(t, false)
		member.releaseBeforePut(t)
		s.check(t, way.name+", währenddessen gelöst: Keycloak-Konto bleibt gesperrt", way.wantCode+"|false|false", way.confirm(member)+"|"+member.access(t))
	}
}

// testReleaseDuringEmailChange prüft die Wege, die eine Adresse nach Keycloak schreiben oder die alte zurückgeben.
func (s *suite) testReleaseDuringEmailChange(t *testing.T, fake *keycloaktest.Server, newMember func() *releasedMember) {
	member := newMember()
	owner := s.loginPlayer(t, member.email)
	member.releaseBeforePut(t)
	owner.postHTMX(t, "/account/email", formValues("email", "eigen-"+member.email, "email_confirm", "eigen-"+member.email, "current_password", "passwort123"))
	s.check(t, "Eigene Adresse geändert, währenddessen gelöst: Keycloak-Konto bleibt gesperrt", "false|false", member.access(t))

	// Der Browser bricht ab, sobald Keycloak die Adresse hat: Gesperrt wird trotzdem, denn mit der Anfrage endete sonst auch das Nachsehen
	member = newMember()
	owner = s.loginPlayer(t, member.email)
	put, abortedAddress := "/users/"+member.subject, "abbruch-"+member.email
	hasReachedKeycloak := false
	s.abortRequestWhen(owner, "/account/email", formValues("email", abortedAddress, "email_confirm", abortedAddress, "current_password", "passwort123"),
		func(abort func()) {
			// Lehnt Keycloak den neuen Benutzernamen ab, schreibt Respawn ohne ihn noch einmal: erst abbrechen, wenn die Adresse wirklich dort steht
			var abortOnceStored func()
			abortOnceStored = func() {
				if stored, _ := fake.User(member.subject); stored.Email != abortedAddress {
					member.interruption.set(http.MethodPut, put, true, abortOnceStored)
					return
				}
				hasReachedKeycloak = true
				abort()
			}
			member.interruption.set(http.MethodPut, put, false, func() {
				member.release(t)
				member.interruption.set(http.MethodPut, put, true, abortOnceStored)
			})
		})
	s.check(t, "Der Browser bricht ab, sobald Keycloak die neue Adresse hat", "true", fmt.Sprint(hasReachedKeycloak))
	s.check(t, "… und der Browser bricht dabei ab: ebenso", "false|false", member.access(t))

	member = newMember()
	member.releaseBeforePut(t)
	saved := member.saveAsAdmin(t, "admin-"+member.email, "")
	s.check(t, "Adresse in der Nutzerverwaltung, währenddessen gelöst: inzwischen geändert, Keycloak-Konto bleibt gesperrt", "1|false|false",
		has(saved.Body, "inzwischen")+"|"+member.access(t))

	// Keycloak nimmt die Adresse, aber nicht das Passwort: Die zweite Anfrage gibt die alte Adresse zurück
	member = newMember()
	fake.SetMinimumPasswordLength(20)
	member.interruption.set(http.MethodPut, "/reset-password", true, func() { member.releaseBeforePut(t) })
	member.saveAsAdmin(t, "zurueck-"+member.email, "neuespw123")
	fake.SetMinimumPasswordLength(0)
	keycloakUser, _ := fake.User(member.subject)
	s.check(t, "Alte Adresse zurückgegeben, währenddessen gelöst: Keycloak-Konto bleibt gesperrt", member.email+"|false|false", keycloakUser.Email+"|"+member.access(t))
}

// testReleaseTiming prüft die übrigen Momente am Weg „Als bestätigt markieren“.
func (s *suite) testReleaseTiming(t *testing.T, newMember func() *releasedMember) {
	// ---------- Zwischen Sperren und Lösen ----------
	member := newMember()
	member.unconfirm(t, false)
	reached, proceed, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	put := "/users/" + member.subject
	member.interruption.set(http.MethodPut, put, false, func() {
		member.interruption.set(http.MethodPut, put, true, func() {
			close(reached)
			<-proceed
		})
		go func() {
			defer close(released)
			s.adminClient.saveLoaded(t, member.path(), withValues(profileForm(member.nickname, member.email), "is_active", "on"))
		}()
		<-reached
	})
	s.markEmailConfirmed(t, member.id)
	s.check(t, "Bestätigt zwischen Sperren und Lösen: noch verknüpft, schon wieder gesperrt", "true|false", member.access(t))
	close(proceed)
	<-released
	s.check(t, "… danach gelöst und gesperrt", "false|false", member.access(t))

	// ---------- Die Rolle kommt zurück ----------
	member = newMember()
	member.unconfirm(t, false)
	put = "/users/" + member.subject
	member.interruption.set(http.MethodPut, put, true, func() {
		s.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2::bigint", member.id, member.teamRoleID)
		// Die nächste Änderung ist das Sperren beim Nachsehen
		member.interruption.set(http.MethodPut, put, true, func() {
			s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2::bigint)", member.id, member.teamRoleID)
		})
	})
	s.markEmailConfirmed(t, member.id)
	s.check(t, "Rolle weg und beim Nachsehen wieder da: verknüpft und eingeschaltet", "true|true", member.access(t))

	// ---------- Das Konto wird gelöscht ----------
	member = newMember()
	member.unconfirm(t, false)
	member.interruption.set(http.MethodPut, "/users/"+member.subject, false, func() {
		s.check(t, "Vorbereitung: Konto gelöscht", "200", s.adminClient.deleteHTMX(t, member.path()).code())
	})
	s.markEmailConfirmed(t, member.id)
	s.check(t, "Konto währenddessen gelöscht: Keycloak-Konto bleibt gesperrt", "false|false", member.access(t))

	// ---------- Die Antwort geht verloren ----------
	member = newMember()
	member.unconfirm(t, false)
	member.interruption.set(http.MethodPut, "/users/"+member.subject, false, func() {
		member.release(t)
		member.interruption.loseAnswer(http.MethodPut, "/users/"+member.subject)
	})
	s.markEmailConfirmed(t, member.id)
	s.check(t, "Gelöst, und die Antwort auf das Einschalten geht verloren: Keycloak-Konto bleibt gesperrt", "false|false", member.access(t))
}

// testReleaseWhileMoving löst Konten, die gerade erst verknüpft wurden: Die Bestätigung kam beim Anlegen des Keycloak-Kontos und wird nachgereicht.
func (s *suite) testReleaseWhileMoving(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	for number, way := range []struct {
		name string
		join func(member *newAccountMember)
	}{
		{"Umzug beim ersten Login", func(member *newAccountMember) { member.login(t, "passwort123") }},
		{"Übertragen", func(*newAccountMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }},
	} {
		member := &newAccountMember{s.newMovingMember(t, fake, teamRoleID, "KcGeloestUmzug"+strconv.Itoa(number), false)}
		interruption.set(http.MethodPost, "/users", true, func() {
			member.markConfirmed(t)
			interruption.set(http.MethodPut, "/users/"+fake.UserIDByEmail(member.email), false, func() {
				s.adminClient.saveLoaded(t, member.path(), withValues(profileForm(member.nickname, member.email), "is_active", "on"))
			})
		})
		way.join(member)
		s.check(t, way.name+": Bestätigung nachgereicht, währenddessen gelöst: Keycloak-Konto bleibt gesperrt", "false|"+member.email+" true|false|true", member.emailState(t))
	}
}

// testLostEnabling: Keycloak schaltet ein Konto für das Verknüpfen ein, aber die Antwort geht verloren. Verknüpft wird dann nicht, und niemand sonst
// sperrt es wieder.
func (s *suite) testLostEnabling(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	for number, way := range []struct {
		name string
		link func(member *movingMember)
	}{
		{"Login", func(member *movingMember) { member.login(t, "passwort123") }},
		{"Übertragen", func(*movingMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }},
	} {
		member := s.newMovingMember(t, fake, teamRoleID, "KcGeloestAntwort"+strconv.Itoa(number), true)
		subject := fake.AddUser(keycloaktest.User{Email: member.email, IsEmailVerified: true})
		interruption.loseAnswer(http.MethodPut, "/users/"+subject)
		way.link(member)
		s.check(t, way.name+": Antwort auf das Einschalten verloren: nicht verknüpft, wieder gesperrt", "false|true||false", member.state(t))
		s.check(t, "… der nächste Versuch verknüpft und schaltet ein", "303|true|false|passwort123|true", member.login(t, "passwort123")+"|"+member.state(t))
	}
}

// testAbortedConfirmation: Der Browser bricht ab, während Keycloak die Bestätigung bekommt. Hier ist sie schon gespeichert, und ohne Steuerung
// holte sie niemand nach: Wer sich mit Bestätigungspflicht registriert hat, bliebe dort gesperrt.
func (s *suite) testAbortedConfirmation(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	for number, moment := range []struct{ name, method string }{
		{"beim Lesen des Kontos", http.MethodGet},
		{"beim Einschalten", http.MethodPut},
	} {
		member := &releasedMember{s.newVerifiedEmailMember(t, fake, teamRoleID, "KcGeloestAbbruch"+strconv.Itoa(number)), interruption}
		member.unconfirm(t, true)
		interruption.abortRequest(s, moment.method, "/users/"+member.subject, false, s.anonymous, "/account/confirm-email",
			formValues("token", s.openConfirmationLink(t, member.id, member.email)))
		s.check(t, "Browser bricht "+moment.name+" ab: in Keycloak bestätigt und eingeschaltet", member.email+" true|"+member.email+" true|true|true|303",
			member.state(t)+"|"+member.access(t)+"|"+member.login(t, member.email))
	}
}

// testFailedCleanUp: Keycloak fällt aus, bevor Respawn ein Konto sperren kann, das niemandem mehr gehört. Von selbst holt das niemand nach, also muss
// das Log alles nennen, womit die Anleitung im Wiki beginnt, aber keine Adresse.
func (s *suite) testFailedCleanUp(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	const notChecked = "keycloak: an account that may have been released meanwhile was not checked, it may still be enabled in keycloak"
	const notCleanedUp = "keycloak: cleaning up after a failed link failed"
	// warningDuring führt action aus und liefert „Benutzer|Keycloak-Konto|Besitzer stehen in der Warnung|Adresse|noch eingeschaltet“
	warningDuring := func(message, userID, subject, ownerID string, action func()) string {
		logLengthBefore := len(appLog.String())
		action()
		fake.SetAdminUnavailable(false)
		line := s.transferLogLine(message, logLengthBefore) + " "
		return has(line, "user_id="+userID+" ") + "|" + has(line, "subject="+subject+" ") + "|" + has(line, "owner_id="+ownerID+" ") + "|" +
			has(line, "@example.org") + "|" + isEnabledAt(fake, subject)
	}
	unlink := func(userID string) { s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", userID) }
	loseKeycloak := func() { fake.SetAdminUnavailable(true) }

	// ---------- Nach dem Bestätigen ----------
	newMember := func(suffix string) (member *releasedMember, put string) {
		member = &releasedMember{s.newVerifiedEmailMember(t, fake, teamRoleID, "KcGeloestAusfall"+suffix), interruption}
		member.unconfirm(t, false)
		return member, "/users/" + member.subject
	}
	member, put := newMember("Niemand")
	interruption.set(http.MethodPut, put, true, func() { unlink(member.id); loseKeycloak() })
	s.check(t, "Keycloak fällt vor dem Nachsehen aus: Warnung nennt das Konto, das niemandem gehört", "1|1|1|0|true",
		warningDuring(notChecked, member.id, member.subject, "0", func() { s.markEmailConfirmed(t, member.id) }))

	member, put = newMember("Alt")
	successor, _ := newMember("Neu")
	interruption.set(http.MethodPut, put, true, func() {
		unlink(member.id)
		// Die nächste Änderung ist das Sperren beim Nachsehen. Genau dann bekommt jemand anderes das Keycloak-Konto
		interruption.set(http.MethodPut, put, true, func() {
			s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", successor.id, member.subject)
			loseKeycloak()
		})
	})
	s.check(t, "Keycloak fällt vor dem Wiedereinschalten aus: Warnung nennt den neuen Besitzer", "1|1|1|0|false",
		warningDuring(notChecked, member.id, member.subject, successor.id, func() { s.markEmailConfirmed(t, member.id) }))

	member, put = newMember("Entfernt")
	interruption.set(http.MethodPut, put, true, func() { unlink(member.id); fake.RemoveUser(member.subject) })
	s.check(t, "Keycloak-Konto vor dem Nachsehen gelöscht: nichts zu tun, also keine Warnung", "0|0|0|0|false",
		warningDuring(notChecked, member.id, member.subject, "0", func() { s.markEmailConfirmed(t, member.id) }))

	// ---------- Nach einer gescheiterten Verknüpfung ----------
	for number, way := range []struct {
		name string
		link func(member *movingMember)
	}{
		{"Login", func(member *movingMember) { member.login(t, "passwort123") }},
		{"Übertragen", func(*movingMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }},
	} {
		moving := s.newMovingMember(t, fake, teamRoleID, "KcGeloestAufraeumen"+strconv.Itoa(number), true)
		subject := fake.AddUser(keycloaktest.User{Email: moving.email, IsEmailVerified: true})
		interruption.set(http.MethodPut, "/users/"+subject, true, func() {
			s.exec(t, "DELETE FROM users WHERE id = $1", moving.id)
			loseKeycloak()
		})
		s.check(t, way.name+": Konto beim Verknüpfen gelöscht und Keycloak fällt aus: Warnung nennt das Keycloak-Konto", "1|1|1|0|true",
			warningDuring(notCleanedUp, strconv.FormatInt(moving.id, 10), subject, "0", func() { way.link(moving) }))
	}
}
