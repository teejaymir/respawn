//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Ein einzelnes Konto oder eine einzelne Gruppe, die Keycloak ablehnt, hält den Abgleich der
// anderen nicht auf (#253). Ist Keycloak ganz ausgefallen, endet der Lauf weiterhin sofort.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// syncAbortedMessage steht im Bericht, wenn der volle Lauf abgebrochen wurde.
const syncAbortedMessage = "Der Lauf wurde abgebrochen"

// refusedMember ist ein verknüpftes Team-Mitglied dieses Teils.
type refusedMember struct{ nickname, email, path, subject string }

// refusedAccountTest hält, was die Prüfungen dieses Teils gemeinsam brauchen. Das erste Mitglied trägt in Respawn einen Namen,
// den Keycloak nicht nimmt; der volle Lauf geht nach ID, die beiden anderen kommen also nach ihm dran.
type refusedAccountTest struct {
	*suite
	fake                          *keycloaktest.Server
	teamRoleID, participantRoleID string
	first, second, third          refusedMember
}

// testKeycloakRefusedAccount prüft den vollen Lauf und den Abgleich nach einer Änderung, während Keycloak einzelne Anfragen
// ablehnt. Steuerung danach aus.
func (s *suite) testKeycloakRefusedAccount(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	refused := &refusedAccountTest{suite: s, fake: fake, teamRoleID: teamRoleID,
		participantRoleID: s.queryText(t, "SELECT id FROM roles WHERE name = 'Teilnehmer'")}
	s.saveKeycloakSyncSettings(t, fake, true)
	refused.first = refused.createMember(t, "KcAbgelehnt-1", "kc-abgelehnt-1@example.org")
	refused.second = refused.createMember(t, "KcAbgelehnt-2", "kc-abgelehnt-2@example.org")
	refused.third = refused.createMember(t, "KcAbgelehnt-3", "kc-abgelehnt-3@example.org")
	defer fake.FailAdminRequests(nil)

	refused.checkRefusedName(t)
	refused.checkLockWithRefusedName(t)
	refused.checkTakenAddress(t)
	refused.checkStoredRefusedName(t)
	refused.checkUnreadableAccounts(t)
	refused.checkRefusedMembership(t)
	refused.checkRefusedGroups(t)
	refused.checkRefusedGroupsInSingleUpdate(t)
	refused.checkOutage(t)

	fake.FailAdminRequests(nil)
	s.saveKeycloakSyncSettings(t, fake, false)
	s.exec(t, "DELETE FROM users WHERE email LIKE 'kc-abgelehnt-%'")
}

