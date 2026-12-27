//go:build e2e

package e2e

import (
	"testing"
)

// testTheme prüft die Karte „Theme-Ordner“ unter Admin → Darstellung an der App ohne THEME_DIR:
// Anzeige, Rechte (site.manage) und dass die frühere Seite Admin → Theme samt ihrem Farbformular,
// der Vorschau und den generierten Stylesheets nicht mehr existiert. Den Ordner selbst prüft der
// Bereich „Theme-Ordner“.
func (s *suite) testTheme(t *testing.T) {
	anonymous, admin, orga := s.anonymous, s.adminClient, s.orgaClient
	if admin == nil || orga == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	const (
		appearanceURL = "/admin/settings/appearance"
		folderURL     = appearanceURL + "/theme-folder"
		removedURL    = "/admin/settings/theme"
	)

	// ---------- Karte ohne Theme-Ordner ----------
	page := admin.get(t, appearanceURL)
	s.check(t, "Darstellung: Karte Theme-Ordner, ohne THEME_DIR keine Aktionen", "200|1|0",
		page.code()+"|"+has(page.Body, "Kein Theme-Ordner eingerichtet")+"|"+has(page.Body, `action="`+folderURL))
	s.check(t, "Ohne Theme-Ordner: kein Theme-Stylesheet", "0|404",
		has(anonymous.get(t, "/news").Body, "/theme/")+"|"+anonymous.get(t, "/theme/theme.css").code())

	// ---------- Rechte ----------
	s.check(t, "Theme-Ordner: ohne Login → Login", "303 /login?return_to=%2F|303 /login?return_to=%2F",
		anonymous.post(t, folderURL, formValues("active_theme", "alpha")).codeAndRedirect()+"|"+
			anonymous.post(t, folderURL+"/reload", nil).codeAndRedirect())
	s.check(t, "Theme-Ordner: Orga ohne site.manage → 403", "403|403|403",
		orga.get(t, appearanceURL).code()+"|"+orga.post(t, folderURL, formValues("active_theme", "alpha")).code()+"|"+
			orga.post(t, folderURL+"/reload", nil).code())
	s.check(t, "Ohne THEME_DIR gibt es kein Theme zu wählen", "422", admin.post(t, folderURL, formValues("active_theme", "alpha")).code())
	s.check(t, "… nichts gespeichert", "0", s.queryText(t, "SELECT count(*) FROM site_settings WHERE key LIKE 'theme.%'"))
	s.check(t, "Theme-Ordner: GET schaltet nichts", "404|404", admin.get(t, folderURL).code()+"|"+admin.get(t, folderURL+"/reload").code())

	// ---------- Entfernt: Admin → Theme, Farbformular, Vorschau, generierte Stylesheets ----------
	s.check(t, "Kein Menüpunkt Theme", "0", has(admin.get(t, "/admin").Body, `href="`+removedURL+`"`))
	s.check(t, "Frühere Seiten und Stylesheets → 404", "404|404|404",
		admin.get(t, removedURL).code()+"|"+admin.get(t, "/theme/tokens.css").code()+"|"+admin.get(t, "/theme/tokens-draft.css").code())
	s.check(t, "Frühere Aktionen → 404", "404|404|404|404|404|404|404",
		admin.post(t, removedURL, formValues("brand_primary", "#123456")).code()+"|"+admin.post(t, removedURL+"/publish", nil).code()+"|"+
			admin.post(t, removedURL+"/discard", nil).code()+"|"+admin.post(t, removedURL+"/reset", nil).code()+"|"+
			admin.post(t, removedURL+"/preview", formValues("is_preview_enabled", "true")).code()+"|"+
			admin.post(t, removedURL+"/folder", nil).code()+"|"+admin.post(t, removedURL+"/folder/reload", nil).code())
	s.check(t, "Kein Recht site.theme in der Rechte-Matrix", "0", has(admin.get(t, "/admin/roles").Body, "site.theme"))
}
