//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"testing"
)

// testUserAdministrationRefusals prüft, was die Nutzer- und Rollenverwaltung ablehnt: Eingriffe in ein Konto mit mehr
// Rechten, manipulierte Rollen, und Konten und Rollen, die es nicht mehr gibt.
func (s *suite) testUserAdministrationRefusals(t *testing.T) {
	admin := s.adminClient
	const operatorEmail, strongerEmail = "ablehnung-orga@example.org", "ablehnung-stark@example.org"
	s.registerPlayer(t, "AblehnungOrga", operatorEmail)
	s.registerPlayer(t, "AblehnungStark", strongerEmail)
	operatorID := s.queryText(t, "SELECT id FROM users WHERE email = $1", operatorEmail)
	strongerID := s.queryText(t, "SELECT id FROM users WHERE email = $1", strongerEmail)
	requireID(t, "Konto ablehnung-orga", operatorID)
	requireID(t, "Konto ablehnung-stark", strongerID)
	operatorRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Ablehnung-Orga') RETURNING id")
	for _, permission := range []string{"admin.access", "users.view", "users.manage", "users.roles"} {
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", operatorRoleID, permission)
	}
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2), ($3, $4)", operatorID, operatorRoleID, strongerID, s.administratorRoleID)
	operator, stronger := s.loginPlayer(t, operatorEmail), s.loginPlayer(t, strongerEmail)

	// ---------- Ein Konto mit mehr Rechten ----------
	strongerURL := "/admin/users/" + strongerID
	version := operator.formVersion(t, strongerURL)
	s.check(t, "Konto mit mehr Rechten speichern, auch mit aktuellem Stand → 403", "403",
		operator.postHTMX(t, strongerURL, withValues(profileForm("AblehnungStark", strongerEmail), "password", "neuespw123", "form_version", version)).code())
	s.check(t, "… überall abmelden → 403, Sitzung bleibt", "403|200",
		operator.postHTMX(t, strongerURL+"/logout", nil).code()+"|"+stronger.get(t, "/admin").code())
	s.check(t, "… löschen → 403, Konto bleibt aktiv", "403|true", operator.deleteHTMX(t, strongerURL).code()+"|"+
		s.queryText(t, "SELECT is_active::text FROM users WHERE id = $1", strongerID))
	s.check(t, "… Notiz → 403", "403|", operator.postHTMX(t, strongerURL+"/internal-note", formValues("internal_note", "nein")).code()+"|"+
		s.queryText(t, "SELECT internal_note FROM users WHERE id = $1", strongerID))

	// ---------- Manipulierte Rollen ----------
	const rolesQuery = "SELECT COALESCE(string_agg(role_id::text, ' ' ORDER BY role_id), '') FROM user_roles WHERE user_id = $1"
	targetID := s.lockUser(t, "AblehnungZiel")
	targetURL := "/admin/users/" + strconv.FormatInt(targetID, 10)
	targetForm := withValues(profileForm("AblehnungZiel", "ablehnungziel@sperren.example.org"), "is_active", "on")
	s.check(t, "Mitgeschickte Administrator-Rolle zählt nicht, die eigene Rolle schon", "200|"+operatorRoleID,
		operator.saveLoaded(t, targetURL, withValues(targetForm, "roles", s.administratorRoleID, "roles", operatorRoleID)).code()+"|"+
			s.queryText(t, rolesQuery, targetID))

	// ---------- Inzwischen gelöscht ----------
	s.check(t, "Konto speichern, während es gelöscht wird → 404", "404",
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", targetID, lockSide{"Konto speichern", func(context.Context) string {
			return admin.saveLoaded(t, targetURL, targetForm).code()
		}}))
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Ablehnung-Rolle') RETURNING id")
	roleURL := "/admin/roles/" + strconv.FormatInt(roleID, 10)
	roleForm := formValues("name", "Ablehnung-Rolle", "color", "#336699")
	roleVersion := admin.formVersion(t, roleURL)
	s.check(t, "Rolle speichern, während sie gelöscht wird → 404", "404",
		s.duringDeletion(t, "DELETE FROM roles WHERE id = $1", roleID, lockSide{"Rolle speichern", func(context.Context) string {
			return admin.saveLoaded(t, roleURL, roleForm).code()
		}}))
	for _, gone := range []struct {
		name    string
		answers []response
	}{
		{"Konto", []response{admin.get(t, targetURL), admin.postHTMX(t, targetURL, withValues(targetForm, "form_version", version)),
			admin.deleteHTMX(t, targetURL), admin.postHTMX(t, targetURL+"/logout", nil), admin.postHTMX(t, targetURL+"/internal-note", nil)}},
		{"Rolle", []response{admin.get(t, roleURL), admin.postHTMX(t, roleURL, withValues(roleForm, "form_version", roleVersion)),
			admin.deleteHTMX(t, roleURL)}},
		{"Keine ID", []response{admin.get(t, "/admin/users/abc"), admin.postHTMX(t, "/admin/users/abc", targetForm),
			admin.deleteHTMX(t, "/admin/roles/abc")}},
	} {
		for index, answer := range gone.answers {
			s.check(t, gone.name+" gelöscht oder unbekannt: Anfrage "+strconv.Itoa(index+1)+" → 404", "404", answer.code())
		}
	}

	s.exec(t, "DELETE FROM users WHERE id IN ($1, $2)", operatorID, strongerID)
	s.exec(t, "DELETE FROM roles WHERE id = $1", operatorRoleID)
}