// createMember legt ein aktives Team-Mitglied an, es wird dabei verknüpft.
func (r *refusedAccountTest) createMember(t *testing.T, nickname, email string) refusedMember {
	t.Helper()
	r.check(t, "Vorbereitung: "+email, "303", r.adminClient.post(t, "/admin/users", withValues(profileForm(nickname, email),
		"is_active", "on", "roles", r.participantRoleID, "roles", r.teamRoleID, "password", "passwort123")).code())
	return refusedMember{nickname, email, "/admin/users/" + r.queryText(t, "SELECT id FROM users WHERE email = $1", email),
		r.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1", email)}
}

// save speichert ein Mitglied über die Nutzerverwaltung, mit Nachname, Status und zusätzlichen Rollen.
func (r *refusedAccountTest) save(t *testing.T, member refusedMember, lastName string, isActive bool, extraRoleIDs ...string) {
	t.Helper()
	form := withValues(profileForm(member.nickname, member.email), "roles", r.participantRoleID, "roles", r.teamRoleID)
	form.Set("last_name", lastName)
	if isActive {
		form.Set("is_active", "on")
	}
	for _, roleID := range extraRoleIDs {
		form.Add("roles", roleID)
	}
	r.check(t, member.nickname+" speichern", "303", r.adminClient.saveLoadedPage(t, member.path, form).code())
}

// run startet den vollen Lauf und liefert die Seite mit seinem Bericht.
func (r *refusedAccountTest) run(t *testing.T) string {
	t.Helper()
	r.application.SynchronizeKeycloakAccounts(context.Background(), r.appLogger)
	return r.adminClient.get(t, "/admin/settings/keycloak").Body
}

// state beschreibt ein Mitglied in Keycloak: „Vorname Nachname|aktiv“.
func (r *refusedAccountTest) state(member refusedMember) string {
	user, _ := r.fake.User(member.subject)
	return user.FirstName + " " + user.LastName + "|" + fmt.Sprint(user.IsEnabled)
}

// disarrange verstellt Namen und Status eines Mitglieds in Keycloak, wie von Hand.
func (r *refusedAccountTest) disarrange(members ...refusedMember) {
	for _, member := range members {
		r.fake.SetUserNames(member.subject, "Falsch", "Falsch")
		r.fake.SetUserEnabled(member.subject, false)
	}
}

// arrange stellt Mitglieder in Keycloak auf den Stand „Max Muster, aktiv“. So hängt keine Prüfung davon ab, was die davor
// hinterlassen hat.
func (r *refusedAccountTest) arrange(members ...refusedMember) {
	for _, member := range members {
		r.fake.SetUserNames(member.subject, "Max", "Muster")
		r.fake.SetUserEnabled(member.subject, true)
	}
}

// isInGroup sagt, ob ein Mitglied in der Gruppe einer Rolle ist.
func (r *refusedAccountTest) isInGroup(roleName string, member refusedMember) string {
	group, _ := r.fake.GroupByPath("/Respawn/" + roleName)
	return fmt.Sprint(slices.Contains(group.MemberIDs, member.subject))
}

// fail lässt im Fake jede Anfrage mit dieser Methode scheitern, deren Pfad so beginnt.
func (r *refusedAccountTest) fail(method, pathPrefix string) {
	r.fake.FailAdminRequests(func(requestMethod, apiPath string) int {
		if requestMethod == method && strings.HasPrefix(apiPath, pathPrefix) {
			return http.StatusInternalServerError
		}
		return 0
	})
}

// checkRefusedName: Ein abgelehnter Name lässt die Konten dahinter nicht liegen, und Adresse und Status kommen trotzdem an.
func (r *refusedAccountTest) checkRefusedName(t *testing.T) {
	r.save(t, r.first, "Muster (Orga)", true)
	r.check(t, "Name mit Klammer: Keycloak lehnt ihn ab, dort bleibt der alte", "Max Muster|true", r.state(r.first))

	r.disarrange(r.first, r.second, r.third)
	page := r.run(t)
	r.check(t, "Abgelehnter Name: die Konten dahinter stimmen nach dem vollen Lauf", "Max Muster|true / Max Muster|true",
		r.state(r.second)+" / "+r.state(r.third))
	r.check(t, "… beim abgelehnten stimmt wenigstens der Status", "Falsch Falsch|true", r.state(r.first))
	r.check(t, "… der Bericht nennt Konto und Grund, der Lauf ist nicht abgebrochen", "1|0",
		has(page, "Keycloak nimmt den Namen des Kontos "+r.first.email+" nicht an")+"|"+has(page, syncAbortedMessage))

	const newEmail = "kc-abgelehnt-1neu@example.org"
	r.exec(t, "UPDATE users SET email = $2 WHERE keycloak_subject = $1", r.first.subject, newEmail)
	r.run(t)
	renamed, _ := r.fake.User(r.first.subject)
	r.check(t, "… auch eine neue Adresse kommt an", newEmail, renamed.Email)
	r.exec(t, "UPDATE users SET email = $2 WHERE keycloak_subject = $1", r.first.subject, r.first.email)

	// Ein Fehler ohne erkennbaren Grund bei einem Konto: ebenfalls nur dieses
	r.disarrange(r.first, r.second)
	r.fail(http.MethodPut, "/users/"+r.first.subject)
	page = r.run(t)
	r.fake.FailAdminRequests(nil)
	r.check(t, "Keycloak meldet zu einem Konto einen Fehler: das nächste stimmt, der Bericht nennt das eine", "Falsch Falsch|false / Max Muster|true / 1|0",
		r.state(r.first)+" / "+r.state(r.second)+" / "+
			has(page, "Das Konto "+r.first.email+" konnte in Keycloak nicht aktualisiert werden (Details im Log)")+"|"+has(page, syncAbortedMessage))
	r.run(t)
}

// checkLockWithRefusedName: Sperren und Entsperren kommen an, auch wenn Keycloak den Namen nicht nimmt.
func (r *refusedAccountTest) checkLockWithRefusedName(t *testing.T) {
	isEnabled := func(member refusedMember) string {
		user, _ := r.fake.User(member.subject)
		return fmt.Sprint(user.IsEnabled)
	}
	r.arrange(r.first, r.second)
	r.save(t, r.first, "Muster (Orga)", false)
	r.check(t, "Abgelehnter Name, in Respawn gesperrt: sofort auch in Keycloak", "false", isEnabled(r.first))
	r.fake.SetUserEnabled(r.first.subject, true)
	r.run(t)
	r.check(t, "… von Hand wieder aktiviert: Der volle Lauf sperrt es", "false", isEnabled(r.first))
	r.save(t, r.first, "Muster (Orga)", true)
	r.check(t, "… in Respawn entsperrt: sofort auch in Keycloak", "true", isEnabled(r.first))

	// Umgekehrt: Der ungültige Name steht schon in Keycloak, dort scheitert dann auch das Sperren allein
	r.fake.SetUserNames(r.second.subject, "Max", "Alt (Orga)")
	r.save(t, r.second, "Muster", false)
	r.check(t, "Ungültiger Name nur in Keycloak: Sperren kommt an, der Name wird ersetzt", "Max Muster|false", r.state(r.second))
	r.save(t, r.second, "Muster", true)
}

// checkTakenAddress: Ist die Adresse in Keycloak vergeben, kommt eine Sperre an, ein Entsperren nicht. Sonst wäre dort ein Konto
// mit falscher Adresse aktiv.
func (r *refusedAccountTest) checkTakenAddress(t *testing.T) {
	const takenEmail = "kc-abgelehnt-vergeben@example.org"
	otherID := r.fake.AddUser(keycloaktest.User{Email: takenEmail, IsEnabled: true, IsEmailVerified: true})
	setInRespawn := func(email string, isActive bool) {
		r.exec(t, "UPDATE users SET email = $2, is_active = $3 WHERE keycloak_subject = $1", r.third.subject, email, isActive)
	}
	emailAndStatus := func() string {
		user, _ := r.fake.User(r.third.subject)
		return user.Email + "|" + fmt.Sprint(user.IsEnabled)
	}
	r.arrange(r.third)
	setInRespawn(takenEmail, false)
	r.run(t)
	r.check(t, "Adresse in Keycloak vergeben, in Respawn gesperrt: Die Sperre kommt an", r.third.email+"|false", emailAndStatus())
	setInRespawn(takenEmail, true)
	page := r.run(t)
	r.check(t, "… wieder entsperrt: bleibt dort gesperrt, solange die Adresse nicht stimmt, und steht im Bericht", r.third.email+"|false|1",
		emailAndStatus()+"|"+has(page, "Das Konto "+takenEmail+" konnte in Keycloak nicht aktualisiert werden (E-Mail-Adresse vergeben"))
	r.fake.RemoveUser(otherID)
	setInRespawn(r.third.email, true)
	r.run(t)
	r.check(t, "… Adresse stimmt wieder: aktiv", r.third.email+"|true", emailAndStatus())
}

// checkStoredRefusedName: Nimmt Keycloak den Namen nicht mehr, den es selbst gespeichert hat, lehnt es auch das Sperren allein ab. Mit
// dem Namen aus Respawn kommt die Sperre trotzdem an, notfalls ohne die Zeichen, die Keycloak nicht nimmt, sogar bei vergebener Adresse.
func (r *refusedAccountTest) checkStoredRefusedName(t *testing.T) {
	const takenEmail = "kc-abgelehnt-vergeben@example.org"
	otherID := r.fake.AddUser(keycloaktest.User{Email: takenEmail, IsEnabled: true, IsEmailVerified: true})
	lockInRespawn := func(email, lastName string) {
		r.fake.SetUserNames(r.third.subject, "Max", "Alt (Orga)")
		r.fake.SetUserEnabled(r.third.subject, true)
		r.exec(t, "UPDATE users SET email = $2, last_name = $3, is_active = false WHERE keycloak_subject = $1", r.third.subject, email, lastName)
	}
	problems := func(page, email string) string {
		return has(page, "Das Konto "+email+" konnte in Keycloak nicht aktualisiert werden (Details im Log)") + "|" +
			has(page, "Das Konto "+email+" konnte in Keycloak nicht aktualisiert werden (E-Mail-Adresse vergeben")
	}

	lockInRespawn(takenEmail, "Muster")
	page := r.run(t)
	r.check(t, "Ungültiger Name in Keycloak und Adresse vergeben: Die Sperre kommt an, der Bericht nennt die Adresse", "Max Muster|false / 0|1",
		r.state(r.third)+" / "+problems(page, takenEmail))
	lockInRespawn(takenEmail, "Neu (Orga)")
	page = r.run(t)
	r.check(t, "… Name auch in Respawn ungültig: Die Sperre kommt an, in Keycloak steht der Name ohne Klammern", "Max Neu Orga|false / 0|1",
		r.state(r.third)+" / "+problems(page, takenEmail))
	r.fake.RemoveUser(otherID)
	lockInRespawn(r.third.email, "Neu (Orga)")
	page = r.run(t)
	r.check(t, "Name auf beiden Seiten ungültig: Die Sperre kommt an, der Bericht nennt den Namen", "Max Neu Orga|false / 0|0|1",
		r.state(r.third)+" / "+problems(page, r.third.email)+"|"+has(page, "Keycloak nimmt den Namen des Kontos "+r.third.email+" nicht an"))
	r.run(t)
	r.check(t, "… der nächste Lauf ändert daran nichts", "Max Neu Orga|false", r.state(r.third))
	r.exec(t, "UPDATE users SET is_active = true WHERE keycloak_subject = $1", r.third.subject)
	r.run(t)
	r.check(t, "… entsperrt: wieder aktiv, der Name bleibt ohne Klammern", "Max Neu Orga|true", r.state(r.third))
	r.exec(t, "UPDATE users SET is_active = false WHERE keycloak_subject = $1", r.third.subject)
	r.save(t, r.third, "Muster", false)
	r.check(t, "… Name in Respawn berichtigt: Name und Sperre kommen sofort an", "Max Muster|false", r.state(r.third))
	r.save(t, r.third, "Muster", true)
}

// checkUnreadableAccounts: Lassen sich die Konten in Keycloak nicht auflisten, bleiben sie, wie sie sind, und die Gruppen kommen trotzdem dran.
func (r *refusedAccountTest) checkUnreadableAccounts(t *testing.T) {
	r.arrange(r.first, r.second, r.third)
	r.disarrange(r.second)
	r.exec(t, "DELETE FROM user_roles WHERE role_id = $1 AND user_id = (SELECT id FROM users WHERE email = $2)", r.participantRoleID, r.third.email)
	r.fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodGet && apiPath == "/users" {
			return http.StatusInternalServerError
		}
		return 0
	})
	page := r.run(t)
	r.fake.FailAdminRequests(nil)
	r.check(t, "Konten lesen scheitert: die Gruppen stimmen, der Bericht nennt es und hält niemanden für unbekannt", "false|Falsch Falsch|false / 1|0|0",
		r.isInGroup("Teilnehmer", r.third)+"|"+r.state(r.second)+" / "+has(page, "Die Konten in Keycloak konnten nicht gelesen werden (Details im Log)")+"|"+
			has(page, "den Keycloak nicht kennt")+"|"+has(page, syncAbortedMessage))
	r.giveRole(t, r.third.email, r.participantRoleID)
	r.run(t)
	r.check(t, "… der nächste Lauf holt sie nach", "Max Muster|true|true", r.state(r.second)+"|"+r.isInGroup("Teilnehmer", r.third))
}

