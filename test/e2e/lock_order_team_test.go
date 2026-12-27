//go:build e2e

package e2e

// Gleichzeitige Änderungen am Team (Issue #202). Die Helfer stehen in lock_order_test.go.

import (
	"context"
	"testing"

	"respawn/internal/team"
)

const groupPhotoURL = "/admin/team/photo"

// testLocksTeam prüft das Foto eines Mitglieds und das Teamfoto.
func (s *suite) testLocksTeam(t *testing.T) {
	photoBefore := s.queryText(t, "SELECT coalesce((SELECT value FROM site_settings WHERE key = 'team.photo_media_id'), '')")
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Team", 1, 2, 3)
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID) // nur die Bilder werden gebraucht
	s.testLocksTeamPhotos(t, mediaIDs[0], mediaIDs[1])
	s.testLocksPhotoTwice(t, mediaIDs[2])
	s.testLocksMemberMoves(t)
	s.testLocksTeamOrderAndDeletion(t)
	s.adminClient.deleteHTMX(t, groupPhotoURL)
	if photoBefore != "" {
		s.adminClient.postHTMX(t, groupPhotoURL+"/select", formValues("media_id", photoBefore))
	}
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}

// testLocksTeamPhotos wählt ein Bild als Foto eines Mitglieds und eines als Teamfoto, während sie aus der Mediathek
// gelöscht werden.
func (s *suite) testLocksTeamPhotos(t *testing.T, memberMediaID, groupMediaID string) {
	roleID := s.lockID(t, "INSERT INTO roles (name, is_team) VALUES ('Sperrteam Foto', true) RETURNING id")
	memberID := s.lockUser(t, "SperrFoto")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", memberID, roleID)
	for _, photo := range []struct{ name, mediaID, selectURL string }{
		{"Foto eines Mitglieds", memberMediaID, "/admin/team/" + s.queryText(t, "SELECT $1::bigint", memberID) + "/photo/select"},
		{"Teamfoto", groupMediaID, groupPhotoURL + "/select"},
	} {
		deleted, chosen := s.crossLocks(t, heldRow{"SELECT 1 FROM media WHERE id = $1 FOR UPDATE", []any{photo.mediaID}},
			lockSide{"Bild löschen", func(context.Context) string {
				return s.adminClient.deleteHTMX(t, "/admin/media/"+photo.mediaID).code()
			}},
			lockSide{photo.name, func(context.Context) string {
				return s.adminClient.postHTMX(t, photo.selectURL, formValues("media_id", photo.mediaID)).code()
			}})
		s.check(t, photo.name+": Bild löschen und wählen: gelöscht, Bild nicht gefunden", "200|404", deleted+"|"+chosen)
		s.check(t, "… nichts gespeichert", "0|0", s.queryText(t, "SELECT count(*) FROM site_settings WHERE value = $1", photo.mediaID)+"|"+
			s.queryText(t, "SELECT count(photo_media_id) FROM team_profiles WHERE user_id = $1", memberID))
	}
	s.exec(t, "DELETE FROM users WHERE id = $1", memberID)
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}

