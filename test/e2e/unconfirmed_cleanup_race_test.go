//go:build e2e

package e2e

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
	"respawn/internal/events"
	"respawn/internal/keycloak/keycloaktest"
)

// testUnconfirmedCleanupRaces ändert ein abgelaufenes, unbestätigtes Konto genau dann, wenn das Aufräumen es
// schon ausgewählt hat und löschen will: Es darf dann nicht mehr verschwinden. Das Aufräumen wartet
// dabei auf die Zeile des Kontos; erst danach wird die Änderung bestätigt (duringChange).
func (s *suite) testUnconfirmedCleanupRaces(t *testing.T) {
	cleanUp := lockSide{"Aufräumen", func(ctx context.Context) string {
		s.application.RunNotificationTasks(ctx, s.appLogger)
		return "fertig"
	}}
	// makeExpired legt ein Konto an, das seit acht Tagen auf seine Bestätigung wartet
	makeExpired := func(nickname string) int64 {
		userID := s.lockUser(t, nickname)
		s.exec(t, `UPDATE users SET requires_email_confirmation = true, email_confirmed_at = NULL,
			created_at = now() - interval '8 days' WHERE id = $1`, userID)
		return userID
	}
	exists := func(userID int64) string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE id = $1", userID)
	}
	const confirmSQL = "UPDATE users SET email_confirmed_at = now() WHERE id = $1"
	roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Aufräum-Rennen') RETURNING id")
	eventID := s.lockEvent(t, "Aufräum-Rennen", "registered")

	// ---------- Je Änderung: Konto bleibt, das nächste wird trotzdem gelöscht ----------
	for _, change := range []struct{ name, sql string }{
		{"Adresse bestätigen", confirmSQL},
		{"Zu einem Event anmelden", "INSERT INTO event_attendees (event_id, user_id) VALUES (" + strconv.FormatInt(eventID, 10) + ", $1)"},
		{"Rolle geben", `WITH held AS (SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE)
			INSERT INTO user_roles (user_id, role_id) SELECT id, ` + roleID + ` FROM held`},
	} {
		changedID, expiredID := makeExpired("AufraeumRennen"), makeExpired("AufraeumDanach")
		logStart := len(appLog.String())
		s.duringChange(t, change.sql, changedID, cleanUp)
		s.check(t, change.name+" während des Aufräumens: Konto bleibt", "1", exists(changedID))
		s.check(t, "… das nächste abgelaufene Konto ist gelöscht", "0", exists(expiredID))
		s.check(t, "… ohne Warnung", "0", has(appLog.String()[logStart:], "deleting unconfirmed account failed"))
		s.exec(t, "DELETE FROM users WHERE id IN ($1, $2)", changedID, expiredID)
	}

	// Umgekehrt: Das Aufräumen ist zuerst dran, die Anmeldung wartet dahinter – ohne Verklemmung
	goneID := makeExpired("AufraeumZuerst")
	_, registration := s.crossLocks(t, heldRow{"SELECT id FROM users WHERE id = $1 FOR UPDATE", []any{goneID}}, cleanUp,
		lockSide{"Zum Event anmelden", func(ctx context.Context) string {
			_, err := events.NewStore(s.db).AddAttendee(ctx, eventID, goneID)
			return outcomeOf(err)
		}})
	s.check(t, "Aufräumen zuerst: Konto weg, Anmeldung findet es nicht mehr", "0|"+events.ErrAccountNotFound.Error(), exists(goneID)+"|"+registration)

	s.testUnconfirmedCleanupRollback(t, makeExpired, cleanUp)
	s.exec(t, "DELETE FROM events WHERE id = $1", eventID)
	s.exec(t, "DELETE FROM roles WHERE id = $1::bigint", roleID)
}

