//go:build e2e

package e2e

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// teamMemberName findet die Namen von Lisa und Zoe auf der Teamseite (wie
// grep -o '>Zoe Zett<\|>Lisa Muster<'), um die Reihenfolge zu prüfen.
var teamMemberName = regexp.MustCompile(`>(Zoe Zett|Lisa Muster)<`)

// teamMemberOrder liefert die Namen in Seitenreihenfolge, je mit Komma abgeschlossen
// (wie … | tr -d '<>' | tr '\n' ',' in der Bash-Suite).
func teamMemberOrder(page string) string {
	var order strings.Builder
	for _, match := range teamMemberName.FindAllStringSubmatch(page, -1) {
		order.WriteString(match[1] + ",")
	}
	return order.String()
}

// testTeam prüft die Teamseite (nur Mitglieder mit Team-Rolle, keine E-Mail),
// die Teamverwaltung durch die Orga: Motto, Reihenfolge, Fotos je Mitglied
// und das Teamfoto mit Bildunterschrift.
func (s *suite) testTeam(t *testing.T) {
	anonymous := s.anonymous
	admin := s.adminClient
	gast := s.gastClient
	orga := s.orgaClient
	if admin == nil || gast == nil || orga == nil || s.lisaID == "" || s.landscapeMediaID == "" {
		t.Fatalf("sitzungen, lisa oder bilder fehlen – vorige bereiche fehlgeschlagen")
	}
	landscape, portrait := s.landscapeMediaID, s.portraitMediaID
	lisaTeamURL := "/admin/team/" + s.lisaID

	// ---------- Öffentliche Teamseite ----------
	s.check(t, "Teamseite", "200", anonymous.get(t, "/team").code())
	s.check(t, "Lisa (Orga) im Team", "1", has(anonymous.get(t, "/team").Body, "Lisa Muster"))
	s.check(t, "Admin nicht im Team", "0", has(anonymous.get(t, "/team").Body, ">Chef<"))
	s.check(t, "Gast nicht im Team", "0", has(anonymous.get(t, "/team").Body, "Gast Gustav"))
	s.check(t, "keine E-Mail öffentlich", "0", has(anonymous.get(t, "/team").Body, "lisa@example.org"))

	// ---------- Verwaltung: Motto, Reihenfolge ----------
	s.check(t, "Orga: Teamverwaltung", "200", orga.get(t, "/admin/team").code())
	s.check(t, "… mit E-Mail", "1", has(orga.get(t, "/admin/team").Body, "lisa"))
	s.check(t, "Teilnehmer: verboten", "403", gast.get(t, "/admin/team").code())
	s.check(t, "Motto (Toast)", "1",
		countLines(orga.postHTMX(t, lisaTeamURL, formValues("motto", "  Netzwerk  &  Strom ")).header("HX-Trigger"), "Motto gespeichert"))
	s.check(t, "… bereinigt", "Netzwerk & Strom", s.queryText(t, "SELECT motto FROM team_profiles WHERE user_id=$1", s.lisaID))
	s.check(t, "Motto zu lang", "422", orga.postHTMX(t, lisaTeamURL, formValues("motto", strings.Repeat("x", 121))).code())
	orga.postHTMX(t, lisaTeamURL, formValues("motto", "<script>alert(1)</script>"))
	teamPageBody := anonymous.get(t, "/team").Body
	s.check(t, "Motto: XSS escaped", "1", has(teamPageBody, "&lt;script&gt;alert(1)"))
	s.check(t, "Motto: kein rohes script", "0", has(teamPageBody, "<script>alert"))
	orga.postHTMX(t, lisaTeamURL, formValues("motto", "Netzwerk & Strom"))
	s.check(t, "Teamseite ohne Aufgabe", "0", has(anonymous.get(t, "/team").Body, "Aufgabe"))
	s.check(t, "Teamverwaltung ohne name=task", "0", has(orga.get(t, "/admin/team/"+s.lisaID).Body, `name="task"`))
	admin.post(t, "/admin/users", withValues(profileForm("Zoe Zett", "zoe@example.org"), "password", "passwort123", "is_active", "on", "roles", s.orgaRoleID))
	zoeID := s.queryText(t, "SELECT id FROM users WHERE email='zoe@example.org'")
	orga.postHTMX(t, "/admin/team/"+zoeID+"/move?direction=up", nil)
	s.check(t, "Reihenfolge", "Zoe Zett,Lisa Muster,", teamMemberOrder(anonymous.get(t, "/team").Body))

	// Drag & Drop (fetch ohne HX-Request): genannte Mitglieder vorn, Antwort immer die Liste
	gastID := s.queryText(t, "SELECT id FROM users WHERE email='gast@example.org'")
	requireID(t, "Gast", gastID)
	teamOrderURL := "/admin/team/order"
	teamOrder := func() string { return teamMemberOrder(anonymous.get(t, "/team").Body) }
	orderResponse := orga.post(t, teamOrderURL, url.Values{"order": {s.lisaID, zoeID}})
	s.check(t, "Team: Reihenfolge per Drag & Drop", "200", orderResponse.code())
	s.check(t, "… ohne HTMX die Liste (keine Weiterleitung)", "1", has(orderResponse.Body, `id="team-list"`))
	s.check(t, "… gespeichert", "Lisa Muster,Zoe Zett,", teamOrder())
	s.check(t, "… mit HTMX ebenfalls die Liste", "1", has(orga.postHTMX(t, teamOrderURL, url.Values{"order": {zoeID, s.lisaID}}).Body, `id="team-list"`))
	s.check(t, "… zurück", "Zoe Zett,Lisa Muster,", teamOrder())
	orga.postHTMX(t, "/admin/team/"+s.lisaID+"/move?direction=up", nil)
	s.check(t, "Pfeil ↑ funktioniert weiter", "Lisa Muster,Zoe Zett,", teamOrder())
	orga.postHTMX(t, "/admin/team/"+s.lisaID+"/move?direction=down", nil)
	s.check(t, "Pfeil ↓ funktioniert weiter", "Zoe Zett,Lisa Muster,", teamOrder())
	teamAdminPage := orga.get(t, "/admin/team").Body
	s.check(t, "Verwaltung: Sortier-Adresse", "1", has(teamAdminPage, `data-sort-url="/admin/team/order"`))
	s.check(t, "Verwaltung: Griff", "1", has(teamAdminPage, `class="sort-handle"`))

	// Gegenproben: ohne Login, ohne Recht, fremde und ungültige IDs
	s.check(t, "Team-Reihenfolge ohne Login", "303", anonymous.post(t, teamOrderURL, url.Values{"order": {s.lisaID, zoeID}}).code())
	s.check(t, "Team-Reihenfolge ohne Recht", "403", gast.post(t, teamOrderURL, url.Values{"order": {s.lisaID, zoeID}}).code())
	s.check(t, "… unverändert", "Zoe Zett,Lisa Muster,", teamOrder())
	s.check(t, "Team-Reihenfolge mit Nicht-Mitglied", "200", orga.post(t, teamOrderURL, url.Values{"order": {gastID, s.lisaID}}).code())
	s.check(t, "… legt keine Zeile für Nicht-Mitglieder an", "0", s.queryText(t, "SELECT count(*) FROM team_profiles WHERE user_id=$1", gastID))
	s.check(t, "… Nicht-Mitglied ignoriert, Lisa vorn", "Lisa Muster,Zoe Zett,", teamOrder())
	orga.post(t, teamOrderURL, url.Values{"order": {zoeID, s.lisaID}})
	s.check(t, "Team-Reihenfolge mit Müll", "200", orga.post(t, teamOrderURL, url.Values{"order": {"abc", "-1", "0"}}).code())
	s.check(t, "… unverändert (Müll)", "Zoe Zett,Lisa Muster,", teamOrder())

	// ---------- Fotos der Mitglieder ----------
	s.check(t, "Foto hochladen", lisaTeamURL, orga.uploadHTMX(t, lisaTeamURL+"/photo/upload", "file", "portrait.jpg", nil).header("HX-Redirect"))
	lisaPhotoID := s.queryText(t, "SELECT photo_media_id FROM team_profiles WHERE user_id=$1", s.lisaID)
	s.check(t, "… auf Teamseite (Thumbnail)", "1", has(anonymous.get(t, "/team").Body, "/media/"+lisaPhotoID+"/thumbnail"))
	s.check(t, "Teammitglied-Seite", "200", orga.get(t, lisaTeamURL).code())
	s.check(t, "Fotoauswahl: Suche", "1", has(orga.getHTMX(t, lisaTeamURL+"/picker?q=landschaft").Body, landscape))
	s.check(t, "Fotoauswahl: aktuelles Foto markiert", "1", has(orga.get(t, lisaTeamURL).Body, "Aktuelles Foto"))
	s.check(t, "… Auto-Tag team", "1", s.queryText(t, "SELECT count(*) FROM media_tags WHERE media_id=$1 AND tag='team'", lisaPhotoID))
	orga.postHTMX(t, "/admin/team/"+zoeID+"/photo/select", formValues("media_id", landscape))
	s.check(t, "Foto aus Mediathek wählen", landscape, s.queryText(t, "SELECT photo_media_id FROM team_profiles WHERE user_id=$1", zoeID))
	orga.deleteHTMX(t, "/admin/team/"+zoeID+"/photo")
	s.check(t, "Foto entfernen", "", s.queryText(t, "SELECT COALESCE(photo_media_id::text,'') FROM team_profiles WHERE user_id=$1", zoeID))

	// ---------- Teamfoto ----------
	s.check(t, "Teamfoto", "/admin/team/photo", orga.uploadHTMX(t, "/admin/team/photo/upload", "file", "landschaft.jpg", nil).header("HX-Redirect"))
	orga.postHTMX(t, "/admin/team/photo/caption", formValues("caption", "Das Team 2025"))
	s.check(t, "Bildunterschrift", "1", has(anonymous.get(t, "/team").Body, "Das Team 2025"))
	s.check(t, "Teamfoto-Seite", "200", orga.get(t, "/admin/team/photo").code())
	s.check(t, "Teamfoto-Auswahl", "1", has(orga.getHTMX(t, "/admin/team/photo/picker?q=portrait").Body, portrait))
	orga.postHTMX(t, "/admin/team/photo/select", formValues("media_id", portrait))
	s.check(t, "Teamfoto auswählen", portrait, s.queryText(t, "SELECT value FROM site_settings WHERE key='team.photo_media_id'"))
	s.check(t, "unbekanntes Bild wählen 404", "404",
		orga.postHTMX(t, "/admin/team/photo/select", formValues("media_id", "00000000-0000-4000-8000-000000000000")).code())
	s.check(t, "Nicht-Teammitglied 404", "404", orga.get(t, "/admin/team/"+gastID).code())

	s.check(t, "Motto und Bildunterschrift mit NUL → 422", "422|422", orga.postHTMX(t, lisaTeamURL, formValues("motto", "a\x00b")).code()+"|"+
		orga.postHTMX(t, "/admin/team/photo/caption", formValues("caption", "a\x00b")).code())
	s.testFormerTeamMember(t)

	// ---------- Konto gelöscht: Foto wird freigegeben ----------
	admin.post(t, "/admin/users", withValues(profileForm("Tim Weg", "tim-team@example.org"), "password", "passwort123", "is_active", "on", "roles", s.orgaRoleID))
	timID := s.queryText(t, "SELECT id FROM users WHERE email='tim-team@example.org'")
	requireID(t, "Tim", timID)
	orga.postHTMX(t, "/admin/team/"+timID+"/photo/select", formValues("media_id", landscape))
	timPhotoUsage := "SELECT count(*) FROM media_usages WHERE source_type='team' AND source_id=$1"
	s.check(t, "Foto von Tim: Verwendung", "1", s.queryText(t, timPhotoUsage, timID))
	s.check(t, "Tim löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+timID).header("HX-Redirect"))
	s.check(t, "… Verwendung des Fotos entfernt", "0", s.queryText(t, timPhotoUsage, timID))
}

// testFormerTeamMember prüft die Seite eines früheren Mitglieds: Solange es ein Foto hat, sperrt das Foto das Bild in der
// Mediathek. Die Seite bietet deshalb nur das Entfernen an, ohne Kontaktdaten und Rollen.
func (s *suite) testFormerTeamMember(t *testing.T) {
	admin, orga, gast := s.adminClient, s.orgaClient, s.gastClient
	admin.post(t, "/admin/users", withValues(profileForm("Fred Früher", "fred-team@example.org"), "password", "passwort123", "is_active", "on", "roles", s.orgaRoleID))
	fredID := s.queryText(t, "SELECT id FROM users WHERE email='fred-team@example.org'")
	requireID(t, "Fred", fredID)
	fredURL := "/admin/team/" + fredID
	selectPhoto := formValues("media_id", s.landscapeMediaID)
	photoUsages := func() string {
		return s.queryText(t, "SELECT count(*) FROM media_usages WHERE source_type='team' AND source_id=$1", fredID)
	}

	for _, former := range []struct{ reason, leave, comeBack string }{
		{"ohne Team-Rolle", "DELETE FROM user_roles WHERE user_id = $1", "INSERT INTO user_roles (user_id, role_id) VALUES ($1, " + s.orgaRoleID + ")"},
		{"gesperrt", "UPDATE users SET is_active = false WHERE id = $1", "UPDATE users SET is_active = true WHERE id = $1"},
	} {
		orga.postHTMX(t, fredURL, formValues("motto", "Ich war mal da"))
		s.check(t, "Mitglied mit Foto", "200|1", orga.postHTMX(t, fredURL+"/photo/select", selectPhoto).code()+"|"+photoUsages())
		s.exec(t, former.leave, fredID)
		page := orga.get(t, fredURL)
		s.check(t, "Früheres Mitglied "+former.reason+": Seite mit Name, Foto und Entfernen", "200|1|1|1", strings.Join([]string{page.code(),
			has(page.Body, "Fred Früher"), has(page.Body, "/media/"+s.landscapeMediaID+"/thumbnail"), has(page.Body, `hx-delete="`+fredURL+`/photo"`)}, "|"))
		s.check(t, "… ohne E-Mail, Motto-Formular, Hochladen und Auswahl", "0|0|0|0", strings.Join([]string{
			has(page.Body, "fred-team@example.org"), has(page.Body, `name="motto"`), has(page.Body, "photo/upload"), has(page.Body, "photo-picker-results")}, "|"))
		s.check(t, "… nur mit Recht", "403|303", gast.get(t, fredURL).code()+"|"+s.anonymous.get(t, fredURL).code())
		s.check(t, "… nicht auf der Teamseite", "0", has(s.anonymous.get(t, "/team").Body, "Fred Früher"))
		s.check(t, "… Motto, Auswahl, Wählen, Hochladen, Verschieben → 404", "404|404|404|404|404", strings.Join([]string{
			orga.postHTMX(t, fredURL, formValues("motto", "x")).code(), orga.getHTMX(t, fredURL+"/picker").code(),
			orga.postHTMX(t, fredURL+"/photo/select", selectPhoto).code(), orga.uploadHTMX(t, fredURL+"/photo/upload", "file", "portrait.jpg", nil).code(),
			orga.postHTMX(t, fredURL+"/move?direction=up", nil).code()}, "|"))
		s.check(t, "Foto entfernen → Übersicht, Verwendung weg", "/admin/team|0", orga.deleteHTMX(t, fredURL+"/photo").header("HX-Redirect")+"|"+photoUsages())
		s.check(t, "… danach gibt es die Seite nicht mehr", "404|404", orga.get(t, fredURL).code()+"|"+orga.deleteHTMX(t, fredURL+"/photo").code())
		s.exec(t, former.comeBack, fredID)
	}
	s.check(t, "Fred löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+fredID).header("HX-Redirect"))
}
