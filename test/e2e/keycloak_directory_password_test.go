//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// Teil des Bereichs „Keycloak“: Konten, deren Passwort in einem Verzeichnis (LDAP) liegt. Keycloak 26.0.0 nennt es in der Liste der Anmeldearten nicht. Respawn hielt es
// deshalb für „kein Passwort dort“: Die veraltete lokale Kopie galt, am Code vorbei, und ihr Passwort überschrieb das im Verzeichnis.

// testPasswordInDirectory prüft Anmeldung, erste Verknüpfung und „Mein Konto“ mit dem alten Passwort. Im Verzeichnis gilt längst ein anderes.
func (logins *codeLogins) testPasswordInDirectory(t *testing.T) {
	s, fake := logins.suite, logins.fake
	const inDirectory = "anders12345"
	stored := func(subject string) string {
		user, _ := fake.User(subject)
		return "|" + user.Password + "|" + user.Email
	}
	for _, testCase := range []struct {
		name  string
		codes []string
		asked string // was Keycloak beim alten Passwort gefragt wird und als Fehlversuch zählt
	}{
		{"ohne Code dort", nil, `["" ""]|2`},
		{"mit Code dort", []string{"111111"}, `[""]|1`},
	} {
		state := codeAccountState{inDirectory, testCase.codes}
		rightCode := append(testCase.codes, "")[0]

		email, subject := logins.linked(t, state, true)
		fake.KeepPasswordInDirectory(subject)
		s.check(t, "Verzeichnis, "+testCase.name+", altes Passwort aus der Kopie: abgelehnt, dort unverändert",
			"401|"+testCase.asked+"|-|false|true|"+inDirectory+"|"+email, logins.login(t, email, codePassword, "")+"|"+s.keycloakAccess(t, email)+stored(subject))
		s.check(t, "… mit dem richtigen hinein, die alte Kopie ist weg", "303|false|false",
			logins.login(t, email, inDirectory, rightCode)[:3]+"|"+s.keycloakAccess(t, email))

		email, subject, member := logins.loggedInWithCopy(t, state)
		fake.KeepPasswordInDirectory(subject)
		for path, form := range map[string]url.Values{"/account/password": passwordChangeForm(codePassword, "", "neues12345"),
			"/account/email": emailChangeForm(codePassword, "", logins.address())} {
			s.check(t, "Verzeichnis, "+testCase.name+", "+path+" mit dem alten Passwort: abgelehnt, dort unverändert",
				"422|1|"+testCase.asked+"|"+inDirectory+"|"+email,
				logins.during(subject, func() string { return codeAndMessage(member.post(t, path, form), wrongPasswordOrCodeText) })+stored(subject))
		}
	}

	// Noch nicht verknüpft: Ein anderes Passwort dort heißt, dass es eine andere Person sein kann
	email, subject := logins.unlinked(t, codeAccountState{password: inDirectory})
	fake.KeepPasswordInDirectory(subject)
	s.check(t, "Verzeichnis, erster Login mit anderem Passwort: herein, nicht verknüpft, dort unverändert",
		`303|[""]|1|nicht belegt|true|true|`+inDirectory+"|"+email, logins.login(t, email, codePassword, "")+"|"+s.keycloakAccess(t, email)+stored(subject))
	email, subject = logins.unlinked(t, codeAccountState{password: codePassword})
	fake.KeepPasswordInDirectory(subject)
	s.check(t, "… mit demselben: verknüpft", `303|[""]|0|nicht belegt|false|false|`+codePassword+"|"+email,
		logins.login(t, email, codePassword, "")+"|"+s.keycloakAccess(t, email)+stored(subject))
}
