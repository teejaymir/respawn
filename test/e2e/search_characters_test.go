//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// testSearchCharacters ruft jede Seite und jedes Fragment mit einer Suche mit Zeichen auf, die PostgreSQL
// ablehnt (NUL, kaputtes UTF-8): Sie zählen nicht mit, statt einen 500 auszulösen. Läuft in der
// Routen-Matrix, weil deren Event einen Sitzplan, Turniere und Teams hat. Eine neue Suche gehört in die Liste.
func (s *suite) testSearchCharacters(t *testing.T, fixtures *routeMatrixFixtures) {
	t.Helper()
	admin, event := s.adminClient, fixtures.open

	// 1. Objekte, zu denen eine Suche gehört
	albumID := s.queryText(t, "INSERT INTO gallery_albums (title) VALUES ('Zeichensuche') RETURNING id")
	defer s.exec(t, "DELETE FROM gallery_albums WHERE id = $1", albumID)
	sponsorID := s.queryText(t, "INSERT INTO sponsors (name) VALUES ('Zeichensuche') RETURNING id")
	defer s.exec(t, "DELETE FROM sponsors WHERE id = $1", sponsorID)
	groupID := s.queryText(t, "INSERT INTO circular_groups (name) VALUES ('Zeichensuche') RETURNING id")
	defer s.exec(t, "DELETE FROM circular_groups WHERE id = $1", groupID)
	memberID := s.queryText(t, `SELECT users.id FROM users JOIN user_roles ON user_roles.user_id = users.id
		JOIN roles ON roles.id = user_roles.role_id WHERE roles.is_team ORDER BY users.id LIMIT 1`)
	for name, id := range map[string]string{"Album": albumID, "Sponsor": sponsorID, "Gruppe": groupID, "Teammitglied": memberID} {
		requireID(t, name, id)
	}
	eventURL, deskURL := "/management/events/"+event.id, "/management/check-in/"+event.id
	tournamentsURL := managementTournamentsURL(event.id)

	// 2. Jede Suche mit jedem ungültigen Wert in jedem ihrer Textfelder
	for _, search := range []struct {
		address string
		fields  []string
	}{
		{"/admin/users", []string{"q"}},
		{"/admin/media", []string{"q", "tag"}},
		{"/admin/gallery/" + albumID + "/picker", []string{"q", "tag"}},
		{"/admin/settings/appearance/banner/picker", []string{"q", "tag"}},
		{"/admin/team/photo/picker", []string{"q", "tag"}},
		{"/admin/team/" + memberID + "/picker", []string{"q", "tag"}},
		{"/management/sponsors/" + sponsorID + "/picker", []string{"q", "tag"}},
		{"/management/sponsors", []string{"q", "status"}},
		{"/management/news", []string{"q", "status"}},
		{"/management/circulars", []string{"q", "status"}},
		{"/management/circular-groups/" + groupID + "/candidates", []string{"q"}},
		{"/management/support", []string{"q", "view", "category", "event", "assignee"}},
		{eventURL, []string{"q", "status"}},
		{eventURL + "/attendees/candidates", []string{"q"}},
		{eventURL + "/seats", []string{"q", "seat"}},
		{eventURL + "/seats/assign?user_id=" + fixtures.captain.userID, []string{"q", "seat"}},
		{eventURL + "/seats/blocks/new", []string{"q", "seat"}},
		{tournamentsURL + "/" + event.soloID + "/candidates", []string{"q"}},
		{tournamentsURL + "/" + event.doublesID + "/teams/" + event.teamID + "/candidates", []string{"q"}},
		{deskURL, []string{"q", "filter"}},
		{deskURL + "/candidates", []string{"q"}},
		{deskURL + "/attendees/" + fixtures.captain.userID, []string{"q", "filter"}},
	} {
		address, err := url.Parse(search.address)
		if err != nil {
			t.Fatalf("adresse %q: %v", search.address, err)
		}
		for _, field := range search.fields {
			for _, value := range []string{"\x00", "\xff", "a\x00b"} {
				parameters := address.Query()
				parameters.Set(field, value)
				target := address.Path + "?" + parameters.Encode()
				s.check(t, "Suche mit ungültigen Zeichen: "+target, "200", admin.get(t, target).code())
			}
		}
	}

	// 3. Die übrigen Zeichen zählen, auch bei Tags und der Nummer der LAN-Karte. Nur ungültige Zeichen sind keine
	// Suche: Listen zeigen dann alles, die Suche nach Personen nichts
	s.exec(t, "UPDATE users SET lan_card_id = 'MATRIX01' WHERE id = $1", fixtures.captain.userID)
	defer s.exec(t, "UPDATE users SET lan_card_id = NULL WHERE id = $1", fixtures.captain.userID)
	found := func(address, nickname string) string { return has(admin.get(t, address).Body, nickname) }
	s.check(t, "Nutzersuche ohne das ungültige Zeichen", "1|0",
		found("/admin/users?q=Matrix%00Kapi", "MatrixKapitaen")+"|"+found("/admin/users?q=Matrix%00Kapi", "MatrixFremd"))
	s.check(t, "Kasse: LAN-Karte ohne das ungültige Zeichen", "1|0",
		found(deskURL+"?q=matrix%0001", "MatrixKapitaen")+"|"+found(deskURL+"?q=matrix%0001", "MatrixMitglied"))
	s.check(t, "Nur ungültige Zeichen: Liste zeigt alle, Personensuche niemanden", "1|1|0",
		found(deskURL+"?q=%00", "MatrixKapitaen")+"|"+found(deskURL+"?q=%00", "MatrixMitglied")+"|"+
			found("/management/circular-groups/"+groupID+"/candidates?q=%00", "Matrix"))
}