// testUnconfirmedCleanupRollback prüft, dass Keycloak und Discord zurückbekommen, was ihnen das
// abgebrochene Löschen genommen hat: Das Konto ist verknüpft, wird bestätigt und bekommt zugleich eine
// Team-Rolle (nur damit gehört es weiter nach Keycloak).
func (s *suite) testUnconfirmedCleanupRollback(t *testing.T, makeExpired func(nickname string) int64, cleanUp lockSide) {
	const discordUserID = "751000000000000099"
	const nickname = "AufraeumVerknuepft"

	// 1. Beide Anbindungen an; erst danach verknüpfen, damit kein voller Lauf dazwischenkommt
	keycloakFake := s.newKeycloakFake(t)
	defer keycloakFake.Close()
	s.saveKeycloakSettings(t, keycloakFake, true, false)
	defer s.saveKeycloakSettings(t, keycloakFake, false, false)
	wasDiscordEnabled := s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id = 1") == "true"
	setDiscord := func(isEnabled bool) {
		form := formValues()
		if isEnabled {
			form.Set("is_enabled", "on")
		}
		s.check(t, "Discord umschalten", "/admin/settings/discord", s.adminClient.postHTMX(t, "/admin/settings/discord/activation", form).header("HX-Redirect"))
	}
	setDiscord(true)
	defer func() { setDiscord(wasDiscordEnabled) }()
	teamRoleID := s.createTeamRole(t, "Aufräum-Verknüpft", false)
	defer s.deleteRole(t, teamRoleID)

	userID := makeExpired(nickname)
	subject := keycloakFake.AddUser(keycloaktest.User{Email: strings.ToLower(nickname) + "@sperren.example.org", IsEnabled: true, IsEmailVerified: true})
	s.exec(t, "UPDATE users SET keycloak_subject = $2 WHERE id = $1", userID, subject)
	s.discordFake.AddMember(discordGuildID, discordtest.Member{UserID: discordUserID, Username: "aufraeumen", Nick: nickname})
	defer s.discordFake.RemoveMember(discordGuildID, discordUserID)
	s.exec(t, "INSERT INTO discord_links (user_id, discord_user_id, username, is_guild_member) VALUES ($1, $2, 'aufraeumen', true)", userID, discordUserID)

	state := func() string {
		keycloakUser, _ := keycloakFake.User(subject)
		member, _ := s.discordFake.GuildMember(discordGuildID, discordUserID)
		return strconv.FormatBool(keycloakUser.IsEnabled) + "|" + member.Nick
	}
	countNicknameUpdates := func() int {
		count := 0
		for _, request := range s.discordFake.Requests() {
			if request.Method == "PATCH" && strings.HasSuffix(request.Path, "/members/"+discordUserID) {
				count++
			}
		}
		return count
	}
	s.check(t, "Verknüpftes Konto vorher: in Keycloak frei, Nickname bei Discord", "true|"+nickname, state())

	// 2. Beim Löschen ist beides schon weg, danach wieder da
	keycloakUpdatesBefore, nicknameUpdatesBefore := keycloakFake.UserUpdateRequests(), countNicknameUpdates()
	s.duringChange(t, `WITH confirmed AS (UPDATE users SET email_confirmed_at = now() WHERE id = $1 RETURNING id)
		INSERT INTO user_roles (user_id, role_id) SELECT id, `+teamRoleID+` FROM confirmed`, userID, cleanUp)
	s.check(t, "Verknüpftes Konto bestätigt: bleibt, Keycloak und Discord wie vorher", "1|true|"+nickname,
		s.queryText(t, "SELECT count(*) FROM users WHERE id = $1", userID)+"|"+state())
	s.check(t, "… dazwischen in Keycloak gesperrt und ohne Nickname: je zwei Änderungen", "2|2",
		strconv.Itoa(keycloakFake.UserUpdateRequests()-keycloakUpdatesBefore)+"|"+strconv.Itoa(countNicknameUpdates()-nicknameUpdatesBefore))
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}

// newKeycloakFake startet einen Fake-Keycloak mit dem Client „respawn“. Er vergibt IDs ab user-0001, und
// frühere Bereiche haben solche Subjects schon verknüpft: Platzhalter schieben die neuen IDs dahinter.
func (s *suite) newKeycloakFake(t *testing.T) *keycloaktest.Server {
	t.Helper()
	fake := keycloaktest.NewServer()
	fake.SetClient("respawn", "geheim")
	highestSubject := mustAtoi(t, s.queryText(t,
		"SELECT COALESCE(max(substring(keycloak_subject FROM 6)::int), 0) FROM users WHERE keycloak_subject ~ '^user-[0-9]+$'"))
	for i := range highestSubject + 1 {
		fake.AddUser(keycloaktest.User{Email: "platzhalter-" + strconv.Itoa(i) + "@keycloak.test"})
	}
	return fake
}
