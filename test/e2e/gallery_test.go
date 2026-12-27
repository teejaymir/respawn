//go:build e2e

package e2e

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// testGallery prüft die Bildergalerie: Album anlegen, Bilder aus der Mediathek
// hinzufügen und hochladen, Reihenfolge, Titelbild, Bildunterschrift, Veröffentlichen,
// öffentliche Einzelbilder und das Entfernen samt Verwendungen in der Mediathek.
func (s *suite) testGallery(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	gast := s.gastClient
	if admin == nil || gast == nil || s.landscapeMediaID == "" || s.portraitMediaID == "" {
		t.Fatalf("admin-/gast-sitzung oder bilder fehlen – vorige bereiche fehlgeschlagen")
	}
	landscape, portrait := s.landscapeMediaID, s.portraitMediaID

	// ---------- Album anlegen, Bilder hinzufügen ----------
	createRedirect := admin.postHTMX(t, "/admin/gallery",
		formValues("title", "Respawn 2024", "description", "Schön war es", "event_date", "2024-11-15", "status", "draft")).header("HX-Redirect")
	albumID := s.queryText(t, "SELECT id FROM gallery_albums WHERE title='Respawn 2024'")
	if albumID == "" {
		t.Fatalf("album „Respawn 2024“ wurde nicht angelegt")
	}
	albumURL := "/admin/gallery/" + albumID
	s.check(t, "Album anlegen → Bearbeiten", albumURL, createRedirect)
	s.check(t, "Album: Datum ungültig", "1", has(admin.postHTMX(t, "/admin/gallery", formValues("title", "X", "event_date", "kaputt")).Body, "gültiges Datum"))
	s.check(t, "Entwurf: anonym 404", "404", anonymous.get(t, "/gallery/"+albumID).code())
	s.check(t, "Bilder hinzufügen (Toast)", "1",
		countLines(admin.postHTMX(t, albumURL+"/items", formValues("media_id", landscape, "media_id", portrait, "media_id", landscape)).header("HX-Trigger"), "2 Bilder hinzugef"))
	s.check(t, "… Ereignis für Auswahl", "1",
		countLines(admin.postHTMX(t, albumURL+"/items", formValues("media_id", landscape)).header("HX-Trigger"), "gallery-changed"))
	s.check(t, "Upload ins Album", "1", countLines(admin.uploadHTMX(t, albumURL+"/upload", "file", "grafik.png", nil).header("HX-Trigger"), "1 Bild hochgeladen"))
	s.check(t, "3 Bilder im Album", "3", s.queryText(t, "SELECT count(*) FROM gallery_items WHERE album_id=$1", albumID))
	s.check(t, "Auto-Tag Galerie", "3", s.queryText(t, "SELECT count(*) FROM media_tags WHERE tag='gallery' AND is_auto"))
	s.check(t, "Verwendung: Album", "3", s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='gallery' AND title='Respawn 2024'"))
	s.check(t, "Albumbild nicht löschbar", "409", admin.deleteHTMX(t, "/admin/media/"+landscape).code())
	s.check(t, "… bleibt im Album", "3", s.queryText(t, "SELECT count(*) FROM gallery_items WHERE album_id=$1", albumID))
	s.check(t, "Album-Editor", "200", admin.get(t, albumURL).code())
	s.check(t, "Galerie-Verwaltung", "1", has(admin.get(t, "/admin/gallery").Body, "Respawn 2024"))
	s.check(t, "Album anlegen (Formular)", "200", admin.get(t, "/admin/gallery/new").code())
	s.check(t, "Album-Editor: Bilder im Album markiert", "3", countLines(admin.get(t, albumURL).Body, "✓ im Album"))

	// ---------- Reihenfolge, Titelbild, Bildunterschrift ----------
	uploadedMediaID := s.queryText(t, "SELECT media_id FROM gallery_items WHERE album_id=$1 ORDER BY position DESC LIMIT 1", albumID)
	admin.postHTMX(t, albumURL+"/items/"+uploadedMediaID+"/move?direction=up", nil)
	s.check(t, "Verschieben", uploadedMediaID, s.queryText(t, "SELECT media_id FROM gallery_items WHERE album_id=$1 ORDER BY position LIMIT 1 OFFSET 1", albumID))
	admin.postHTMX(t, albumURL+"/order", formValues("order", portrait, "order", uploadedMediaID, "order", landscape))
	s.check(t, "Reihenfolge per Drag & Drop", portrait+" "+uploadedMediaID+" "+landscape,
		s.queryText(t, "SELECT string_agg(media_id::text, ' ' ORDER BY position) FROM gallery_items WHERE album_id=$1", albumID))
	admin.postHTMX(t, albumURL+"/items/"+landscape+"/cover", nil)
	s.check(t, "Titelbild", landscape, s.queryText(t, "SELECT cover_media_id FROM gallery_albums WHERE id=$1", albumID))
	s.check(t, "Bildunterschrift (Toast)", "1",
		countLines(admin.postHTMX(t, albumURL+"/items/"+portrait+"/caption", formValues("caption", "Der Sieger")).header("HX-Trigger"), "Bildunterschrift gespeichert"))
	s.check(t, "Bildunterschrift zu lang", "422",
		admin.postHTMX(t, albumURL+"/items/"+portrait+"/caption", formValues("caption", strings.Repeat("x", 301))).code())
	s.check(t, "Bildauswahl", "1", has(admin.getHTMX(t, albumURL+"/picker?q=foto").Body, s.photoMediaID))

	// ---------- Veröffentlichen und öffentliche Ansicht ----------
	publishResponse := admin.saveLoaded(t, albumURL,
		formValues("title", "Respawn 2024", "description", "Schön war es", "event_date", "2024-11-15", "status", "published"))
	s.check(t, "Veröffentlichen (Toast)", "1", countLines(publishResponse.header("HX-Trigger"), "ffentlicht"))
	s.check(t, "Galerie öffentlich", "1", has(anonymous.get(t, "/gallery").Body, "Respawn 2024"))
	s.check(t, "Album öffentlich", "200", anonymous.get(t, "/gallery/"+albumID).code())
	singleImagePage := anonymous.get(t, "/gallery/"+albumID+"/2").Body
	s.check(t, "Einzelbild", "1", has(singleImagePage, "/media/"+uploadedMediaID))
	s.check(t, "… zurück-Link", "1", has(singleImagePage, "/gallery/"+albumID+"/1"))
	s.check(t, "… weiter-Link", "1", has(singleImagePage, "/gallery/"+albumID+"/3"))
	s.check(t, "Bildunterschrift als Alt-Text", "1", has(anonymous.get(t, "/gallery/"+albumID+"/1").Body, `alt="Der Sieger"`))
	s.check(t, "Bild außerhalb 404", "404", anonymous.get(t, "/gallery/"+albumID+"/9").code())
	admin.postHTMX(t, "/admin/gallery", formValues("title", "Leer", "status", "published"))
	s.check(t, "leeres Album öffentlich unsichtbar", "0", has(anonymous.get(t, "/gallery").Body, ">Leer<"))

	s.testGalleryStaleForm(t)
	s.testGalleryInput(t, albumURL, portrait)

	// ---------- Entfernen und Löschen ----------
	admin.deleteHTMX(t, albumURL+"/items/"+uploadedMediaID)
	s.check(t, "Bild entfernen", "2", s.queryText(t, "SELECT count(*) FROM gallery_items WHERE album_id=$1", albumID))
	s.check(t, "… Verwendung entfernt", "0", s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id=$1", uploadedMediaID))
	s.check(t, "Album löschen", "/admin/gallery", admin.deleteHTMX(t, albumURL).header("HX-Redirect"))
	s.check(t, "… Verwendungen weg", "0", s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='gallery'"))
	s.check(t, "Teilnehmer: Verwaltung verboten", "403", gast.get(t, "/admin/gallery").code())
}

// testGalleryStaleForm prüft zwei Tabs mit demselben Album (wie testArticleStaleForm): alter, fehlender oder ungültiger
// Stand → 409 und nichts gespeichert. Bilder stehen auf derselben Seite und machen das Formular nicht ungültig.
func (s *suite) testGalleryStaleForm(t *testing.T) {
	admin := s.adminClient
	albumURL := admin.postHTMX(t, "/admin/gallery", formValues("title", "Zwei Tabs", "status", "published")).header("HX-Redirect")
	albumID := trailingNumber(albumURL)
	requireID(t, "album Zwei Tabs", albumID)
	state := func() string {
		return s.queryText(t, "SELECT title, description, is_published FROM gallery_albums WHERE id=$1", albumID)
	}
	fields := func(description, status string) url.Values {
		return formValues("title", "Zwei Tabs", "description", description, "status", status)
	}

	s.checkSubmitLocked(t, "Album anlegen", `id="album-form"`, admin.get(t, "/admin/gallery/new").Body)
	s.checkSubmitLocked(t, "Album bearbeiten", `id="album-form"`, admin.get(t, albumURL).Body)

	// 1. Der zweite Tab zieht das Album zurück, der erste speichert danach seinen alten Stand
	staleVersion := admin.formVersion(t, albumURL)
	withdrawn := admin.saveLoaded(t, albumURL, fields("Zurückgezogen", "draft"))
	s.check(t, "Zweiter Tab zieht das Album zurück", "200|Zwei Tabs|Zurückgezogen|f", withdrawn.code()+"|"+state())
	refused := admin.postHTMX(t, albumURL, withValues(fields("Alt", "published"), "form_version", staleVersion))
	s.check(t, "Alter Tab veröffentlicht nicht wieder: 409 mit Meldung", "409|1", refused.code()+"|"+has(refused.Body, staleFormMessage))
	s.check(t, "Album ohne Stand speichern → 409", "409", admin.postHTMX(t, albumURL, fields("x", "published")).code())
	for _, version := range invalidFormVersions {
		s.check(t, "Album mit Stand "+version+" → 409", "409", admin.postHTMX(t, albumURL, withValues(fields("x", "published"), "form_version", version)).code())
	}
	s.check(t, "… nichts gespeichert", "Zwei Tabs|Zurückgezogen|f", state())

	// 2. Bilder hinzufügen, Titelbild wählen, sortieren und entfernen lassen das offene Formular gelten
	currentVersion := formVersionIn(withdrawn.Body)
	image := s.landscapeMediaID
	admin.postHTMX(t, albumURL+"/items", formValues("media_id", image, "media_id", s.portraitMediaID))
	admin.postHTMX(t, albumURL+"/items/"+image+"/cover", nil)
	admin.postHTMX(t, albumURL+"/items/"+image+"/move?direction=down", nil)
	admin.deleteHTMX(t, albumURL+"/items/"+image)
	saved := admin.postHTMX(t, albumURL, withValues(fields("Mit Bildern", "draft"), "form_version", currentVersion))
	s.check(t, "Nach Änderungen an den Bildern gilt das offene Formular noch", "200|Zwei Tabs|Mit Bildern|f", saved.code()+"|"+state())
	again := admin.postHTMX(t, albumURL, withValues(fields("Noch einmal", "draft"), "form_version", formVersionIn(saved.Body)))
	s.check(t, "Zweimal hintereinander speichern", "200|Zwei Tabs|Noch einmal|f", again.code()+"|"+state())

	// 3. Feldfehler: Das Formular behält den abgeschickten Stand; ohne HTMX kommt die Seite mit 422
	invalid := formValues("title", "", "status", "draft", "form_version", staleVersion)
	answer := admin.postHTMX(t, albumURL, invalid)
	s.check(t, "Feldfehler vor 409, Formular behält den alten Stand", "200|1|"+staleVersion,
		answer.code()+"|"+has(answer.Body, "Bitte einen Titel angeben")+"|"+formVersionIn(answer.Body))
	page := admin.post(t, albumURL, invalid)
	s.check(t, "… ohne HTMX die Seite mit 422", "422|1|1", page.code()+"|"+has(page.Body, "Bitte einen Titel angeben")+"|"+has(page.Body, `id="album-items"`))
	admin.deleteHTMX(t, albumURL)
	s.check(t, "Gelöschtes Album: offenes Formular → 404", "404",
		admin.postHTMX(t, albumURL, withValues(fields("x", "draft"), "form_version", currentVersion)).code())
}

// testGalleryInput prüft ungültige Zeichen und zu viele Bilder in einer Anfrage.
func (s *suite) testGalleryInput(t *testing.T, albumURL, mediaID string) {
	admin := s.adminClient
	for name, value := range map[string]string{"NUL": "a\x00b", "kaputtes UTF-8": "a\xffb"} {
		s.check(t, "Albumtitel mit "+name, "1", has(admin.postHTMX(t, "/admin/gallery", formValues("title", value, "status", "draft")).Body, "ungültige Zeichen"))
		s.check(t, "Beschreibung mit "+name, "1",
			has(admin.postHTMX(t, "/admin/gallery", formValues("title", "Zeichen", "description", value, "status", "draft")).Body, "ungültige Zeichen"))
		s.check(t, "Bildunterschrift mit "+name, "422", admin.postHTMX(t, albumURL+"/items/"+mediaID+"/caption", formValues("caption", value)).code())
	}
	s.check(t, "… kein Album angelegt", "0", s.queryText(t, "SELECT count(*) FROM gallery_albums WHERE title = 'Zeichen'"))

	order := func() string {
		return s.queryText(t, "SELECT string_agg(media_id::text, ' ' ORDER BY position) FROM gallery_items WHERE album_id=$1", trailingNumber(albumURL))
	}
	unknownIDs := func(count int) []string {
		ids := make([]string, count)
		for i := range ids {
			ids[i] = "00000000-0000-4000-8000-" + strconv.Itoa(100_000_000_000+i)
		}
		return ids
	}
	orderBefore := order()
	s.check(t, "501 Bilder auf einmal hinzufügen → 422", "422", admin.postHTMX(t, albumURL+"/items", url.Values{"media_id": unknownIDs(501)}).code())
	s.check(t, "500 unbekannte Bilder: keine neuen", "200", admin.postHTMX(t, albumURL+"/items", url.Values{"media_id": unknownIDs(500)}).code())
	s.check(t, "5001 Bilder sortieren → 422", "422", admin.postHTMX(t, albumURL+"/order", url.Values{"order": append([]string{mediaID}, unknownIDs(5000)...)}).code())
	s.check(t, "… Reihenfolge und Bilder unverändert", orderBefore, order())
}
