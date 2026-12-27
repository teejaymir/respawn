//go:build e2e

package e2e

// Nachrichten-Seiten der drei Kanäle (Fund B5 aus #210): Worum es geht – Titel, Nummer, Teamname und Adresse –, steht nur
// da, wenn der Betrachter die verlinkte Seite öffnen darf. Sonst nennt die Spalte nur die Art.

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// messageSubject ist ein Gegenstand, zu dem es auf jeder Seite eine Nachricht gibt.
type messageSubject struct {
	hidden      string   // was die Spalte ohne Fachrecht zeigt
	shown       string   // … und was mit
	url         string   // Adresse des Links
	permissions []string // jedes davon genügt, zusammen mit management.access
	messageID   int64
}

var (
	htmlTag   = regexp.MustCompile(`<[^>]*>`)
	hrefValue = regexp.MustCompile(`href="([^"]*)"`)
)

// messageCell liefert Text und Adresse der Spalte „Betrifft“ einer Nachricht: „Text|/adresse“.
func messageCell(page, channel string, messageID int64) string {
	_, row, isFound := strings.Cut(page, `<tr id="`+channel+`-message-`+strconv.FormatInt(messageID, 10)+`"`)
	if !isFound {
		return "Zeile fehlt"
	}
	row, _, _ = strings.Cut(row, "</tr>")
	cells := strings.Split(row, "<td>")
	if len(cells) != 6 {
		return "Spalten: " + strconv.Itoa(len(cells)-1)
	}
	address := ""
	if link := hrefValue.FindStringSubmatch(cells[4]); link != nil {
		address = link[1]
	}
	return strings.Join(strings.Fields(html.UnescapeString(htmlTag.ReplaceAllString(cells[4], ""))), " ") + "|" + address
}

