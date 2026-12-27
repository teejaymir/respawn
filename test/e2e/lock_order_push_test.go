//go:build e2e

package e2e

// Geräte für Push-Nachrichten und ihre Sitzung: Was geschieht, wenn die Anmeldung genau dann endet, während der
// Browser sein Gerät hinzufügt. Aufgerufen vom Bereich „Push“, weil Push dafür eingeschaltet sein muss.

import (
	"context"
	"strconv"
	"testing"
)

// testPushSessionEnds beendet die Sitzung, während sie ein Gerät hinzufügt: „nicht verfügbar“ (404) statt 500, und es
// bleibt kein Gerät zurück.
func (s *suite) testPushSessionEnds(t *testing.T) {
	t.Helper()
	const email = "psh-sitzungsende@example.org"
	member, _ := s.registerLocally(t, "PshSitzungsende", email)
	userID, err := strconv.ParseInt(s.queryText(t, "SELECT id FROM users WHERE email=$1", email), 10, 64)
	if err != nil {
		t.Fatalf("konto %s: %v", email, err)
	}
	device := s.pushFake.NewDevice()
	form := formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey, "auth", device.AuthSecret)
	result := s.duringDeletion(t, "DELETE FROM sessions WHERE user_id = $1", userID, lockSide{"Gerät hinzufügen", func(context.Context) string {
		answer := member.postHTMX(t, "/account/push/subscriptions", form)
		return answer.code() + "|" + has(answer.Body, "Push-Nachrichten sind nicht eingerichtet.")
	}})
	s.check(t, "Sitzung endet beim Hinzufügen eines Geräts: 404 mit Meldung", "404|1", result)
	s.check(t, "… kein Gerät gespeichert", "0", s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=$1", userID))
}
