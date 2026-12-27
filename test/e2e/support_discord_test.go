//go:build e2e

package e2e

// Bereich „Support-Discord“: Nachrichten zu Support-Tickets gegen den Fake-Discord –
// Einrichtung in Schritt 5 (Ticket-Kanal, erwähnte Rolle, drei Schalter) mit Prüfung und
// Prüfliste, Kanal-Post bei neuem Ticket (ohne und mit Rollen-Erwähnung, allowed_mentions,
// nie der Ticket-Text), Kanal-Post bei Antwort des Users, Direktnachrichten bei Zuweisung
// (nicht bei Selbstzuweisung), an den Zuständigen bei Antwort des Users (auch nach einem
// Wechsel der Zuständigkeit), an den Autor bei Antwort des Teams, keine bei interner Notiz,
// Schalter aus → nichts eingereiht, Einstellung „Support / Discord“ aus → notifications_off,
// Markdown und @everyone im Betreff maskiert, Seite Admin → Discord → Nachrichten.
// Baut auf den Discord-Bereichen davor auf (Einrichtung vollständig, Anbindung aus).

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
)

// IDs auf dem Fake-Discord, nur in diesem Bereich benutzt.
const (
	supportDiscordChannelID    = "730000000000000011"
	supportDiscordRoleID       = "720000000000000011"
	supportDiscordAuthorID     = "753000000000000001"
	supportDiscordStaffOneID   = "753000000000000002"
	supportDiscordStaffTwoID   = "753000000000000003"
	supportDiscordTicketSecret = "Geheimer Tickettext SupportDiscord"
)

