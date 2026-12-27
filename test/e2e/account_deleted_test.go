//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
)

// testAccountDeletedMeanwhile löscht das eigene Konto, während es sich gerade registriert oder eine Bestätigungsmail anfordert.
// Beides antwortet „gibt es nicht (mehr)“ statt mit einem internen Fehler. Der Mailserver ist an.
func (s *suite) testAccountDeletedMeanwhile(t *testing.T) {
	const registeredEmail, email = "geloescht-neu@example.org", "geloescht-mail@example.org"
	form := withValues(profileForm("GeloeschtNeu", registeredEmail), "password", "passwort123", "password_confirm", "passwort123")
	visitor := s.newClient(t)
	// Die ID steht erst fest, wenn das Konto da ist, deshalb löscht die Anweisung nach der Adresse
	s.check(t, "Registrieren, Konto vor der Anmeldung gelöscht", accountGone, s.deletedBeforeRead(t, heldRow{}, "sessions",
		"DELETE FROM users WHERE email = '"+registeredEmail+"' AND $1::bigint = 0", 0, lockSide{"Registrieren", func(context.Context) string {
			answer := visitor.registerFrom(t, "203.0.113.91", form)
			return answer.code() + " " + strings.Join(submatches(answer.Body, `(Dieses Konto gibt es nicht \(mehr\)\.)`), "|")
		}}))

	s.registerPlayer(t, "GeloeschtMail", email)
	player := s.loginPlayer(t, email)
	userID := s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	s.check(t, "Bestätigung senden, Konto währenddessen gelöscht", accountGone, s.duringDeletion(t, "DELETE FROM users WHERE id = $1", userID,
		lockSide{"Bestätigung senden", func(context.Context) string {
			return codeAndError(player.postHTMX(t, "/account/confirm-email/resend", nil))
		}}))
}