// testLocksPhotoTwice setzt ein erstes Foto, während jemand es entfernt. Solange es keines gibt, hat das Entfernen keine Zeile,
// auf die einer der beiden warten könnte. Ein Trigger hält es zwischen seinen beiden Schritten an: Das Foto ist schon entfernt
// (es gab keines), die Verwendung noch nicht. Wird genau dann ein Foto gesetzt, darf dessen Verwendung nicht verloren gehen,
// sonst ließe sich das Bild in der Mediathek löschen.
func (s *suite) testLocksPhotoTwice(t *testing.T, mediaID string) {
	roleID := s.lockID(t, "INSERT INTO roles (name, is_team) VALUES ('Sperrteam Entfernen', true) RETURNING id")
	memberID := s.lockUser(t, "SperrOhneFoto")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", memberID, roleID)
	s.exec(t, "INSERT INTO team_profiles (user_id) VALUES ($1)", memberID)
	s.adminClient.deleteHTMX(t, groupPhotoURL)
	// Nur eine Anweisung ohne Treffer hält an, also das Entfernen und nicht das Setzen
	s.exec(t, `CREATE FUNCTION lock_pause() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM changed_rows) THEN PERFORM pg_advisory_xact_lock(hashtext('lock_pause')); END IF;
			RETURN NULL;
		END $$`)
	memberPhotoURL := "/admin/team/" + s.queryText(t, "SELECT $1::bigint", memberID) + "/photo"
	for _, photo := range []struct{ name, url, removal, table, storedCount string }{
		{"Teamfoto", groupPhotoURL, "DELETE", "site_settings", "SELECT count(*) FROM site_settings WHERE value = $1"},
		{"Foto eines Mitglieds", memberPhotoURL, "UPDATE", "team_profiles", "SELECT count(*) FROM team_profiles WHERE photo_media_id::text = $1"},
	} {
		s.exec(t, "CREATE TRIGGER lock_pause AFTER "+photo.removal+" ON "+photo.table+
			" REFERENCING OLD TABLE AS changed_rows FOR EACH STATEMENT EXECUTE FUNCTION lock_pause()")
		chosen, removed := s.choosePhotoWhileRemoving(t, photo.url, mediaID)
		s.exec(t, "DROP TRIGGER lock_pause ON "+photo.table)
		s.check(t, photo.name+" wählen und entfernen: beides gelingt", "200|200", chosen+"|"+removed)
		s.check(t, "… es ist gesetzt und als Verwendung gemeldet", "1|1", s.queryText(t, photo.storedCount, mediaID)+"|"+
			s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id = $1", mediaID))
		s.adminClient.deleteHTMX(t, photo.url)
	}
	s.exec(t, "DROP FUNCTION lock_pause")
	s.exec(t, "DELETE FROM users WHERE id = $1", memberID)
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}

// choosePhotoWhileRemoving wählt ein Foto, während das Entfernen am Trigger lock_pause steht.
func (s *suite) choosePhotoWhileRemoving(t *testing.T, photoURL, mediaID string) (chosenResult, removedResult string) {
	ctx, cancel := context.WithTimeout(context.Background(), lockSideTimeout)
	defer cancel()
	holder := s.holdRow(t, ctx, heldRow{"SELECT pg_advisory_xact_lock(hashtext('lock_pause'))", nil})
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	removed := startSide(ctx, lockSide{"Foto entfernen", func(context.Context) string { return s.adminClient.deleteHTMX(t, photoURL).code() }})
	removerPID := waitBlockedBy(t, ctx, observer, holder.pid, removed)
	s.check(t, "Foto entfernen steht am Trigger", "1", boolText(removerPID != 0))
	chosen := startSide(ctx, lockSide{"Foto wählen", func(context.Context) string {
		return s.adminClient.postHTMX(t, photoURL+"/select", formValues("media_id", mediaID)).code()
	}})
	waitBlockedBy(t, ctx, observer, removerPID, chosen) // wartet auf das Entfernen oder ist fertig
	holder.release()
	return <-chosen, <-removed
}

// keepTeamOrder merkt sich die Reihenfolge des Teams; die gelieferte Funktion stellt sie wieder her.
func (s *suite) keepTeamOrder(t *testing.T) (restore func()) {
	t.Helper()
	s.exec(t, "CREATE TABLE lock_team_profiles AS TABLE team_profiles")
	return func() {
		t.Helper()
		s.exec(t, "DELETE FROM team_profiles WHERE user_id NOT IN (SELECT user_id FROM lock_team_profiles)")
		s.exec(t, "UPDATE team_profiles SET position = before.position FROM lock_team_profiles before WHERE before.user_id = team_profiles.user_id")
		s.exec(t, "DROP TABLE lock_team_profiles")
	}
}

// testLocksMemberMoves schiebt ein Mitglied zweimal gleichzeitig nach oben: Der zweite Schritt baut auf dem ersten auf.
func (s *suite) testLocksMemberMoves(t *testing.T) {
	restoreTeamOrder := s.keepTeamOrder(t)
	roleID := s.lockID(t, "INSERT INTO roles (name, is_team) VALUES ('Sperrteam Schritte', true) RETURNING id")
	memberIDs := []int64{s.lockUser(t, "SperrSchritt1"), s.lockUser(t, "SperrSchritt2"), s.lockUser(t, "SperrSchritt3")}
	for i, memberID := range memberIDs {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", memberID, roleID)
		s.exec(t, "INSERT INTO team_profiles (user_id, position) VALUES ($1, $2)", memberID, 5000+i)
	}
	moveUp := lockSide{"Mitglied nach oben", func(ctx context.Context) string { return outcomeOf(team.NewService(s.db).Move(ctx, memberIDs[2], -1)) }}
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM team_profiles WHERE user_id = $1 FOR UPDATE", []any{memberIDs[0]}}, moveUp, moveUp)
	s.check(t, "Mitglied zweimal nach oben: zwei Schritte", "ok|ok|3,1,2", first+"|"+second+"|"+s.queryText(t, `
		SELECT string_agg(right(nickname, 1), ',' ORDER BY position) FROM team_profiles JOIN users ON id = user_id WHERE user_id = ANY($1)`, memberIDs))
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", memberIDs)
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
	restoreTeamOrder()
}

// testLocksTeamOrderAndDeletion sortiert das Team, während das Konto eines Mitglieds gelöscht wird, das noch keine Zeile in
// team_profiles hat: Das Mitglied fehlt danach, das Sortieren gelingt.
func (s *suite) testLocksTeamOrderAndDeletion(t *testing.T) {
	roleID := s.lockID(t, "INSERT INTO roles (name, is_team) VALUES ('Sperrteam Löschen', true) RETURNING id")
	memberID := s.lockUser(t, "SperrWeg")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", memberID, roleID)
	deleted, sorted := s.crossLocks(t, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{memberID}},
		lockSide{"Konto löschen", func(context.Context) string {
			return s.adminClient.deleteHTMX(t, "/admin/users/"+s.queryText(t, "SELECT $1::bigint", memberID)).code()
		}},
		lockSide{"Team sortieren", func(ctx context.Context) string {
			return outcomeOf(team.NewService(s.db).Reorder(ctx, []int64{memberID}))
		}})
	s.check(t, "Konto löschen und Team sortieren: beides gelingt", "200|ok", deleted+"|"+sorted)
	s.check(t, "… keine Zeile für das gelöschte Mitglied", "0", s.queryText(t, "SELECT count(*) FROM team_profiles WHERE user_id = $1", memberID))
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}