// testSupportDiscord prüft die Discord-Nachrichten zu Support-Tickets.
func (s *suite) testSupportDiscord(t *testing.T) {
	admin, fake := s.adminClient, s.discordFake
	if admin == nil || fake == nil || s.orgaRoleID == "" {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	sentCount := func() int { return len(fake.SentMessages()) }
	sentSince := func(count int) []discordtest.SentMessage { return fake.SentMessages()[count:] }
	// queueOf liefert die Zeilen der Warteschlange eines Tickets als „Art:Stand“, sortiert
	queueOf := func(ticketID string) string {
		return s.queryText(t, `SELECT coalesce(string_agg(kind||':'||CASE WHEN sent_at IS NOT NULL THEN 'sent'
			WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END, ',' ORDER BY kind, id), '')
			FROM notification_messages WHERE ticket_id=$1`, ticketID)
	}
	// recipientsOf liefert die Empfänger sortiert („Kanal:…“ für Posts im Kanal)
	recipientsOf := func(sentMessages []discordtest.SentMessage) string {
		var recipients []string
		for _, message := range sentMessages {
			if message.RecipientUserID == "" {
				recipients = append(recipients, "Kanal:"+message.ChannelID)
				continue
			}
			recipients = append(recipients, message.RecipientUserID)
		}
		slices.Sort(recipients)
		return strings.Join(recipients, ",")
	}
	// onlyMessage liefert die einzige seit count gesendete Nachricht (sonst ein leeres Ergebnis)
	onlyMessage := func(count int) discordtest.SentMessage {
		if sentMessages := sentSince(count); len(sentMessages) == 1 {
			return sentMessages[0]
		}
		return discordtest.SentMessage{}
	}

	// ---------- Fake: Ticket-Kanal und Rolle ----------
	fake.AddChannel(discordGuildID, discordtest.Channel{ID: supportDiscordChannelID, Name: "support-tickets", Type: 0, Position: 4})
	fake.AddRole(discordGuildID, discordtest.Role{ID: supportDiscordRoleID, Name: "Support-Team", Position: 2})

	// ---------- Konten: Autor und zwei Orgas, alle verknüpft ----------
	author, _ := s.registerLocally(t, "SdcAutor", "sdc-autor@example.org")
	staffOne, _ := s.registerLocally(t, "SdcOrgaEins", "sdc-orga-eins@example.org")
	staffTwo, _ := s.registerLocally(t, "SdcOrgaZwei", "sdc-orga-zwei@example.org")
	authorID := s.queryText(t, "SELECT id FROM users WHERE email='sdc-autor@example.org'")
	requireID(t, "authorID", authorID)
	staffOneID := s.queryText(t, "SELECT id FROM users WHERE email='sdc-orga-eins@example.org'")
	requireID(t, "staffOneID", staffOneID)
	staffTwoID := s.queryText(t, "SELECT id FROM users WHERE email='sdc-orga-zwei@example.org'")
	requireID(t, "staffTwoID", staffTwoID)
	for _, staffID := range []string{staffOneID, staffTwoID} {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", staffID, s.orgaRoleID)
	}
	technikID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Technik & Netzwerk'")
	requireID(t, "technikID", technikID)

	// ---------- Einrichtung Schritt 5: Ticket-Kanal und Rolle ----------
	options := func(extra ...string) url.Values {
		return formValues(append([]string{"announcement_channel_id", discordTextChannelID, "is_nickname_sync_enabled", "on",
			"notifies_tournament_start", "on", "notifies_next_match", "on"}, extra...)...)
	}
	optionsPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Schritt 5: Ticket-Kanal und Rolle zur Auswahl, @everyone nicht", "1|1|1|0",
		has(optionsPage, `name="ticket_channel_id"`)+"|"+has(optionsPage, `value="`+supportDiscordChannelID+`">#support-tickets`)+"|"+
			has(optionsPage, `value="`+supportDiscordRoleID+`">@Support-Team`)+"|"+has(optionsPage, `value="`+discordGuildID+`">@`))
	for _, invalid := range []struct{ name, field, value, message string }{
		{"Ticket-Kanal unbekannt", "ticket_channel_id", discordUnknownChannel, "Diesen Text- oder Ankündigungskanal gibt es"},
		{"Ticket-Kanal Sprachkanal", "ticket_channel_id", discordVoiceChannelID, "Diesen Text- oder Ankündigungskanal gibt es"},
		{"Ticket-Kanal keine Snowflake", "ticket_channel_id", "abc", "Bitte einen Kanal aus der Liste"},
		{"Rolle unbekannt", "ticket_mention_role_id", "720000000000000099", "Diese Rolle gibt es auf dem Server nicht"},
		{"Rolle @everyone", "ticket_mention_role_id", discordGuildID, "Diese Rolle gibt es auf dem Server nicht"},
		{"Rolle des Bots (verwaltet)", "ticket_mention_role_id", discordBotRoleID, "Diese Rolle gibt es auf dem Server nicht"},
		{"Rolle keine Snowflake", "ticket_mention_role_id", "@everyone", "Bitte eine Rolle aus der Liste"},
	} {
		response := admin.postHTMX(t, "/admin/settings/discord/options", options(invalid.field, invalid.value))
		s.check(t, "Schritt 5: "+invalid.name+" → Feldfehler", "200|1", response.code()+"|"+has(response.Body, invalid.message))
	}
	s.check(t, "… nichts gespeichert", "|", s.queryText(t, "SELECT ticket_channel_id||'|'||ticket_mention_role_id FROM discord_settings WHERE id=1"))
	allTicketSwitches := []string{"ticket_channel_id", supportDiscordChannelID, "notifies_ticket_created", "on",
		"notifies_ticket_user_reply", "on", "notifies_ticket_direct_messages", "on"}
	s.check(t, "Ticket-Kanal speichern, ohne Rolle, alle Schalter an", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options(allTicketSwitches...)).header("HX-Redirect"))
	s.check(t, "… gespeichert", supportDiscordChannelID+"||true|true|true",
		s.queryText(t, "SELECT ticket_channel_id||'|'||ticket_mention_role_id||'|'||notifies_ticket_created||'|'||"+
			"notifies_ticket_user_reply||'|'||notifies_ticket_direct_messages FROM discord_settings WHERE id=1"))

	// ---------- Anbindung aus: nichts eingereiht ----------
	s.check(t, "Anbindung noch aus", "false", s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))
	createTicket := func(member *client, subject, body string) string {
		t.Helper()
		member.postHTMX(t, "/support/new", formValues("subject", subject, "category_id", technikID, "body", body))
		ticketID := s.queryText(t, "SELECT id FROM support_tickets WHERE subject=$1", subject)
		requireID(t, "ticket "+subject, ticketID)
		// Das Anlegen ist je Konto begrenzt (3 Tickets pro Stunde): zurückdatieren.
		s.backdateTicket(t, ticketID)
		return ticketID
	}
	offTicketID := createTicket(author, "Ticket bei Anbindung aus SupportDiscord", "Text")
	s.check(t, "Aus: neues Ticket → nichts eingereiht", "", queueOf(offTicketID))

	// ---------- Einschalten, Konten verknüpfen ----------
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	for _, linking := range []struct {
		member        *client
		discordUserID string
	}{{author, supportDiscordAuthorID}, {staffOne, supportDiscordStaffOneID}, {staffTwo, supportDiscordStaffTwoID}} {
		s.check(t, "Verknüpfen "+linking.discordUserID, "303 /account",
			s.linkDiscordAccount(t, linking.member, discordtest.OAuthUser{ID: linking.discordUserID, Username: "sdc_" + linking.discordUserID}))
	}
	run()

	// ---------- Prüfliste: Ticket-Kanal und Erwähnung ----------
	s.check(t, "Rolle zum Erwähnen speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options(append(allTicketSwitches, "ticket_mention_role_id", supportDiscordRoleID)...)).header("HX-Redirect"))
	checks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste: Ticket-Kanal in Ordnung, Rolle nicht erwähnbar → Hinweis", "1|1|1|1",
		has(checks, "Ticket-Kanal beschreibbar")+"|"+has(checks, "Kanal: #support-tickets")+"|"+
			has(checks, "discord-check--warning")+"|"+has(checks, "Die Rolle @Support-Team ist nicht erwähnbar"))
	fake.AddRole(discordGuildID, discordtest.Role{ID: supportDiscordRoleID, Name: "Support-Team", Position: 2, IsMentionable: true})
	checks = admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "… Rolle erwähnbar → in Ordnung", "0|1", has(checks, "discord-check--warning")+"|"+has(checks, "Rolle: @Support-Team"))
	s.check(t, "Rolle wieder entfernen", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options(allTicketSwitches...)).header("HX-Redirect"))

	// ---------- Neues Ticket ohne Rolle: Post im Kanal, ohne Text ----------
	markupSubject := "**Hilfe** @everyone [klick](https://evil.example) SupportDiscord"
	sentBefore := sentCount()
	ticketID := createTicket(author, markupSubject, supportDiscordTicketSecret+"\n\nZweite Zeile")
	managementTicketURL, ownTicketURL := "/management/support/"+ticketID, "/support/"+ticketID
	s.check(t, "Neues Ticket: Kanal-Post eingereiht", "channel_ticket_created:waiting", queueOf(ticketID))
	run()
	post := onlyMessage(sentBefore)
	s.check(t, "… gesendet in den Ticket-Kanal", "Kanal:"+supportDiscordChannelID, recipientsOf(sentSince(sentBefore)))
	s.check(t, "… Nummer, Autor, Kategorie, Link, kein Ticket-Text", "1|1|1|1|0", strings.Join([]string{
		has(post.Content, "#"+ticketID), has(post.Content, "SdcAutor"), has(post.Content, "Technik & Netzwerk"),
		has(post.Content, discordPublicURL+managementTicketURL), has(post.Content, supportDiscordTicketSecret)}, "|"))
	s.check(t, "… Betreff maskiert (Markdown, Link), @everyone ohne Wirkung", "1|1|0|1|0|0", strings.Join([]string{
		has(post.Content, `\*\*Hilfe\*\*`), has(post.Content, `\[klick\]\(https`), has(post.Content, "[klick](https"),
		boolText(post.HasAllowedMentions && post.AllowedMentionsParse != nil && len(post.AllowedMentionsParse) == 0),
		boolText(len(post.AllowedMentionsRoles) > 0), has(post.Content, "<@&")}, "|"))
	s.check(t, "… keine Direktnachricht (niemand zugewiesen)", "channel_ticket_created:sent", queueOf(ticketID))

	// ---------- Neues Ticket mit Rolle: genau diese Rolle erwähnt ----------
	s.check(t, "Rolle zum Erwähnen speichern (2)", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options(append(allTicketSwitches, "ticket_mention_role_id", supportDiscordRoleID)...)).header("HX-Redirect"))
	sentBefore = sentCount()
	mentionTicketID := createTicket(author, "Ticket mit Rolle SupportDiscord", "Text mit Rolle")
	run()
	post = onlyMessage(sentBefore)
	s.check(t, "Mit Rolle: Post beginnt mit der Erwähnung, allowed_mentions nur diese Rolle", "1|1|"+supportDiscordRoleID,
		boolText(strings.HasPrefix(post.Content, "<@&"+supportDiscordRoleID+"> "))+"|"+
			boolText(post.HasAllowedMentions && post.AllowedMentionsParse != nil && len(post.AllowedMentionsParse) == 0)+"|"+
			strings.Join(post.AllowedMentionsRoles, ","))
	s.check(t, "… gesendet", "channel_ticket_created:sent", queueOf(mentionTicketID))

	// ---------- Zuweisen: keine Nachricht an sich selbst, sonst an den Neuen ----------
	s.check(t, "Orga 1: mir zuweisen", "303 "+managementTicketURL,
		staffOne.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", "me")).codeAndRedirect())
	s.check(t, "… keine Direktnachricht bei Selbstzuweisung", "channel_ticket_created:sent", queueOf(ticketID))
	sentBefore = sentCount()
	s.check(t, "Orga 1 weist Orga 2 zu", "303 "+managementTicketURL,
		staffOne.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", staffTwoID)).codeAndRedirect())
	run()
	directMessage := onlyMessage(sentBefore)
	s.check(t, "… Direktnachricht an Orga 2 mit Auszug und Orga-Link", supportDiscordStaffTwoID+"|1|1|1|0|1", strings.Join([]string{
		directMessage.RecipientUserID, has(directMessage.Content, "zugewiesen"), has(directMessage.Content, supportDiscordTicketSecret+" Zweite Zeile"),
		has(directMessage.Content, discordPublicURL+managementTicketURL), has(directMessage.Content, "[klick](https"),
		boolText(directMessage.HasAllowedMentions && len(directMessage.AllowedMentionsParse) == 0 && len(directMessage.AllowedMentionsRoles) == 0)}, "|"))

	// ---------- Antwort des Users: Kanal-Post ohne Text, Direktnachricht an den Zuständigen ----------
	sentBefore = sentCount()
	author.postHTMX(t, ownTicketURL+"/replies", formValues("body", "Antwort des Autors SupportDiscord"))
	run()
	s.check(t, "Antwort des Users: Kanal-Post und Direktnachricht an Orga 2",
		supportDiscordStaffTwoID+",Kanal:"+supportDiscordChannelID, recipientsOf(sentSince(sentBefore)))
	for _, message := range sentSince(sentBefore) {
		if message.RecipientUserID == "" {
			s.check(t, "… Kanal-Post: Antwort, Erwähnung, ohne Antworttext", "1|1|0",
				has(message.Content, "Neue Antwort von SdcAutor")+"|"+has(message.Content, "<@&"+supportDiscordRoleID+">")+"|"+
					has(message.Content, "Antwort des Autors SupportDiscord"))
			continue
		}
		s.check(t, "… Direktnachricht: Auszug der Antwort, Orga-Link", "1|1",
			has(message.Content, "„Antwort des Autors SupportDiscord“")+"|"+has(message.Content, discordPublicURL+managementTicketURL))
	}

	// ---------- Antwort des Teams: Direktnachricht an den Autor ----------
	sentBefore = sentCount()
	staffTwo.postHTMX(t, managementTicketURL+"/replies", formValues("body", "Antwort des Teams SupportDiscord"))
	run()
	directMessage = onlyMessage(sentBefore)
	s.check(t, "Antwort des Teams: Direktnachricht an den Autor mit Auszug und Link auf die eigene Seite", supportDiscordAuthorID+"|1|1|0",
		directMessage.RecipientUserID+"|"+has(directMessage.Content, "„Antwort des Teams SupportDiscord“")+"|"+
			has(directMessage.Content, discordPublicURL+ownTicketURL)+"|"+has(directMessage.Content, "/admin/"))

	// ---------- Interne Notiz: nichts ----------
	queueBefore := queueOf(ticketID)
	staffTwo.postHTMX(t, managementTicketURL+"/notes", formValues("body", "Interne Notiz SupportDiscord"))
	sentBefore = sentCount()
	run()
	s.check(t, "Interne Notiz: nichts eingereiht, nichts gesendet", queueBefore+"|0", queueOf(ticketID)+"|"+boolText(len(sentSince(sentBefore)) > 0))
	s.check(t, "… Notiz in keiner Nachricht", "0", func() string {
		for _, message := range fake.SentMessages() {
			if strings.Contains(message.Content, "Interne Notiz SupportDiscord") {
				return "1"
			}
		}
		return "0"
	}())

	// ---------- Zuständigkeit wechselt vor dem Senden: der Aktuelle bekommt die Antwort ----------
	author.postHTMX(t, ownTicketURL+"/replies", formValues("body", "Zweite Antwort des Autors SupportDiscord"))
	staffTwo.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", staffOneID))
	sentBefore = sentCount()
	run()
	s.check(t, "Wechsel vor dem Senden: Antwort und Zuweisung an Orga 1, Kanal-Post",
		supportDiscordStaffOneID+","+supportDiscordStaffOneID+",Kanal:"+supportDiscordChannelID, recipientsOf(sentSince(sentBefore)))
	s.check(t, "… Empfänger der Antwort-Nachricht nachgeführt", staffOneID,
		s.queryText(t, "SELECT recipient_user_id FROM notification_messages WHERE ticket_id=$1 AND kind='ticket_user_reply' ORDER BY id DESC LIMIT 1", ticketID))
	// Zuweisung überholt: Orga 2 zugewiesen, vor dem Senden zurück an Orga 1 → die Nachricht an Orga 2 entfällt
	staffOne.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", staffTwoID))
	staffTwo.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", staffOneID))
	run()
	s.check(t, "Zuweisung vor dem Senden geändert: überholt", "outdated",
		s.queryText(t, "SELECT dropped_reason FROM notification_messages WHERE ticket_id=$1 AND kind='ticket_assigned' AND recipient_user_id=$2 ORDER BY id DESC LIMIT 1",
			ticketID, staffTwoID))

	s.testSupportDiscordLostPermission(t, author, staffOne, ticketID, staffOneID, staffTwoID, run)

	// ---------- Einstellung „Support / Discord“ aus: verworfen ----------
	s.check(t, "Autor schaltet Support-Benachrichtigungen aus", "303 /account",
		author.post(t, "/account/notifications", formValues("is_enabled_tournaments_discord", "on")).codeAndRedirect())
	s.check(t, "… Mein Konto zeigt es", "1|1", has(author.get(t, "/account").Body, `name="is_enabled_support_discord">`)+"|"+
		has(author.get(t, "/account").Body, `name="is_enabled_tournaments_discord" checked`))
	sentBefore = sentCount()
	staffOne.postHTMX(t, managementTicketURL+"/replies", formValues("body", "Antwort trotz aus SupportDiscord"))
	run()
	s.check(t, "… Antwort des Teams: eingereiht, verworfen als notifications_off, nichts gesendet", "notifications_off|0",
		s.queryText(t, "SELECT dropped_reason FROM notification_messages WHERE ticket_id=$1 AND kind='ticket_staff_reply' ORDER BY id DESC LIMIT 1", ticketID)+"|"+
			boolText(len(sentSince(sentBefore)) > 0))
	author.post(t, "/account/notifications", formValues("is_enabled_tournaments_discord", "on", "is_enabled_support_discord", "on"))

	// ---------- Schalter aus: nichts eingereiht ----------
	s.check(t, "Alle Ticket-Schalter aus (Kanal bleibt)", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options("ticket_channel_id", supportDiscordChannelID)).header("HX-Redirect"))
	switchedOffTicketID := createTicket(author, "Ticket bei Schaltern aus SupportDiscord", "Text")
	staffOne.post(t, "/management/support/"+switchedOffTicketID+"/assignee", formValues("assignee_user_id", staffTwoID))
	author.postHTMX(t, "/support/"+switchedOffTicketID+"/replies", formValues("body", "Antwort bei Schaltern aus"))
	staffTwo.postHTMX(t, "/management/support/"+switchedOffTicketID+"/replies", formValues("body", "Teamantwort bei Schaltern aus"))
	s.check(t, "… neues Ticket, Zuweisung, beide Antworten: nichts eingereiht", "", queueOf(switchedOffTicketID))
	s.check(t, "Schalter wieder an", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options(allTicketSwitches...)).header("HX-Redirect"))

	// ---------- Seite Admin → Discord → Nachrichten ----------
	messagesPage := admin.get(t, "/admin/settings/discord/messages").Body
	s.check(t, "Nachrichten-Seite: Ticket-Zeilen mit Link, Arten und Gründen auf Deutsch", "1|1|1|1|1|1|1", strings.Join([]string{
		has(messagesPage, `href="/management/support/`+ticketID+`">Ticket #`+ticketID+` „`),
		has(messagesPage, "Neues Ticket im Kanal"), has(messagesPage, "Ticket zugewiesen"), has(messagesPage, "Antwort des Teams"),
		has(messagesPage, "Antwort des Users im Kanal"),
		has(messagesPage, "Support-Benachrichtigungen über Discord vom Empfänger ausgeschaltet"),
		has(messagesPage, "überholt (Ticket anders zugewiesen, Beitrag gelöscht oder nicht mehr im Support-Team)")}, "|"))

	// ---------- Aufräumen: Anbindung wieder aus ----------
	s.check(t, "Anbindung ausschalten", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect"))
	s.check(t, "Kein Bot-Token im Log", "0", has(appLog.String(), discordtest.DefaultBotToken))
}

