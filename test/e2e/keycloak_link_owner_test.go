//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// testAbandonedLinkOwner lässt das Verknüpfen scheitern, weil die Adresse wechselt, und gibt die alte einem anderen Team-Mitglied, das
// gleich mit dem Keycloak-Konto verknüpft wird. Das Aufräumen darf es dann nicht sperren: Ohne Kontenabgleich schaltet es niemand
// wieder ein. Läuft nach dem Übertragen wie testLinkDuringEmailChange.
func (s *suite) testAbandonedLinkOwner(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kcerbe%@example.org'")
	const wantOwner = "true|true"

	for number, way := range []struct {
		name string
		link func(member *movingMember)
	}{
		{"Login", func(member *movingMember) { member.login(t, "passwort123") }},
		{"Übertragen", func(*movingMember) { s.adminClient.postHTMX(t, "/admin/settings/keycloak/transfer", nil) }},
	} {
		for _, isLinkedLate := range []bool{false, true} {
			member := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcErbe%d%t", number, isLinkedLate), true)
			heir := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcErbe%d%tNeu", number, isLinkedLate), true)
			oldEmail := member.email
			subject := fake.AddUser(keycloaktest.User{Email: oldEmail, IsEmailVerified: true})
			linkHeir := func() {
				s.exec(t, "UPDATE users SET email = $2, keycloak_subject = $3 WHERE id = $1", heir.id, oldEmail, subject)
			}
			// Der erste PUT schaltet das Keycloak-Konto ein, der zweite wäre das Sperren
			interruption.set(http.MethodPut, "/"+subject, true, func() {
				s.exec(t, "UPDATE users SET email = 'neu-' || email WHERE id = $1", member.id)
				if !isLinkedLate {
					linkHeir()
					return
				}
				interruption.set(http.MethodPut, "/"+subject, true, linkHeir)
			})
			way.link(member)
			keycloakUser, _ := fake.User(subject)
			s.check(t, fmt.Sprintf("%s: Die alte Adresse gehört inzwischen einem anderen verknüpften Konto (erst nach dem Sperren: %t), seins bleibt eingeschaltet",
				way.name, isLinkedLate), wantOwner, s.queryText(t, "SELECT (keycloak_subject IS NOT NULL)::text FROM users WHERE id = $1", heir.id)+
				fmt.Sprintf("|%t", keycloakUser.IsEnabled))
			s.check(t, "… das Konto mit der neuen Adresse ist nicht mit ihm verknüpft", "true",
				s.queryText(t, "SELECT (keycloak_subject IS DISTINCT FROM $2)::text FROM users WHERE id = $1", member.id, subject))
			s.exec(t, "DELETE FROM users WHERE id = ANY(ARRAY[$1, $2]::bigint[])", member.id, heir.id)
		}
	}
}
