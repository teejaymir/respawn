//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// testMedia prüft die Mediathek: Upload mit EXIF-Drehung, bereinigte Fassungen
// (ohne EXIF, Kameradaten, PNG-Text), Auslieferung, Rechte, Suche, Tags und Löschen.
// Legt die vier Bilder an, die spätere Bereiche nutzen (s.photoMediaID …).
func (s *suite) testMedia(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	gast := s.gastClient
	if admin == nil || gast == nil {
		t.Fatalf("admin- oder gast-sitzung fehlt – vorige bereiche fehlgeschlagen")
	}

	// ---------- Upload und bereinigte Fassungen ----------
	s.photoMediaID = admin.uploadMedia(t, "foto-exif.jpg")
	s.graphicMediaID = admin.uploadMedia(t, "grafik.png")
	s.portraitMediaID = admin.uploadMedia(t, "portrait.jpg")
	s.landscapeMediaID = admin.uploadMedia(t, "landschaft.jpg")
	photo, graphic := s.photoMediaID, s.graphicMediaID
	s.check(t, "Upload liefert ID", "36", strconv.Itoa(len(photo)))
	s.check(t, "EXIF-Drehung angewendet (800×600 → 600×800)", "600x800",
		s.queryText(t, "SELECT width||'x'||height FROM media WHERE id=$1", photo))
	// Downloads nur im Speicher prüfen (die Bash-Suite schrieb dl-*-Dateien)
	downloadedOriginal := anonymous.get(t, "/media/"+photo+"/original").Body
	downloadedWeb := anonymous.get(t, "/media/"+photo).Body
	downloadedGraphic := anonymous.get(t, "/media/"+graphic+"/original").Body
	s.check(t, "Original ohne EXIF", "0", countLines(downloadedOriginal, "Exif"))
	s.check(t, "Original ohne Kameradaten", "0", countLines(downloadedOriginal, "TESTCAM"))
	s.check(t, "Webansicht ohne EXIF", "0", countLines(downloadedWeb, "Exif"))
	s.check(t, "PNG ohne Text-Chunk", "0", countLines(downloadedGraphic, "GEHEIM"))

	// ---------- Auslieferung ----------
	s.check(t, "Webansicht Typ", "image/jpeg", anonymous.get(t, "/media/"+photo).header("Content-Type"))
	s.check(t, "Thumbnail", "200", anonymous.get(t, "/media/"+photo+"/thumbnail").code())
	s.check(t, "PNG bleibt PNG", "image/png", anonymous.get(t, "/media/"+graphic+"/thumbnail").header("Content-Type"))
	s.check(t, "alte Adresse /thumb gibt es nicht", "404", anonymous.get(t, "/media/"+photo+"/thumb").code())
	s.check(t, "Cache-Header", "1", countLines(anonymous.get(t, "/media/"+photo).headerText(), "immutable"))
	s.check(t, "unbekanntes Bild 404", "404", anonymous.get(t, "/media/00000000-0000-4000-8000-000000000000").code())
	s.check(t, "Unsinn-ID 404", "404", anonymous.get(t, "/media/kaputt").code())

	// ---------- Rechte, Dateityp, Verwaltung ----------
	s.check(t, "Teilnehmer: kein Upload", "403", gast.upload(t, "/admin/media", "file", "grafik.png", nil).code())
	s.check(t, "falscher Dateityp", "415", admin.upload(t, "/admin/media", "file", "text.txt", nil).code())
	s.check(t, "Mediathek", "200", admin.get(t, "/admin/media").code())
	s.check(t, "Mediathek-Suche", "1", has(admin.getHTMX(t, "/admin/media?q=grafik").Body, graphic))
	s.check(t, "Detailseite", "200", admin.get(t, "/admin/media/"+photo).code())

	// ---------- Dateinamen ----------
	s.check(t, "Dateiname mit NUL: gespeichert, ohne Steuerzeichen", "200|nul-test.png",
		s.uploadNamed(t, admin, "nul-%00test.png")+"|"+s.queryText(t, "SELECT filename FROM media ORDER BY created_at DESC LIMIT 1"))
	s.check(t, "Dateiname zu lang: auf 200 Zeichen gekürzt, Endung bleibt", "200|200|.png",
		s.uploadNamed(t, admin, strings.Repeat("a", 5000)+".png")+"|"+
			s.queryText(t, "SELECT length(filename) || '|' || right(filename, 4) FROM media ORDER BY created_at DESC LIMIT 1"))
	s.exec(t, "DELETE FROM media WHERE filename = 'nul-test.png' OR filename LIKE 'aaaa%'")

	// ---------- Tags ----------
	tagsResponse := admin.postHTMX(t, "/admin/media/"+photo+"/tags", formValues("tags", "Turnier, Abend, turnier"))
	s.check(t, "Tags speichern (Toast)", "1", countLines(tagsResponse.header("HX-Trigger"), "Tags gespeichert"))
	s.check(t, "… normalisiert, doppelte entfernt", "abend turnier",
		s.queryText(t, "SELECT string_agg(tag, ' ' ORDER BY tag) FROM media_tags WHERE media_id=$1", photo))
	s.check(t, "Tag ungültig", "1", has(admin.postHTMX(t, "/admin/media/"+photo+"/tags", formValues("tags", "$$$")).Body, "kein gültiger Tag"))
	s.check(t, "Tag-Filter", "1", has(admin.getHTMX(t, "/admin/media?tag=turnier").Body, photo))
	s.check(t, "Tag-Filter schließt aus", "0", has(admin.getHTMX(t, "/admin/media?tag=turnier").Body, graphic))

	s.check(t, "Tags eines unbekannten Bildes", "404",
		admin.postHTMX(t, "/admin/media/00000000-0000-4000-8000-000000000000/tags", formValues("tags", "abend")).code())
	s.testTagsOfDeletedImage(t)
	s.testAutomaticTagsStay(t)

	// ---------- Verwendet in ----------
	s.testForeignUsages(t)

	// ---------- HTMX-Upload und Löschen ----------
	s.check(t, "HTMX-Upload in Mediathek (Toast)", "1",
		countLines(admin.uploadHTMX(t, "/admin/media", "file", "grafik.png", nil).header("HX-Trigger"), "1 Bild hochgeladen"))
	extraMediaID := s.queryText(t, "SELECT id FROM media ORDER BY created_at DESC LIMIT 1")
	s.check(t, "ungenutztes Bild löschen", "/admin/media", admin.deleteHTMX(t, "/admin/media/"+extraMediaID).header("HX-Redirect"))
	s.check(t, "… Datei weg", "404", anonymous.get(t, "/media/"+extraMediaID).code())
}

