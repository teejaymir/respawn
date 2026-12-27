//go:build e2e

package e2e

import (
	"context"
	"testing"
)

// testUnconfirmedCleanup prüft, dass der Ticker Konten löscht, die ihre E-Mail-Adresse nach
// sieben Tagen nie bestätigt haben – und alle anderen in Ruhe lässt.
func (s *suite) testUnconfirmedCleanup(t *testing.T) {
	t.Helper()
	const lifetimeInterval = "8 days"

	// makeUnconfirmed legt ein Konto an und biegt es auf „unbestätigt, so alt wie angegeben“.
	makeUnconfirmed := func(nickname, email, age string) string {
		s.registerPlayer(t, nickname, email)
		s.exec(t, "UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL, created_at = now() - $2::interval WHERE email = $1", email, age)
		return s.queryText(t, "SELECT id FROM users WHERE email = $1", email)
	}
	exists := func(userID string) string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE id = $1", userID)
	}

	expiredID := makeUnconfirmed("AufraeumAlt", "aufraeum-alt@example.org", lifetimeInterval)
	youngID := makeUnconfirmed("AufraeumJung", "aufraeum-jung@example.org", "6 days")
	confirmedID := makeUnconfirmed("AufraeumBestaetigt", "aufraeum-bestaetigt@example.org", lifetimeInterval)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id = $1", confirmedID)
	attendeeID := makeUnconfirmed("AufraeumEvent", "aufraeum-event@example.org", lifetimeInterval)
	s.exec(t, "INSERT INTO event_attendees (event_id, user_id) VALUES ($1, $2)", s.eventID, attendeeID)
	teamID := makeUnconfirmed("AufraeumTeam", "aufraeum-team@example.org", lifetimeInterval)
	teamRoleID := s.queryText(t, "INSERT INTO roles (name, is_team) VALUES ('Aufräum-Team', true) RETURNING id")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", teamID, teamRoleID)
	customRoleUserID := makeUnconfirmed("AufraeumRolle", "aufraeum-rolle@example.org", lifetimeInterval)
	customRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Aufräum-Rolle') RETURNING id")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", customRoleUserID, customRoleID)
	s.check(t, "Vorher: das alte Konto hat eine Rollenzeile (Standardrolle)", "1",
		s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id = $1", expiredID))

	s.application.RunNotificationTasks(context.Background(), s.appLogger)

	s.check(t, "8 Tage alt, unbestätigt: gelöscht", "0", exists(expiredID))
	s.check(t, "… samt Rollenzeilen", "0", s.queryText(t, "SELECT count(*) FROM user_roles WHERE user_id = $1", expiredID))
	s.check(t, "6 Tage alt: bleibt", "1", exists(youngID))
	s.check(t, "8 Tage alt, aber bestätigt: bleibt", "1", exists(confirmedID))
	s.check(t, "zu einem Event angemeldet: bleibt", "1", exists(attendeeID))
	s.check(t, "mit Team-Rolle: bleibt", "1", exists(teamID))
	s.check(t, "mit Nicht-Standardrolle: bleibt", "1", exists(customRoleUserID))
	s.check(t, "der erste Administrator bleibt", "1",
		s.queryText(t, "SELECT count(*) FROM users WHERE is_first_admin"))

	// Aufräumen: die übrigen Testkonten und Rollen entfernen
	s.exec(t, "DELETE FROM users WHERE id IN ($1, $2, $3, $4, $5)", youngID, confirmedID, attendeeID, teamID, customRoleUserID)
	s.exec(t, "DELETE FROM roles WHERE id IN ($1, $2)", teamRoleID, customRoleID)

	s.testUnconfirmedCleanupRaces(t)
}
