//go:build e2e

package e2e

import (
	"context"
	"testing"

	"respawn/internal/database"
)

// teamMessageNamesSeed legt Nachrichten im Stand vor der Migration 0053 an: zu einem Team je eine wartende, gesendete und
// verworfene Zeile „entfernt“ (noch ohne Teamname), dazu je eine Zeile „neuer Kapitän“, „aufgelöst“ und „Turnierstart“. Die
// letzte Zeile „entfernt“ nennt gar kein Team: Die alte Prüfung erlaubte das, auch wenn der Code sie nie geschrieben hat.
const teamMessageNamesSeed = `
INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city)
VALUES ('migration', 'migration@example.test', 'F', 'L', 'S', '12345', 'C');
INSERT INTO events (name, starts_at, ends_at, max_participants, min_age, entry_fee_cents)
VALUES ('Migrationsprobe', now() + interval '10 days', now() + interval '12 days', 50, 0, 2500);
INSERT INTO tournament_templates DEFAULT VALUES;
INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes) SELECT id, 1, 'Probe', '', 2, 30 FROM tournament_templates;
INSERT INTO tournaments (event_id, template_version_id, name, starts_at, max_teams, token_cost)
SELECT events.id, tournament_template_versions.id, 'Probe', events.starts_at, 16, 1 FROM events, tournament_template_versions;
INSERT INTO tournament_teams (tournament_id, name, captain_user_id, join_password)
SELECT tournaments.id, 'Vierzig Zeichen lang ist dieser Teamname', users.id, 'geheim' FROM tournaments, users;
INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_id, expires_at, sent_at, dropped_reason)
SELECT 'email', old.kind, users.id, team.tournament_id, team.id, now() + interval '1 day', old.sent_at, old.dropped_reason
FROM users, tournament_teams team, (VALUES
 ('tournament_member_removed', NULL::timestamptz, ''),
 ('tournament_member_removed', now(), ''),
 ('tournament_member_removed', NULL, 'outdated'),
 ('tournament_captain_assigned', NULL, ''),
 ('tournament_started', NULL, '')) AS old (kind, sent_at, dropped_reason);
INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, team_name, expires_at)
SELECT 'email', 'tournament_team_dissolved', users.id, tournaments.id, 'Aufgelöst', now() + interval '1 day' FROM users, tournaments;
INSERT INTO notification_messages (channel, kind, recipient_user_id, tournament_id, expires_at, sent_at)
SELECT 'email', 'tournament_member_removed', users.id, tournaments.id, now(), now() FROM users, tournaments;
`

// TestTeamMessageNamesMigration spielt 0053 auf Altzeilen ein: Jede Zeile „entfernt“ kennt danach den Namen ihres Teams, die
// neue Prüfung gilt, und das Löschen des Teams leert nur noch den Verweis.
func TestTeamMessageNamesMigration(t *testing.T) {
	ctx := context.Background()
	pool := newFreshDatabase(t)
	migrationPath := applyMigrationsBefore(t, pool, "0053")
	if _, err := pool.Exec(ctx, teamMessageNamesSeed); err != nil {
		t.Fatalf("altzeilen anlegen: %v", err)
	}
	applyMigrationFile(t, pool, migrationPath)

	// rows nennt jede Zeile: Art, Stand, Teamname und ob sie auf ein Team verweist
	rows := func() string {
		t.Helper()
		var text string
		if err := pool.QueryRow(ctx, `SELECT string_agg(replace(kind, 'tournament_', '') || ' ' || CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason <> '' THEN dropped_reason ELSE 'waiting' END
			|| ' ' || COALESCE(team_name, '-') || ' ' || (team_id IS NOT NULL)::text, E'\n' ORDER BY id) FROM notification_messages`).Scan(&text); err != nil {
			t.Fatalf("zeilen lesen: %v", err)
		}
		return text
	}
	const teamName = "Vierzig Zeichen lang ist dieser Teamname"
	want := func(hasTeam string) string {
		return "member_removed waiting " + teamName + " " + hasTeam + "\nmember_removed sent " + teamName + " " + hasTeam + "\nmember_removed outdated " + teamName + " " + hasTeam +
			"\ncaptain_assigned waiting - " + hasTeam + "\nstarted waiting - " + hasTeam + "\nteam_dissolved waiting Aufgelöst false\nmember_removed sent  false"
	}
	if got := rows(); got != want("true") {
		t.Errorf("nach der migration:\n%s\nerwartet:\n%s", got, want("true"))
	}

	// Die Prüfung: „entfernt“ braucht einen Namen, „aufgelöst“ einen Namen und kein Team, alles andere keinen Namen
	for description, statement := range map[string]string{
		"entfernt ohne namen":        "UPDATE notification_messages SET team_name = NULL WHERE kind = 'tournament_member_removed'",
		"aufgelöst ohne namen":       "UPDATE notification_messages SET team_name = NULL WHERE kind = 'tournament_team_dissolved'",
		"aufgelöst mit team":         "UPDATE notification_messages SET team_id = (SELECT id FROM tournament_teams) WHERE kind = 'tournament_team_dissolved'",
		"neuer kapitän mit namen":    "UPDATE notification_messages SET team_name = 'Name' WHERE kind = 'tournament_captain_assigned'",
		"turnierstart mit teamnamen": "UPDATE notification_messages SET team_name = 'Name' WHERE kind = 'tournament_started'",
	} {
		_, err := pool.Exec(ctx, statement)
		if name := database.ViolatedConstraintName(err); name != "notification_messages_team_name_check" {
			t.Errorf("%s: %v, erwartet ein verstoß gegen notification_messages_team_name_check", description, err)
		}
	}

	// Der Fremdschlüssel: Die Zeilen überleben das Team, aber nicht das Turnier
	if _, err := pool.Exec(ctx, "DELETE FROM tournament_teams"); err != nil {
		t.Fatalf("team löschen: %v", err)
	}
	if got := rows(); got != want("false") {
		t.Errorf("nach dem löschen des teams:\n%s\nerwartet:\n%s", got, want("false"))
	}
	if _, err := pool.Exec(ctx, "DELETE FROM tournaments"); err != nil {
		t.Fatalf("turnier löschen: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM notification_messages").Scan(&count); err != nil || count != 0 {
		t.Errorf("nach dem löschen des turniers: %d nachrichten, %v", count, err)
	}
}