// checkRefusedMembership: Lässt sich ein Mitglied nicht in eine Gruppe aufnehmen oder daraus entfernen, gilt das nur für dieses.
func (r *refusedAccountTest) checkRefusedMembership(t *testing.T) {
	const earlierRole, laterRole = "KcAbgelehnt A", "KcAbgelehnt B"
	earlierRoleID, laterRoleID := r.createTeamRole(t, earlierRole, false), r.createTeamRole(t, laterRole, false)
	membership := func(roleName string) string {
		return r.isInGroup(roleName, r.first) + "," + r.isInGroup(roleName, r.second) + "," + r.isInGroup(roleName, r.third)
	}

	// ---------- Voller Lauf ----------
	for _, member := range []refusedMember{r.first, r.second, r.third} {
		r.giveRole(t, member.email, earlierRoleID)
		r.giveRole(t, member.email, laterRoleID)
	}
	r.disarrange(r.second)
	r.fail(http.MethodPut, "/users/"+r.first.subject+"/groups/")
	page := r.run(t)
	r.check(t, "Aufnehmen scheitert bei einem Mitglied: alle anderen sind in beiden Gruppen, die Konten stimmen",
		"false,true,true|false,true,true|Max Muster|true", membership(earlierRole)+"|"+membership(laterRole)+"|"+r.state(r.second))
	r.check(t, "… der Bericht nennt Konto und jede Rolle, der Lauf ist nicht abgebrochen", "1|1|0",
		has(page, "Das Konto "+r.first.email+" konnte nicht in die Gruppe der Rolle „"+earlierRole+"“ aufgenommen werden")+"|"+
			has(page, "Das Konto "+r.first.email+" konnte nicht in die Gruppe der Rolle „"+laterRole+"“ aufgenommen werden")+"|"+has(page, syncAbortedMessage))
	r.fake.FailAdminRequests(nil)
	r.run(t)

	r.exec(t, "DELETE FROM user_roles WHERE role_id = ANY(ARRAY[$1, $2]::bigint[])", earlierRoleID, laterRoleID)
	r.disarrange(r.second)
	r.fail(http.MethodDelete, "/users/"+r.first.subject+"/groups/")
	page = r.run(t)
	r.check(t, "Entfernen scheitert bei einem Mitglied: alle anderen sind draußen, die Konten stimmen",
		"true,false,false|true,false,false|Max Muster|true", membership(earlierRole)+"|"+membership(laterRole)+"|"+r.state(r.second))
	r.check(t, "… der Bericht nennt Konto und Rolle, der Lauf ist nicht abgebrochen", "1|0",
		has(page, "Das Konto "+r.first.email+" konnte nicht aus der Gruppe der Rolle „"+earlierRole+"“ entfernt werden")+"|"+has(page, syncAbortedMessage))

	// Jemand ohne Konto in Respawn heißt im Bericht wie in Keycloak
	strangerID := r.fake.AddUser(keycloaktest.User{Email: "kc-abgelehnt-fremd@example.org", IsEnabled: true})
	earlierGroup, _ := r.fake.GroupByPath("/Respawn/" + earlierRole)
	r.fake.AddGroupMember(earlierGroup.ID, strangerID)
	r.fail(http.MethodDelete, "/users/"+strangerID+"/groups/")
	r.check(t, "… auch wer in Respawn kein Konto hat, steht mit seiner Keycloak-ID da", "1",
		has(r.run(t), "Das Konto "+strangerID+" konnte nicht aus der Gruppe der Rolle „"+earlierRole+"“ entfernt werden"))
	r.fake.FailAdminRequests(nil)
	r.fake.RemoveUser(strangerID)
	r.run(t)

	// ---------- Abgleich nach einer Änderung ----------
	r.save(t, r.first, "Muster (Orga)", true, earlierRoleID)
	r.check(t, "Abgelehnter Name, neue Rolle: sofort in ihrer Gruppe", "true", r.isInGroup(earlierRole, r.first))
	r.fail(http.MethodPut, "/users/"+r.second.subject+"/groups/"+earlierGroup.ID)
	r.save(t, r.second, "Neu", true, earlierRoleID, laterRoleID)
	r.check(t, "Rollen vergeben, eine Gruppe scheitert: die andere und der Name kommen sofort an", "false|true|Max Neu|true",
		r.isInGroup(earlierRole, r.second)+"|"+r.isInGroup(laterRole, r.second)+"|"+r.state(r.second))
	r.fake.FailAdminRequests(nil)
	r.run(t)
	r.arrange(r.second)
	r.fail(http.MethodDelete, "/users/"+r.second.subject+"/groups/"+earlierGroup.ID)
	r.save(t, r.second, "Muster", false, earlierRoleID, laterRoleID)
	r.check(t, "Gesperrt, eine Gruppe scheitert: in Keycloak sofort gesperrt und aus der anderen heraus", "true|false|Max Muster|false",
		r.isInGroup(earlierRole, r.second)+"|"+r.isInGroup(laterRole, r.second)+"|"+r.state(r.second))
	r.fake.FailAdminRequests(nil)
	r.save(t, r.second, "Muster", true)
	r.deleteRole(t, earlierRoleID)
	r.deleteRole(t, laterRoleID)
}