// testTagsOfDeletedImage speichert Tags, während das Bild gelöscht wird: Die Seite hat es noch gefunden,
// das Speichern wartet auf das Löschen und findet es nicht mehr.
func (s *suite) testTagsOfDeletedImage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*lockSideTimeout)
	defer cancel()
	mediaID := s.adminClient.uploadMedia(t, "grafik.png")
	observer, deleter := s.connectForLocks(t, ctx), s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	defer deleter.Close(context.Background())
	for _, sql := range []string{"BEGIN", "DELETE FROM media WHERE id = '" + mediaID + "'"} {
		if _, err := deleter.Exec(ctx, sql); err != nil {
			t.Fatalf("bild löschen: %v", err)
		}
	}
	tagged := startSide(ctx, lockSide{"Tags ändern", func(context.Context) string {
		return s.adminClient.postHTMX(t, "/admin/media/"+mediaID+"/tags", formValues("tags", "abend")).bodyAndCode()
	}})
	waitBlockedBy(t, ctx, observer, deleter.PgConn().PID(), tagged)
	if _, err := deleter.Exec(ctx, "COMMIT"); err != nil {
		t.Fatalf("bild löschen: %v", err)
	}
	answer := <-tagged
	s.check(t, "Tags eines gerade gelöschten Bildes: 404 mit Meldung", "1|1", has(answer, "404")+"|"+has(answer, "Dieses Bild gibt es nicht (mehr)."))
}

