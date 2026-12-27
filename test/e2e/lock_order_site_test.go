//go:build e2e

package e2e

// Gleichzeitige Änderungen unter Admin → Darstellung (Issue #202). Die Helfer stehen in lock_order_test.go.

import (
	"context"
	"testing"
	"time"
)

const appearanceURL = "/admin/settings/appearance"

// testLocksSite prüft Banner und Favicon.
func (s *suite) testLocksSite(t *testing.T) {
	bannerBefore := s.queryText(t, "SELECT coalesce((SELECT value FROM site_settings WHERE key = 'banner.media_id'), '')")
	albumID, mediaIDs := s.lockAlbum(t, "Sperralbum Darstellung", 1, 2)
	s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID) // nur die Bilder werden gebraucht
	s.testLocksBannerAltText(t, mediaIDs[0])
	s.testLocksBannerImage(t, mediaIDs[1])
	s.adminClient.deleteHTMX(t, appearanceURL+"/banner")
	s.adminClient.postHTMX(t, appearanceURL+"/banner/alt-text", formValues("alt_text", ""))
	if bannerBefore != "" {
		s.adminClient.postHTMX(t, appearanceURL+"/banner/select", formValues("media_id", bannerBefore))
	}
	s.exec(t, "DELETE FROM media WHERE id::text = ANY($1)", mediaIDs)
}

// testLocksBannerAltText entfernt das Banner, während jemand den Alternativtext speichert: Beides muss gelten, im Speicher
// wie in der Datenbank.
func (s *suite) testLocksBannerAltText(t *testing.T, mediaID string) {
	ctx, cancel := context.WithTimeout(context.Background(), lockSideTimeout)
	defer cancel()
	s.adminClient.postHTMX(t, appearanceURL+"/banner/select", formValues("media_id", mediaID))
	s.adminClient.postHTMX(t, appearanceURL+"/banner/alt-text", formValues("alt_text", "Vorher"))

	holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM site_settings WHERE key = 'banner.alt_text' FOR UPDATE", nil})
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	altText := startSide(ctx, lockSide{"Alternativtext speichern", func(context.Context) string {
		return s.adminClient.postHTMX(t, appearanceURL+"/banner/alt-text", formValues("alt_text", "Nachher")).code()
	}})
	waitBlockedBy(t, ctx, observer, holder.pid, altText)
	removed := startSide(ctx, lockSide{"Banner entfernen", func(context.Context) string {
		return s.adminClient.deleteHTMX(t, appearanceURL+"/banner").code()
	}})
	// Der zweite wartet in der App und nicht in der Datenbank, das ist von außen nicht zu sehen. Ist die Pause zu kurz,
	// laufen beide nacheinander, und der Test besteht erst recht
	time.Sleep(200 * time.Millisecond)
	holder.release()
	s.check(t, "Alternativtext speichern und Banner entfernen: beides gespeichert", "200|200", <-altText+"|"+<-removed)
	s.check(t, "… in der Datenbank gilt beides", "|Nachher", s.queryText(t, `SELECT
		coalesce((SELECT value FROM site_settings WHERE key = 'banner.media_id'), '') || '|' || (SELECT value FROM site_settings WHERE key = 'banner.alt_text')`))
	s.check(t, "… auf der Seite auch", "0|1", has(s.anonymous.get(t, "/news").Body, `src="/media/`+mediaID+`"`)+"|"+
		has(s.adminClient.get(t, appearanceURL).Body, `value="Nachher"`))
}

// testLocksBannerImage macht ein Bild zum Banner, während es aus der Mediathek gelöscht wird.
func (s *suite) testLocksBannerImage(t *testing.T, mediaID string) {
	deleted, chosen := s.crossLocks(t, heldRow{"SELECT 1 FROM media WHERE id = $1 FOR UPDATE", []any{mediaID}},
		lockSide{"Bild löschen", func(context.Context) string { return s.adminClient.deleteHTMX(t, "/admin/media/"+mediaID).code() }},
		lockSide{"Banner wählen", func(context.Context) string {
			return s.adminClient.postHTMX(t, appearanceURL+"/banner/select", formValues("media_id", mediaID)).code()
		}})
	s.check(t, "Bild löschen und als Banner wählen: gelöscht, Bild nicht gefunden", "200|404", deleted+"|"+chosen)
	s.check(t, "… kein Banner ohne Bild", "0|0", s.queryText(t, "SELECT count(*) FROM site_settings WHERE key = 'banner.media_id' AND value = $1", mediaID)+"|"+
		has(s.anonymous.get(t, "/news").Body, `src="/media/`+mediaID+`"`))
}