// checkRefusedGroups: Scheitert im vollen Lauf eine Gruppe, werden die übrigen Gruppen und die Konten trotzdem abgeglichen.
func (r *refusedAccountTest) checkRefusedGroups(t *testing.T) {
	groupID := func(path string) string {
		group, _ := r.fake.GroupByPath(path)
		return group.ID
	}
	parentID, teamGroupID := groupID("/Respawn"), groupID("/Respawn/KcTeam")
	exists := func(path string) string { return fmt.Sprint(groupID(path) != "") }
	addRole := func(name string) {
		r.exec(t, "INSERT INTO roles (name, is_team) VALUES ($1, true)", name)
	}
	const aborted = "0"
	for _, testCase := range []struct {
		name    string
		prepare func()
		fail    func()
		problem string
		// others beschreibt, was trotz des Fehlers geschehen sein muss
		others     func() string
		wantOthers string
	}{
		{"Umbenennen",
			func() {
				r.exec(t, "UPDATE roles SET name = 'KcTeam neu' WHERE id = $1", r.teamRoleID)
				addRole("KcAbgelehnt X")
			},
			func() { r.fail(http.MethodPut, "/groups/"+teamGroupID) },
			"Die Gruppe der Rolle „KcTeam neu“ konnte nicht angelegt oder umbenannt werden (Details im Log).",
			// Die alte Gruppe bleibt in Gebrauch, sonst verlören alle den Zugang
			func() string {
				return exists("/Respawn/KcAbgelehnt X") + "|" + r.isInGroup("KcTeam", r.second)
			}, "true|true"},
		{"Anlegen",
			func() { addRole("KcAbgelehnt Y"); addRole("KcAbgelehnt Z") },
			func() { r.failFirst(http.MethodPost, "/groups/"+parentID+"/children") },
			"Die Gruppe der Rolle „KcAbgelehnt Y“ konnte nicht angelegt oder umbenannt werden (Details im Log).",
			func() string {
				return exists("/Respawn/KcAbgelehnt Y") + "|" + exists("/Respawn/KcAbgelehnt Z")
			}, "false|true"},
		{"Löschen",
			func() { r.fake.AddGroup(parentID, "Fremd 1"); r.fake.AddGroup(parentID, "Fremd 2") },
			func() { r.fail(http.MethodDelete, "/groups/"+groupID("/Respawn/Fremd 1")) },
			"Die überzählige Gruppe „Fremd 1“ konnte nicht gelöscht werden (Details im Log).",
			func() string { return exists("/Respawn/Fremd 1") + "|" + exists("/Respawn/Fremd 2") }, "true|false"},
		{"Mitglieder lesen",
			func() {
				r.exec(t, "DELETE FROM user_roles WHERE role_id = $1 AND user_id = (SELECT id FROM users WHERE email = $2)", r.participantRoleID, r.third.email)
			},
			func() { r.fail(http.MethodGet, "/groups/"+teamGroupID+"/members") },
			"Die Mitglieder der Gruppe zur Rolle „KcTeam“ konnten nicht gelesen werden (Details im Log).",
			func() string { return r.isInGroup("Teilnehmer", r.third) }, "false"},
		{"Obergruppe lesen",
			func() { r.giveRole(t, r.third.email, r.participantRoleID) },
			// Nur die Suche nach der Obergruppe, nicht die Gruppen selbst
			func() {
				r.fake.FailAdminRequests(func(method, apiPath string) int {
					if method == http.MethodGet && apiPath == "/groups" {
						return http.StatusInternalServerError
					}
					return 0
				})
			},
			"Die Gruppen in Keycloak konnten nicht abgeglichen werden (Details im Log).",
			func() string { return r.isInGroup("Teilnehmer", r.third) }, "true"},
		{"Untergruppen lesen",
			func() {
				r.exec(t, "DELETE FROM user_roles WHERE role_id = $1 AND user_id = (SELECT id FROM users WHERE email = $2)", r.participantRoleID, r.third.email)
			},
			func() { r.fail(http.MethodGet, "/groups/"+parentID+"/children") },
			"Die Gruppen in Keycloak konnten nicht abgeglichen werden (Details im Log).",
			// Ohne die Liste darf Respawn keine Gruppe für überzählig oder fehlend halten
			func() string { return r.isInGroup("Teilnehmer", r.third) + "|" + exists("/Respawn/KcTeam") }, "false|true"},
	} {
		testCase.prepare()
		r.disarrange(r.second)
		testCase.fail()
		page := r.run(t)
		r.fake.FailAdminRequests(nil)
		r.check(t, "Gruppen, "+testCase.name+" scheitert: der Rest und die Konten stimmen, der Bericht nennt es",
			testCase.wantOthers+" / Max Muster|true / 1|"+aborted,
			testCase.others()+" / "+r.state(r.second)+" / "+has(page, testCase.problem)+"|"+has(page, syncAbortedMessage))
		r.exec(t, "UPDATE roles SET name = 'KcTeam' WHERE id = $1", r.teamRoleID)
		r.run(t)
	}
	r.giveRole(t, r.third.email, r.participantRoleID)
	r.exec(t, "DELETE FROM roles WHERE name LIKE 'KcAbgelehnt %'")
	r.run(t)
	r.check(t, "Gruppen: Danach räumt ein Lauf ohne Fehler alles auf", "false|false|true",
		exists("/Respawn/KcAbgelehnt X")+"|"+exists("/Respawn/Fremd 1")+"|"+r.isInGroup("Teilnehmer", r.third))
}

