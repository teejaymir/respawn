//go:build e2e

package e2e

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Ein Konto wird gelöst oder an ein anderes Keycloak-Konto gehängt, während sein Passwort wechselt oder die lokale Kopie
// verschwinden soll (#243). Danach muss genau das richtige Passwort gelten, und ganz ohne darf niemand dastehen.

// copiedMember ist ein verknüpftes Team-Mitglied mit dem Passwort passwort123. Es ist angemeldet und hat davon hier noch eine Kopie aus der Zeit, als
// Kopien behalten wurden.
type copiedMember struct {
	*releasedMember
	owner *client
}

// newCopiedMember legt das Mitglied an. Die Kopie kommt nach dem Login, der sie sonst gleich wieder löschte.
func (s *suite) newCopiedMember(t *testing.T, fake *keycloaktest.Server, teamRoleID, nickname string, interruption *keycloakInterruption) *copiedMember {
	t.Helper()
	member := &copiedMember{releasedMember: &releasedMember{s.newVerifiedEmailMember(t, fake, teamRoleID, "KcKopie"+nickname), interruption}}
	member.owner = s.loginPlayer(t, member.email)
	s.exec(t, "UPDATE users SET password_hash = $2 WHERE id = $1", member.id, returnerLocalHash())
	return member
}

// relink hängt das Konto an ein anderes Keycloak-Konto ohne Passwort.
func (member *copiedMember) relink(t *testing.T) {
	member.subject = member.fake.AddUser(keycloaktest.User{Email: "anders-" + member.email, IsEnabled: true, IsEmailVerified: true})
	member.suite.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", member.id, member.subject)
}

// hasCopy sagt, ob hier noch ein Passwort steht.
func (member *copiedMember) hasCopy(t *testing.T) string {
	return member.suite.queryText(t, "SELECT (password_hash IS NOT NULL)::text FROM users WHERE id = $1", member.id)
}

// copyMatches sagt, welches Passwort hier steht: „neu“, „alt“ oder „keins“. Dafür ist die Verknüpfung kurz weg.
func (member *copiedMember) copyMatches(t *testing.T) string {
	if member.hasCopy(t) == "false" {
		return "keins"
	}
	// Ohne Team-Rolle und Verknüpfung entscheidet nur das lokale Passwort
	member.suite.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", member.id)
	member.suite.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2::bigint", member.id, member.teamRoleID)
	login := func(password string) string {
		return member.suite.newClient(t).post(t, "/login", formValues("email", member.email, "password", password)).code()
	}
	switch login("neuespw123") + "|" + login("passwort123") {
	case "303|401":
		return "neu"
	case "401|303":
		return "alt"
	}
	return "unklar"
}

// testReleaseDuringPasswordChange braucht die Anbindung ohne Abgleich und ohne lokale Kopien.
func (s *suite) testReleaseDuringPasswordChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kckopie%@example.org'")

	outcome := func(answer response, savedText string) string {
		switch {
		case has(answer.header("HX-Trigger"), savedText) == "1":
			return "gespeichert"
		case has(answer.Body, "inzwischen") == "1":
			return "inzwischen geändert"
		}
		return answer.code()
	}
	for number, way := range []struct {
		name string
		// change setzt das Passwort neuespw123 und liefert „gespeichert“, „inzwischen geändert“ oder den Status
		change func(member *copiedMember) string
		// wantChanged ist die Antwort, wenn die Verknüpfung währenddessen wechselt
		wantChanged string
	}{
		{"„Mein Konto“", func(member *copiedMember) string {
			answer := member.owner.postHTMX(t, "/account/password", formValues("current_password", "passwort123", "password", "neuespw123", "password_confirm", "neuespw123"))
			return outcome(answer, "Passwort ge")
		}, "gespeichert"},
		// Der Rest des Formulars ist dann veraltet, das Passwort gilt trotzdem
		{"Nutzerverwaltung", func(member *copiedMember) string {
			return outcome(member.saveAsAdmin(t, member.email, "neuespw123"), "gespeichert")
		}, "inzwischen geändert"},
		{"Passwort-Link", func(member *copiedMember) string {
			answer := s.anonymous.post(t, "/account/reset-password", formValues("token", s.openResetLink(t, member.id, "", member.email),
				"password", "neuespw123", "password_confirm", "neuespw123"))
			if has(answer.Body, "Neues Passwort speichern") == "1" {
				return "Formular mit Fehler"
			}
			return strings.Replace(answer.code(), "200", "gespeichert", 1)
		}, "gespeichert"},
	} {
		newMember := func(suffix string) *copiedMember {
			return s.newCopiedMember(t, fake, teamRoleID, strconv.Itoa(number)+suffix, interruption)
		}
		released := newMember("Geloest")
		interruption.set(http.MethodPut, "/reset-password", true, func() { released.release(t) })
		s.check(t, way.name+": gelöst, als Keycloak das neue Passwort hat: Es gilt auch hier, das alte nicht mehr", way.wantChanged+"|false|false|neu",
			way.change(released)+"|"+released.access(t)+"|"+released.copyMatches(t))

		relinked := newMember("Anders")
		interruption.set(http.MethodPut, "/reset-password", true, func() { relinked.relink(t) })
		s.check(t, way.name+": währenddessen an ein Keycloak-Konto ohne Passwort gehängt: Das neue bleibt hier stehen", way.wantChanged+"|neu",
			way.change(relinked)+"|"+relinked.copyMatches(t))

		unchanged := newMember("Gleich")
		s.check(t, way.name+", Gegenprobe ohne Lösen: Die Kopie ist weg, nur Keycloak hat das neue", "gespeichert|keins|true|true",
			way.change(unchanged)+"|"+unchanged.copyMatches(t)+"|"+unchanged.access(t))
	}
	s.testReleaseWhileDroppingCopy(t, fake, teamRoleID, interruption)
	s.testReleaseDuringPasswordCheck(t, fake, teamRoleID, interruption)
}

