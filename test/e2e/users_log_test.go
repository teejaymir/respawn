//go:build e2e

package e2e

import (
	"testing"
)

// testUserActionsLogged prüft, dass Eingriffe in fremde Konten auch während einer Übernahme im Log stehen, und zwar mit dem
// übernommenen Konto (by) und dem echten (impersonator). Sie bleiben dabei erlaubt: Mehr Rechte als das übernommene Konto
// hat niemand. Ohne die zweite ID sähe es aber so aus, als hätte die übernommene Person das Konto gelöscht.
func (s *suite) testUserActionsLogged(t *testing.T) {
	const operatorEmail, targetEmail = "protokoll-orga@example.org", "protokoll-ziel@example.org"
	s.registerPlayer(t, "ProtokollOrga", operatorEmail)
	s.registerPlayer(t, "ProtokollZiel", targetEmail)
	operatorID := s.queryText(t, "SELECT id FROM users WHERE email = $1", operatorEmail)
	targetID := s.queryText(t, "SELECT id FROM users WHERE email = $1", targetEmail)
	requireID(t, "Konto protokoll-orga", operatorID)
	requireID(t, "Konto protokoll-ziel", targetID)
	operatorRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Protokoll-Orga') RETURNING id")
	for _, permission := range []string{"admin.access", "users.view", "users.manage", "roles.manage", "discord.manage"} {
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", operatorRoleID, permission)
	}
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", operatorID, operatorRoleID)
	plainRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Protokoll-Rolle') RETURNING id")
	s.exec(t, "INSERT INTO discord_links (user_id, discord_user_id, username) VALUES ($1, '900000000000000077', 'protokoll')", targetID)
	chefID := s.queryText(t, "SELECT id FROM users WHERE email = 'chef@example.org'")
	const impersonator = " impersonator="
	logged := func(message, ids string) string {
		return has(appLog.String(), `msg="`+message+`" `+ids)
	}

	// Ohne Übernahme steht nur da, wer es war
	s.check(t, "Überall abmelden", "200", s.adminClient.postHTMX(t, "/admin/users/"+targetID+"/logout", nil).code())
	s.check(t, "… im Log", "1|0", logged("account logged out everywhere", "user_id="+targetID+" by="+chefID)+"|"+
		logged("account logged out everywhere", "user_id="+targetID+" by="+chefID+impersonator))

	s.check(t, "Admin übernimmt ProtokollOrga", "/", s.adminClient.postHTMX(t, "/admin/users/"+operatorID+"/impersonate", nil).header("HX-Redirect"))
	who := " by=" + operatorID + impersonator + chefID
	s.check(t, "Übernahme: überall abmelden bleibt erlaubt", "200", s.adminClient.postHTMX(t, "/admin/users/"+targetID+"/logout", nil).code())
	s.check(t, "… im Log mit beiden Konten", "1", logged("account logged out everywhere", "user_id="+targetID+who))
	s.check(t, "Übernahme: Discord-Verknüpfung lösen bleibt erlaubt", "/admin/users/"+targetID,
		s.adminClient.postHTMX(t, "/admin/users/"+targetID+"/discord/unlink", nil).header("HX-Redirect"))
	s.check(t, "… im Log mit beiden Konten", "1", logged("discord link removed by an administrator", "user_id="+targetID+who))
	s.check(t, "Übernahme: Konto löschen bleibt erlaubt", "/admin/users", s.adminClient.deleteHTMX(t, "/admin/users/"+targetID).header("HX-Redirect"))
	s.check(t, "… im Log mit beiden Konten", "1", logged("account deleted", "user_id="+targetID+who))
	s.check(t, "Übernahme: Rolle löschen bleibt erlaubt", "/admin/roles", s.adminClient.deleteHTMX(t, "/admin/roles/"+plainRoleID).header("HX-Redirect"))
	s.check(t, "… im Log mit beiden Konten", "1", has(appLog.String(), `msg="role deleted"`+who+" role_id="+plainRoleID))
	s.check(t, "Übernahme beenden", "303", s.adminClient.post(t, "/impersonation/end", nil).code())

	// Ein abgelehnter Versuch ist kein Eingriff
	s.check(t, "Erster Administrator lässt sich nicht löschen", "409", s.adminClient.deleteHTMX(t, "/admin/users/"+chefID).code())
	s.check(t, "… steht nicht im Log", "0", logged("account deleted", "user_id="+chefID+" by="))
	s.exec(t, "DELETE FROM roles WHERE id = $1", operatorRoleID)
	s.exec(t, "DELETE FROM users WHERE id = $1", operatorID)
}
