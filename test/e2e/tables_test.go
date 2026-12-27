//go:build e2e

package e2e

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// Patterns for the rendered tables. The templates write the row link as <a class="table__link" …> and the
// action cell as <td class="table__actions"> (maybe with a modifier class); a button is any <a> or <button> whose class list has "btn".
var (
	tablePattern        = regexp.MustCompile(`(?s)<table class="([^"]*)">(.*?)</table>`)
	tableRowPattern     = regexp.MustCompile(`(?s)<tr\b[^>]*>(.*?)</tr>`)
	rowLinkPattern      = regexp.MustCompile(`<a class="table__link"[^>]*>`)
	actionCellPattern   = regexp.MustCompile(`(?s)<td class="table__actions(?: [^"]*)?">(.*?)</td>`)
	firstButtonPattern  = regexp.MustCompile(`<(a|button)\b[^>]*\bclass="[^"]*\bbtn\b[^"]*"[^>]*>`)
	hrefAttributeRegexp = regexp.MustCompile(`\bhref="([^"]*)"`)
	hxGetAttributeRegex = regexp.MustCompile(`\bhx-get="([^"]*)"`)
)

// rowActionReport is what rowActionProblems found on one page: how many clickable rows it has and what is
// wrong with their first button.
type rowActionReport struct {
	rows     int
	problems []string
}

// rowActionProblems goes through every table of the page that has clickable rows (a link .table__link,
// stretched over the row) and checks that the action cell of each such row starts with a button that goes
// where the row link goes: an <a> with the same href and, if the row link has one, the same hx-get.
// Tables with .table--without-row-link are not clickable and are skipped.
func rowActionProblems(page string) rowActionReport {
	var report rowActionReport
	for _, table := range tablePattern.FindAllStringSubmatch(page, -1) {
		if strings.Contains(table[1], "table--without-row-link") {
			continue
		}
		for _, row := range tableRowPattern.FindAllStringSubmatch(table[2], -1) {
			rowLink := rowLinkPattern.FindString(row[1])
			if rowLink == "" {
				continue
			}
			report.rows++
			label := firstText(hrefAttributeRegexp, rowLink)
			actionCell := actionCellPattern.FindStringSubmatch(row[1])
			if actionCell == nil {
				report.problems = append(report.problems, label+": no action cell")
				continue
			}
			firstButton := firstButtonPattern.FindStringSubmatch(actionCell[1])
			switch {
			case firstButton == nil:
				report.problems = append(report.problems, label+": no button")
			case firstButton[1] != "a":
				report.problems = append(report.problems, label+": first button is not a link")
			case firstText(hrefAttributeRegexp, firstButton[0]) != label:
				report.problems = append(report.problems, label+": first button goes to "+firstText(hrefAttributeRegexp, firstButton[0]))
			case firstText(hxGetAttributeRegex, firstButton[0]) != firstText(hxGetAttributeRegex, rowLink):
				report.problems = append(report.problems, label+": first button has another hx-get")
			}
		}
	}
	return report
}

// firstText returns the first group of the first match of the pattern in text, or "" without a match.
func firstText(pattern *regexp.Regexp, text string) string {
	if match := pattern.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}

// TestRowActionProblems checks the checker itself on small tables, so that a green e2e result means that
// the real pages were looked at and not that the patterns found nothing.
func TestRowActionProblems(t *testing.T) {
	good := `<table class="table"><tbody>
<tr><td><a class="table__link" href="/a/1">One</a></td><td class="table__actions">
<a class="btn btn--small" href="/a/1">Öffnen</a><button class="btn btn--danger" type="button" hx-delete="/a/1">Löschen</button></td></tr>
</tbody></table>`
	hx := `<table class="table"><tbody>
<tr><td><a class="table__link" href="/p/1" hx-get="/p/1" hx-target="#panel">One</a></td><td class="table__actions">
<a class="btn btn--small" href="/p/1" hx-get="/p/1" hx-target="#panel">Öffnen</a></td></tr>
</tbody></table>`
	tests := []struct {
		name         string
		page         string
		wantRows     int
		wantProblems int
	}{
		{"button with the same address", good, 1, 0},
		{"button with the same address and hx-get", hx, 1, 0},
		{"action cell with a modifier class", strings.Replace(good, `<td class="table__actions">`, `<td class="table__actions table__actions--wrap">`, 1), 1, 0},
		{"no action cell", `<table class="table"><tr><td><a class="table__link" href="/a/1">One</a></td></tr></table>`, 1, 1},
		{"delete button first", strings.Replace(good, `<a class="btn btn--small" href="/a/1">Öffnen</a>`, "", 1), 1, 1},
		{"other address", strings.Replace(good, `class="btn btn--small" href="/a/1"`, `class="btn btn--small" href="/a/1/edit"`, 1), 1, 1},
		{"hx-get missing", strings.Replace(hx, `<a class="btn btn--small" href="/p/1" hx-get="/p/1" hx-target="#panel">`, `<a class="btn btn--small" href="/p/1">`, 1), 1, 1},
		{"table without row link is skipped", `<table class="table table--without-row-link"><tr><td><a class="table__link" href="/a/1">One</a></td></tr></table>`, 0, 0},
		{"row without link is skipped", `<table class="table"><tr><td>One</td></tr></table>`, 0, 0},
	}
	for _, test := range tests {
		report := rowActionProblems(test.page)
		if report.rows != test.wantRows || len(report.problems) != test.wantProblems {
			t.Errorf("%s: %d rows and problems %q, want %d rows and %d problems", test.name, report.rows, report.problems, test.wantRows, test.wantProblems)
		}
	}
}