// testReleaseWhileDroppingCopy: Die Kopie soll weg, weil Keycloak das Passwort hat. Hängt das Konto inzwischen woanders, wäre sie das letzte.
func (s *suite) testReleaseWhileDroppingCopy(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	// ---------- Lokale Passwort-Kopien löschen ----------
	clearCopies := func() response {
		return s.adminClient.postHTMX(t, "/admin/settings/keycloak/local-passwords/clear", nil)
	}
	clearCopies() // Kopien früherer Tests
	for number, change := range []struct {
		name string
		run  func(member *copiedMember)
	}{
		{"an ein anderes Keycloak-Konto gehängt", func(member *copiedMember) { member.relink(t) }},
		{"gelöst", func(member *copiedMember) { member.release(t) }},
	} {
		keptBefore := mustAtoi(t, reportCount(clearCopies().Body, "Behalten"))
		member := s.newCopiedMember(t, fake, teamRoleID, "Loeschen"+strconv.Itoa(number), interruption)
		interruption.set(http.MethodGet, "/users/"+member.subject+"/credentials", true, func() { change.run(member) })
		report := clearCopies().Body
		s.check(t, "Kopien löschen, ein Konto währenddessen "+change.name+": Es behält sein Passwort und zählt als behalten", "0|1|alt",
			reportCount(report, "Gelöscht")+"|"+strconv.Itoa(mustAtoi(t, reportCount(report, "Behalten"))-keptBefore)+"|"+member.copyMatches(t))
	}

	// ---------- Login ----------
	member := s.newCopiedMember(t, fake, teamRoleID, "Login", interruption)
	interruption.set(http.MethodPost, "/token", true, func() { member.relink(t) })
	s.check(t, "Login, das Konto währenddessen an ein anderes Keycloak-Konto gehängt: klappt, das Passwort bleibt hier", "303|alt",
		member.login(t, member.email)+"|"+member.copyMatches(t))

	moving := s.newCopiedMember(t, fake, teamRoleID, "Umzug", interruption)
	fake.SetPassword(moving.subject, "")
	interruption.set(http.MethodPut, "/reset-password", true, func() { moving.release(t) })
	s.check(t, "Login zieht das Passwort nach Keycloak um, währenddessen gelöst: klappt, das Passwort bleibt hier", "303|false|false|alt",
		moving.login(t, moving.email)+"|"+moving.access(t)+"|"+moving.copyMatches(t))
}

