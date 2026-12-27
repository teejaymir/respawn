//go:build e2e

package e2e

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// testUsers prüft die Nutzerverwaltung (legt Lisa Muster mit Rolle Orga an),
// Suche und Rollenfilter, die Rechte der Orga, Sperren, die LAN-Card und
// die Rollenverwaltung (anlegen, Name doppelt, löschen).
func (s *suite) testUsers(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	gast := s.gastClient
	if admin == nil || gast == nil {
		t.Fatalf("admin- oder gast-sitzung fehlt – vorige bereiche fehlgeschlagen")
	}
	s.orgaRoleID = s.queryText(t, "SELECT id FROM roles WHERE name='Orga'")
	s.participantRoleID = s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	s.administratorRoleID = s.queryText(t, "SELECT id FROM roles WHERE name='Administrator'")
	if s.orgaRoleID == "" || s.participantRoleID == "" || s.administratorRoleID == "" {
		t.Fatalf("systemrollen fehlen: orga=%q teilnehmer=%q administrator=%q", s.orgaRoleID, s.participantRoleID, s.administratorRoleID)
	}
	chefID := func() string { return s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'") }

	// ---------- Nutzer anlegen, Suche, Filter ----------
	s.check(t, "Nutzerliste", "200", admin.get(t, "/admin/users").code())
	createRedirect := admin.post(t, "/admin/users",
		withValues(profileForm("Lisa Muster", "lisa@example.org"), "password", "passwort123", "is_active", "on", "roles", s.orgaRoleID)).redirectURL()
	s.lisaID = s.queryText(t, "SELECT id FROM users WHERE email='lisa@example.org'")
	if s.lisaID == "" {
		t.Fatalf("konto lisa@example.org wurde nicht angelegt")
	}
	lisaURL := "/admin/users/" + s.lisaID
	s.check(t, "Nutzer anlegen → Bearbeiten", lisaURL, createRedirect)
	s.check(t, "… Rolle Orga", "Orga",
		s.queryText(t, "SELECT r.name FROM user_roles ur JOIN roles r ON r.id=ur.role_id WHERE ur.user_id=$1", s.lisaID))
	s.check(t, "Nutzer doppelt (E-Mail)", "1",
		has(admin.postHTMX(t, "/admin/users", withValues(profileForm("Lisa2", "LISA@example.org"), "password", "passwort123", "is_active", "on")).Body, "wird bereits verwendet"))
	s.check(t, "Nutzer ohne Profil: Fehler", "1",
		has(admin.postHTMX(t, "/admin/users", formValues("password", "passwort123", "is_active", "on")).Body, "Bitte den Nachnamen angeben"))
	s.check(t, "Admin: Nickname doppelt", "1",
		has(admin.postHTMX(t, "/admin/users", withValues(profileForm("lisa MUSTER", "lisa3@example.org"), "password", "passwort123", "is_active", "on")).Body, "Nickname ist bereits vergeben"))
	s.check(t, "Mein Konto: Nickname doppelt", "1",
		has(gast.postHTMX(t, "/account/profile", profileForm("Lisa Muster", "gast@example.org")).Body, "Nickname ist bereits vergeben"))
	s.check(t, "… nichts geändert", "Gast Gustav", s.queryText(t, "SELECT nickname FROM users WHERE email='gast@example.org'"))
	s.check(t, "Suche nach echtem Namen", "1", has(admin.getHTMX(t, "/admin/users?q=max%20muster").Body, "Lisa Muster"))
	s.check(t, "Suche", "1", has(admin.getHTMX(t, "/admin/users?q=lisa").Body, "Lisa Muster"))
	s.check(t, "Rollenfilter", "0", has(admin.getHTMX(t, "/admin/users?role="+s.participantRoleID).Body, "Lisa Muster"))

	// ---------- Zahlen über der Liste: Nutzer, Rollen, Rollen im Überblick ----------
	userListPage := admin.get(t, "/admin/users").Body
	statisticValue := func(page, label string) string {
		match := regexp.MustCompile(`statistic__value">(\d+)</span>\s*<span class="statistic__label">` + label + `</span>`).FindStringSubmatch(page)
		if match == nil {
			return ""
		}
		return match[1]
	}
	s.check(t, "Nutzerliste: Zahl der Nutzer wie in der Datenbank", s.queryText(t, "SELECT count(*) FROM users"), statisticValue(userListPage, "Nutzer"))
	s.check(t, "Nutzerliste: Zahl der Rollen wie in der Datenbank", s.queryText(t, "SELECT count(*) FROM roles"), statisticValue(userListPage, "Rollen"))
	s.check(t, "Nutzerliste: Rollen im Überblick mit Link auf den Rollenfilter", "1|1",
		has(userListPage, "Rollen im Überblick")+"|"+has(userListPage, `href="/admin/users?role=`+s.orgaRoleID+`"`))
	s.check(t, "Nutzerliste: Admin darf von der Kachel zu Rollen & Rechte", "1", has(userListPage, `<a class="card statistic" href="/admin/roles">`))
	s.check(t, "Nutzerliste: Suche ersetzt nur die Ergebnisse, nicht die Zahlen", "0|0",
		has(admin.getHTMX(t, "/admin/users?q=lisa").Body, "Rollen im Überblick")+"|"+has(admin.getHTMX(t, "/admin/users?q=lisa").Body, `class="card statistic"`))
	s.check(t, "Übersicht: keine Nutzer- und Rollenzahlen mehr", "0|0",
		has(admin.get(t, "/admin").Body, "Rollen im Überblick")+"|"+has(admin.get(t, "/admin").Body, `class="card statistic"`))

	// ---------- Rechte der Orga, Sperren ----------
	s.orgaClient = s.newClient(t)
	orga := s.orgaClient
	orga.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))
	s.check(t, "Orga: Admin-Bereich", "200", orga.get(t, "/admin").code())
	s.check(t, "Orga: Rollen verboten", "403", orga.get(t, "/admin/roles").code())
	orgaUserListPage := orga.get(t, "/admin/users").Body
	s.check(t, "Orga: sieht Rollen im Überblick, aber die Kachel Rollen führt nicht zu Rollen & Rechte", "1|0|1",
		has(orgaUserListPage, "Rollen im Überblick")+"|"+has(orgaUserListPage, `href="/admin/roles"`)+"|"+has(orgaUserListPage, `<span class="statistic__label">Rollen</span>`))
	s.check(t, "Orga: Admin-Konto nur lesen", "403",
		orga.postHTMX(t, "/admin/users/"+chefID(), withValues(profileForm("X", "chef@example.org"), "is_active", "on")).code())
	lockResponse := admin.saveLoaded(t, lisaURL, withValues(profileForm("Lisa Muster", "lisa@example.org"), "roles", s.orgaRoleID))
	s.check(t, "Nutzer sperren (Toast)", "1", countLines(lockResponse.header("HX-Trigger"), "gespeichert"))
	s.check(t, "… gesperrt", "f", s.queryText(t, "SELECT is_active FROM users WHERE id=$1", s.lisaID))
	s.check(t, "… Sitzung beendet", "303", orga.get(t, "/admin").code())
	s.check(t, "gesperrt: Login abgelehnt", "1",
		has(anonymous.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123")).Body, "gesperrt"))
	admin.saveLoaded(t, lisaURL, withValues(profileForm("Lisa Muster", "lisa@example.org"), "is_active", "on", "roles", s.orgaRoleID))
	s.check(t, "Rollenliste", "200", admin.get(t, "/admin/roles").code())
	s.check(t, "Nutzer-Seite", "200", admin.get(t, lisaURL).code())

	// ---------- LAN-Card ----------
	lisaForm := withValues(profileForm("Lisa Muster", "lisa@example.org"), "is_active", "on", "roles", s.orgaRoleID)
	lisaCardQuery := "SELECT lan_card_id FROM users WHERE id=$1"
	s.check(t, "LAN-Card: Feld im Admin", "1", has(admin.get(t, lisaURL).Body, `name="lan_card_id"`))
	admin.saveLoaded(t, lisaURL, withValues(lisaForm, "lan_card_id", " 04a1b2c3 "))
	s.check(t, "LAN-Card speichern (Großbuchstaben)", "04A1B2C3", s.queryText(t, lisaCardQuery, s.lisaID))
	s.check(t, "… im Admin angezeigt", "1", has(admin.get(t, lisaURL).Body, `value="04A1B2C3"`))
	s.check(t, "… Suche nach Karte", "1", has(admin.getHTMX(t, "/admin/users?q=04a1b2").Body, "Lisa Muster"))
	s.check(t, "LAN-Card ungültig", "1",
		has(admin.saveLoaded(t, lisaURL, withValues(lisaForm, "lan_card_id", "04 A1")).Body, "Doppelpunkt und Bindestrich"))
	s.check(t, "LAN-Card doppelt", "1",
		has(admin.postHTMX(t, "/admin/users", withValues(profileForm("Karte", "karte@example.org"), "password", "passwort123", "is_active", "on", "lan_card_id", "04a1b2c3")).Body, "bereits einem anderen Konto zugeordnet"))
	anonymous.register(t, withValues(profileForm("Kartenlos", "kartenlos@example.org"), "password", "passwort123", "password_confirm", "passwort123", "lan_card_id", "DEADBEEF"))
	s.check(t, "Registrieren setzt keine Karte", "", s.queryText(t, "SELECT COALESCE(lan_card_id,'') FROM users WHERE email='kartenlos@example.org'"))
	s.check(t, "… Konto trotzdem angelegt", "1", s.queryText(t, "SELECT count(*) FROM users WHERE email='kartenlos@example.org'"))
	s.lisaClient = s.newClient(t)
	lisa := s.lisaClient
	lisa.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))
	s.check(t, "Mein Konto zeigt keine Karte", "0", countLines(lisa.get(t, "/account").Body, "04A1B2C3", "LAN-Card", "lan_card_id"))
	lisa.postHTMX(t, "/account/profile", withValues(profileForm("Lisa Muster", "lisa@example.org"), "lan_card_id", "FFFFFFFF"))
	s.check(t, "Mein Konto ändert die Karte nicht", "04A1B2C3", s.queryText(t, lisaCardQuery, s.lisaID))
	admin.saveLoaded(t, lisaURL, withValues(lisaForm, "lan_card_id", ""))
	s.check(t, "LAN-Card entfernen → NULL", "t", s.queryText(t, "SELECT lan_card_id IS NULL FROM users WHERE id=$1", s.lisaID))
	admin.saveLoaded(t, lisaURL, withValues(lisaForm, "lan_card_id", "04A1B2C3"))
	s.check(t, "… und wieder eingetragen", "04A1B2C3", s.queryText(t, lisaCardQuery, s.lisaID))

	// ---------- Fehler im Formular ändern das Passwort nicht ----------
	lisaHashQuery := "SELECT password_hash FROM users WHERE id=$1"
	lisaHash := s.queryText(t, lisaHashQuery, s.lisaID)
	takenNickname := admin.saveLoaded(t, lisaURL, withValues(profileForm("Chef", "lisa@example.org"), "is_active", "on", "roles", s.orgaRoleID,
		"lan_card_id", "04A1B2C3", "password", "neuespasswort1"))
	s.check(t, "Neues Passwort + vergebener Nickname: Feldfehler", "1", has(takenNickname.Body, "Nickname ist bereits vergeben"))
	s.check(t, "… Passwort unverändert, Sitzung bleibt", lisaHash+"|200", s.queryText(t, lisaHashQuery, s.lisaID)+"|"+lisa.get(t, "/account").code())

	// ---------- Rollen ----------
	s.check(t, "Rollen-Seite", "200", admin.get(t, "/admin/roles/"+s.orgaRoleID).code())
	roleRedirect := admin.post(t, "/admin/roles", formValues("name", "Technik", "color", "#336699", "description", "Netz",
		"permissions", "admin.access", "permissions", "media.view", "is_team", "on")).redirectURL()
	technikRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Technik'")
	s.check(t, "Rolle anlegen", "/admin/roles/"+technikRoleID, roleRedirect)
	s.check(t, "… Rechte", "admin.access media.view",
		s.queryText(t, "SELECT string_agg(permission, ' ' ORDER BY permission) FROM role_permissions WHERE role_id=$1", technikRoleID))
	s.check(t, "… Team-Eigenschaft", "t", s.queryText(t, "SELECT is_team FROM roles WHERE id=$1", technikRoleID))
	s.check(t, "Rolle: Name doppelt", "1",
		has(admin.postHTMX(t, "/admin/roles", formValues("name", "Orga", "color", "#336699")).Body, "gibt es bereits"))
	s.check(t, "Systemrolle löschen", "409", admin.deleteHTMX(t, "/admin/roles/"+s.participantRoleID).code())
	s.check(t, "Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+technikRoleID).header("HX-Redirect"))

	// ---------- Rollen mit fremden Rechten sind schreibgeschützt ----------
	// Wer nur roles.manage hat, darf eine Rolle mit mehr Rechten (Orga) weder ändern
	// noch zur Standardrolle machen – sonst bekäme jedes neue Konto ihre Rechte.
	admin.post(t, "/admin/roles", formValues("name", "Rollenpflege", "color", "#336699",
		"permissions", "admin.access", "permissions", "roles.manage"))
	rolesEditorRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Rollenpflege'")
	requireID(t, "Rolle Rollenpflege", rolesEditorRoleID)
	admin.post(t, "/admin/users", withValues(profileForm("Rollenpflege", "rollenpflege@example.org"),
		"password", "passwort123", "is_active", "on", "roles", rolesEditorRoleID))
	rolesEditor := s.loginPlayer(t, "rollenpflege@example.org")
	orgaRoleURL := "/admin/roles/" + s.orgaRoleID
	s.check(t, "Rollenpflege: fremde Rolle schreibgeschützt", "1",
		has(rolesEditor.get(t, orgaRoleURL).Body, "Rechte, die du selbst nicht besitzt"))
	s.check(t, "Rollenpflege: fremde Rolle zur Standardrolle → 403", "403",
		rolesEditor.postHTMX(t, orgaRoleURL, formValues("name", "Orga", "color", "#336699", "is_default", "on")).code())
	s.check(t, "… nicht Standardrolle", "f", s.queryText(t, "SELECT is_default FROM roles WHERE id=$1", s.orgaRoleID))
	s.check(t, "… Name unverändert", "Orga", s.queryText(t, "SELECT name FROM roles WHERE id=$1", s.orgaRoleID))
	s.check(t, "Rollenpflege: Administrator-Rolle → 403", "403",
		rolesEditor.postHTMX(t, "/admin/roles/"+s.administratorRoleID, formValues("name", "Administrator", "color", "#336699")).code())
	s.check(t, "Rollenpflege: eigene Rolle ändern", "1",
		countLines(rolesEditor.saveLoaded(t, "/admin/roles/"+rolesEditorRoleID, formValues("name", "Rollenpflege", "color", "#336699",
			"description", "geändert", "permissions", "admin.access", "permissions", "roles.manage")).header("HX-Trigger"), "gespeichert"))
	s.check(t, "… gespeichert", "geändert", s.queryText(t, "SELECT description FROM roles WHERE id=$1", rolesEditorRoleID))

	// ---------- Der Haken „Team“ gehört Administratoren ----------
	// Eine Team-Rolle bringt ein Keycloak-Konto und damit Zugang zu anderen Apps. Als Standardrolle
	// bekäme sie jedes neue Konto.
	const teamFlagsQuery = "SELECT is_team::text||'|'||is_default::text FROM roles WHERE id=$1"
	rolesEditorRoleURL := "/admin/roles/" + rolesEditorRoleID
	rolesEditorForm := formValues("name", "Rollenpflege", "color", "#336699", "description", "geändert",
		"permissions", "admin.access", "permissions", "roles.manage")
	s.check(t, "Rollenpflege: Haken „Team“ gesperrt mit Hinweis, „Standardrolle“ offen", "1|1|0",
		hasRegexp(rolesEditor.get(t, rolesEditorRoleURL).Body, `name="is_team"[^>]* disabled>`)+"|"+
			has(rolesEditor.get(t, rolesEditorRoleURL).Body, "Die Eigenschaft „Team“ kann nur ein Administrator ändern.")+"|"+
			hasRegexp(rolesEditor.get(t, rolesEditorRoleURL).Body, `name="is_default"[^>]* disabled>`))
	s.check(t, "Administrator: kein Haken gesperrt", "0",
		hasRegexp(admin.get(t, rolesEditorRoleURL).Body, `name="is_(team|default)"[^>]* disabled>`))
	rolesEditor.saveLoaded(t, rolesEditorRoleURL, withValues(rolesEditorForm, "is_team", "on", "is_default", "on"))
	s.check(t, "… mitgeschickter Haken „Team“ zählt nicht, „Standardrolle“ schon", "false|true", s.queryText(t, teamFlagsQuery, rolesEditorRoleID))
	rolesEditor.saveLoaded(t, rolesEditorRoleURL, rolesEditorForm)
	s.check(t, "… „Standardrolle“ wieder aus", "false|false", s.queryText(t, teamFlagsQuery, rolesEditorRoleID))
	rolesEditor.postHTMX(t, "/admin/roles", formValues("name", "Neue Teamrolle", "color", "#336699", "is_team", "on"))
	s.check(t, "Rollenpflege legt Rolle mit Haken „Team“ an: bleibt ohne", "false|false",
		s.queryText(t, "SELECT is_team::text||'|'||is_default::text FROM roles WHERE name='Neue Teamrolle'"))
	plainRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Neue Teamrolle'")
	requireID(t, "Neue Teamrolle", plainRoleID)
	s.check(t, "Rollenpflege löscht Rolle ohne Haken „Team“: Knopf da, erlaubt", "1|/admin/roles",
		has(rolesEditor.get(t, "/admin/roles/"+plainRoleID).Body, "Rolle löschen")+"|"+
			rolesEditor.deleteHTMX(t, "/admin/roles/"+plainRoleID).header("HX-Redirect"))

	admin.post(t, "/admin/roles", formValues("name", "Teamrolle", "color", "#336699", "is_team", "on"))
	teamRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teamrolle'")
	requireID(t, "Teamrolle", teamRoleID)
	teamRoleURL := "/admin/roles/" + teamRoleID
	s.check(t, "Team-Rolle: auch „Standardrolle“ gesperrt", "1",
		hasRegexp(rolesEditor.get(t, teamRoleURL).Body, `name="is_default"[^>]* disabled>`))
	rolesEditor.saveLoaded(t, teamRoleURL, formValues("name", "Teamrolle", "color", "#336699", "description", "neu", "is_default", "on"))
	s.check(t, "… wird nicht zur Standardrolle, bleibt Team; die Beschreibung ändert sich", "true|false|neu",
		s.queryText(t, teamFlagsQuery, teamRoleID)+"|"+s.queryText(t, "SELECT description FROM roles WHERE id=$1", teamRoleID))
	admin.saveLoaded(t, teamRoleURL, formValues("name", "Teamrolle", "color", "#336699", "is_team", "on", "is_default", "on"))
	s.check(t, "Administrator: Team-Rolle wird Standardrolle", "true|true", s.queryText(t, teamFlagsQuery, teamRoleID))
	s.check(t, "Rollenpflege: speichert, entfernt aber keinen der beiden Haken", "200|true|true",
		rolesEditor.saveLoaded(t, teamRoleURL, formValues("name", "Teamrolle", "color", "#336699")).code()+"|"+s.queryText(t, teamFlagsQuery, teamRoleID))
	// Löschen wirkt auf die Inhaber wie das Entfernen des Hakens: Ohne andere Team-Rolle ist ihr Keycloak-Konto weg
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", s.lisaID, teamRoleID)
	s.check(t, "Team-Rolle löschen: Knopf nur für Administratoren", "0|1",
		has(rolesEditor.get(t, teamRoleURL).Body, "Rolle löschen")+"|"+has(admin.get(t, teamRoleURL).Body, "Rolle löschen"))
	s.check(t, "… Rollenpflege trotzdem → 403", "403", rolesEditor.deleteHTMX(t, teamRoleURL).code())
	s.check(t, "… Rolle und Zuweisung bleiben", "1|1", s.queryText(t, "SELECT count(*) FROM roles WHERE id=$1", teamRoleID)+"|"+
		s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id=$1 AND role_id=$2", s.lisaID, teamRoleID))
	admin.saveLoaded(t, teamRoleURL, formValues("name", "Teamrolle", "color", "#336699"))
	s.check(t, "Administrator: entfernt beide Haken", "false|false", s.queryText(t, teamFlagsQuery, teamRoleID))
	chefLogPrefix := `msg="role saved" by=` + chefID() + ` role_id=` + teamRoleID
	s.check(t, "Protokoll: wer die Haken gesetzt und entfernt hat", "1|1",
		has(appLog.String(), chefLogPrefix+" is_team=true is_default=true")+"|"+has(appLog.String(), chefLogPrefix+" is_team=false is_default=false"))
	s.check(t, "Teamrolle wieder löschen", "/admin/roles", admin.deleteHTMX(t, teamRoleURL).header("HX-Redirect"))
	s.check(t, "Protokoll: wer die Rolle gelöscht hat", "1",
		has(appLog.String(), `msg="role deleted" by=`+chefID()+` role_id=`+teamRoleID+" is_team=false"))
	s.testReservedRoleNames(t, rolesEditor)

	// ---------- Nutzer löschen ----------
	admin.post(t, "/admin/users", withValues(profileForm("Weg", "weg@example.org"), "password", "passwort123", "is_active", "on", "roles", s.participantRoleID))
	removableUserID := s.queryText(t, "SELECT id FROM users WHERE email='weg@example.org'")
	s.check(t, "Nutzer löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+removableUserID).header("HX-Redirect"))
	s.check(t, "erster Admin löscht sich selbst → 409", "409", admin.deleteHTMX(t, "/admin/users/"+chefID()).code())

	// ---------- Erster Administrator ----------
	s.check(t, "is_first_admin Chef", "t", s.queryText(t, "SELECT is_first_admin FROM users WHERE email='chef@example.org'"))
	s.check(t, "is_first_admin Lisa", "f", s.queryText(t, "SELECT is_first_admin FROM users WHERE email='lisa@example.org'"))
	admin.post(t, "/admin/users", withValues(profileForm("Zweiter", "zweiter@example.org"), "password", "passwort123", "is_active", "on", "roles", s.administratorRoleID))
	secondAdminID := s.queryText(t, "SELECT id FROM users WHERE email='zweiter@example.org'")
	secondAdmin := s.loginPlayer(t, "zweiter@example.org")
	s.check(t, "erster Admin löschen → 409", "409", secondAdmin.deleteHTMX(t, "/admin/users/"+chefID()).code())
	s.check(t, "erster Admin existiert noch", "1", s.queryText(t, "SELECT count(*) FROM users WHERE email='chef@example.org'"))
	s.check(t, "sich selbst löschen verboten", "403", secondAdmin.deleteHTMX(t, "/admin/users/"+secondAdminID).code())
	s.check(t, "ersten Admin ohne Haken „aktiv“ speichern: bleibt aktiv", "200|t",
		secondAdmin.saveLoaded(t, "/admin/users/"+chefID(), withValues(profileForm("Chef", "chef@example.org"), "roles", s.administratorRoleID)).code()+"|"+
			s.queryText(t, "SELECT is_active FROM users WHERE email='chef@example.org'"))
	s.check(t, "ersten Admin ohne Administrator-Rolle speichern: behält sie", "200|1",
		secondAdmin.saveLoaded(t, "/admin/users/"+chefID(), withValues(profileForm("Chef", "chef@example.org"), "is_active", "on", "roles", s.participantRoleID)).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id=$1 AND role_id=$2", chefID(), s.administratorRoleID))
	s.check(t, "Badge in der Nutzerliste", "1", has(admin.get(t, "/admin/users").Body, "Erster Admin"))
	s.check(t, "Hinweis im Formular", "1", has(admin.get(t, "/admin/users/"+chefID()).Body, "ist geschützt"))
	s.check(t, "kein Badge beim zweiten Admin", "0", has(admin.get(t, "/admin/users/"+secondAdminID).Body, "Erster Admin"))

	// ---------- Eigenes Konto: E-Mail und Passwort nur unter Mein Konto ----------
	secondAdminURL := "/admin/users/" + secondAdminID
	s.check(t, "Eigenes Konto: Hinweis statt E-Mail- und Passwortfeld", "1|0|0",
		has(secondAdmin.get(t, secondAdminURL).Body, "änderst du unter")+"|"+has(secondAdmin.get(t, secondAdminURL).Body, `id="user-password"`)+"|"+
			has(secondAdmin.get(t, secondAdminURL).Body, `id="user-email"`))
	secondAdminHash := s.queryText(t, "SELECT password_hash FROM users WHERE id=$1", secondAdminID)
	selfEdit := secondAdmin.saveLoaded(t, secondAdminURL, withValues(profileForm("Zweiter", "anders@example.org"),
		"is_active", "on", "password", "neuespasswort1", "clan", "Eigenclan"))
	s.check(t, "Eigenes Konto speichern: Profil ja, E-Mail und Passwort nein", "1|Eigenclan|zweiter@example.org|true",
		countLines(selfEdit.header("HX-Trigger"), "gespeichert")+"|"+
			s.queryText(t, "SELECT clan||'|'||email||'|'||(password_hash=$2)::text FROM users WHERE id=$1", secondAdminID, secondAdminHash))
	s.check(t, "… Sitzung bleibt", "200", secondAdmin.get(t, "/admin").code())
	s.check(t, "Fremdes Konto: E-Mail- und Passwortfeld da", "1|1",
		has(secondAdmin.get(t, "/admin/users/"+s.lisaID).Body, `id="user-password"`)+"|"+has(secondAdmin.get(t, "/admin/users/"+s.lisaID).Body, `id="user-email"`))

	s.check(t, "zweiten Admin löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+secondAdminID).header("HX-Redirect"))

	s.testNamesWithInvisibleCharacters(t)
	s.testSimilarEmail(t)
	s.testPasswordChecksBusy(t)
	s.testAccountVersion(t)
	s.testUserActionsLogged(t)
	s.testOutdatedUserForm(t)
	s.testOutdatedRoleForm(t)
	s.testUserAdministrationRefusals(t)
}

// testReservedRoleNames prüft Rollennamen, aus denen in Keycloak eine Gruppe mit besonderer Bedeutung würde: Nextcloud gibt
// der Gruppe „admin“ volle Rechte, und „/“ trennt in Gruppenpfaden die Ebenen. rolesEditor darf nur Rollen verwalten.
func (s *suite) testReservedRoleNames(t *testing.T, rolesEditor *client) {
	const reservedMessage, slashMessage = "Diesen Namen darf nur ein Administrator vergeben", "Der Name darf keinen Schrägstrich enthalten."
	admin := s.adminClient
	roleForm := func(name, description string) url.Values {
		return formValues("name", name, "color", "#336699", "description", description)
	}
	countRoles := func(name string) string { return s.queryText(t, "SELECT count(*) FROM roles WHERE name = $1", name) }
	// createRole legt eine Rolle an: „Status|Meldung|Rollen mit dem Namen“
	createRole := func(actor *client, name, message string) string {
		answer := actor.postHTMX(t, "/admin/roles", roleForm(name, ""))
		return answer.code() + "|" + has(answer.Body, message) + "|" + countRoles(strings.TrimSpace(name))
	}

	// ---------- Anlegen ----------
	for _, name := range []string{"admin", "ADMIN", " Admins ", "administrators", "root", "SuperUser", "superadmin", "sudo", "wheel", "ADM\u0130N", "adm\u0131n", "\u017fudo"} {
		s.check(t, "Rollenpflege legt „"+name+"“ an: Feldfehler", "200|1|0", createRole(rolesEditor, name, reservedMessage))
	}
	s.check(t, "Rollenpflege legt „admin“ mit unsichtbarem Zeichen an: Feldfehler", "200|1|0",
		createRole(rolesEditor, "adm\u200bin", "Die Eingabe enthält ungültige Zeichen"))
	s.check(t, "Rollenpflege legt „Technik/Strom“ an: Feldfehler", "200|1|0", createRole(rolesEditor, "Technik/Strom", slashMessage))
	s.check(t, "Administrator: „/“ ebenso, ohne HTMX 422", "200|1|0|422", createRole(admin, "Technik/Strom", slashMessage)+"|"+
		admin.post(t, "/admin/roles", roleForm("Technik/Strom", "")).code())
	s.check(t, "Rollenpflege: ein Name, der nur damit anfängt, geht", "200|0|1", createRole(rolesEditor, "Administration", reservedMessage))

	// ---------- Umbenennen ----------
	rolePath := "/admin/roles/" + s.queryText(t, "SELECT id FROM roles WHERE name = 'Administration'")
	rename := func(actor *client, name, description, message string) string {
		answer := actor.saveLoaded(t, rolePath, roleForm(name, description))
		return answer.code() + "|" + has(answer.Body, message) + "|" + s.queryText(t, "SELECT name||'|'||description FROM roles WHERE id = $1", trailingNumber(rolePath))
	}
	s.check(t, "Rollenpflege benennt in „root“ um: Feldfehler", "200|1|Administration|", rename(rolesEditor, "root", "neu", reservedMessage))
	s.check(t, "… in „A/B“ ebenso", "200|1|Administration|", rename(rolesEditor, "A/B", "neu", slashMessage))
	s.check(t, "Administrator benennt in „root“ um", "200|0|root|neu", rename(admin, "root", "neu", reservedMessage))
	s.check(t, "Rollenpflege speichert „root“ mit unverändertem Namen", "200|0|root|anders", rename(rolesEditor, "root", "anders", reservedMessage))
	s.check(t, "… aber nicht in anderer Schreibweise oder als „wheel“", "200|1|root|anders 200|1|root|anders",
		rename(rolesEditor, "Root", "x", reservedMessage)+" "+rename(rolesEditor, "wheel", "x", reservedMessage))
	s.exec(t, "UPDATE roles SET name = 'Technik/Strom' WHERE id = $1", trailingNumber(rolePath))
	s.check(t, "Bestehende Rolle mit „/“: mit unverändertem Namen speicherbar", "200|0|Technik/Strom|bleibt",
		rename(rolesEditor, "Technik/Strom", "bleibt", slashMessage))
	s.check(t, "Rolle wieder löschen", "/admin/roles", admin.deleteHTMX(t, rolePath).header("HX-Redirect"))
}
