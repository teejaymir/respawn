//go:build e2e

// Bilder in den Regeln der Turniervorlagen: verwendet, solange irgendeine Version sie zeigt (Aufruf in testTournamentTemplates).

package e2e

import (
	"net/url"
	"testing"
)

// templateRulesForm liefert die Felder einer gültigen Vorlage mit den Regeln.
func templateRulesForm(name, rules string) url.Values {
	return url.Values{"name": {name}, "rules": {rules}, "team_size": {"1"}, "round_minutes": {"30"}, "format": {"single_elimination"}}
}

// templateImages liefert, welche Bilder die Vorlage in der Mediathek verwendet: „Titel|Adresse|automatischer Tag“ je Bild.
func (s *suite) templateImages(t *testing.T, mediaID string) string {
	t.Helper()
	return s.queryText(t, `SELECT coalesce(string_agg(u.title || '|' || u.url || '|' ||
			(SELECT count(*) FROM media_tags WHERE media_id = u.media_id AND tag = 'tournaments' AND is_auto), ' '), '-')
		FROM media_usages u WHERE u.media_id = $1 AND u.source_type = 'tournaments'`, mediaID)
}

// testTournamentTemplateImages prüft den Löschschutz für die Bilder aller Versionen, „Verwendet in“, das Abmelden beim Löschen und
// dass eine einzelne Version gezielt geladen wird.
func (s *suite) testTournamentTemplateImages(t *testing.T) {
	orga, admin := s.orgaClient, s.adminClient
	oldImageID, sharedImageID := admin.uploadMedia(t, "grafik.png"), admin.uploadMedia(t, "grafik.png")
	if oldImageID == "" || sharedImageID == "" {
		t.Fatal("bilder für die vorlage nicht hochgeladen")
	}
	imageOf := func(mediaID string) string { return "![Karte](/media/" + mediaID + ")" }

	// 1. Version 1 zeigt beide Bilder, Version 2 (umbenannt) nur noch eins: Beide bleiben verwendet
	templateURL := orga.postHTMX(t, tournamentTemplatesURL, templateRulesForm("Bilder alt", imageOf(oldImageID)+"\n\n"+imageOf(sharedImageID))).header("HX-Redirect")
	s.check(t, "Vorlage mit Bild: in der Mediathek verwendet", "Bilder alt|"+templateURL+"|1", s.templateImages(t, oldImageID))
	orga.saveTemplate(t, templateURL, templateRulesForm("Bilder neu", "Ohne das eine: "+imageOf(sharedImageID)))
	s.check(t, "… Bild nur in der alten Version: weiter verwendet, Titel der neuesten Version", "Bilder neu|"+templateURL+"|1", s.templateImages(t, oldImageID))
	s.check(t, "… Bild in beiden Versionen: ein Eintrag", "Bilder neu|"+templateURL+"|1", s.templateImages(t, sharedImageID))
	s.check(t, "… Bild der alten Version nicht löschbar", "409", admin.deleteHTMX(t, "/admin/media/"+oldImageID).code())
	s.check(t, "… „Verwendet in“ nennt die Vorlage", "1|1", has(admin.get(t, "/admin/media/"+oldImageID).Body, `href="`+templateURL+`"`)+"|"+
		has(admin.get(t, "/admin/media/"+oldImageID).Body, "Turniervorlage: Bilder neu"))
	s.check(t, "Alte Version zeigt ihr Bild, die neue nicht", "1|0", has(orga.get(t, templateURL+"/versions/1").Body, "/media/"+oldImageID)+"|"+
		has(orga.get(t, templateURL+"/versions/2").Body, "/media/"+oldImageID))
	for _, number := range []string{"0", "3", "abc", "99999999999"} {
		s.check(t, "Version "+number+" gibt es nicht", "404|1", orga.get(t, templateURL+"/versions/"+number).code()+"|"+
			has(orga.get(t, templateURL+"/versions/"+number).Body, "Diese Version der Vorlage gibt es nicht."))
	}

	// 2. Löschen der Vorlage gibt die Bilder frei
	orga.deleteHTMX(t, templateURL)
	s.check(t, "Vorlage gelöscht: Bilder nicht mehr verwendet, Tag weg", "-|-|0", s.templateImages(t, oldImageID)+"|"+s.templateImages(t, sharedImageID)+"|"+
		s.queryText(t, "SELECT count(*) FROM media_tags WHERE tag = 'tournaments' AND media_id IN ($1, $2)", oldImageID, sharedImageID))
	for _, mediaID := range []string{oldImageID, sharedImageID} {
		s.check(t, "… und löschbar", "/admin/media", admin.deleteHTMX(t, "/admin/media/"+mediaID).header("HX-Redirect"))
	}
}