// testReleaseDuringPasswordCheck: Keycloak meldet das Konto als gesperrt, weil es gerade gelöst wird. Das sagt nichts gegen das Passwort, es darf also
// weder „falsch“ heißen noch als Fehlversuch zählen.
func (s *suite) testReleaseDuringPasswordCheck(t *testing.T, fake *keycloaktest.Server, teamRoleID string, interruption *keycloakInterruption) {
	// Ohne Punkt: Solange das Konto verknüpft ist, geht der Satz mit dem Code weiter
	const wrong, noPassword, later = "Das aktuelle Passwort ist falsch", "Für dein Konto ist kein Passwort gesetzt.", "Die Änderung ist gerade nicht möglich."
	const locked = "Zu viele Fehlversuche."
	const maxFailures = 5 // wie maxOwnPasswordFailures
	for number, form := range []struct {
		name string
		send func(member *copiedMember, currentPassword string) response
		// stored ist danach wahr, wenn die Änderung hier gespeichert ist
		stored string
	}{
		{"E-Mail ändern", func(member *copiedMember, currentPassword string) response {
			newEmail := "neu-" + member.email
			return member.owner.postHTMX(t, "/account/email", formValues("email", newEmail, "email_confirm", newEmail, "current_password", currentPassword))
		}, "SELECT (email LIKE 'neu-%')::text FROM users WHERE id = $1"},
		{"Passwort ändern", func(member *copiedMember, currentPassword string) response {
			return member.owner.postHTMX(t, "/account/password", formValues("current_password", currentPassword, "password", "neuespw123", "password_confirm", "neuespw123"))
		}, "SELECT (password_hash IS NOT NULL AND password_hash <> '" + returnerLocalHash() + "')::text FROM users WHERE id = $1"},
	} {
		answerOf := func(member *copiedMember, currentPassword string) string {
			answer := form.send(member, currentPassword)
			for _, text := range []string{wrong, noPassword, later, locked} {
				if has(answer.Body, text) == "1" {
					return text
				}
			}
			return answer.code() + " " + s.queryText(t, form.stored, member.id)
		}
		newMember := func(suffix string, hasCopy bool) *copiedMember {
			member := s.newCopiedMember(t, fake, teamRoleID, "Pruefung"+strconv.Itoa(number)+suffix, interruption)
			if !hasCopy {
				s.exec(t, "UPDATE users SET password_hash = NULL WHERE id = $1", member.id)
			}
			return member
		}
		for _, testCase := range []struct {
			name, suffix, currentPassword string
			hasCopy, isBackInTeam         bool
			want                          string
		}{
			{"mit Kopie: gespeichert", "Kopie", "passwort123", true, false, "200 true"},
			{"mit Kopie, falsches Passwort: abgelehnt", "KopieFalsch", "falsches123", true, false, wrong},
			// Zurück im Team, aber noch nicht wieder verknüpft: Hier entscheidet ebenso die Kopie
			{"mit Kopie, Team-Rolle gleich wieder da: gespeichert", "Zurueck", "passwort123", true, true, "200 true"},
			{"ohne Passwort: sagt, wie es weitergeht", "Ohne", "passwort123", false, false, noPassword},
			{"ohne Passwort, falsches Passwort: abgelehnt", "OhneFalsch", "falsches123", false, false, wrong},
		} {
			member := newMember(testCase.suffix, testCase.hasCopy)
			if testCase.want == wrong { // Der Versuch während des Lösens ist dann der letzte erlaubte
				for range maxFailures - 1 {
					answerOf(member, testCase.currentPassword)
				}
			}
			interruption.set(http.MethodPost, "/token", false, func() {
				member.release(t)
				if testCase.isBackInTeam {
					s.giveRole(t, member.email, member.teamRoleID)
				}
			})
			s.check(t, form.name+", währenddessen gelöst, "+testCase.name, testCase.want, answerOf(member, testCase.currentPassword))
			if testCase.want == wrong {
				s.check(t, "… und als letzter Fehlversuch gezählt", locked, answerOf(member, testCase.currentPassword))
			}
		}

		// ---------- Das Lösen hängt noch, oder jemand hat das Konto in Keycloak von Hand gesperrt ----------
		releasing := newMember("Mitten", true)
		fake.SetUserEnabled(releasing.subject, false)
		s.exec(t, "DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2::bigint", releasing.id, releasing.teamRoleID)
		byHand := newMember("VonHand", true)
		fake.SetUserEnabled(byHand.subject, false)
		for range maxFailures {
			s.check(t, form.name+", das Lösen läuft noch: später noch einmal", later, answerOf(releasing, "passwort123"))
			s.check(t, form.name+", in Keycloak von Hand gesperrt: abgelehnt wie bisher", wrong, answerOf(byHand, "passwort123"))
		}
		s.check(t, form.name+": Das Lösen zählt nie als Fehlversuch, das gesperrte Konto schon", later+"|"+locked,
			answerOf(releasing, "passwort123")+"|"+answerOf(byHand, "passwort123"))
	}
}
