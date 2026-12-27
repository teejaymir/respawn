//go:build e2e

package e2e

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/news"
)

// testNews prüft die News: anlegen mit Bild (Verwendung und Auto-Tag in der
// Mediathek), Entwurf und geplante Veröffentlichung, Validierung, Vorschau,
// Versionen (Vergleich, Wiederherstellen), Verwaltungsliste und Löschen.
func (s *suite) testNews(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	gast := s.gastClient
	if admin == nil || gast == nil || s.photoMediaID == "" {
		t.Fatalf("admin-/gast-sitzung oder foto fehlt – vorige bereiche fehlgeschlagen")
	}
	photo := s.photoMediaID
	revisionCountQuery := "SELECT count(*) FROM revisions WHERE kind='news' AND entity_id=$1"

	// ---------- Anlegen mit Bild ----------
	s.check(t, "News-Übersicht", "200", anonymous.get(t, "/news").code())
	s.check(t, "Willkommens-News", "1", has(anonymous.get(t, "/news").Body, "Willkommen bei Respawn"))
	createRedirect := admin.postHTMX(t, "/management/news", formValues("title", "Turnier-News", "body", "Bild: ![Foto](/media/"+photo+")",
		"status", "published", "is_pinned", "on")).header("HX-Redirect")
	pinnedNewsID := s.queryText(t, "SELECT id FROM news WHERE title='Turnier-News'")
	if pinnedNewsID == "" {
		t.Fatalf("news „Turnier-News“ wurde nicht angelegt")
	}
	s.check(t, "News anlegen → Editor", "/management/news/"+pinnedNewsID, createRedirect)
	s.check(t, "… angepinnt", "t", s.queryText(t, "SELECT is_pinned FROM news WHERE id=$1", pinnedNewsID))
	s.check(t, "News-Editor", "200", admin.get(t, "/management/news/"+pinnedNewsID).code())
	s.check(t, "News schreiben", "200", admin.get(t, "/management/news/new").code())
	s.check(t, "öffentlich sichtbar", "1", has(anonymous.get(t, "/news").Body, "Turnier-News"))
	s.check(t, "Detailseite", "200", anonymous.get(t, "/news/"+pinnedNewsID).code())
	s.check(t, "Bild gerendert", "1", has(anonymous.get(t, "/news/"+pinnedNewsID).Body, `src="/media/`+photo+`"`))
	s.check(t, "Mediathek: Auto-Tag news", "1", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND tag='news' AND is_auto", photo))
	s.check(t, "Mediathek: Auto-Tag auf Detailseite", "1", has(admin.get(t, "/admin/media/"+photo).Body, "media-tag--auto"))
	s.check(t, "Mediathek: Filter nur ungenutzte", "0", has(admin.getHTMX(t, "/admin/media?only_unused=on").Body, photo))
	s.check(t, "Mediathek: Verwendung", "Turnier-News", s.queryText(t, "SELECT title FROM media_usages WHERE media_id=$1 AND source_type='news'", photo))
	s.check(t, "Mediathek: Verwendung verlinkt den News-Editor in der Verwaltung", "/management/news/"+pinnedNewsID,
		s.queryText(t, "SELECT url FROM media_usages WHERE media_id=$1 AND source_type='news'", photo))
	s.check(t, "verwendetes Bild nicht löschbar", "409", admin.deleteHTMX(t, "/admin/media/"+photo).code())
	s.check(t, "Version 1", "1", s.queryText(t, revisionCountQuery, pinnedNewsID))

	// ---------- Entwurf und geplant ----------
	admin.postHTMX(t, "/management/news", formValues("title", "Entwurf intern", "body", "geheim", "status", "draft"))
	draftNewsID := s.queryText(t, "SELECT id FROM news WHERE title='Entwurf intern'")
	s.check(t, "Entwurf anonym 404", "404", anonymous.get(t, "/news/"+draftNewsID).code())
	s.check(t, "Entwurf für Redaktion sichtbar", "200", admin.get(t, "/news/"+draftNewsID).code())
	s.check(t, "Entwurf nicht in Übersicht", "0", has(anonymous.get(t, "/news").Body, "Entwurf intern"))
	admin.postHTMX(t, "/management/news", formValues("title", "Zukunft", "body", "bald", "status", "scheduled", "publish_at", "2099-01-01T12:00"))
	scheduledNewsID := s.queryText(t, "SELECT id FROM news WHERE title='Zukunft'")
	s.check(t, "geplant: anonym 404", "404", anonymous.get(t, "/news/"+scheduledNewsID).code())
	s.check(t, "geplant: Vorschau für Redaktion", "1", has(admin.get(t, "/news/"+scheduledNewsID).Body, "Geplant für"))
	s.check(t, "geplant: Editor zeigt Zeitpunkt", "1", has(admin.get(t, "/management/news/"+scheduledNewsID).Body, `value="2099-01-01T12:00"`))
	s.check(t, "geplant: Zeitpunkt in Ortszeit", "2099-01-01 11:00:00+00",
		s.queryText(t, "SELECT published_at AT TIME ZONE 'UTC' || '+00' FROM news WHERE id=$1", scheduledNewsID))
	s.check(t, "geplant in Vergangenheit abgelehnt", "1",
		has(admin.postHTMX(t, "/management/news", formValues("title", "Alt", "body", "x", "status", "scheduled", "publish_at", "2000-01-01T12:00")).Body, "in der Zukunft liegen"))

	// ---------- Validierung und Vorschau ----------
	missingTitleForm := formValues("title", "", "body", "x", "status", "draft")
	s.check(t, "Validierung: Titel fehlt (HTMX 200)", "200", admin.postHTMX(t, "/management/news", missingTitleForm).code())
	s.check(t, "… Meldung", "1", has(admin.postHTMX(t, "/management/news", missingTitleForm).Body, "Bitte einen Titel angeben"))
	s.check(t, "Validierung ohne HTMX 422", "422", admin.post(t, "/management/news", missingTitleForm).code())
	s.checkTooComplexText(t, admin, "/management/news", "body", formValues("title", "Zu aufwendig", "status", "published"),
		"SELECT count(*) FROM news WHERE title='Zu aufwendig'")
	s.check(t, "Vorschau: zu aufwendiger Text → Meldung statt Tabelle", "200|1|0", tooComplexPreview(admin.postHTMX(t, "/management/news/preview", formValues("body", tooComplexText))))
	s.check(t, "Vorschau", "1", has(admin.post(t, "/management/news/preview", formValues("body", "**fett**")).Body, "<strong>fett</strong>"))
	s.check(t, "Vorschau: kein Roh-HTML", "0", has(admin.post(t, "/management/news/preview", formValues("body", "<script>alert(1)</script>")).Body, "<script>"))

	// ---------- Bearbeiten und Versionen ----------
	editForm := formValues("title", "Turnier-News", "body", "Neuer Text ohne Bild", "status", "published")
	editResponse := admin.saveLoaded(t, "/management/news/"+pinnedNewsID, editForm)
	s.check(t, "Bearbeiten (Toast)", "1", countLines(editResponse.header("HX-Trigger"), "toast"))
	s.check(t, "… Versionsliste neu laden", "1", countLines(editResponse.header("HX-Trigger"), "revisions-changed"))
	s.check(t, "… Version 2", "2", s.queryText(t, revisionCountQuery, pinnedNewsID))
	s.check(t, "… Bild freigegeben", "0", s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id=$1", photo))
	s.check(t, "… Auto-Tag entfernt", "0", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND is_auto", photo))
	s.check(t, "Mediathek: jetzt ungenutzt", "1", has(admin.getHTMX(t, "/admin/media?only_unused=on").Body, photo))
	admin.saveLoaded(t, "/management/news/"+pinnedNewsID, editForm)
	s.check(t, "unverändert: keine neue Version", "2", s.queryText(t, revisionCountQuery, pinnedNewsID))
	s.check(t, "Versionsliste", "1", has(admin.getHTMX(t, "/management/news/"+pinnedNewsID+"/versions").Body, "Version 2"))
	s.check(t, "Versionen unbekannter News 404", "404", admin.get(t, "/management/news/999999/versions").code())
	comparisonPage := admin.get(t, "/management/news/"+pinnedNewsID+"/versions/2").Body
	s.check(t, "Versionsvergleich", "1", has(comparisonPage, "Neuer Text ohne Bild"))
	s.check(t, "… im Menü der Verwaltung", "1|0",
		has(comparisonPage, `<nav class="area-nav" aria-label="Verwaltung">`)+"|"+has(comparisonPage, `aria-label="Admin-Navigation"`))
	s.check(t, "Wiederherstellen", "/management/news/"+pinnedNewsID,
		admin.restoreVersion(t, "/management/news/"+pinnedNewsID+"/versions/1").header("HX-Redirect"))
	s.check(t, "… Text zurück", "1", has(s.queryText(t, "SELECT body FROM news WHERE id=$1", pinnedNewsID), "/media/"+photo))
	s.check(t, "… Version 3", "3", s.queryText(t, revisionCountQuery, pinnedNewsID))
	s.check(t, "… Bild wieder verwendet", "1", s.queryText(t, "SELECT count(*) FROM media_usages WHERE media_id=$1", photo))

	// ---------- Schalter „Bei Veröffentlichung benachrichtigen“ ----------
	switchChecked := `name="notifies_on_publish" checked`
	s.check(t, "Schalter: neuer Editor standardmäßig an", "1", has(admin.get(t, "/management/news/new").Body, switchChecked))
	admin.postHTMX(t, "/management/news", formValues("title", "Schalter an", "body", "x", "status", "draft", "notifies_on_publish", "on"))
	switchOnID := s.queryText(t, "SELECT id FROM news WHERE title='Schalter an'")
	requireID(t, "news Schalter an", switchOnID)
	s.check(t, "Schalter: an gespeichert", "t", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", switchOnID))
	s.check(t, "Schalter: Editor zeigt an", "1", has(admin.get(t, "/management/news/"+switchOnID).Body, switchChecked))
	s.check(t, "Schalter: Entwurf aus gespeichert", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", draftNewsID))
	s.check(t, "Schalter: Editor zeigt aus", "0", has(admin.get(t, "/management/news/"+draftNewsID).Body, switchChecked))
	s.check(t, "Schalter: alte öffentliche News aus", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=1"))
	// Toggling alone creates no new version
	versionsBefore := s.queryText(t, revisionCountQuery, switchOnID)
	admin.saveLoaded(t, "/management/news/"+switchOnID, formValues("title", "Schalter an", "body", "x", "status", "draft"))
	s.check(t, "Schalter: ausgeschaltet", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", switchOnID))
	s.check(t, "Schalter: Umschalten erzeugt keine Version", versionsBefore, s.queryText(t, revisionCountQuery, switchOnID))
	// Restoring a version leaves the switch alone
	admin.saveLoaded(t, "/management/news/"+switchOnID, formValues("title", "Schalter an", "body", "y", "status", "draft"))
	admin.restoreVersion(t, "/management/news/"+switchOnID+"/versions/1")
	s.check(t, "Schalter: Wiederherstellen ändert nichts", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", switchOnID))
	// A validation error keeps the entered value
	errorPage := admin.saveLoaded(t, "/management/news/"+switchOnID, formValues("title", "", "body", "y", "status", "draft", "notifies_on_publish", "on")).Body
	s.check(t, "Schalter: Fehler-Rerender behält Wert", "1", has(errorPage, switchChecked))
	s.check(t, "Schalter: Fehler-Rerender speichert nicht", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", switchOnID))
	// No permission: no change
	s.check(t, "Schalter: Teilnehmer darf nicht speichern", "403",
		gast.postHTMX(t, "/management/news/"+switchOnID, formValues("title", "Schalter an", "body", "y", "status", "draft", "notifies_on_publish", "on")).code())
	s.check(t, "Schalter: anonym nicht erlaubt", "0",
		has(anonymous.post(t, "/management/news/"+switchOnID, formValues("title", "x", "body", "y", "status", "draft", "notifies_on_publish", "on")).code(), "200"))
	s.check(t, "Schalter: Wert unverändert", "f", s.queryText(t, "SELECT notifies_on_publish FROM news WHERE id=$1", switchOnID))
	s.check(t, "Schalter: nicht in öffentlicher Übersicht", "0", has(anonymous.get(t, "/news").Body, "notifies_on_publish"))
	s.check(t, "Schalter: nicht auf Detailseite", "0", has(anonymous.get(t, "/news/"+pinnedNewsID).Body, "benachrichtigen"))

	// ---------- Verwaltungsliste und Löschen ----------
	s.check(t, "Verwaltungsliste", "200", admin.get(t, "/management/news").code())
	s.check(t, "Statusfilter Entwurf", "1", has(admin.getHTMX(t, "/management/news?status=draft").Body, "Entwurf intern"))
	s.check(t, "Statusfilter schließt aus", "0", has(admin.getHTMX(t, "/management/news?status=draft").Body, "Turnier-News"))
	s.check(t, "Teilnehmer: News-Verwaltung verboten", "403", gast.get(t, "/management/news").code())
	s.check(t, "Löschen aus der Liste (Toast)", "1", countLines(admin.deleteHTMX(t, "/management/news/"+draftNewsID).header("HX-Trigger"), "gel"))
	s.check(t, "… Versionen gelöscht", "0", s.queryText(t, revisionCountQuery, draftNewsID))
	s.check(t, "Mehr laden (Seite 2)", "200", anonymous.getHTMX(t, "/news?page=2").code())

	s.testNewsStaleForm(t)
	s.testNewsDoubleSubmit(t)
	s.testNewsCharacters(t)
	s.testNewsVersionPages(t)
	s.testNewsSavedTogether(t)
}

// staleFormMessage ist der Anfang der Meldung, wenn der Datensatz seit dem Laden des Formulars geändert wurde.
const staleFormMessage = "Der Eintrag wurde inzwischen geändert"

// invalidFormVersions sind Werte für form_version, die kein Browser schickt: ungültig, außerhalb von
// int64 und außerhalb dessen, was PostgreSQL als Zeitpunkt annimmt.
var invalidFormVersions = []string{"", "abc", `"><script>alert(5)</script>`, "0", "-1", "99999999999999999999",
	"9223372036854775807", "-9223372036854775807", "-9223372036854775808", "-300000000000000000"}

// testNewsStaleForm prüft zwei Tabs mit derselben News: Wer mit einem alten, fehlenden oder ungültigen
// Stand speichert oder wiederherstellt, bekommt 409 und ändert nichts.
func (s *suite) testNewsStaleForm(t *testing.T) {
	admin := s.adminClient
	newsURL := admin.postHTMX(t, "/management/news", formValues("title", "Zwei Tabs", "body", "Erster Text", "status", "published")).header("HX-Redirect")
	newsID := trailingNumber(newsURL)
	requireID(t, "news Zwei Tabs", newsID)
	state := func() string {
		return s.queryText(t, "SELECT title, body, published_at IS NOT NULL, (SELECT count(*) FROM revisions WHERE kind='news' AND entity_id=news.id) FROM news WHERE id=$1", newsID)
	}

	// 1. Der zweite Tab zieht die News zurück, der erste speichert danach seinen alten Stand
	staleVersion := admin.formVersion(t, newsURL)
	s.check(t, "Formular trägt den Stand auf die Mikrosekunde", staleVersion,
		s.queryText(t, "SELECT (extract(epoch FROM updated_at) * 1000000)::bigint FROM news WHERE id=$1", newsID))
	withdrawn := admin.saveLoaded(t, newsURL, formValues("title", "Zwei Tabs", "body", "Zweiter Text", "status", "draft"))
	s.check(t, "Zweiter Tab zieht die News zurück", "200|Zwei Tabs|Zweiter Text|f|2", withdrawn.code()+"|"+state())
	oldTab := formValues("title", "Zwei Tabs", "body", "Erster Text, ergänzt", "status", "published", "form_version", staleVersion)
	s.check(t, "Alter Tab veröffentlicht nicht wieder: 409 mit Meldung", "409|1", func() string {
		refused := admin.postHTMX(t, newsURL, oldTab)
		return refused.code() + "|" + has(refused.Body, staleFormMessage)
	}())
	s.check(t, "… ohne HTMX 409", "409", admin.post(t, newsURL, oldTab).code())
	for _, version := range invalidFormVersions {
		s.check(t, "Speichern mit Stand "+version+" → 409", "409",
			admin.postHTMX(t, newsURL, withValues(formValues("title", "Zwei Tabs", "body", "x", "status", "published"), "form_version", version)).code())
	}
	s.check(t, "Speichern ohne Stand → 409", "409", admin.postHTMX(t, newsURL, formValues("title", "Zwei Tabs", "body", "x", "status", "published")).code())
	s.check(t, "… nichts gespeichert, keine Version", "Zwei Tabs|Zweiter Text|f|2", state())

	// 2. Das Fragment nach dem Speichern trägt den neuen Stand
	s.check(t, "Nach dem Speichern: neuer Stand im Formular", admin.formVersion(t, newsURL), formVersionIn(withdrawn.Body))
	again := admin.postHTMX(t, newsURL, formValues("title", "Zwei Tabs", "body", "Dritter Text", "status", "draft", "form_version", formVersionIn(withdrawn.Body)))
	s.check(t, "… damit geht das nächste Speichern", "200|Zwei Tabs|Dritter Text|f|3", again.code()+"|"+state())

	// 3. Ein Feldfehler kommt vor dem Stand und behält ihn; ungültige Werte kommen nicht zurück
	invalid := admin.postHTMX(t, newsURL, formValues("title", "", "body", "x", "status", "draft", "form_version", staleVersion))
	s.check(t, "Feldfehler vor 409, Formular behält den alten Stand", "200|1|"+staleVersion,
		invalid.code()+"|"+has(invalid.Body, "Bitte einen Titel angeben")+"|"+formVersionIn(invalid.Body))
	s.check(t, "… der zweite Versuch überschreibt nicht", "409",
		admin.postHTMX(t, newsURL, formValues("title", "Zwei Tabs", "body", "x", "status", "draft", "form_version", formVersionIn(invalid.Body))).code())
	invalid = admin.postHTMX(t, newsURL, formValues("title", "", "body", "x", "status", "draft", "form_version", `"><script>alert(5)</script>`))
	s.check(t, "Ungültiger Stand wird nicht zurückgegeben", "|0", formVersionIn(invalid.Body)+"|"+has(invalid.Body, "alert(5)"))
	s.check(t, "Unbekannte News: 404 vor allem anderen", "404|404",
		admin.postHTMX(t, "/management/news/999999", formValues("title", "", "body", "", "form_version", staleVersion)).code()+"|"+
			admin.postHTMX(t, "/management/news/999999/versions/1/restore", formValues("form_version", staleVersion)).code())

	// 4. Wiederherstellen mit altem Stand
	restoreURL := newsURL + "/versions/1/restore"
	staleVersion = admin.formVersion(t, newsURL+"/versions/1")
	s.check(t, "Vergleichsseite trägt den Stand der News", admin.formVersion(t, newsURL), staleVersion)
	admin.saveLoaded(t, newsURL, formValues("title", "Zwei Tabs", "body", "Vierter Text", "status", "draft"))
	s.check(t, "Wiederherstellen mit altem Stand → 409", "409", admin.postHTMX(t, restoreURL, formValues("form_version", staleVersion)).code())
	s.check(t, "Wiederherstellen ohne Stand → 409", "409", admin.postHTMX(t, restoreURL, nil).code())
	for _, version := range invalidFormVersions {
		s.check(t, "Wiederherstellen mit Stand "+version+" → 409", "409", admin.postHTMX(t, restoreURL, formValues("form_version", version)).code())
	}
	s.check(t, "… nichts wiederhergestellt", "Zwei Tabs|Vierter Text|f|4", state())
	freshVersion := admin.formVersion(t, newsURL)
	s.check(t, "Unbekannte Version wiederherstellen → 404", "404|404|404",
		admin.postHTMX(t, newsURL+"/versions/99/restore", formValues("form_version", freshVersion)).code()+"|"+
			admin.postHTMX(t, newsURL+"/versions/99999999999/restore", formValues("form_version", freshVersion)).code()+"|"+
			admin.get(t, newsURL+"/versions/99999999999").code())
	s.check(t, "Wiederherstellen mit aktuellem Stand", newsURL+"|Zwei Tabs|Erster Text|f|5",
		admin.postHTMX(t, restoreURL, formValues("form_version", freshVersion)).header("HX-Redirect")+"|"+state())
	admin.deleteHTMX(t, newsURL)
	s.check(t, "Gelöschte News: offener Editor und Wiederherstellen → 404", "404|404",
		admin.postHTMX(t, newsURL, formValues("title", "Zwei Tabs", "body", "x", "status", "draft", "form_version", freshVersion)).code()+"|"+
			admin.postHTMX(t, restoreURL, formValues("form_version", freshVersion)).code())
}

// checkSubmitLocked prüft an einem Formular (formMarker steht in seinem Tag), dass der Knopf während des Absendens gesperrt
// ist und ein Textfeld mit Vorschau das Attribut nicht erbt (htmx meldete sonst je Tastendruck einen Fehler).
func (s *suite) checkSubmitLocked(t *testing.T, name, formMarker, page string) {
	t.Helper()
	_, form, _ := strings.Cut(page, formMarker)
	formTag, form, _ := strings.Cut(form, ">")
	_, textField, _ := strings.Cut(form, "<textarea")
	textFieldTag, _, _ := strings.Cut(textField, ">")
	isExempt := !strings.Contains(textFieldTag, "hx-") || strings.Contains(textFieldTag, `hx-disabled-elt="unset"`)
	s.check(t, name+": Knopf beim Absenden gesperrt, Textfeld ausgenommen", "1|1",
		has(formTag, `hx-disabled-elt="find button[type=submit]"`)+"|"+boolText(isExempt))
}

// testNewsDoubleSubmit prüft die Sperre gegen doppeltes Absenden beim Anlegen und Bearbeiten.
func (s *suite) testNewsDoubleSubmit(t *testing.T) {
	s.checkSubmitLocked(t, "News schreiben", `class="content-editor"`, s.adminClient.get(t, "/management/news/new").Body)
	s.checkSubmitLocked(t, "News bearbeiten", `class="content-editor"`, s.adminClient.get(t, "/management/news/1").Body)
}

// invalidCharactersMessage ist der Anfang der Meldung für NUL, kaputtes UTF-8 und Steuerzeichen im Titel.
const invalidCharactersMessage = "Die Eingabe enthält ungültige Zeichen"

// checkInvalidCharacters prüft für ein Formular, dass Zeichen, die PostgreSQL nicht speichert, und im
// einzeiligen Feld lineField auch Steuerzeichen als Feldfehler erscheinen (HTMX 200, sonst 422) statt als 500.
// textField ist das mehrzeilige Feld; ein leerer Name lässt die Fälle dieses Feldes weg. Die übrigen Felder kommen aus form.
func (s *suite) checkInvalidCharacters(t *testing.T, editor *client, path, lineField, textField string, form url.Values) {
	t.Helper()
	for _, invalid := range []struct{ name, field, value string }{
		{"NUL", lineField, "Kaputt\x00er Titel"},
		{"kaputtes UTF-8", lineField, "Kaputt\xffer Titel"},
		{"Steuerzeichen", lineField, "Kaputt\x1ber Titel"},
		{"NUL", textField, "Te\x00xt"},
		{"kaputtes UTF-8", textField, "Te\xc3xt"},
	} {
		if invalid.field == "" {
			continue
		}
		invalidForm := withValues(form)
		for _, field := range []string{lineField, textField} {
			if field != "" {
				invalidForm.Set(field, "Gültig")
			}
		}
		invalidForm.Set(invalid.field, invalid.value)
		result := editor.postHTMX(t, path, invalidForm)
		s.check(t, invalid.name+" in "+invalid.field+": Feldfehler (HTMX 200, sonst 422)", "200|1|422", result.code()+"|"+
			has(result.Body, `<p class="field__error">`+invalidCharactersMessage)+"|"+editor.post(t, path, invalidForm).code())
	}
}

// testNewsCharacters prüft ungültige Zeichen und dass Umbrüche und Tabs im Titel zu Leerzeichen werden –
// beim Speichern wie beim Wiederherstellen einer alten Version.
func (s *suite) testNewsCharacters(t *testing.T) {
	admin := s.adminClient
	newsCount := func() string { return s.queryText(t, "SELECT count(*) FROM news") }
	countBefore := newsCount()
	s.checkInvalidCharacters(t, admin, "/management/news", "title", "body", formValues("status", "draft"))
	s.check(t, "… nichts angelegt", countBefore, newsCount())

	newsURL := admin.postHTMX(t, "/management/news", formValues("title", " Titel\r\nmit\tUmbruch ", "body", "Zeile 1\n\tZeile 2", "status", "draft")).header("HX-Redirect")
	newsID := trailingNumber(newsURL)
	requireID(t, "news mit Umbruch", newsID)
	stored := func() string { return s.queryText(t, "SELECT title, body FROM news WHERE id=$1", newsID) }
	s.check(t, "Umbruch und Tab im Titel werden Leerzeichen, der Text bleibt", "Titel mit Umbruch|Zeile 1\n\tZeile 2", stored())
	s.checkInvalidCharacters(t, admin, newsURL, "title", "body", formValues("status", "draft", "form_version", admin.formVersion(t, newsURL)))
	s.check(t, "… nichts geändert", "Titel mit Umbruch|Zeile 1\n\tZeile 2", stored())

	// Versionen aus der Zeit vor der Prüfung
	s.exec(t, "UPDATE revisions SET title=E'Alter\nTitel' WHERE kind='news' AND entity_id=$1 AND version=1", newsID)
	admin.saveLoaded(t, newsURL, formValues("title", "Neuer Titel", "body", "Neu", "status", "draft"))
	admin.restoreVersion(t, newsURL+"/versions/1")
	s.check(t, "Wiederherstellen bereinigt den Titel", "Alter Titel|Zeile 1\n\tZeile 2", stored())
	s.exec(t, "UPDATE revisions SET title=E'Alt\x1bTitel' WHERE kind='news' AND entity_id=$1 AND version=1", newsID)
	refused := admin.restoreVersion(t, newsURL+"/versions/1")
	s.check(t, "Wiederherstellen mit Steuerzeichen → 422 mit Meldung", "422|1", refused.code()+"|"+has(refused.Body, invalidCharactersMessage))
	s.check(t, "… nichts geändert", "Alter Titel|Zeile 1\n\tZeile 2", stored())
	admin.deleteHTMX(t, newsURL)
}

// testNewsVersionPages prüft die Versionsliste mit zwölf Versionen: zehn je Seite, richtiger Vergleich
// über die Seitengrenze, „aktuell“ nur auf der ersten Seite, „erste Version“ nur bei Version 1.
func (s *suite) testNewsVersionPages(t *testing.T) {
	admin := s.adminClient
	body := "Zeile 1"
	newsURL := admin.postHTMX(t, "/management/news", formValues("title", "Zwölf Versionen", "body", body, "status", "draft")).header("HX-Redirect")
	newsID := trailingNumber(newsURL)
	requireID(t, "news Zwölf Versionen", newsID)
	for version := 2; version <= 12; version++ {
		body += "\n\nZeile " + strconv.Itoa(version)
		admin.saveLoaded(t, newsURL, formValues("title", "Zwölf Versionen", "body", body, "status", "draft"))
	}
	s.check(t, "Zwölf Versionen gespeichert", "12", s.queryText(t, "SELECT count(*) FROM revisions WHERE kind='news' AND entity_id=$1", newsID))

	// describe fasst eine Seite zusammen: Versionen, Zeilen mit „+2“, „erste Version“, „aktuell“, Angabe der Seite
	describe := func(page response) string {
		return strings.Join(submatches(page.Body, `table__link" href="[^"]*">Version ([0-9]+)<`), " ") + "|" +
			strconv.Itoa(strings.Count(page.Body, `<span class="change-summary__added">+2</span>`)) + "|" +
			strconv.Itoa(strings.Count(page.Body, "erste Version")) + "|" + strconv.Itoa(strings.Count(page.Body, ">aktuell<")) + "|" +
			strings.Join(submatches(page.Body, `(Seite [0-9]+ von [0-9]+)`), "")
	}
	versionsURL := newsURL + "/versions"
	firstPage := admin.getHTMX(t, versionsURL)
	s.check(t, "Versionen Seite 1", "12 11 10 9 8 7 6 5 4 3|10|0|1|Seite 1 von 2", describe(firstPage))
	s.check(t, "… blättert in #revision-results, ohne neue Adresse", "1|1|1|0", has(firstPage.Body, `<div id="revision-results">`)+"|"+
		has(firstPage.Body, `hx-get="`+versionsURL+`?page=2"`)+"|"+has(firstPage.Body, `hx-target="#revision-results"`)+"|"+has(firstPage.Body, "hx-push-url"))
	s.check(t, "Versionen Seite 2", "2 1|1|1|0|Seite 2 von 2", describe(admin.getHTMX(t, versionsURL+"?page=2")))
	s.check(t, "Seite hinter dem Ende: keine Versionen", "200|1|0", func() string {
		page := admin.getHTMX(t, versionsURL+"?page=99999999999")
		return page.code() + "|" + has(page.Body, "Noch keine Versionen gespeichert") + "|" + has(page.Body, "Seite ")
	}())
	s.check(t, "Vergleich: nur die neueste Version ist aktuell", "1|0|0|1|1",
		has(admin.get(t, versionsURL+"/12").Body, ">aktuell<")+"|"+has(admin.get(t, versionsURL+"/12").Body, "/restore")+"|"+
			has(admin.get(t, versionsURL+"/11").Body, ">aktuell<")+"|"+has(admin.get(t, versionsURL+"/11").Body, "/restore")+"|"+
			has(admin.get(t, versionsURL+"/11").Body, `href="`+versionsURL+`/12"`))
	s.check(t, "Unbekannte Versionen, auch über int4 hinaus → 404", "404|404|404|404", admin.get(t, versionsURL+"/13").code()+"|"+
		admin.get(t, versionsURL+"/99999999999").code()+"|"+admin.get(t, versionsURL+"/0").code()+"|"+admin.get(t, versionsURL+"/x").code())
	s.check(t, "Versionen Seite 2 ohne Recht 403, ohne Login → Login", "403|303",
		s.gastClient.getHTMX(t, versionsURL+"?page=2").code()+"|"+s.anonymous.get(t, versionsURL+"?page=2").code())
	admin.deleteHTMX(t, newsURL)
}

// testNewsSavedTogether lässt die Version bzw. die Verwendung in der Mediathek scheitern (Trigger in der
// Test-Datenbank): Dann ist auch die News nicht angelegt, geändert, wiederhergestellt oder gelöscht, und
// niemand erfährt von einer Veröffentlichung.
func (s *suite) testNewsSavedTogether(t *testing.T) {
	// Direkt am Service: Über HTTP stünde der gewollte Fehler im Log, das am Ende geprüft wird
	ctx, service, publishedCount := context.Background(), news.NewService(s.db, nil, s.appLogger), 0
	service.Published.Add(func(context.Context, news.Post) error { publishedCount++; return nil })
	editor := &auth.CurrentUser{User: auth.User{ID: s.lockID(t, "SELECT min(id) FROM users"), Profile: auth.Profile{Nickname: "Redaktion"}}}
	input := news.Input{Title: "Alles oder nichts", Body: "![Foto](/media/" + s.photoMediaID + ")", Status: news.StatusPublished, NotifiesOnPublish: true}
	post, err := service.Create(ctx, editor, input)
	if err != nil {
		t.Fatalf("news anlegen: %v", err)
	}
	state := func() string {
		return s.queryText(t, `SELECT (SELECT count(*) FROM news) || '|' || title || '|' || (SELECT count(*) FROM revisions WHERE kind = 'news' AND entity_id = news.id)
			|| '|' || (SELECT count(*) FROM media_usages WHERE source_type = 'news' AND source_id = news.id) FROM news WHERE id = $1`, post.ID)
	}
	before := state()
	s.check(t, "Angelegt: eine Version, ein Bild, einmal gemeldet", "Alles oder nichts|1|1|1", before[strings.Index(before, "|")+1:]+"|"+strconv.Itoa(publishedCount))

	s.exec(t, "CREATE FUNCTION fail_for_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'gewollter Fehler'; END $$")
	changed := input
	changed.Title = "Halb gespeichert"
	for _, table := range []string{"revisions", "media_usages"} {
		s.exec(t, "CREATE TRIGGER fail_for_test BEFORE INSERT OR DELETE ON "+table+" FOR EACH ROW EXECUTE FUNCTION fail_for_test()")
		_, createErr := service.Create(ctx, editor, changed)
		_, _, updateErr := service.Update(ctx, editor, post.ID, post.UpdatedAt, changed)
		restoreErr := service.Restore(ctx, editor, post.ID, post.UpdatedAt, changed.Title, changed.Body)
		deleteErr := service.Delete(ctx, post.ID)
		s.exec(t, "DROP TRIGGER fail_for_test ON "+table)
		for _, failed := range []struct {
			name string
			err  error
		}{{"Anlegen", createErr}, {"Ändern", updateErr}, {"Wiederherstellen", restoreErr}, {"Löschen", deleteErr}} {
			s.check(t, failed.name+" scheitert mit "+table, "1", has(outcomeOf(failed.err), "gewollter Fehler"))
		}
		s.check(t, "… nichts davon ist gespeichert, niemand erfährt etwas", before+"|1", state()+"|"+strconv.Itoa(publishedCount))
	}
	s.exec(t, "DROP FUNCTION fail_for_test()")
	s.check(t, "Danach löschen", "ok", outcomeOf(service.Delete(ctx, post.ID)))
}

// tooComplexText ist eine Tabelle knapp über der Grenze für Zellen (internal/markdown/limits.go):
// 150 Spalten, deren kurze Zeilen beim Rendern aufgefüllt würden.
var tooComplexText = strings.Repeat("a|", 149) + "a\n" + strings.Repeat("-|", 149) + "-\n" + strings.Repeat("b|\n", 140)

// tooComplexMessage ist der Anfang der Meldung am Textfeld und in der Vorschau.
const tooComplexMessage = "Der Text ist zu lang oder zu aufwendig formatiert."

// tooComplexPreview fasst die Antwort der Vorschau zusammen: Status, Meldung da, Tabelle da.
func tooComplexPreview(preview response) string {
	return preview.code() + "|" + has(preview.Body, tooComplexMessage) + "|" + has(preview.Body, "<td")
}

// checkTooComplexText prüft für ein Formular mit Markdown-Feld, dass ein zu aufwendiger Text die
// Meldung am Feld zeigt (HTMX 200, ohne 422) und nichts gespeichert wird. form enthält alle
// übrigen Felder gültig, countQuery zählt die Datensätze, die sonst entstünden.
func (s *suite) checkTooComplexText(t *testing.T, editor *client, path, fieldName string, form url.Values, countQuery string) {
	t.Helper()
	form.Set(fieldName, tooComplexText)
	result := editor.postHTMX(t, path, form)
	s.check(t, "zu aufwendiger Text: Meldung am Feld (HTMX 200, ohne 422)", "200|1|422",
		result.code()+"|"+has(result.Body, `<p class="field__error">`+tooComplexMessage)+"|"+editor.post(t, path, form).code())
	s.check(t, "… nichts gespeichert", "0", s.queryText(t, countQuery))
}