// testNotificationMessagePages prüft, dass die Nachrichten-Seiten der drei Kanäle einen Titel nur
// zeigen, wenn der Betrachter die verlinkte Seite öffnen darf.
func (s *suite) testNotificationMessagePages(t *testing.T) {
	// 1. Ein Konto, dessen Rechte wechseln, und je Art ein Gegenstand
	viewer, _ := s.registerLocally(t, "SeitenLeser", "seitenleser@example.org")
	viewerID := s.lockID(t, "SELECT id FROM users WHERE nickname = 'SeitenLeser'")
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Nachrichten-Seiten') RETURNING id")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", viewerID, roleID)
	setPermissions := func(permissions ...string) {
		s.exec(t, "DELETE FROM role_permissions WHERE role_id = $1", roleID)
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest($2::text[])", roleID, permissions)
	}
	author := s.lockUser(t, "SeitenAutor")
	eventID := s.lockEvent(t, "Geheimes Event", "paid", author)
	tournamentID := s.lockTournament(t, eventID, "Geheimes Turnier", 2)
	teamID := s.lockTeam(t, tournamentID, "Geheimes Team", author)
	ticketID, postID := s.lockTicket(t, author, "Geheimes Ticket")
	newsID := s.lockID(t, "INSERT INTO news (title, body, author_name) VALUES ('Geheime News', 'Text', 'Redaktion') RETURNING id")
	circularID := s.lockID(t, "INSERT INTO circular_mails (subject, body, author_name) VALUES ('Geheime Rundmail', 'Text', 'Redaktion') RETURNING id")
	id := func(value int64) string { return strconv.FormatInt(value, 10) }

	// queue legt eine schon versendete Nachricht an, die auf der Seite des Kanals ganz oben steht
	queue := func(channel, kind, columns string, recipient any, ids ...any) int64 {
		placeholders := ""
		for i := range ids {
			placeholders += ", $" + strconv.Itoa(i+4)
		}
		return s.lockID(t, "INSERT INTO notification_messages (channel, kind, recipient_user_id, expires_at, sent_at, "+columns+
			") VALUES ($1, $2, $3, now() + interval '1 hour', now()"+placeholders+") RETURNING id", append([]any{channel, kind, recipient}, ids...)...)
	}
	// subjectsOf legt alle Gegenstände an, die der Kanal kennt
	subjectsOf := func(channel string) []messageSubject {
		tournamentURL := "/management/events/" + id(eventID) + "/tournaments/" + id(tournamentID)
		subjects := []messageSubject{
			{"Ticket", "Ticket #" + id(ticketID) + " „Geheimes Ticket“", "/management/support/" + id(ticketID), []string{"support.manage"},
				queue(channel, "ticket_staff_reply", "ticket_id, ticket_post_id", author, ticketID, postID)},
			{"Turnier", "Geheimes Turnier", tournamentURL, []string{"tournaments.manage"},
				queue(channel, "tournament_started", "tournament_id, team_id", author, tournamentID, teamID)},
			{"Turnier", "Geheimes Turnier · Team „Geheimes Team“", tournamentURL, []string{"tournaments.manage"},
				queue(channel, "tournament_captain_assigned", "tournament_id, team_id", author, tournamentID, teamID)},
			{"Turnier", "Geheimes Turnier · Team „Geheimes Altteam“", tournamentURL, []string{"tournaments.manage"},
				queue(channel, "tournament_team_dissolved", "tournament_id, team_name", author, tournamentID, "Geheimes Altteam")},
		}
		news := messageSubject{"News", "News „Geheime News“", "/management/news/" + id(newsID), []string{"news.edit"}, 0}
		event := messageSubject{"Event", "Geheimes Event", "/management/events/" + id(eventID), []string{"events.manage"}, 0}
		switch channel {
		case "discord":
			news.messageID = queue(channel, "channel_news_published", "news_id", nil, newsID)
			return append(subjects, news)
		case "email":
			event.messageID = queue(channel, "event_registered", "event_id", author, eventID)
			return append(subjects, event, messageSubject{"Rundmail", "Rundmail „Geheime Rundmail“", "/management/circulars/" + id(circularID),
				[]string{"circulars.manage", "circulars.send"}, queue(channel, "circular_mail", "circular_mail_id", author, circularID)})
		}
		event.messageID = queue(channel, "event_registered", "event_id", author, eventID)
		news.messageID = queue(channel, "news_published", "news_id", author, newsID)
		return append(subjects, news, event)
	}

	// 2. Je Kanal: ohne Fachrecht, mit Fachrecht ohne Verwaltung, mit jedem Fachrecht einzeln
	onDumpApp, _ := s.startDumpApp(t)
	for _, channel := range []struct{ name, url, permission string }{
		{"discord", "/admin/settings/discord/messages", "discord.manage"},
		{"email", "/admin/settings/mail/messages", "mail.manage"},
		{"push", "/admin/settings/push/messages", "push.manage"},
	} {
		subjects := subjectsOf(channel.name)
		// cells nennt die Spalte jeder Nachricht; wantCells, was dort stehen soll, wenn granted reicht
		cells := func() string {
			page := viewer.get(t, channel.url)
			lines := []string{page.code()}
			for _, subject := range subjects {
				lines = append(lines, messageCell(page.Body, channel.name, subject.messageID))
			}
			return strings.Join(lines, "\n")
		}
		wantCells := func(granted string) string {
			lines := []string{"200"}
			for _, subject := range subjects {
				if strings.Contains(" "+strings.Join(subject.permissions, " ")+" ", " "+granted+" ") {
					lines = append(lines, subject.shown+"|"+subject.url)
				} else {
					lines = append(lines, subject.hidden+"|")
				}
			}
			return strings.Join(lines, "\n")
		}
		setPermissions("admin.access", channel.permission)
		s.check(t, channel.name+": ohne Fachrecht nur die Art", wantCells(""), cells())
		// dumped nennt, was das Template bekommt: Status, Kontrollwert, ob ein Titel dabei ist, und die Zahl der Adressen
		dumped := func() string {
			dump := onDumpApp(viewer).get(t, channel.url)
			data, urls := html.UnescapeString(dump.Body), map[string]bool{}
			for _, subject := range subjects {
				if strings.Contains(data, subject.url) {
					urls[subject.url] = true
				}
			}
			return dump.code() + "|" + has(data, "tournament_captain_assigned") + "|" + has(data, "Geheime") + "|" + strconv.Itoa(len(urls))
		}
		s.check(t, channel.name+": Das Template bekommt weder Titel noch Adresse", "200|1|0|0", dumped())
		setPermissions("admin.access", channel.permission, "management.access", "support.manage", "tournaments.manage", "news.edit", "events.manage", "circulars.manage")
		s.check(t, channel.name+": … mit allen Fachrechten beides", "200|1|1|"+strconv.Itoa(len(subjects)-2), dumped()) // drei Zeilen zum selben Turnier
		for _, permission := range []string{"support.manage", "tournaments.manage", "news.edit", "events.manage", "circulars.manage", "circulars.send"} {
			setPermissions("admin.access", channel.permission, permission)
			s.check(t, channel.name+": "+permission+" ohne Verwaltung: nur die Art", wantCells(""), cells())
			setPermissions("admin.access", channel.permission, permission, "management.access")
			s.check(t, channel.name+": "+permission+" zeigt genau seine Titel", wantCells(permission), cells())
		}
	}

	// 3. Aufräumen
	s.exec(t, deleteEventSQL, eventID)
	s.exec(t, deleteNewsSQL, newsID)
	s.exec(t, "DELETE FROM circular_mails WHERE id = $1", circularID)
	s.exec(t, "DELETE FROM users WHERE id = ANY($1)", []int64{viewerID, author})
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}
