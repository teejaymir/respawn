//go:build e2e

package e2e

// Gleichzeitige Änderungen an Sponsoren (Issue #202). Die Helfer stehen in lock_order_test.go.

import (
	"context"
	"testing"
)

// testLocksSponsors macht ein Bild zum Logo, während es aus der Mediathek gelöscht wird.
func (s *suite) testLocksSponsors(t *testing.T) {
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Sponsoren", 1)
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID) // nur das Bild wird gebraucht
	mediaID := mediaIDs[0]
	sponsorURL := s.adminClient.postHTMX(t, "/management/sponsors", formValues("name", "Sperr-Sponsor")).header("HX-Redirect")
	deleted, chosen := s.crossLocks(t, heldRow{"SELECT 1 FROM media WHERE id = $1 FOR UPDATE", []any{mediaID}},
		lockSide{"Bild löschen", func(context.Context) string { return s.adminClient.deleteHTMX(t, "/admin/media/"+mediaID).code() }},
		lockSide{"Logo wählen", func(context.Context) string {
			return s.adminClient.postHTMX(t, sponsorURL+"/logo/select", formValues("media_id", mediaID)).code()
		}})
	s.check(t, "Bild löschen und als Logo wählen: gelöscht, Bild nicht gefunden", "200|404", deleted+"|"+chosen)
	s.check(t, "… Sponsor ohne Logo, keine Verwendung", "0|0", s.queryText(t, "SELECT count(logo_media_id) FROM sponsors WHERE name = 'Sperr-Sponsor'")+"|"+
		s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id = $1", mediaID))
	s.adminClient.deleteHTMX(t, sponsorURL)
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}
