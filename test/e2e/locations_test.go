//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// testLocations prüft Locations (anlegen, bearbeiten, Rechte), die Sitzpläne
// mit Editor-Speichern, Platzgruppen und Nummern, die Zuordnung von Location und
// Sitzplan zu Events sowie das Löschen (gesperrt, solange ein Event sie benutzt).
func (s *suite) testLocations(t *testing.T) {
	anonymous := s.anonymous
	gast := s.gastClient
	orga := s.orgaClient
	if gast == nil || orga == nil || s.eventID == "" || s.minAgeEventID == "" {
		t.Fatalf("sitzungen oder events fehlen – vorige bereiche fehlgeschlagen")
	}
	eventID := s.eventID

	// ---------- Locations anlegen und bearbeiten ----------
	// Adresse für gültige Formulare ($LOCBASE)
	locationAddress := "street=Hauptstrasse 12&postal_code=49074&city=Osnabrueck"
	s.check(t, "Teilnehmer: Liste verboten", "403", gast.get(t, "/management/locations").code())
	s.check(t, "Teilnehmer: Formular verboten", "403", gast.get(t, "/management/locations/new").code())
	s.check(t, "Teilnehmer: Anlegen verboten", "403", gast.postHTMX(t, "/management/locations", curlForm(t, "name=Verboten&"+locationAddress)).code())
	s.check(t, "Orga: Liste", "200", orga.get(t, "/management/locations").code())
	s.check(t, "Orga: Liste leer", "1", has(orga.get(t, "/management/locations").Body, "Noch keine Locations angelegt"))
	s.check(t, "Orga: Verwaltungsmenü Locations", "1", has(orga.get(t, "/management/events").Body, `href="/management/locations"`))
	s.check(t, "Orga: Formular", "200", orga.get(t, "/management/locations/new").code())
	page := orga.postHTMX(t, "/management/locations", curlForm(t, "name=&street=&postal_code=&city=")).Body
	s.check(t, "Anlegen: Pflichtfelder (HTMX)", "1|1|1|1",
		has(page, "Bitte einen Namen")+"|"+has(page, "Bitte Straße und Hausnummer")+"|"+has(page, "Bitte die Postleitzahl")+"|"+has(page, "Bitte den Ort"))
	s.check(t, "Anlegen: Fehler HTMX 200", "200", orga.postHTMX(t, "/management/locations", formValues("name", "X")).code())
	s.check(t, "Anlegen: Fehler ohne HTMX 422", "422", orga.post(t, "/management/locations", formValues("name", "X")).code())
	s.check(t, "Anlegen: PLZ ungültig", "1",
		has(orga.postHTMX(t, "/management/locations", curlForm(t, "name=X&street=Weg 1&postal_code=49<74&city=Ort")).Body, "Ungültige Postleitzahl"))
	createRedirect := orga.postHTMX(t, "/management/locations", curlForm(t, "name=Buergerhaus&"+locationAddress)).header("HX-Redirect")
	locationID := s.queryText(t, "SELECT id FROM locations WHERE name='Buergerhaus'")
	if locationID == "" {
		t.Fatalf("location „Buergerhaus“ wurde nicht angelegt")
	}
	locationURL := "/management/locations/" + locationID
	s.check(t, "Anlegen → Seite (HX-Redirect)", locationURL, createRedirect)
	s.check(t, "… gespeichert", "Hauptstrasse 12|49074|Osnabrueck", s.queryText(t, "SELECT street||'|'||postal_code||'|'||city FROM locations WHERE id=$1", locationID))
	s.check(t, "Anlegen ohne HTMX → 303", "303 /management/locations/",
		strings.TrimRight(orga.post(t, "/management/locations", curlForm(t, "name=Turnhalle&street=Sportweg 3&postal_code=49076&city=Osnabrueck")).codeAndRedirect(), "0123456789"))
	gymLocationID := s.queryText(t, "SELECT id FROM locations WHERE name='Turnhalle'")
	s.check(t, "Anlegen: doppelter Name (Groß/klein egal)", "1",
		has(orga.postHTMX(t, "/management/locations", curlForm(t, "name=BUERGERHAUS&"+locationAddress)).Body, "Diese Location gibt es schon"))
	s.check(t, "… nicht angelegt", "1", s.queryText(t, "SELECT count(*) FROM locations WHERE lower(name)='buergerhaus'"))
	page = orga.get(t, "/management/locations").Body
	s.check(t, "Liste: Name, Adresse, Bearbeiten", "1|1|1",
		has(page, `href="`+locationURL+`">Buergerhaus`)+"|"+has(page, "Hauptstrasse 12, 49074 Osnabrueck")+"|"+has(page, `href="`+locationURL+`/edit"`))
	s.check(t, "Liste: alphabetisch", "Buergerhaus Turnhalle",
		strings.Join(submatches(page, `table__link" href="/management/locations/[0-9]*">([^<]*)`), " "))
	s.check(t, "Teilnehmer: Seite verboten", "403", gast.get(t, locationURL).code())
	page = orga.get(t, locationURL).Body
	s.check(t, "Seite: Adresse, keine Events, Löschen", "1|1|1|0",
		has(page, "Hauptstrasse 12<br>49074 Osnabrueck")+"|"+has(page, "Noch kein Event.")+"|"+has(page, `hx-delete="`+locationURL+`?from=page"`)+"|"+has(page, `name="street"`))
	s.check(t, "Seite: unbekannte Location 404", "404", orga.get(t, "/management/locations/999999").code())
	s.check(t, "Seite: ungültige ID 404", "404", orga.get(t, "/management/locations/abc").code())
	s.check(t, "Teilnehmer: Bearbeiten verboten", "403", gast.get(t, locationURL+"/edit").code())
	// saveLocation bearbeitet die Location wie der Browser: lädt das Formular und sendet dessen Stand mit
	saveLocation := func(form url.Values) response {
		return orga.postHTMX(t, locationURL, withValues(form, "form_version", orga.formVersion(t, locationURL+"/edit")))
	}
	page = orga.get(t, locationURL+"/edit").Body
	s.check(t, "Bearbeiten-Formular vorbelegt", "1|1",
		has(page, `name="postal_code" type="text" maxlength="10" required value="49074"`)+"|"+has(page, `href="`+locationURL+`">Abbrechen`))
	s.check(t, "Bearbeiten: doppelter Name", "1", has(saveLocation(curlForm(t, "name=turnhalle&"+locationAddress)).Body, "Diese Location gibt es schon"))
	s.check(t, "Bearbeiten: Fehler ohne HTMX 422", "422", orga.post(t, locationURL, curlForm(t, "name=&"+locationAddress)).code())
	s.check(t, "Bearbeiten → Seite (HX-Redirect)", locationURL,
		saveLocation(curlForm(t, "name=Buergerhaus Musterstadt&street= Hauptstrasse 14 &postal_code=49074&city=Osnabrueck")).header("HX-Redirect"))
	s.check(t, "… gespeichert (getrimmt)", "Buergerhaus Musterstadt|Hauptstrasse 14", s.queryText(t, "SELECT name||'|'||street FROM locations WHERE id=$1", locationID))
	s.checkSubmitLocked(t, "Location anlegen", `id="location-form"`, orga.get(t, "/management/locations/new").Body)
	s.checkSubmitLocked(t, "Location bearbeiten", `id="location-form"`, page)
	s.checkSubmitLocked(t, "Sitzplan anlegen", `id="seating-plan-form"`, orga.get(t, locationURL).Body)

	// Zwei Tabs: Der veraltete Stand überschreibt nichts, auch nicht nach einem Feldfehler
	savedLocation := func() string {
		return s.queryText(t, "SELECT name||'|'||street FROM locations WHERE id=$1", locationID)
	}
	staleVersion := orga.formVersion(t, locationURL+"/edit")
	saveStale := func(name string) response {
		return orga.postHTMX(t, locationURL, withValues(curlForm(t, "name="+name+"&"+locationAddress), "form_version", staleVersion))
	}
	s.check(t, "Anderer Tab speichert", locationURL,
		saveLocation(curlForm(t, "name=Buergerhaus Musterstadt&street=Hauptstrasse 14&postal_code=49074&city=Osnabrueck")).header("HX-Redirect"))
	outdated := saveStale("Veraltet")
	s.check(t, "Veralteter Stand: 409 mit Meldung, nichts überschrieben", "409|1|Buergerhaus Musterstadt|Hauptstrasse 14",
		outdated.code()+"|"+has(outdated.Body, staleFormMessage)+"|"+savedLocation())
	s.check(t, "Feldfehler: Das Formular behält den abgeschickten Stand", staleVersion, formVersionIn(saveStale("").Body))
	s.check(t, "Ohne und mit unlesbarem Stand: 409", "409|409|Buergerhaus Musterstadt|Hauptstrasse 14",
		orga.postHTMX(t, locationURL, curlForm(t, "name=Veraltet&"+locationAddress)).code()+"|"+
			orga.post(t, locationURL, curlForm(t, "form_version=abc&name=Veraltet&"+locationAddress)).code()+"|"+savedLocation())
	s.check(t, "Neues Formular: kein Stand", "0", has(orga.get(t, "/management/locations/new").Body, `name="form_version"`))

	// Zeichen, die PostgreSQL ablehnt: Feldfehler statt 500, beim Anlegen wie beim Ändern
	s.checkInvalidCharacters(t, orga, "/management/locations", "name", "", curlForm(t, locationAddress))
	s.checkInvalidCharacters(t, orga, locationURL, "name", "", curlForm(t, locationAddress))
	s.checkInvalidCharacters(t, orga, locationURL, "city", "", curlForm(t, "name=Buergerhaus Musterstadt&street=Hauptstrasse 14&postal_code=49074"))
	brokenWebsite := withValues(curlForm(t, "name=Kaputt&"+locationAddress), "website_url", "https://buergerhaus.example/\xff")
	page = orga.postHTMX(t, "/management/locations", brokenWebsite).bodyAndCode()
	s.check(t, "Website mit kaputtem UTF-8: Feldfehler, ohne HTMX 422", "1|1|422", has(page, `<p class="field__error">`+invalidCharactersMessage)+"|"+
		boolText(strings.HasSuffix(page, " 200"))+"|"+orga.post(t, "/management/locations", brokenWebsite).code())
	s.check(t, "… nichts angelegt oder geändert", "2|Buergerhaus Musterstadt|Osnabrueck", s.queryText(t, `
		SELECT (SELECT count(*) FROM locations)||'|'||name||'|'||city FROM locations WHERE id=$1`, locationID))
	s.check(t, "Teilnehmer: Bearbeiten speichern verboten", "403", gast.postHTMX(t, locationURL, curlForm(t, "name=X&"+locationAddress)).code())
	s.check(t, "Teilnehmer: Löschen verboten", "403", gast.deleteHTMX(t, "/management/locations/"+gymLocationID).code())

	// ---------- Sitzpläne ----------
	seatingPlansURL := locationURL + "/seating-plans" // $SPBASE
	var planID string                                 // Sitzplan „Halle“, wird gleich angelegt ($PLAN)
	// savePlan speichert wie der Editor (fetch mit HX-Request) und liefert
	// "Antworttext Status" (wie saveplan() in der Bash-Suite)
	// planVersion liefert die Version des Plans, wie der Editor sie mitschickt
	// (updated_at in Mikrosekunden seit 1970)
	planVersion := func() string {
		return s.queryText(t, "SELECT (extract(epoch FROM updated_at) * 1000000)::bigint FROM seating_plans WHERE id=$1", planID)
	}
	savePlan := func(name, width, height, cells string) string {
		return orga.postHTMX(t, seatingPlansURL+"/"+planID, formValues("name", name, "width", width, "height", height, "cells", cells, "version", planVersion())).bodyAndCode()
	}
	page = orga.get(t, locationURL).Body
	s.check(t, "Seite: Sitzpläne leer, Formular vorbelegt", "1|1|1",
		has(page, "Noch kein Sitzplan.")+"|"+has(page, `hx-post="`+seatingPlansURL+`"`)+"|"+has(page, `name="width" type="number" min="5" max="120" required value="40"`))
	s.check(t, "Teilnehmer: Sitzplan anlegen verboten", "403", gast.postHTMX(t, seatingPlansURL, curlForm(t, "name=X&width=10&height=10")).code())
	s.check(t, "Sitzplan anlegen: Größe 4 → Fehler", "1",
		has(orga.postHTMX(t, seatingPlansURL, curlForm(t, "name=Klein&width=4&height=30")).Body, "Bitte eine Größe von 5 bis 120 Feldern angeben."))
	s.check(t, "… HTMX 200", "200", orga.postHTMX(t, seatingPlansURL, curlForm(t, "name=Klein&width=4&height=30")).code())
	s.check(t, "… ohne HTMX 422", "422", orga.post(t, seatingPlansURL, curlForm(t, "name=&width=abc&height=30")).code())
	page = orga.post(t, seatingPlansURL, curlForm(t, "name=&width=abc&height=30")).Body
	s.check(t, "… ohne HTMX ganze Seite mit Fehler", "1|1", has(page, "Bitte einen Namen angeben.")+"|"+has(page, `class="area-nav`))
	s.checkInvalidCharacters(t, orga, seatingPlansURL, "name", "", curlForm(t, "width=10&height=8"))
	s.check(t, "… kein Sitzplan angelegt", "0", s.queryText(t, "SELECT count(*) FROM seating_plans WHERE location_id=$1", locationID))
	createRedirect = orga.postHTMX(t, seatingPlansURL, curlForm(t, "name=Halle&width=10&height=8")).header("HX-Redirect")
	planID = s.queryText(t, "SELECT id FROM seating_plans WHERE location_id=$1 AND name='Halle'", locationID)
	planURL := seatingPlansURL + "/" + planID
	s.check(t, "Sitzplan anlegen → Editor (HX-Redirect)", planURL, createRedirect)
	s.check(t, "… leer gespeichert", "10|8|0|0", s.queryText(t, "SELECT width||'|'||height||'|'||jsonb_array_length(cells)||'|'||seat_count FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Sitzplan anlegen: doppelter Name (Groß/klein egal)", "1",
		has(orga.postHTMX(t, seatingPlansURL, curlForm(t, "name=HALLE&width=10&height=10")).Body, "Diesen Sitzplan gibt es an dieser Location schon."))
	s.check(t, "… nicht angelegt", "1", s.queryText(t, "SELECT count(*) FROM seating_plans WHERE location_id=$1", locationID))
	s.check(t, "Teilnehmer: Editor verboten", "403", gast.get(t, planURL).code())
	page = orga.get(t, planURL).Body
	s.check(t, "Editor: data-plan, Skript, Feldtypen, Löschen", "1|1|1|1|1",
		has(page, "data-plan=")+"|"+has(page, `src="/static/js/seating-editor.js?v=`)+"|"+has(page, `data-tile-type="emergency_exit"`)+"|"+has(page, `data-tile-type="floor"`)+"|"+has(page, `hx-delete="`+planURL+`?from=editor"`))
	s.check(t, "Editor: Plan als JSON im Attribut (mit Gruppen und Grenzen)", "1",
		has(page, `data-plan="{&#34;width&#34;:10,&#34;height&#34;:8,&#34;cells&#34;:[],&#34;groups&#34;:[],&#34;version&#34;:&#34;`+planVersion()+
			`&#34;,&#34;limits&#34;:{&#34;minGridSize&#34;:5,&#34;maxGridSize&#34;:120,&#34;maxNameLength&#34;:100,&#34;maxGroupCount&#34;:52,&#34;maxSeatNumber&#34;:999,&#34;maxBlockNoteLength&#34;:100}}"`))
	s.check(t, "Editor: Grenzen an den Eingabefeldern", "1|1",
		has(page, `maxlength="100" required value="Halle"`)+"|"+has(page, `name="width" type="number" min="5" max="120"`))
	s.check(t, "Editor: Plan einer anderen Location 404", "404", orga.get(t, "/management/locations/"+gymLocationID+"/seating-plans/"+planID).code())
	s.check(t, "Editor: unbekannter Plan 404", "404", orga.get(t, seatingPlansURL+"/999999").code())
	hallCells := `[{"x":2,"y":0,"type":"label","text":"A"},{"x":0,"y":0,"type":"seat"},{"x":1,"y":0,"type":"arrow","direction":"left"}]` // $CELLS
	s.check(t, "Speichern (Klartext)", "Sitzplan gespeichert. 200", savePlan("Halle", "10", "8", hallCells))
	s.check(t, "… Plätze, Felder, sortiert", "1|3|seat|left|A",
		s.queryText(t, "SELECT seat_count||'|'||jsonb_array_length(cells)||'|'||(cells->0->>'type')||'|'||(cells->1->>'direction')||'|'||(cells->2->>'text') FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Editor zeigt gespeicherte Felder", "1", has(orga.get(t, planURL).Body, "&#34;type&#34;:&#34;arrow&#34;,&#34;direction&#34;:&#34;left&#34;"))

	// ---------- Gleichzeitiges Bearbeiten: Version des geladenen Plans ----------
	stalePlanVersion := planVersion() // Stand, den ein zweiter Tab geladen hat
	versionResult := orga.postHTMX(t, planURL, formValues("name", "Halle", "width", "10", "height", "8", "cells", hallCells, "version", stalePlanVersion))
	s.check(t, "Speichern liefert die neue Version im Header", "200|"+planVersion()+"|1",
		versionResult.code()+"|"+versionResult.header("X-Seating-Plan-Version")+"|"+boolText(versionResult.header("X-Seating-Plan-Version") != stalePlanVersion))
	s.check(t, "Speichern mit veralteter Version → 409, nichts überschrieben",
		"Der Sitzplan wurde inzwischen geändert (von jemand anderem oder in einem anderen Tab). Nicht gespeichert – bitte neu laden. 409|3",
		orga.postHTMX(t, planURL, formValues("name", "Halle", "width", "10", "height", "8", "cells", "[]", "version", stalePlanVersion)).bodyAndCode()+"|"+
			s.queryText(t, "SELECT jsonb_array_length(cells) FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Speichern ohne Version → 409", "409|3",
		orga.postHTMX(t, planURL, formValues("name", "Halle", "width", "10", "height", "8", "cells", "[]")).code()+"|"+
			s.queryText(t, "SELECT jsonb_array_length(cells) FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Editor: data-plan enthält die aktuelle Version", "1", has(orga.get(t, planURL).Body, "&#34;version&#34;:&#34;"+planVersion()+"&#34;"))
	s.check(t, "Speichern: x außerhalb → 422", "Feld außerhalb des Rasters. 422", savePlan("Halle", "10", "8", `[{"x":10,"y":0,"type":"seat"}]`))
	s.check(t, "Speichern: unbekannter Typ → 422", "Unbekannter Feldtyp. 422", savePlan("Halle", "10", "8", `[{"x":0,"y":0,"type":"sofa"}]`))
	s.check(t, "Speichern: Pfeil ohne Richtung → 422", "Ungültige Richtung eines Feldes. 422", savePlan("Halle", "10", "8", `[{"x":0,"y":0,"type":"arrow"}]`))
	s.check(t, "Speichern: kaputtes JSON → 422", "Ungültige Sitzplan-Daten. 422", savePlan("Halle", "10", "8", `[{"x":`))
	shortLabelResult := savePlan("Halle", "10", "8", `[{"x":0,"y":0,"type":"label","text":"AB"}]`)
	s.check(t, "Speichern: Text mit 2 Zeichen → 422", "422", shortLabelResult[max(0, len(shortLabelResult)-3):])
	s.check(t, "Speichern: verkleinert, Feld außerhalb → 422", "Feld außerhalb des Rasters. 422", savePlan("Halle", "5", "5", `[{"x":7,"y":6,"type":"wall"}]`))
	s.check(t, "Speichern: Größe 121 → 422", "Bitte eine Größe von 5 bis 120 Feldern angeben. 422", savePlan("Halle", "121", "8", "[]"))
	s.check(t, "Speichern: Name mit NUL → 422", "1|1", func() string {
		result := savePlan("Hal\x00le", "10", "8", "[]")
		return has(result, invalidCharactersMessage) + "|" + boolText(strings.HasSuffix(result, " 422"))
	}())
	s.check(t, "Speichern: ohne Name → 422", "Bitte einen Namen angeben. 422", savePlan(" ", "10", "8", "[]"))
	s.exec(t, "INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, 'Nebenraum', 12, 12)", locationID)
	sideRoomPlanID := s.queryText(t, "SELECT id FROM seating_plans WHERE location_id=$1 AND name='Nebenraum'", locationID)
	s.check(t, "Speichern: doppelter Name → 422", "Diesen Sitzplan gibt es an dieser Location schon. 422", savePlan("NEBENRAUM", "10", "8", "[]"))
	s.check(t, "… alles unverändert", "Halle|10|8|1|3",
		s.queryText(t, "SELECT name||'|'||width||'|'||height||'|'||seat_count||'|'||jsonb_array_length(cells) FROM seating_plans WHERE id=$1", planID))

	// ---------- Platzgruppen und Nummern ----------
	// saveWithGroups speichert Felder und Gruppen wie der Editor; Ausgabe
	// "Antworttext Status" (wie savegroups() in der Bash-Suite)
	saveWithGroups := func(cells, groups string) string {
		return orga.postHTMX(t, planURL, formValues("name", "Halle", "width", "10", "height", "8", "cells", cells, "groups", groups, "version", planVersion())).bodyAndCode()
	}
	seatGroups := `[{"name":"A","numbering":"rows"},{"name":"VIP","numbering":"columns"}]`
	groupedCells := `[{"x":0,"y":0,"type":"seat","group":"A","number":1},{"x":1,"y":0,"type":"seat","group":"A","number":2},{"x":0,"y":1,"type":"seat","group":"VIP","number":12},{"x":1,"y":1,"type":"seat"},{"x":2,"y":0,"type":"table"}]`
	s.check(t, "Gruppen: Speichern mit 2 Gruppen", "Sitzplan gespeichert. 200", saveWithGroups(groupedCells, seatGroups))
	s.check(t, "… gespeichert (Gruppen, Plätze, Gruppe/Nummer)", "2|4|A|VIP|columns|12",
		s.queryText(t, "SELECT jsonb_array_length(seat_groups)||'|'||seat_count||'|'||(cells->0->>'group')||'|'||(seat_groups->1->>'name')||'|'||(seat_groups->1->>'numbering')||'|'||(cells->3->>'number') FROM seating_plans WHERE id=$1", planID))
	s.check(t, "… Platz ohne Gruppe ohne Felder group/number", "0",
		s.queryText(t, "SELECT count(*) FROM seating_plans, jsonb_array_elements(cells) c WHERE id=$1 AND c->>'x'='1' AND c->>'y'='1' AND (c ? 'group' OR c ? 'number')", planID))
	s.check(t, "Editor: data-plan enthält groups", "1", has(orga.get(t, planURL).Body, "&#34;groups&#34;:[{&#34;name&#34;:&#34;A&#34;,&#34;numbering&#34;:&#34;rows&#34;}"))
	page = orga.get(t, planURL).Body
	s.check(t, "Editor: Gruppenbereich und Gruppen-Werkzeuge", "1|1|1|1|1",
		has(page, "Gruppe hinzufügen")+"|"+has(page, "Gruppe zuweisen")+"|"+has(page, "Nummer ändern")+"|"+has(page, `data-tool="assign-group"`)+"|"+has(page, "data-group-list"))
	s.check(t, "Editor-Skript: Gruppen speichern", "1", has(anonymous.get(t, "/static/js/seating-editor.js").Body, "groups: JSON.stringify(seatGroups)"))
	s.check(t, "Gruppen: kaputtes JSON → 422", "Ungültige Gruppen-Daten. 422", saveWithGroups("[]", `[{"name":`))
	s.check(t, "Gruppen: unbekannte Reihenfolge → 422", "Ungültige Gruppen-Daten. 422", saveWithGroups("[]", `[{"name":"A","numbering":"diagonal"}]`))
	s.check(t, "Gruppen: Name ungültig → 422", "Gruppenname „ABCDEF“: 1–5 Buchstaben oder Ziffern. 422", saveWithGroups("[]", `[{"name":"ABCDEF","numbering":"rows"}]`))
	s.check(t, "Gruppen: doppelt (Groß/klein egal) → 422", "Die Gruppe „a“ gibt es doppelt. 422",
		saveWithGroups("[]", `[{"name":"A","numbering":"rows"},{"name":"a","numbering":"rows"}]`))
	tooManyGroups := make([]string, 53)
	for i := range tooManyGroups {
		tooManyGroups[i] = fmt.Sprintf(`{"name":"G%d","numbering":"rows"}`, i+1)
	}
	s.check(t, "Gruppen: 53 Gruppen → 422", "Höchstens 52 Gruppen. 422", saveWithGroups("[]", "["+strings.Join(tooManyGroups, ",")+"]"))
	s.check(t, "Gruppen: Gruppe bei Tisch → 422", "Ungültige Sitzplan-Daten. 422", saveWithGroups(`[{"x":0,"y":0,"type":"table","group":"A","number":1}]`, seatGroups))
	s.check(t, "Gruppen: Nummer ohne Gruppe → 422", "Ungültige Sitzplan-Daten. 422", saveWithGroups(`[{"x":0,"y":0,"type":"seat","number":3}]`, seatGroups))
	s.check(t, "Gruppen: unbekannte Gruppe → 422", "Platz in unbekannter Gruppe „B“. 422", saveWithGroups(`[{"x":0,"y":0,"type":"seat","group":"B","number":1}]`, seatGroups))
	s.check(t, "Gruppen: Plätze mit Gruppe, aber ohne groups → 422", "Platz in unbekannter Gruppe „A“. 422",
		savePlan("Halle", "10", "8", `[{"x":0,"y":0,"type":"seat","group":"A","number":1}]`))
	s.check(t, "Gruppen: Nummer 1000 → 422", "Platznummern müssen zwischen 1 und 999 liegen. 422",
		saveWithGroups(`[{"x":0,"y":0,"type":"seat","group":"A","number":1000}]`, seatGroups))
	s.check(t, "Gruppen: Nummer doppelt → 422", "Die Platznummer A-07 ist doppelt vergeben. 422",
		saveWithGroups(`[{"x":0,"y":0,"type":"seat","group":"A","number":7},{"x":3,"y":3,"type":"seat","group":"A","number":7}]`, seatGroups))
	s.check(t, "… alles unverändert", "2|4|5",
		s.queryText(t, "SELECT jsonb_array_length(seat_groups)||'|'||seat_count||'|'||jsonb_array_length(cells) FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Speichern: Name und Größe (120 × 120)", "Sitzplan gespeichert. 200",
		savePlan("Grosse Halle", "120", "120", `[{"x":119,"y":119,"type":"seat"},{"x":0,"y":0,"type":"wall"}]`))
	s.check(t, "… gespeichert (ohne groups: keine Gruppen mehr)", "Grosse Halle|120|120|1|0",
		s.queryText(t, "SELECT name||'|'||width||'|'||height||'|'||seat_count||'|'||jsonb_array_length(seat_groups) FROM seating_plans WHERE id=$1", planID))
	s.check(t, "Speichern ohne HTMX-Header: Fehler als Seite", "422", orga.post(t, planURL, formValues("cells", "[", "name", "Halle", "width", "10", "height", "8")).code())
	s.check(t, "Speichern: Plan einer anderen Location 404", "404",
		orga.postHTMX(t, "/management/locations/"+gymLocationID+"/seating-plans/"+planID, formValues("cells", "[]", "name", "Halle", "width", "10", "height", "8")).code())
	s.check(t, "Teilnehmer: Speichern verboten", "403", gast.postHTMX(t, planURL, formValues("cells", "[]", "name", "X", "width", "10", "height", "10")).code())
	s.check(t, "Speichern: wall_diagonal (Typ entfallen) → 422", "Unbekannter Feldtyp. 422",
		savePlan("Halle", "10", "8", `[{"x":0,"y":0,"type":"wall_diagonal","direction":"rising"}]`))
	s.check(t, "Teilnehmer: Sitzplan löschen verboten", "403", gast.deleteHTMX(t, seatingPlansURL+"/"+sideRoomPlanID).code())
	savePlan("Halle", "10", "8", hallCells)
	page = orga.get(t, locationURL).Body
	s.check(t, "Seite: Sitzpläne alphabetisch mit Größe, Plätzen, Löschen", "Halle Nebenraum|1|1|1",
		strings.Join(submatches(page, `table__link" href="`+regexp.QuoteMeta(seatingPlansURL)+`/[0-9]*">([^<]*)`), " ")+"|"+
			has(page, "<td>10 × 8</td>")+"|"+has(page, `href="`+planURL+`">Editor öffnen`)+"|"+has(page, `hx-delete="`+seatingPlansURL+"/"+sideRoomPlanID+`"`))
	s.check(t, "Symbole ausgeliefert", "200|1",
		anonymous.get(t, "/static/img/seating-icons.svg").code()+"|"+has(anonymous.get(t, "/static/img/seating-icons.svg").Body, `id="emergency_exit"`))
	s.check(t, "Editor-Skript ausgeliefert", "200", anonymous.get(t, "/static/js/seating-editor.js").code())
	deleteResponse := orga.deleteHTMX(t, seatingPlansURL+"/"+sideRoomPlanID)
	s.check(t, "Sitzplan löschen aus der Liste (Toast)", "1|200", countLines(deleteResponse.header("HX-Trigger"), "success")+"|"+deleteResponse.code())
	s.check(t, "… weg", "0", s.queryText(t, "SELECT count(*) FROM seating_plans WHERE id=$1", sideRoomPlanID))

	// ---------- Events: Location und Sitzplan zuordnen ----------
	eventURL := "/management/events/" + eventID
	// Gültige Angaben des Events „Respawn 2030 XL“ ($EVFORM)
	eventForm := "name=Respawn 2030 XL&starts_at=2030-05-09T18:00&ends_at=2030-05-12T14:00&max_participants=2&max_tournament_tokens=10&min_age=18"
	s.exec(t, "INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, 'Turnhallenplan', 10, 10)", gymLocationID)
	gymPlanID := s.queryText(t, "SELECT id FROM seating_plans WHERE location_id=$1", gymLocationID)
	page = orga.get(t, "/management/events/new").Body
	s.check(t, "Event-Formular: Auswahl Location und Sitzplan", "1|1|1|1",
		has(page, `name="location_id"`)+"|"+has(page, `<option value="`+locationID+`">Buergerhaus Musterstadt</option>`)+"|"+
			has(page, `id="event-seating-plan" name="seating_plan_id"`)+"|"+has(page, `hx-get="/management/events/seating-plan-options"`))
	page = orga.getHTMX(t, "/management/events/seating-plan-options?location_id="+locationID).Body
	s.check(t, "Optionen-Route: Pläne der Location", "1|1|0",
		has(page, `<option value="">– keiner –</option>`)+"|"+has(page, `<option value="`+planID+`">Halle</option>`)+"|"+has(page, "Turnhallenplan"))
	s.check(t, "Optionen-Route: ohne Location nur keiner", "1", countLines(orga.getHTMX(t, "/management/events/seating-plan-options?location_id=").Body, "<option"))
	s.check(t, "Teilnehmer: Optionen-Route verboten", "403", gast.getHTMX(t, "/management/events/seating-plan-options?location_id="+locationID).code())
	s.check(t, "Event: Plan ohne Location → Fehler", "1",
		has(orga.saveEvent(t, eventID, curlForm(t, eventForm+"&location_id=&seating_plan_id="+planID)).Body, "Bitte zuerst eine Location wählen."))
	page = orga.saveEvent(t, eventID, curlForm(t, eventForm+"&location_id="+gymLocationID+"&seating_plan_id="+planID)).Body
	s.check(t, "Event: Plan einer anderen Location → Fehler, Auswahl bleibt", "1|1|1",
		has(page, "Dieser Sitzplan gehört nicht zur gewählten Location.")+"|"+has(page, `<option value="`+gymLocationID+`" selected>`)+"|"+has(page, `<option value="`+gymPlanID+`">Turnhallenplan`))
	s.check(t, "Event: unbekannte Location → Fehler", "1",
		has(orga.saveEvent(t, eventID, curlForm(t, eventForm+"&location_id=999999")).Body, "Diese Location gibt es nicht (mehr)."))
	s.check(t, "Event: Fehler ohne HTMX 422", "422", orga.post(t, eventURL, withEntryFee(curlForm(t, eventForm+"&location_id="+gymLocationID+"&seating_plan_id="+planID))).code())
	s.check(t, "… nichts gespeichert", "||",
		s.queryText(t, "SELECT coalesce(location_id::text,'')||'|'||coalesce(seating_plan_id::text,'')||'|' FROM events WHERE id=$1", eventID))
	s.check(t, "Event mit Location + Plan speichern", eventURL,
		orga.saveEvent(t, eventID, curlForm(t, eventForm+"&location_id="+locationID+"&seating_plan_id="+planID)).header("HX-Redirect"))
	s.check(t, "… gespeichert", locationID+"|"+planID, s.queryText(t, "SELECT location_id||'|'||seating_plan_id FROM events WHERE id=$1", eventID))
	page = orga.get(t, eventURL+"/edit").Body
	s.check(t, "… Formular vorbelegt", "1|1",
		has(page, `<option value="`+locationID+`" selected>Buergerhaus Musterstadt`)+"|"+has(page, `<option value="`+planID+`" selected>Halle`))
	page = orga.get(t, eventURL).Body
	s.check(t, "Admin-Seite: Location und Sitzplan verlinkt", "1|1|1",
		has(page, `href="`+locationURL+`">Buergerhaus Musterstadt</a>`)+"|"+has(page, "Hauptstrasse 14, 49074 Osnabrueck")+"|"+has(page, `href="`+planURL+`">Halle</a>`))
	page = anonymous.get(t, "/events/"+eventID).Body
	s.check(t, "Karte: Name und Adresse, kein Sitzplan", "1|0",
		has(page, `event-card__location">Buergerhaus Musterstadt · Hauptstrasse 14, 49074 Osnabrueck</p>`)+"|"+has(page, "seating-plans"))
	s.check(t, "Startseite: Karte mit Location", "1", has(anonymous.get(t, "/").Body, `event-card__location">Buergerhaus Musterstadt`))
	s.check(t, "Karte ohne Location: keine Zeile", "0", has(anonymous.get(t, "/events/"+s.minAgeEventID).Body, "event-card__location"))

	// ---------- Website der Location: gespeichert, geprüft, als Link am Namen (#175) ----------
	websiteForm := func(websiteURL string) url.Values {
		return formValues("name", "Buergerhaus Musterstadt", "street", "Hauptstrasse 14", "postal_code", "49074", "city", "Osnabrueck", "website_url", websiteURL)
	}
	savedWebsite := func() string { return s.queryText(t, "SELECT website_url FROM locations WHERE id=$1", locationID) }
	const websiteMessage = "Bitte eine Adresse mit http:// oder https:// angeben."
	const websiteAddress = "https://www.buergerhaus.example/anfahrt?x=1&y=2"
	const websiteLink = `<a class="event-location-link" href="https://www.buergerhaus.example/anfahrt?x=1&amp;y=2" target="_blank" rel="noopener noreferrer">Buergerhaus Musterstadt</a>`
	s.check(t, "Formulare: Feld Website (optional, url, 500)", "1|1", has(orga.get(t, "/management/locations/new").Body, `name="website_url" type="url" maxlength="500"`)+"|"+
		has(orga.get(t, locationURL+"/edit").Body, `name="website_url" type="url" maxlength="500"`))
	s.check(t, "Ohne Website: Name der Location ist kein Link, Seite zeigt –", "0|1", has(anonymous.get(t, "/events/"+eventID).Body, "event-location-link")+"|"+
		has(orga.get(t, locationURL).Body, "<dt>Website</dt><dd>–</dd>"))

	// Wrong addresses: field error (HTMX 200, otherwise 422), nothing saved – when changing and when creating
	wrongAddresses := []string{"javascript:alert(1)", "data:text/html,x", "ftp://buergerhaus.example", "buergerhaus.example", "https://", "https://buerger haus.example",
		"https://buergerhaus.example/" + strings.Repeat("a", 500)}
	for _, wrongAddress := range wrongAddresses {
		s.check(t, "Website abgelehnt beim Ändern: "+wrongAddress[:min(len(wrongAddress), 30)], "1|", has(orga.postHTMX(t, locationURL, websiteForm(wrongAddress)).Body, websiteMessage)+"|"+savedWebsite())
	}
	s.check(t, "Website abgelehnt: HTMX 200, ohne HTMX 422", "200|422", orga.postHTMX(t, locationURL, websiteForm("ftp://x.example")).code()+"|"+orga.post(t, locationURL, websiteForm("ftp://x.example")).code())
	s.check(t, "Website abgelehnt beim Anlegen, nichts angelegt", "1|0", has(orga.postHTMX(t, "/management/locations",
		formValues("name", "Website Test", "street", "Weg 1", "postal_code", "49074", "city", "Ort", "website_url", "javascript:alert(1)")).Body, websiteMessage)+"|"+
		s.queryText(t, "SELECT count(*) FROM locations WHERE name='Website Test'"))
	s.check(t, "Teilnehmer ohne Recht und ohne Login: Website nicht änderbar", "403|303 /login?return_to=%2F|", gast.postHTMX(t, locationURL, websiteForm(websiteAddress)).code()+"|"+
		anonymous.post(t, locationURL, websiteForm(websiteAddress)).codeAndRedirect()+"|"+savedWebsite())

	// Save (spaces at the edges go), change, show
	s.check(t, "Website speichern → Seite (HX-Redirect)", locationURL, saveLocation(websiteForm("  "+websiteAddress+"  ")).header("HX-Redirect"))
	s.check(t, "… gespeichert (getrimmt)", websiteAddress, savedWebsite())
	s.check(t, "Seite der Location: Link", "1", has(orga.get(t, locationURL).Body,
		`<dt>Website</dt><dd><a href="https://www.buergerhaus.example/anfahrt?x=1&amp;y=2" target="_blank" rel="noopener noreferrer">`))
	s.check(t, "Bearbeiten-Formular vorbelegt", "1", has(orga.get(t, locationURL+"/edit").Body, `name="website_url" type="url" maxlength="500" value="https://www.buergerhaus.example/anfahrt?x=1&amp;y=2"`))
	eventPage := anonymous.get(t, "/events/"+eventID).Body
	s.check(t, "Event-Seite: Name der Location ist der Link, Adresse bleibt Text", "1", has(eventPage, `event-card__location">`+websiteLink+` · Hauptstrasse 14, 49074 Osnabrueck</p>`))
	s.check(t, "Startseite: Karte mit Link", "1", has(anonymous.get(t, "/").Body, websiteLink))
	s.check(t, "Event-Seite der Verwaltung: Name bleibt der interne Link, Website als eigene Zeile", "1|1", has(orga.get(t, eventURL).Body, `href="`+locationURL+`">Buergerhaus Musterstadt</a>`)+"|"+
		has(orga.get(t, eventURL).Body, `<a class="event-location-link" href="https://www.buergerhaus.example/anfahrt?x=1&amp;y=2" target="_blank" rel="noopener noreferrer">`))
	s.check(t, "Karte ohne Location: weiter kein Link", "0", has(anonymous.get(t, "/events/"+s.minAgeEventID).Body, "event-location-link"))
	s.check(t, "Ändern der Website lässt Name und Adresse stehen", "Buergerhaus Musterstadt|Hauptstrasse 14|49074|Osnabrueck",
		s.queryText(t, "SELECT name||'|'||street||'|'||postal_code||'|'||city FROM locations WHERE id=$1", locationID))

	// XSS: markup in the address (a valid http address for the check) appears only escaped
	xssAddress := "https://www.buergerhaus.example/<script>alert(1)</script>"
	saveLocation(websiteForm(xssAddress))
	s.check(t, "XSS: <script> in der Website nur escaped (Karte, Seite, Formular)", "0|0|0|1", strings.Join([]string{
		has(anonymous.get(t, "/events/"+eventID).Body, "<script>alert(1)"), has(orga.get(t, locationURL).Body, "<script>alert(1)"),
		has(orga.get(t, locationURL+"/edit").Body, "<script>alert(1)"), has(orga.get(t, locationURL).Body, "&lt;script&gt;alert(1)&lt;/script&gt;")}, "|"))

	// Remove: empty field → no website, the name is plain text again
	s.check(t, "Website entfernen", "|0|1", func() string {
		saveLocation(websiteForm(""))
		return savedWebsite() + "|" + has(anonymous.get(t, "/events/"+eventID).Body, "event-location-link") + "|" +
			has(anonymous.get(t, "/events/"+eventID).Body, `event-card__location">Buergerhaus Musterstadt · Hauptstrasse 14, 49074 Osnabrueck</p>`)
	}())
	createRedirect = orga.postHTMX(t, "/management/events",
		withEntryFee(curlForm(t, "name=Turnhallenfest&starts_at=2030-09-10T18:00&ends_at=2030-09-11T14:00&max_participants=10&max_tournament_tokens=10&min_age=0&location_id="+gymLocationID+"&seating_plan_id="))).header("HX-Redirect")
	gymEventID := s.queryText(t, "SELECT id FROM events WHERE name='Turnhallenfest'")
	s.check(t, "Event anlegen mit Location ohne Plan", "/management/events/"+gymEventID+"|"+gymLocationID+"|",
		createRedirect+"|"+s.queryText(t, "SELECT location_id||'|'||coalesce(seating_plan_id::text,'') FROM events WHERE id=$1", gymEventID))
	s.check(t, "… Admin-Seite: Sitzplan –", "1", has(orga.get(t, "/management/events/"+gymEventID).Body, "<dt>Sitzplan</dt><dd>–</dd>"))
	s.check(t, "… Location-Seite listet das Event", "1", has(orga.get(t, "/management/locations/"+gymLocationID).Body, `href="/management/events/`+gymEventID+`">Turnhallenfest`))
	s.check(t, "… Location löschen 409", "409", orga.deleteHTMX(t, "/management/locations/"+gymLocationID).code())
	orga.deleteHTMX(t, "/management/events/"+gymEventID)
	s.check(t, "Event löschen gibt Location frei", "0", s.queryText(t, "SELECT count(*) FROM events WHERE location_id=$1", gymLocationID))

	// ---------- Benutzt von einem Event: nicht löschbar (Location und Sitzplan) ----------
	s.exec(t, "UPDATE events SET location_id=$1, seating_plan_id=$2 WHERE id=$3", locationID, planID, eventID)
	s.check(t, "Sitzplan benutzt: Löschen 409", "Der Sitzplan wird von einem Event benutzt und kann nicht gelöscht werden. 409", orga.deleteHTMX(t, planURL).bodyAndCode())
	page = orga.get(t, planURL).Body
	s.check(t, "… Editor: Löschen gesperrt", "0|1", has(page, "?from=editor")+"|"+has(page, "wird von einem Event benutzt und kann nicht gelöscht werden"))
	s.check(t, "… Liste: kein Löschen-Button", "0", has(orga.get(t, locationURL).Body, `hx-delete="`+planURL+`"`))
	s.check(t, "Benutzt: Löschen 409", "409", orga.deleteHTMX(t, locationURL).code())
	s.check(t, "… Meldung", "Die Location wird von Events benutzt und kann nicht gelöscht werden.", orga.deleteHTMX(t, locationURL).Body)
	page = orga.get(t, locationURL).Body
	s.check(t, "Seite: Event verlinkt, Löschen gesperrt", "1|0|1",
		has(page, `href="/management/events/`+eventID+`">Respawn 2030`)+"|"+has(page, "?from=page")+"|"+has(page, "wird von Events benutzt und kann nicht gelöscht werden"))
	page = orga.get(t, "/management/locations").Body
	s.check(t, "Liste: Löschen-Button nur ohne Events", "0|1", has(page, `hx-delete="`+locationURL+`"`)+"|"+has(page, `hx-delete="/management/locations/`+gymLocationID+`"`))
	s.exec(t, "UPDATE events SET location_id=NULL, seating_plan_id=NULL WHERE id=$1", eventID)
	s.check(t, "Sitzplan löschen aus dem Editor → Location", locationURL, orga.deleteHTMX(t, planURL+"?from=editor").header("HX-Redirect"))
	s.check(t, "… weg", "0", s.queryText(t, "SELECT count(*) FROM seating_plans WHERE id=$1", planID))
	// Löschen aus der Liste: Toast, leere Antwort; Sitzpläne verschwinden mit
	s.exec(t, "INSERT INTO seating_plans (location_id, name, width, height) VALUES ($1, 'Halle', 10, 10)", gymLocationID)
	deleteResponse = orga.deleteHTMX(t, "/management/locations/"+gymLocationID)
	s.check(t, "Löschen aus der Liste (Toast)", "1|200", countLines(deleteResponse.header("HX-Trigger"), "success")+"|"+deleteResponse.code())
	s.check(t, "… samt Sitzplänen weg", "0|0",
		s.queryText(t, "SELECT (SELECT count(*) FROM locations WHERE id=$1)||'|'||(SELECT count(*) FROM seating_plans WHERE location_id=$1)", gymLocationID))
	s.check(t, "Löschen von der Seite → Liste", "/management/locations", orga.deleteHTMX(t, locationURL+"?from=page").header("HX-Redirect"))
	s.check(t, "… weg", "0", s.queryText(t, "SELECT count(*) FROM locations WHERE id=$1", locationID))
	s.check(t, "Bearbeiten: in einem anderen Tab gelöscht → 404", "Diese Location gibt es nicht (mehr). 404", saveStale("Weg").bodyAndCode())
}