// testAutomaticTagsStay ändert die eigenen Tags eines verwendeten Bildes: Der automatische Tag bleibt, auch
// wenn ihn jemand als eigenen eingetragen und wieder entfernt hat.
func (s *suite) testAutomaticTagsStay(t *testing.T) {
	mediaID := s.graphicMediaID
	s.exec(t, "INSERT INTO media_usages (media_id, source_type, source_id, title, url) VALUES ($1, 'news', 900010, 'Tag-Test', '/management/news/900010')", mediaID)
	s.exec(t, "INSERT INTO media_tags (media_id, tag, is_auto) VALUES ($1, 'news', true)", mediaID)
	saveTags := func(tags string) string {
		s.adminClient.postHTMX(t, "/admin/media/"+mediaID+"/tags", formValues("tags", tags))
		return s.queryText(t, "SELECT string_agg(tag || ':' || is_auto::text, ',' ORDER BY tag) FROM media_tags WHERE media_id=$1", mediaID)
	}
	s.check(t, "Automatischer Tag bleibt neben einem eigenen", "lan:false,news:true", saveTags("lan"))
	s.check(t, "… als eigener eingetragen zählt er als eigener", "lan:false,news:false", saveTags("lan, news"))
	s.check(t, "… und ist nach dem Entfernen wieder automatisch", "lan:false,news:true", saveTags("lan"))
	saveTags("news")
	s.check(t, "… auch wenn kein eigener Tag bleibt", "news:true", saveTags(""))
	s.exec(t, "DELETE FROM media_usages WHERE source_type='news' AND source_id=900010")
	s.exec(t, "DELETE FROM media_tags WHERE media_id=$1", mediaID)
}

// testForeignUsages prüft „Verwendet in“: Titel und Adresse sieht nur, wer im Bereich der Verwendung etwas
// darf, alle anderen nur die Art. Eine Quelle, die niemand angemeldet hat, zeigt ihren Titel auch dem
// Administrator nicht – so fällt hier auf, wenn ein Bereich die Anmeldung vergisst.
func (s *suite) testForeignUsages(t *testing.T) {
	// 1. Ein Bild, das jeder Bereich verwendet, und eine Rolle, die nur die Mediathek ansehen darf
	kinds := []struct{ source, label, permission string }{
		{"news", "News", "news.create"}, {"news", "News", "news.edit"}, {"news", "News", "news.delete"},
		{"article", "Artikel", "articles.edit"},
		{"gallery", "Album", "gallery.manage"}, {"team", "Teamfoto", "team.manage"}, {"sponsors", "Sponsor", "sponsors.manage"},
		{"banner", "Seitenbanner", "site.manage"}, {"favicon", "Favicon", "site.manage"},
		{"circulars", "Rundmail", "circulars.manage"}, {"circulars", "Rundmail", "circulars.send"},
		{"tournaments", "Turniervorlage", "tournaments.manage"},
		{"unbekannt", "unbekannt", ""},
	}
	mediaID, itemURL := s.portraitMediaID, "/admin/media/"+s.portraitMediaID
	for _, kind := range kinds {
		s.exec(t, `INSERT INTO media_usages (media_id, source_type, source_id, title, url) VALUES ($1, $2, 900020, 'Entwurf-' || $2, '/geheim/' || $2)
			ON CONFLICT DO NOTHING`, mediaID, kind.source)
	}
	roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Nur Mediathek') RETURNING id")
	requireID(t, "Rolle Nur Mediathek", roleID)
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'admin.access'), ($1, 'media.view'), ($1, 'media.manage')", roleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT id, $1 FROM users WHERE email = 'gast@example.org'", roleID)

	// 2. Ohne Recht am Bereich: nur die Art, auch in der Antwort nach dem Speichern der Tags
	viewer := s.gastClient
	page := viewer.get(t, itemURL)
	s.check(t, "Verwendet in ohne Rechte: kein Titel, keine Adresse", "200|0|0", page.code()+"|"+has(page.Body, "Entwurf-")+"|"+has(page.Body, "/geheim/"))
	s.check(t, "… die Mediathek zählt sie trotzdem", "1", has(viewer.getHTMX(t, "/admin/media?q=portrait").Body, "10× verwendet"))
	s.check(t, "… löschen bleibt gesperrt", "409", viewer.deleteHTMX(t, itemURL).code())
	for _, kind := range kinds {
		usageEntry := `<span class="tag">` + kind.source + `</span> ` + kind.label + "</li>"
		s.check(t, "… Art der Verwendung: "+kind.source, "1", has(page.Body, usageEntry))
	}

	// 3. Jedes einzelne Recht öffnet genau seinen Bereich; Administratoren sehen alle angemeldeten Quellen
	administratorPage := s.adminClient.get(t, itemURL).Body
	for _, kind := range kinds {
		if kind.permission == "" {
			s.check(t, "Unbekannte Quelle: auch für Administratoren ohne Titel", "0|0",
				has(administratorPage, "Entwurf-"+kind.source)+"|"+has(administratorPage, "/geheim/"+kind.source))
			continue
		}
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, kind.permission)
		allowedPage := viewer.get(t, itemURL).Body
		s.check(t, "Mit "+kind.permission+" sichtbar: "+kind.source, "1", has(allowedPage, `href="/geheim/`+kind.source+`"`))
		wantVisible := 0
		for _, source := range []string{"news", "article", "gallery", "team", "sponsors", "banner", "favicon", "circulars", "tournaments"} {
			if source == kind.source || kind.permission == "site.manage" && (source == "banner" || source == "favicon") {
				wantVisible++
			}
		}
		s.check(t, "… und sonst nichts: "+kind.permission, strconv.Itoa(wantVisible), strconv.Itoa(strings.Count(allowedPage, `href="/geheim/`)))
		s.exec(t, "DELETE FROM role_permissions WHERE role_id=$1 AND permission=$2", roleID, kind.permission)
	}

	// 4. Löschen allein genügt bei Artikeln nicht: Liste und Entwurf zeigt der Bereich nur zum Bearbeiten
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'articles.delete')", roleID)
	s.check(t, "Mit articles.delete allein: kein Titel, keine Adresse, nur die Art", "0|0|1", has(viewer.get(t, itemURL).Body, "Entwurf-")+"|"+
		has(viewer.get(t, itemURL).Body, "/geheim/")+"|"+has(viewer.get(t, itemURL).Body, `<span class="tag">article</span> Artikel</li>`))

	// 5. Aufräumen, der Gast ist danach wieder Teilnehmer ohne Rechte
	s.exec(t, "DELETE FROM roles WHERE id=$1", roleID)
	s.exec(t, "DELETE FROM media_usages WHERE source_id=900020")
	s.check(t, "Gast ohne Rolle: Mediathek verboten", "403", viewer.get(t, "/admin/media").code())
}

