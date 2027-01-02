//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/credentials"
	"respawn/internal/keycloak/keycloaktest"
)

// Teil des Bereichs „Keycloak“: Jemand anderes bekommt die neue Adresse, während sie in Keycloak schon steht und Respawn sie gerade
// speichern will. Die Änderung ist dann abgelehnt, und auf beiden Seiten gilt weiter die alte.

// onceStoredInKeycloak führt action aus, sobald die Adresse email beim Keycloak-Konto subject steht, noch vor der Antwort. Lehnt Keycloak
// den neuen Benutzernamen ab, schreibt Respawn ohne ihn noch einmal, deshalb wird nach jeder Anfrage nachgesehen.
func (interruption *keycloakInterruption) onceStoredInKeycloak(fake *keycloaktest.Server, subject, email string, action func()) {
	var actOnceStored func()
	actOnceStored = func() {
		if stored, _ := fake.User(subject); stored.Email != email {
			interruption.set(http.MethodPut, "/users/"+subject, true, actOnceStored)
			return
		}
		action()
	}
	interruption.set(http.MethodPut, "/users/"+subject, true, actOnceStored)
}

// testEmailTakenMeanwhile prüft „E-Mail ändern“ mit festem Benutzernamen in Keycloak (Standard) und mit „Edit username“. Mit dem zweiten
// käme das Mitglied mit der alten Adresse nicht mehr hinein, wenn die neue stehen bliebe.
func (s *suite) testEmailTakenMeanwhile(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	interruption, end := s.interruptKeycloak(t, fake, false)
	defer end()
	defer fake.SetAllowsUsernameChanges(false)
	for number, allowsUsernameChanges := range []bool{false, true} {
		fake.SetAllowsUsernameChanges(allowsUsernameChanges)
		member := s.newVerifiedEmailMember(t, fake, teamRoleID, fmt.Sprintf("KcBestaetigt-Begehrt%d", number))
		wantedEmail := fmt.Sprintf("kcbestaetigt-begehrte-adresse%d@example.org", number)
		rivalName := fmt.Sprintf("KcBestaetigt-Rivale%d", number)
		s.registerPlayer(t, rivalName, strings.ToLower(rivalName)+"@example.org")
		isTaken := false
		interruption.onceStoredInKeycloak(fake, member.subject, wantedEmail, func() {
			s.exec(t, "UPDATE users SET email = $1 WHERE nickname = $2", wantedEmail, rivalName)
			isTaken = true
		})
		changer := s.newOwnEmailChanger(t)
		name := fmt.Sprintf("„Edit username“ %t, Adresse währenddessen vergeben: ", allowsUsernameChanges)
		result := changer.change(t, member.email, "passwort123", wantedEmail, "")
		s.check(t, name+"abgelehnt", "true|"+credentials.ErrEmailTaken.Error(), fmt.Sprint(isTaken)+"|"+result)
		s.check(t, "… beide Seiten haben weiter die alte, bestätigt", member.email+" true|"+member.email+" true", member.state(t))
		s.check(t, "… nichts gemeldet, Login klappt", "0|303", strconv.Itoa(len(changer.reported))+"|"+member.login(t, member.email))
	}
}
