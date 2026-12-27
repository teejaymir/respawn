//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Übertragen, Übernehmen und Abgleich verknüpfen ein Konto nur mit dem Keycloak-Konto seiner jetzigen
// Adresse. Wechselt sie dazwischen, gehörte das gefundene vielleicht schon jemand anderem.

// testLinkDuringEmailChange läuft nach dem Übertragen: Offen sind dann nur Konten, die jeder Lauf überspringt.
func (s *suite) testLinkDuringEmailChange(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer s.exec(t, "DELETE FROM users WHERE email LIKE '%kcanderswo%@example.org'")
	run := func(action string) response {
		return s.adminClient.postHTMX(t, "/admin/settings/keycloak/"+action, nil)
	}
	// counts liefert „Angelegt|Verknüpft|Übersprungen|Fehlgeschlagen“
	counts := func(report response) string {
		return reportCount(report.Body, "Angelegt") + "|" + reportCount(report.Body, "Verknüpft") + "|" + reportCount(report.Body, "Übersprungen") + "|" +
			reportCount(report.Body, "Fehlgeschlagen")
	}

	for number, change := range []struct {
		name, action string
		existing     *keycloaktest.User // Keycloak-Konto der alten Adresse; keins: Es wird angelegt
		// Bei dieser Anfrage wechselt die Adresse, nach der Antwort; ohne pathSuffix ist es die Änderung des Keycloak-Kontos
		method, pathSuffix string
		wantEnabled        bool
	}{
		{"Übertragen, Keycloak-Konto eben angelegt", "transfer", nil, http.MethodPost, "/users", false},
		{"Übertragen, gesperrtes eben eingeschaltet", "transfer", &keycloaktest.User{IsEmailVerified: true}, http.MethodPut, "", false},
		{"Übertragen, eingeschaltetes unverändert", "transfer", &keycloaktest.User{IsEmailVerified: true, IsEnabled: true}, http.MethodGet, "/users", true},
		{"Übernehmen, gesperrtes eben eingeschaltet", "import", &keycloaktest.User{IsEmailVerified: true}, http.MethodPut, "", false},
	} {
		run(change.action) // was noch offen ist, damit nur noch das eine Konto dazukommt
		before := run(change.action)
		member := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcAnderswo%d", number), true)
		pathSuffix := change.pathSuffix
		if change.existing != nil {
			change.existing.Email = member.email
			subject := fake.AddUser(*change.existing)
			if pathSuffix == "" {
				pathSuffix = "/" + subject
			}
		}
		interruption.set(change.method, pathSuffix, true, func() {
			s.exec(t, "UPDATE users SET email = 'neu-' || email WHERE id = $1", member.id)
		})
		report := run(change.action)
		s.check(t, change.name+", Adresse wechselt: übersprungen mit Grund, nicht als Fehler",
			fmt.Sprintf("0|0|%d|0|1", mustAtoi(t, reportCount(before.Body, "Übersprungen"))+1),
			counts(report)+"|"+has(report.Body, member.email+" – E-Mail-Adresse wurde gerade geändert"))
		oldUser, isInKeycloak := fakeUserByEmail(fake, member.email)
		s.check(t, "… nicht mit dem Keycloak-Konto der alten Adresse verknüpft, das nicht verwaist eingeschaltet bleibt",
			fmt.Sprintf("neu-%s|false|true|%t", member.email, change.wantEnabled),
			s.queryText(t, "SELECT email || '|' || (keycloak_subject IS NOT NULL)::text FROM users WHERE id = $1", member.id)+
				fmt.Sprintf("|%t|%t", isInKeycloak, oldUser.IsEnabled))
		s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
	}

	// ---------- Der Abgleich nach dem Speichern in der Nutzerverwaltung ----------
	synced := s.newMovingMember(t, fake, teamRoleID, "KcAnderswoAbgleich", true)
	interruption.set(http.MethodPost, "/users", true, func() {
		s.exec(t, "UPDATE users SET email = 'neu-' || email WHERE id = $1", synced.id)
	})
	synced.saveAsAdmin(t, "")
	s.check(t, "Abgleich, Adresse wechselt: nicht verknüpft, das neue Keycloak-Konto der alten ist gesperrt", "false|true||false", synced.state(t))
}