// failFirst lässt im Fake nur die erste Anfrage mit dieser Methode und diesem Pfad scheitern.
func (r *refusedAccountTest) failFirst(method, apiPath string) {
	var requests atomic.Int32
	r.fake.FailAdminRequests(func(requestMethod, requestPath string) int {
		if requestMethod == method && requestPath == apiPath && requests.Add(1) == 1 {
			return http.StatusInternalServerError
		}
		return 0
	})
}

// checkRefusedGroupsInSingleUpdate: Lässt sich die Gruppe einer Rolle nicht anlegen, kommt eine Sperre trotzdem sofort an. Vorher
// blieb jedes Konto in Keycloak aktiv, auch eines ohne diese Rolle.
func (r *refusedAccountTest) checkRefusedGroupsInSingleUpdate(t *testing.T) {
	parentGroup, _ := r.fake.GroupByPath("/Respawn")
	r.exec(t, "INSERT INTO roles (name, is_team) VALUES ('KcAbgelehnt V', true), ('KcAbgelehnt W', true)")
	laterRoleID := r.queryText(t, "SELECT id FROM roles WHERE name = 'KcAbgelehnt W'")
	r.failFirst(http.MethodPost, "/groups/"+parentGroup.ID+"/children")
	r.save(t, r.second, "Muster", true, laterRoleID)
	r.check(t, "Gruppe einer anderen Rolle lässt sich nicht anlegen: die eigene entsteht, das Mitglied ist darin", "true",
		r.isInGroup("KcAbgelehnt W", r.second))
	r.arrange(r.second)
	r.fail(http.MethodPost, "/groups/")
	r.save(t, r.second, "Muster", false)
	r.fake.FailAdminRequests(nil)
	r.check(t, "… Sperren kommt sofort an, und das Mitglied ist aus den Gruppen", "Max Muster|false|false",
		r.state(r.second)+"|"+r.isInGroup("KcTeam", r.second))
	r.save(t, r.second, "Muster", true)
	r.exec(t, "DELETE FROM roles WHERE name LIKE 'KcAbgelehnt %'")
	r.run(t)
}