// testSupportDiscordLostPermission prüft ein Ticket, dessen zuständige Person das Recht verliert: Sie bekommt keine
// Tickettexte mehr, und das Ticket steht unter „Nicht zugewiesen“, bis es jemand neu zuweist. ticketID ist beim Aufruf
// und danach Orga 1 zugewiesen; run versendet, was wartet.
func (s *suite) testSupportDiscordLostPermission(t *testing.T, author, staffOne *client, ticketID, staffOneID, staffTwoID string, run func()) {
	managementTicketURL := "/management/support/" + ticketID
	assign := func(userID string) {
		staffOne.post(t, managementTicketURL+"/assignee", formValues("assignee_user_id", userID))
	}
	reply := func(body string) { author.postHTMX(t, "/support/"+ticketID+"/replies", formValues("body", body)) }
	revoke := func() {
		s.exec(t, "DELETE FROM user_roles WHERE user_id=$1 AND role_id=$2", staffTwoID, s.orgaRoleID)
	}
	giveBack := func() {
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", staffTwoID, s.orgaRoleID)
	}
	// lastMessage liefert Stand und Empfänger der neuesten Direktnachricht dieser Art
	lastMessage := func(kind string) string {
		return s.queryText(t, `SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason <> '' THEN dropped_reason ELSE 'waiting' END
			||'|'||recipient_user_id FROM notification_messages WHERE ticket_id=$1 AND kind=$2 ORDER BY id DESC LIMIT 1`, ticketID, kind)
	}
	// sentToStaffTwo sagt, ob Orga 2 seit count eine Direktnachricht bekam
	sentToStaffTwo := func(count int) string {
		return boolText(slices.ContainsFunc(s.discordFake.SentMessages()[count:], func(message discordtest.SentMessage) bool {
			return message.RecipientUserID == supportDiscordStaffTwoID
		}))
	}
	// unassigned sagt, ob das Ticket im Reiter „Nicht zugewiesen“ steht, was der Reiter zählt und ob der Filter
	// „Nicht zugewiesen“ es findet; die Suche nach der Nummer hält die übrigen Tickets heraus
	unassigned := func() string {
		tab := s.adminClient.get(t, "/management/support?view=unassigned&q=%23"+ticketID).Body
		filtered := s.adminClient.get(t, "/management/support?view=open&assignee=none&q=%23"+ticketID).Body
		return has(tab, `href="`+managementTicketURL+`"`) + "|" +
			strings.Join(submatches(tab, `Nicht zugewiesen<span class="support-tabs__count">([0-9]+)</span>`), "") + "|" +
			has(filtered, `href="`+managementTicketURL+`"`)
	}
	const mustReassign = "kann keine Tickets mehr bearbeiten"

	// ---------- Recht weg zwischen Zuweisen und Versand ----------
	assign(staffTwoID)
	s.check(t, "Zuständig mit Recht: nicht unter Nicht zugewiesen, kein Hinweis", "0|0|0|0",
		unassigned()+"|"+has(s.adminClient.get(t, managementTicketURL).Body, mustReassign))
	revoke()
	sentBefore := len(s.discordFake.SentMessages())
	run()
	s.check(t, "Recht weg vor dem Versand: Zuweisung überholt, keine Nachricht", "outdated|"+staffTwoID+"|0",
		lastMessage("ticket_assigned")+"|"+sentToStaffTwo(sentBefore))

	// ---------- Der Autor antwortet nach dem Entzug ----------
	reply("Antwort nach Entzug SupportDiscord")
	sentBefore = len(s.discordFake.SentMessages())
	run()
	s.check(t, "Antwort nach dem Entzug: überholt, keine Nachricht", "outdated|"+staffTwoID+"|0",
		lastMessage("ticket_user_reply")+"|"+sentToStaffTwo(sentBefore))
	s.check(t, "Ticket ohne berechtigte Person: Reiter, Zahl und Filter Nicht zugewiesen", "1|1|1", unassigned())
	s.check(t, "… die Ticketseite verlangt eine neue Zuweisung, die des Autors nicht", "1|0",
		has(s.adminClient.get(t, managementTicketURL).Body, mustReassign)+"|"+has(author.get(t, "/support/"+ticketID).Body, mustReassign))
	staffOne.post(t, managementTicketURL+"/status", formValues("status", "closed"))
	s.check(t, "Erledigt: nicht unter Nicht zugewiesen, kein Hinweis", "0|0|0|0",
		unassigned()+"|"+has(s.adminClient.get(t, managementTicketURL).Body, mustReassign))
	staffOne.post(t, managementTicketURL+"/status", formValues("status", "open"))

	// ---------- Recht zurück ----------
	giveBack()
	s.check(t, "Recht zurück: Ticket ist wieder zugewiesen", "0|0|0", unassigned())

	// ---------- Eine wartende Nachricht wird nicht auf eine Person ohne Recht umgeschrieben ----------
	assign(staffOneID)
	run()
	reply("Antwort vor dem Wechsel SupportDiscord")
	assign(staffTwoID)
	revoke()
	sentBefore = len(s.discordFake.SentMessages())
	run()
	s.check(t, "Wechsel zu einer Person, die das Recht verliert: überholt, Empfänger bleibt", "outdated|"+staffOneID+"|0",
		lastMessage("ticket_user_reply")+"|"+sentToStaffTwo(sentBefore))
	giveBack()
	assign(staffOneID)
	run()
}