// testMediaUsageSources prüft für jede Quelle, die die Bereiche davor in media_usages hinterlassen haben, dass ihr
// Bereich sie mit media.DefineUsageSource angemeldet hat: Nur dann sieht der Administrator den Link zur Verwendung.
// Sponsoren, Seitenbanner, Favicon, Rundmails und Turniervorlagen löschen ihre Bilder oder sich selbst wieder, sie deckt testForeignUsages ab.
func (s *suite) testMediaUsageSources(t *testing.T) {
	sources := strings.Fields(s.queryText(t, "SELECT coalesce(string_agg(DISTINCT source_type, ' '), '') FROM media_usages"))
	for _, source := range []string{"article", "gallery", "news", "team"} {
		s.check(t, "Bilder in der Mediathek verwendet: "+source, "true", strconv.FormatBool(slices.Contains(sources, source)))
	}
	for _, source := range sources {
		usage := strings.Split(s.queryText(t, "SELECT media_id::text || '|' || url FROM media_usages WHERE source_type=$1 LIMIT 1", source), "|")
		s.check(t, "Quelle der Mediathek angemeldet: "+source, "1",
			has(s.adminClient.get(t, "/admin/media/"+usage[0]).Body, `href="`+usage[1]+`"`))
	}
}

// uploadNamed lädt grafik.png unter einem anderen Namen in die Mediathek und liefert den Statuscode.
// Der Name steht prozentkodiert im Kopf (RFC 5987), nur so kommen Steuerzeichen bis zur App.
func (s *suite) uploadNamed(t *testing.T, uploader *client, encodedName string) string {
	t.Helper()
	fileContent, err := os.ReadFile(filepath.Join("testdata", "grafik.png"))
	if err != nil {
		t.Fatalf("testdatei lesen: %v", err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	filePart, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename*=UTF-8''` + encodedName}})
	if err != nil {
		t.Fatalf("multipart bauen: %v", err)
	}
	_, _ = filePart.Write(fileContent)
	_ = writer.Close()
	request, err := http.NewRequest(http.MethodPost, s.baseURL+"/admin/media", &body)
	if err != nil {
		t.Fatalf("upload bauen: %v", err)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return uploader.do(t, request).code()
}
