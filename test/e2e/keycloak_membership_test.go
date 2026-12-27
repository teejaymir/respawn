//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Ein- und Austritt aus dem Team. Wer eine Team-Rolle bekommt,
// wird in Keycloak angelegt oder verknüpft; wer sie verliert, wird dort gesperrt, aus den
// Gruppen genommen und gelöst – bei Rollenänderungen sofort, sonst durch den vollen Lauf.

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// testKeycloakTeamMembership läuft nach dem Abgleich: Anbindung an, Synchronisation aus, ohne
// lokale Kopien. Es nutzt nur frische Konten und lässt die Synchronisation aus zurück.
func (s *suite) testKeycloakTeamMembership(t *testing.T, fake *keycloaktest.Server) {
	ctx := context.Background()
	admin := s.adminClient
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	// Eine eigene Team-Rolle, die hier umgeschaltet und gelöscht werden darf
	exitRoleID := s.createTeamRole(t, "KcAustritt", false)

	// ---------- Helfer ----------
	userID := func(email string) string {
		return s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
	}
	subjectOf := func(email string) string {
		return s.queryText(t, "SELECT coalesce(keycloak_subject,'') FROM users WHERE email=$1", email)
	}
	isInGroup := func(groupPath, subject string) bool {
		group, found := fake.GroupByPath(groupPath)
		return found && slices.Contains(group.MemberIDs, subject)
	}
	// state: „unverknüpft|in Keycloak aktiv|in Gruppe Teilnehmer|in Gruppe KcAustritt“
	state := func(email, subject string) string {
		fakeUser, _ := fake.User(subject)
		return fmt.Sprintf("%t|%t|%t|%t", subjectOf(email) == "", fakeUser.IsEnabled,
			isInGroup("/Respawn/Teilnehmer", subject), isInGroup("/Respawn/KcAustritt", subject))
	}
	register := func(nickname, email string) {
		_, result := s.registerLocally(t, nickname, email)
		s.check(t, "Vorbereitung: Teilnehmer "+email, "303", result.code())
	}
	// saveUser speichert das Nutzerformular mit den genannten Rollen (zusätzlich Teilnehmer)
	saveUser := func(nickname, email string, isActive bool, roleIDs []string, extra ...string) {
		form := withValues(profileForm(nickname, email), extra...)
		form["roles"] = append([]string{participantRoleID}, roleIDs...)
		if isActive {
			form.Set("is_active", "on")
		}
		s.check(t, "Nutzer speichern: "+email, "303", admin.saveLoadedPage(t, "/admin/users/"+userID(email), form).code())
	}
	login := func(email, password string) string {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", password)).code()
	}
	saveRole := func(isTeam bool) {
		form := url.Values{"name": {"KcAustritt"}, "color": {"#336699"}}
		if isTeam {
			form.Set("is_team", "on")
		}
		s.check(t, fmt.Sprintf("Rolle KcAustritt speichern (Team %t)", isTeam), "303", admin.saveLoadedPage(t, "/admin/roles/"+exitRoleID, form).code())
	}
	fullRun := func() { s.application.SynchronizeKeycloakAccounts(ctx, s.appLogger) }
	team := []string{exitRoleID}

	// ---------- 1. Eintritt und Austritt bei eingeschalteter Synchronisation ----------
	s.saveKeycloakSyncSettings(t, fake, true)
	register("KcEin", "kc-ein@example.org")
	s.check(t, "Teilnehmer ist nicht in Keycloak", "false", isInFake(fake, "kc-ein@example.org"))
	saveUser("KcEin", "kc-ein@example.org", true, team)
	subject := subjectOf("kc-ein@example.org")
	s.check(t, "Team-Rolle bekommen: verknüpft, aktiv, in den Gruppen", "false|true|true|true", state("kc-ein@example.org", subject))
	joined, _ := fake.User(subject)
	s.check(t, "… Keycloak-Konto ohne Passwort, lokales bleibt bis zur Anmeldung", "|false|true",
		joined.Password+"|"+s.keycloakAccess(t, "kc-ein@example.org"))
	saveUser("KcEin", "kc-ein@example.org", true, nil)
	s.check(t, "Team-Rolle entfernt: gelöst, in Keycloak gesperrt, in keiner Gruppe", "true|false|false|false", state("kc-ein@example.org", subject))
	s.check(t, "… Keycloak-Konto nicht gelöscht", "true", isInFake(fake, "kc-ein@example.org"))
	s.check(t, "… mit lokaler Kopie klappt die Anmeldung sofort", "303", login("kc-ein@example.org", "respawn123"))
	fullRun()
	s.check(t, "… der volle Lauf lässt das gelöste Konto in Ruhe", "true|false|false|false", state("kc-ein@example.org", subject))

	// Wiedereintritt: Das vorhandene Konto wird nur verknüpft, wenn die Adresse auf beiden Seiten bestätigt ist. Wer sie nie bestätigt
	// hat, ist auch in Keycloak unbestätigt, dort schaltet es jemand von Hand ein (docs/betrieb/keycloak.md)
	saveUser("KcEin", "kc-ein@example.org", true, team)
	s.check(t, "Wiedereintritt ohne bestätigte Adresse: nicht verknüpft, bleibt gesperrt", "true|false|false|false", state("kc-ein@example.org", subject))
	fake.SetEmailVerified(subject, true)
	saveUser("KcEin", "kc-ein@example.org", true, team)
	s.check(t, "… nur in Keycloak bestätigt: genügt nicht", "true|false|false|false", state("kc-ein@example.org", subject))
	s.check(t, "„Als bestätigt markieren“", "/admin/users/"+userID("kc-ein@example.org"),
		s.markEmailConfirmed(t, userID("kc-ein@example.org")).header("HX-Redirect"))
	s.check(t, "… danach mit demselben Keycloak-Konto verknüpft und wieder aktiv", subject+"|false|true|true|true",
		subjectOf("kc-ein@example.org")+"|"+state("kc-ein@example.org", subject))

	// ---------- 2. Austritt ohne lokale Kopie ----------
	s.check(t, "Anmeldung als Team-Mitglied: Passwort wandert nach Keycloak", "303|false|false",
		login("kc-ein@example.org", "respawn123")+"|"+s.keycloakAccess(t, "kc-ein@example.org"))
	saveUser("KcEin", "kc-ein@example.org", true, nil)
	s.check(t, "Austritt: unverknüpft, kein lokales Passwort", "true|false", s.keycloakAccess(t, "kc-ein@example.org"))
	s.check(t, "… Anmeldung ohne lokale Kopie scheitert", "401", login("kc-ein@example.org", "respawn123"))
	s.check(t, "… Nutzerseite und Liste zeigen „Kein Passwort“", "1|1",
		has(admin.get(t, "/admin/users/"+userID("kc-ein@example.org")).Body, "Kein Passwort")+"|"+
			has(admin.get(t, "/admin/users?source=no_password&q=kc-ein%40").Body, "kc-ein"))

	// Austritt zusammen mit einem neuen Passwort: Es wird lokal gespeichert, nicht in Keycloak
	register("KcNeuPw", "kc-neupw@example.org")
	saveUser("KcNeuPw", "kc-neupw@example.org", true, team)
	newPasswordSubject := subjectOf("kc-neupw@example.org")
	saveUser("KcNeuPw", "kc-neupw@example.org", true, nil, "password", "ganzneu123")
	newPasswordFake, _ := fake.User(newPasswordSubject)
	s.check(t, "Austritt mit neuem Passwort: lokal gespeichert, Keycloak ohne", "true|true|false|",
		s.keycloakAccess(t, "kc-neupw@example.org")+"|"+fmt.Sprint(newPasswordFake.IsEnabled)+"|"+newPasswordFake.Password)
	s.check(t, "… Anmeldung mit dem neuen Passwort", "303", login("kc-neupw@example.org", "ganzneu123"))

	// ---------- 3. Eigenschaft „Team“ ausschalten und Rolle löschen ----------
	register("KcRolle", "kc-rolle@example.org")
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-rolle@example.org'")
	saveUser("KcRolle", "kc-rolle@example.org", true, team)
	roleSubject := subjectOf("kc-rolle@example.org")
	saveRole(false)
	s.check(t, "„Team“ aus: gelöst, gesperrt, in keiner Gruppe (auch nicht der Rolle)", "true|false|false|false", state("kc-rolle@example.org", roleSubject))
	saveRole(true)
	s.check(t, "„Team“ wieder an: dasselbe Konto verknüpft, aktiv, in den Gruppen", roleSubject+"|false|true|true|true",
		subjectOf("kc-rolle@example.org")+"|"+state("kc-rolle@example.org", roleSubject))

	// ---------- 4. Keycloak beim Austritt nicht erreichbar ----------
	fake.SetUnavailable(true)
	saveUser("KcRolle", "kc-rolle@example.org", true, nil)
	fullRun()
	fake.SetUnavailable(false)
	s.check(t, "Keycloak aus: Rolle lokal entfernt, Verknüpfung bleibt", "false|true|true|true", state("kc-rolle@example.org", roleSubject))
	fullRun()
	s.check(t, "… der nächste volle Lauf löst", "true|false|false|false", state("kc-rolle@example.org", roleSubject))
	s.check(t, "… die Keycloak-Seite zeigt den Lauf mit den gelösten Konten", "1|1",
		has(admin.get(t, "/admin/settings/keycloak").Body, "Ehemalige gesperrt und gelöst</dt><dd>1<")+"|"+
			has(admin.get(t, "/admin/settings/keycloak").Body, "braucht „Passwort vergessen“"))

	// ---------- 5. Voller Lauf: schon verknüpfte Teilnehmer, gesperrtes Mitglied, erster Admin ----------
	// linkDirectly stellt den Zustand von vor dem Update her: verknüpft, aktiv, in der Gruppe
	linkDirectly := func(email string) string {
		legacySubject := fake.AddUser(keycloaktest.User{Email: email, Password: "keycloak123", IsEnabled: true, IsEmailVerified: true})
		s.exec(t, "UPDATE users SET keycloak_subject=$2 WHERE email=$1", email, legacySubject)
		group, _ := fake.GroupByPath("/Respawn/Teilnehmer")
		fake.AddGroupMember(group.ID, legacySubject)
		return legacySubject
	}
	register("KcAlt", "kc-alt@example.org")
	legacySubject := linkDirectly("kc-alt@example.org")
	register("KcGesperrt", "kc-gesperrt@example.org")
	saveUser("KcGesperrt", "kc-gesperrt@example.org", true, team)
	lockedSubject := subjectOf("kc-gesperrt@example.org")
	saveUser("KcGesperrt", "kc-gesperrt@example.org", false, team)
	firstAdminSubject := fake.AddUser(keycloaktest.User{Email: "chef@example.org", IsEnabled: true, IsEmailVerified: true})
	s.exec(t, "UPDATE users SET keycloak_subject=$1 WHERE is_first_admin", firstAdminSubject)
	fullRun()
	s.check(t, "Voller Lauf löst den verknüpften Teilnehmer", "true|false|false|false", state("kc-alt@example.org", legacySubject))
	s.check(t, "… gesperrtes Team-Mitglied bleibt verknüpft und gesperrt", lockedSubject+"|false|false|false|false",
		subjectOf("kc-gesperrt@example.org")+"|"+state("kc-gesperrt@example.org", lockedSubject))
	firstAdminFake, _ := fake.User(firstAdminSubject)
	s.check(t, "… erster Administrator unberührt", firstAdminSubject+"|true",
		s.queryText(t, "SELECT keycloak_subject FROM users WHERE is_first_admin")+"|"+fmt.Sprint(firstAdminFake.IsEnabled))
	s.exec(t, "UPDATE users SET keycloak_subject=NULL WHERE is_first_admin")

	// ---------- 6. Voller Lauf holt verpasste Eintritte nach ----------
	for _, name := range []string{"Nach", "NachZu", "NachFremd", "NachUnbest"} {
		email := "kc-" + strings.ToLower(name) + "@example.org"
		register("Kc"+name, email)
		s.giveRole(t, email, exitRoleID)
	}
	s.exec(t, "UPDATE users SET is_active=false WHERE email='kc-nachzu@example.org'")
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-nachfremd@example.org'")
	unverifiedSubject := fake.AddUser(keycloaktest.User{Email: "kc-nachfremd@example.org", IsEnabled: true})
	unconfirmedSubject := fake.AddUser(keycloaktest.User{Email: "kc-nachunbest@example.org", IsEnabled: false, IsEmailVerified: true})
	fullRun()
	s.check(t, "Voller Lauf verknüpft das fehlende Mitglied samt Gruppen", "false|true|true|true", state("kc-nach@example.org", subjectOf("kc-nach@example.org")))
	s.check(t, "… gesperrtes Mitglied bekommt kein Keycloak-Konto", "false|", isInFake(fake, "kc-nachzu@example.org")+"|"+subjectOf("kc-nachzu@example.org"))
	s.check(t, "… in Keycloak unbestätigte Adresse: nicht verknüpft", "true|true|false|false", state("kc-nachfremd@example.org", unverifiedSubject))
	s.check(t, "… hier unbestätigte Adresse: nicht verknüpft, nicht entsperrt", "true|false|false|false", state("kc-nachunbest@example.org", unconfirmedSubject))
	problems := admin.get(t, "/admin/settings/keycloak").Body
	s.check(t, "… beides steht als Problem im Bericht", "1|1",
		has(problems, "kc-nachfremd@example.org wurde nicht verknüpft")+"|"+has(problems, "kc-nachunbest@example.org wurde nicht verknüpft"))

	// ---------- 7. Synchronisation aus: Austritt sperrt trotzdem, der Lauf legt nichts an ----------
	saveRole(false) // alle aus diesem Abschnitt verlassen das Team
	saveRole(true)
	s.saveKeycloakSyncSettings(t, fake, false)
	register("KcAus", "kc-aus@example.org")
	s.exec(t, "UPDATE users SET email_confirmed_at=now() WHERE email='kc-aus@example.org'")
	saveUser("KcAus", "kc-aus@example.org", true, team)
	offSubject := subjectOf("kc-aus@example.org")
	s.check(t, "Ohne Synchronisation: Eintritt verknüpft, ohne Gruppen", "false|true|false|false", state("kc-aus@example.org", offSubject))
	saveUser("KcAus", "kc-aus@example.org", true, nil)
	s.check(t, "… Austritt sperrt und löst", "true|false|false|false", state("kc-aus@example.org", offSubject))
	saveUser("KcAus", "kc-aus@example.org", true, team)
	s.check(t, "… Wiedereintritt entsperrt dasselbe Konto", offSubject+"|false|true|false|false",
		subjectOf("kc-aus@example.org")+"|"+state("kc-aus@example.org", offSubject))

	register("KcAltAus", "kc-altaus@example.org")
	legacyOffSubject := linkDirectly("kc-altaus@example.org")
	register("KcWartet", "kc-wartet@example.org")
	s.giveRole(t, "kc-wartet@example.org", exitRoleID)
	fullRun()
	s.check(t, "Voller Lauf ohne Synchronisation löst den verknüpften Teilnehmer", "true|false", fmt.Sprintf("%t|%t",
		subjectOf("kc-altaus@example.org") == "", func() bool { user, _ := fake.User(legacyOffSubject); return user.IsEnabled }()))
	s.check(t, "… und legt für unverknüpfte Mitglieder nichts an", "false", isInFake(fake, "kc-wartet@example.org"))

	// Gesperrte Mitglieder: Weder die Übertragung noch das Anlegen durch einen Admin öffnet ihnen etwas
	register("KcSperrUeb", "kc-sperrueb@example.org")
	s.giveRole(t, "kc-sperrueb@example.org", exitRoleID)
	s.exec(t, "UPDATE users SET is_active=false, email_confirmed_at=now() WHERE email='kc-sperrueb@example.org'")
	transferred := admin.postHTMX(t, "/admin/settings/keycloak/transfer", nil)
	s.check(t, "Übertragen legt für ein gesperrtes Mitglied kein Keycloak-Konto an", "false||1",
		isInFake(fake, "kc-sperrueb@example.org")+"|"+subjectOf("kc-sperrueb@example.org")+"|"+has(transferred.Body, "Konto ist gesperrt"))
	saveUser("KcSperrUeb", "kc-sperrueb@example.org", true, team)
	s.check(t, "… beim Entsperren tritt es bei", "false|true|false|false",
		state("kc-sperrueb@example.org", subjectOf("kc-sperrueb@example.org")))
	lockedForm := withValues(profileForm("KcSperrNeu", "kc-sperrneu@example.org"), "password", "passwort123", "roles", exitRoleID)
	s.check(t, "Admin legt ein gesperrtes Team-Mitglied an: nur lokal", "303|false|",
		admin.post(t, "/admin/users", lockedForm).code()+"|"+isInFake(fake, "kc-sperrneu@example.org")+"|"+subjectOf("kc-sperrneu@example.org"))

	// ---------- 8. Löschen ohne Synchronisation, dann die Team-Rolle löschen ----------
	register("KcLoesch", "kc-loesch@example.org")
	saveUser("KcLoesch", "kc-loesch@example.org", true, team)
	deletedSubject := subjectOf("kc-loesch@example.org")
	s.check(t, "Nutzerseite kündigt die Sperre beim Löschen an", "1",
		has(admin.get(t, "/admin/users/"+userID("kc-loesch@example.org")).Body, "wird deaktiviert, aber nicht gelöscht"))
	s.check(t, "Konto löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+userID("kc-loesch@example.org")).header("HX-Redirect"))
	deletedFake, _ := fake.User(deletedSubject)
	s.check(t, "… Keycloak-Konto bleibt, aber gesperrt", "true|false", isInFake(fake, "kc-loesch@example.org")+"|"+fmt.Sprint(deletedFake.IsEnabled))

	s.deleteRole(t, exitRoleID)
	s.check(t, "Rolle gelöscht: ihr Mitglied ist gelöst und gesperrt", "true|false|false|false", state("kc-aus@example.org", offSubject))
}