// checkOutage ist die Gegenprobe: Antwortet Keycloak mitten im Lauf nicht mehr, endet er beim ersten Konto. Eine Sperre geht
// deshalb als Erstes hinaus.
func (r *refusedAccountTest) checkOutage(t *testing.T) {
	var isDown atomic.Bool
	r.arrange(r.third)
	r.fake.FailAdminRequests(func(_, apiPath string) int {
		if strings.Contains(apiPath, "/groups") {
			isDown.Store(true)
		}
		if isDown.Load() {
			return http.StatusServiceUnavailable
		}
		return 0
	})
	r.save(t, r.third, "Muster", false)
	r.fake.FailAdminRequests(nil)
	r.check(t, "Gesperrt, und Keycloak fällt bei den Gruppen aus: Das Konto ist dort schon gesperrt", "Max Muster|false", r.state(r.third))
	r.save(t, r.third, "Muster", true)

	// Dasselbe im vollen Lauf: Er gleicht die Konten vor den Gruppen ab
	isDown.Store(false)
	r.fake.FailAdminRequests(func(_, apiPath string) int {
		if strings.HasPrefix(apiPath, "/groups") {
			isDown.Store(true)
		}
		if isDown.Load() {
			return http.StatusServiceUnavailable
		}
		return 0
	})
	r.exec(t, "UPDATE users SET is_active = false WHERE keycloak_subject = $1", r.third.subject)
	abortedPage := r.run(t)
	r.fake.FailAdminRequests(nil)
	r.check(t, "Voller Lauf, und Keycloak fällt bei den Gruppen aus: Die Sperre ist schon angekommen", "Max Muster|false|1",
		r.state(r.third)+"|"+has(abortedPage, syncAbortedMessage))
	r.exec(t, "UPDATE users SET is_active = true WHERE keycloak_subject = $1", r.third.subject)
	r.run(t)

	isDown.Store(false)
	r.disarrange(r.first, r.second, r.third)
	var laterRequests atomic.Int32
	r.fake.FailAdminRequests(func(method, apiPath string) int {
		if method == http.MethodPut && apiPath == "/users/"+r.first.subject {
			isDown.Store(true)
		}
		if !isDown.Load() {
			return 0
		}
		if apiPath == "/users/"+r.second.subject || apiPath == "/users/"+r.third.subject {
			laterRequests.Add(1)
		}
		return http.StatusServiceUnavailable
	})
	page := r.run(t)
	r.fake.FailAdminRequests(nil)
	r.check(t, "Gegenprobe: Keycloak fällt beim ersten Konto aus: Lauf abgebrochen, die anderen werden nicht mehr versucht",
		"1|0|Falsch Falsch|false", has(page, syncAbortedMessage)+"|"+fmt.Sprint(laterRequests.Load())+"|"+r.state(r.second))
	r.run(t)
	r.check(t, "… der nächste Lauf holt es nach", "Max Muster|true / Max Muster|true", r.state(r.second)+" / "+r.state(r.third))
}
