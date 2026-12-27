//go:build e2e

package e2e

// Sperrfolgen der Galerie (Issue #202). Die älteren Fälle und lockAlbum stehen in lock_order_test.go.

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"respawn/internal/database"
	"respawn/internal/gallery"
)

// testLocksAlbumCover macht ein Bild zum Titelbild, während es aus dem Album entfernt wird. Das Titelbild muss immer
// ein Bild des Albums sein.
func (s *suite) testLocksAlbumCover(t *testing.T) {
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Titelbild", 1, 2)
	itemURL := "/admin/gallery/" + strconv.FormatInt(albumID, 10) + "/items/" + mediaIDs[0]
	removed, chosen := s.crossLocks(t, heldRow{"SELECT 1 FROM gallery_items WHERE album_id = $1 AND media_id = $2 FOR UPDATE", []any{albumID, mediaIDs[0]}},
		lockSide{"Bild entfernen", func(context.Context) string { return s.adminClient.deleteHTMX(t, itemURL).code() }},
		lockSide{"Titelbild wählen", func(context.Context) string { return s.adminClient.postHTMX(t, itemURL+"/cover", nil).code() }})
	s.check(t, "Bild entfernen und als Titelbild wählen: entfernt, Bild nicht gefunden", "200|404", removed+"|"+chosen)
	s.check(t, "… kein Titelbild von außerhalb des Albums", "0", s.queryText(t, "SELECT count(cover_media_id) FROM gallery_albums WHERE id = $1", albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}

// testLocksAlbumSaving speichert denselben Stand eines Albums zweimal gleichzeitig und verschiebt ein Bild zweimal
// gleichzeitig; außerdem legt ein Konto ein Album an, das gerade gelöscht wird.
func (s *suite) testLocksAlbumSaving(t *testing.T) {
	service := gallery.NewService(s.db)
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Speichern", 1, 2, 3)
	album, err := service.Get(context.Background(), albumID)
	if err != nil {
		t.Fatalf("album laden: %v", err)
	}
	save := func(title string) lockSide {
		return lockSide{title + " speichern", func(ctx context.Context) string {
			_, _, err := service.Update(ctx, albumID, album.UpdatedAt, gallery.AlbumInput{Title: title})
			if errors.Is(err, database.ErrChanged) {
				return "geändert"
			}
			return outcomeOf(err)
		}}
	}
	first, second := s.crossLocks(t, heldRow{"SELECT 1 FROM gallery_albums WHERE id = $1 FOR UPDATE", []any{albumID}}, save("Erster"), save("Zweiter"))
	s.check(t, "Album zweimal speichern: Der zweite erfährt von der Änderung", "ok|geändert|Erster",
		first+"|"+second+"|"+s.queryText(t, "SELECT title FROM gallery_albums WHERE id = $1", albumID))

	moveUp := lockSide{"Bild verschieben", func(ctx context.Context) string { return outcomeOf(service.Move(ctx, albumID, mediaIDs[2], -1)) }}
	first, second = s.crossLocks(t, heldRow{"SELECT 1 FROM gallery_items WHERE album_id = $1 AND media_id = $2 FOR UPDATE", []any{albumID, mediaIDs[0]}}, moveUp, moveUp)
	s.check(t, "Bild zweimal nach vorne: zwei Schritte", "ok|ok|3,1,2", first+"|"+second+"|"+s.queryText(t,
		"SELECT string_agg(right(media_id::text, 1), ',' ORDER BY position) FROM gallery_items WHERE album_id = $1", albumID))
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)

	creator := s.lockUser(t, "SperrAlbum")
	deleted, created := s.crossLocks(t, s.heldRole(t, creator), s.deleteAccount(t, creator), lockSide{"Album anlegen", func(ctx context.Context) string {
		albumID, err = service.Create(ctx, lockEditor(creator), gallery.AlbumInput{Title: "Sperre neues Album"})
		return outcomeOf(err)
	}})
	s.check(t, "Konto löschen und Album anlegen: gelöscht, Album ohne Ersteller", "/admin/users|ok|0", deleted+"|"+created+"|"+
		s.queryText(t, "SELECT count(created_by) FROM gallery_albums WHERE id = $1", albumID))
	s.check(t, "Aufräumen: Album löschen", "ok", outcomeOf(service.Delete(context.Background(), albumID)))
}