// testRowActionButtons checks (#189) that every table with clickable rows offers the action of the row as the
// first button of its action column – same address as the row link, so a touch device without hover has a
// button to find. It reads the real pages of the admin and management area and the own tickets, checks that
// each page has clickable rows at all (otherwise the check would prove nothing), and then the counter-check:
// without the right to edit news there is neither a row link nor the button.
func (s *suite) testRowActionButtons(t *testing.T) {
	admin := s.adminClient
	if admin == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}

	// 1. The pages and the objects they need
	checkInEventID := s.queryText(t, "SELECT event_id FROM event_attendees GROUP BY event_id ORDER BY count(*) DESC, event_id LIMIT 1")
	tournamentEventID := s.queryText(t, "SELECT event_id FROM tournaments ORDER BY id LIMIT 1")
	templateWithTournamentID := s.queryText(t, "SELECT v.template_id FROM tournaments t JOIN tournament_template_versions v ON v.id = t.template_version_id ORDER BY t.id LIMIT 1")
	locationWithPlanID := s.queryText(t, "SELECT location_id FROM seating_plans ORDER BY id LIMIT 1")
	newsID := s.queryText(t, "SELECT id FROM news ORDER BY id LIMIT 1")
	ticketAuthorEmail := s.queryText(t, "SELECT u.email FROM support_tickets t JOIN users u ON u.id = t.author_user_id ORDER BY t.id LIMIT 1")
	categoryID := s.queryText(t, "SELECT id FROM support_categories ORDER BY id LIMIT 1")
	for description, value := range map[string]string{"Kassen-Event": checkInEventID, "Turnier-Event": tournamentEventID,
		"Vorlage mit Turnier": templateWithTournamentID, "Location mit Sitzplan": locationWithPlanID, "News": newsID,
		"Support-Kategorie": categoryID} {
		requireID(t, description, value)
	}
	ticketAuthor := s.loginPlayer(t, ticketAuthorEmail)
	// The earlier areas may have closed or deleted their circular mails, groups and tickets: add one of each
	s.check(t, "Zeilen-Knopf: Rundmail, Gruppe und Ticket angelegt", "200|200|303",
		admin.postHTMX(t, "/management/circulars", formValues("subject", "Zeilentest Rundmail", "body", "Text")).code()+"|"+
			admin.postHTMX(t, "/management/circular-groups", formValues("name", "Zeilentest Gruppe")).code()+"|"+
			ticketAuthor.post(t, "/support/new", formValues("subject", "Zeilentest Ticket", "body", "Text", "category_id", categoryID)).code())

	pages := []struct {
		name   string
		viewer *client
		path   string
	}{
		{"Nutzer", admin, "/admin/users"},
		{"News", admin, "/management/news"},
		{"Versionen einer News", admin, "/management/news/" + newsID + "/versions"},
		{"Artikel", admin, "/admin/articles"},
		{"Galerie", admin, "/admin/gallery"},
		{"Team", admin, "/admin/team"},
		{"Events", admin, "/management/events"},
		{"Turniere des Events", admin, "/management/events/" + tournamentEventID},
		{"Locations", admin, "/management/locations"},
		{"Sitzpläne der Location", admin, "/management/locations/" + locationWithPlanID},
		{"Turniervorlagen", admin, "/management/tournament-templates"},
		{"Turniere der Vorlage", admin, "/management/tournament-templates/" + templateWithTournamentID},
		{"Sponsoren", admin, "/management/sponsors"},
		{"Tickets der Orga", admin, "/management/support?view=open"},
		{"Eigene Tickets", ticketAuthor, "/support"},
		{"Rundmails", admin, "/management/circulars"},
		{"Rundmail-Gruppen", admin, "/management/circular-groups"},
		{"Kasse", admin, checkInURL(checkInEventID)},
	}

	// 2. Every page has clickable rows and each of them starts with its action
	for _, page := range pages {
		response := page.viewer.get(t, page.path)
		report := rowActionProblems(response.Body)
		s.check(t, "Zeilen-Knopf: "+page.name+" hat klickbare Zeilen", "200|true", response.code()+"|"+fmt.Sprint(report.rows > 0))
		s.check(t, "Zeilen-Knopf: "+page.name+" – erster Knopf wie der Zeilen-Link", "", strings.Join(report.problems, "; "))
	}

	// 3. Counter-check: the circular mail list for somebody who may only open the mails has the button
	// (the column used to exist for writers only), and news without news.edit have neither link nor button
	readerEmail := "zeilenleser@tabellen.example.org"
	s.registerPlayer(t, "Zeilenleser", readerEmail)
	readerID := s.queryText(t, "SELECT id FROM users WHERE email=$1", readerEmail)
	requireID(t, "Konto ohne news.edit", readerID)
	roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", "E2E-Nur-Ansehen")
	for _, permission := range []string{"management.access", "news.create", "circulars.send"} {
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
	}
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", readerID, roleID)
	reader := s.loginPlayer(t, readerEmail)
	circularReport := rowActionProblems(reader.get(t, "/management/circulars").Body)
	s.check(t, "Zeilen-Knopf: Rundmails ohne Schreibrecht – klickbare Zeilen mit Knopf", "true|", fmt.Sprint(circularReport.rows > 0)+"|"+strings.Join(circularReport.problems, "; "))
	newsPage := reader.get(t, "/management/news")
	s.check(t, "Zeilen-Knopf: News ohne news.edit – kein Zeilen-Link, kein „Bearbeiten“", "200|0|0",
		newsPage.code()+"|"+has(newsPage.Body, `class="table__link" href=`)+"|"+has(newsPage.Body, ">Bearbeiten</a>"))
}
