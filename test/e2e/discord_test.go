//go:build e2e

package e2e

// Bereich „Discord“: Einrichtung unter Admin → Discord gegen den Fake-Discord aus main_test.go –
// Rechte, die Schritte Bot-Token, Server, Anmeldung mit Discord, Ankündigungen und Aktivieren,
// die Prüfliste mit dem Intent-Knopf, verschlüsselte Ablage der Geheimnisse, XSS in Namen von
// Discord, Rate-Limit und Formularfehler mit und ohne HTMX. Am Ende bleibt die Einrichtung
// vollständig, aber ausgeschaltet – spätere Bereiche bauen darauf auf.

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// IDs und Namen auf dem Fake-Discord (eindeutig, damit sie sich mit nichts anderem verwechseln lassen).
const (
	discordGuildID        = "710000000000000001"
	discordXSSGuildID     = "710000000000000002"
	discordUnknownGuildID = "719999999999999999"
	discordBotRoleID      = "720000000000000001"
	discordTextChannelID  = "730000000000000001"
	discordVoiceChannelID = "730000000000000002"
	discordXSSChannelID   = "730000000000000003"
	discordUnknownChannel = "739999999999999999"
	discordXSSName        = "<script>alert(1)</script>"
	discordXSSEscaped     = "&lt;script&gt;alert(1)&lt;/script&gt;"
	discordGuildName      = "LAN-Testserver Discord-Bereich"
	discordPublicURL      = "https://lan-discord-e2e.example.org"
	// Bits der eingeschränkten Intents (Presence 1<<13, Guild Members 1<<15) und ein Flag, das
	// nicht über die API änderbar ist (1<<23) – es muss beim Einschalten erhalten bleiben
	discordFlagPresenceLimited     = uint64(1) << 13
	discordFlagGuildMembersLimited = uint64(1) << 15
	discordFlagNotEditable         = uint64(1) << 23
)

// testDiscord prüft die Einrichtung unter Admin → Discord Schritt für Schritt.
func (s *suite) testDiscord(t *testing.T) {
	admin, orga, gast, anonymous := s.adminClient, s.orgaClient, s.gastClient, s.anonymous
	fake := s.discordFake
	if admin == nil || orga == nil || gast == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}

	// Fake vorbereiten: Anwendung mit Presence-Intent und einem festen Flag, der Bot auf zwei
	// Servern (einer heißt wie ein Skript), auf dem echten Server mit allen nötigen Rechten
	application := fake.Application()
	application.Flags = discordFlagPresenceLimited | discordFlagNotEditable
	fake.SetApplication(application)
	fake.AddGuild(discordtest.Guild{
		ID: discordGuildID, Name: discordGuildName, OwnerID: "740000000000000001",
		Roles: []discordtest.Role{
			{ID: discordGuildID, Name: "@everyone", Permissions: 1 << 10},
			{ID: discordBotRoleID, Name: "RespawnBot", Position: 5, Permissions: 402672641},
		},
		Members: []discordtest.Member{
			{UserID: discordtest.DefaultApplicationID, Username: "RespawnBot", IsBot: true, RoleIDs: []string{discordBotRoleID}},
		},
		Channels: []discordtest.Channel{
			{ID: discordTextChannelID, Name: "turnier-ankuendigungen", Type: 0, Position: 1},
			{ID: discordVoiceChannelID, Name: "sprachkanal", Type: 2, Position: 2},
			{ID: discordXSSChannelID, Name: discordXSSName, Type: 0, Position: 3},
		},
	})
	fake.AddGuild(discordtest.Guild{ID: discordXSSGuildID, Name: discordXSSName, OwnerID: "740000000000000001"})

	// ---------- Zugriff ----------
	discordPosts := []string{"/admin/settings/discord/bot", "/admin/settings/discord/server", "/admin/settings/discord/login",
		"/admin/settings/discord/options", "/admin/settings/discord/activation", "/admin/settings/discord/intent"}
	s.check(t, "Admin: Seite", "200", admin.get(t, "/admin/settings/discord").code())
	s.check(t, "Anonym: Seite → Login", "/login?return_to=%2Fadmin%2Fsettings%2Fdiscord", anonymous.get(t, "/admin/settings/discord").redirectURL())
	s.check(t, "Anonym: Prüfliste → Login", "/login?return_to=%2Fadmin%2Fsettings%2Fdiscord%2Fchecks", anonymous.get(t, "/admin/settings/discord/checks").redirectURL())
	s.check(t, "Teilnehmer: Seite verboten", "403", gast.get(t, "/admin/settings/discord").code())
	s.check(t, "Teilnehmer: Prüfliste verboten", "403", gast.getHTMX(t, "/admin/settings/discord/checks").code())
	s.check(t, "Orga: Seite verboten (Recht per Migration niemandem zugewiesen)", "403", orga.get(t, "/admin/settings/discord").code())
	s.check(t, "Orga: Prüfliste verboten", "403", orga.getHTMX(t, "/admin/settings/discord/checks").code())
	for _, path := range discordPosts {
		form := formValues("bot_token", discordtest.DefaultBotToken, "guild_id", discordGuildID, "is_enabled", "on")
		s.check(t, "Anonym: POST "+path+" → Login", "/login?return_to=%2F", anonymous.post(t, path, form).redirectURL())
		s.check(t, "Teilnehmer: POST "+path+" verboten", "403", gast.postHTMX(t, path, form).code())
		s.check(t, "Orga: POST "+path+" verboten", "403", orga.postHTMX(t, path, form).code())
	}
	s.check(t, "… nichts gespeichert", "|||false",
		s.queryText(t, "SELECT application_id||'|'||bot_token_encrypted||'|'||guild_id||'|'||is_enabled FROM discord_settings WHERE id=1"))
	s.check(t, "Admin-Menü: Discord (Admin ja, Orga nein)", "1|0",
		has(admin.get(t, "/admin").Body, `href="/admin/settings/discord"`)+"|"+has(orga.get(t, "/admin").Body, `href="/admin/settings/discord"`))
	emptyPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Seite: Schritt 1 offen, Schritt 3 ausgegraut, Prüfliste wird nachgeladen", "1|1|1",
		has(emptyPage, "noch nicht gesetzt")+"|"+has(emptyPage, `id="discord-step-server" class="card discord-step discord-step--disabled"`)+"|"+
			has(emptyPage, `hx-get="/admin/settings/discord/checks"`))

	// ---------- Schritt 1: Bot-Token ----------
	wrongToken := admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", "falsches-token"))
	s.check(t, "Falsches Token: Feldfehler als Fragment (HTMX 200)", "200|1|0",
		wrongToken.code()+"|"+has(wrongToken.Body, "Discord lehnt dieses Bot-Token ab")+"|"+has(wrongToken.Body, `class="area-nav"`))
	wrongTokenFullPage := admin.post(t, "/admin/settings/discord/bot", formValues("bot_token", "falsches-token"))
	s.check(t, "… ohne HTMX: 422 mit ganzer Seite", "422|1|1",
		wrongTokenFullPage.code()+"|"+has(wrongTokenFullPage.Body, `class="area-nav"`)+"|"+has(wrongTokenFullPage.Body, "Discord lehnt dieses Bot-Token ab"))
	s.check(t, "… Token mit Leerzeichen: Feldfehler", "1",
		has(admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", "zwei teile")).Body, "keine Leerzeichen"))
	s.check(t, "… nichts gespeichert", "||",
		s.queryText(t, "SELECT application_id||'|'||bot_name||'|'||bot_token_encrypted FROM discord_settings WHERE id=1"))

	// Aktivieren vor dem Ende der Einrichtung: Fehler, bleibt aus
	incomplete := admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on"))
	s.check(t, "Aktivieren unvollständig: Fehler, bleibt aus", "200|1|false",
		incomplete.code()+"|"+has(incomplete.Body, "Die Einrichtung ist noch nicht vollständig")+"|"+
			s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))

	// Richtiges Token, beim ersten Versuch mit 429 und kurzem retry_after: der Schritt klappt trotzdem
	fake.RateLimitNextRequest(100 * time.Millisecond)
	savedBot := admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", " "+discordtest.DefaultBotToken+" "))
	s.check(t, "Richtiges Token (nach 429) → HX-Redirect", "/admin/settings/discord", savedBot.header("HX-Redirect"))
	s.check(t, "… Application ID und Bot-Name übernommen", discordtest.DefaultApplicationID+"|RespawnBot",
		s.queryText(t, "SELECT application_id||'|'||bot_name FROM discord_settings WHERE id=1"))
	storedToken := s.queryText(t, "SELECT bot_token_encrypted FROM discord_settings WHERE id=1")
	s.check(t, "… Token verschlüsselt abgelegt", "1|1|0",
		boolText(storedToken != "")+"|"+boolText(storedToken != discordtest.DefaultBotToken)+"|"+has(storedToken, discordtest.DefaultBotToken))
	botPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Seite: „gesetzt – Bot“, Token und Chiffrat nirgends", "1|0|0",
		has(botPage, "gesetzt – Bot: RespawnBot")+"|"+has(botPage, discordtest.DefaultBotToken)+"|"+has(botPage, storedToken))

	// ---------- Prüfliste und Server Members Intent ----------
	checks := admin.getHTMX(t, "/admin/settings/discord/checks")
	s.check(t, "Prüfliste: Fragment, Token gültig, Intent aus mit Knopf", "200|0|1|1",
		checks.code()+"|"+has(checks.Body, `class="area-nav"`)+"|"+has(checks.Body, "Bot: RespawnBot")+"|"+
			has(checks.Body, `hx-post="/admin/settings/discord/intent"`))
	checksFullPage := admin.get(t, "/admin/settings/discord/checks")
	s.check(t, "Prüfliste ohne HTMX: ganze Seite mit Prüfliste", "200|1|1",
		checksFullPage.code()+"|"+has(checksFullPage.Body, `class="area-nav"`)+"|"+has(checksFullPage.Body, `id="discord-checks"`))
	intent := admin.postHTMX(t, "/admin/settings/discord/intent", nil)
	s.check(t, "Intent einschalten: Toast und neue Prüfliste ohne Knopf", "200|1|1|0",
		intent.code()+"|"+has(intent.header("HX-Trigger"), "toast")+"|"+has(intent.Body, `id="discord-checks"`)+"|"+
			has(intent.Body, `hx-post="/admin/settings/discord/intent"`))
	s.check(t, "… Flags beim Fake: Intent an, übrige erhalten",
		fmt.Sprint(discordFlagPresenceLimited|discordFlagGuildMembersLimited|discordFlagNotEditable), fmt.Sprint(fake.Application().Flags))
	s.check(t, "… ohne HTMX: Weiterleitung", "303 /admin/settings/discord", admin.post(t, "/admin/settings/discord/intent", nil).codeAndRedirect())

	// ---------- Schritt 3: Server ----------
	serverPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Einladungslink mit Client-ID und genau den nötigen Rechten", "1|1|1",
		has(serverPage, "client_id="+discordtest.DefaultApplicationID)+"|"+has(serverPage, "permissions=402672641")+"|"+
			has(serverPage, `target="_blank" rel="noopener noreferrer">Bot einladen`))
	s.check(t, "Serverliste: beide Server, Name von Discord nur escaped", "1|1|0",
		has(serverPage, discordGuildName)+"|"+has(serverPage, discordXSSEscaped)+"|"+has(serverPage, discordXSSName))
	unknownGuild := admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordUnknownGuildID))
	s.check(t, "Unbekannter Server: Feldfehler", "200|1",
		unknownGuild.code()+"|"+has(unknownGuild.Body, "Der Bot ist nicht auf diesem Server"))
	s.check(t, "… keine Snowflake: Feldfehler", "1",
		has(admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", "abc")).Body, "Bitte einen Server aus der Liste"))
	s.check(t, "… nichts gespeichert", "", s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1"))
	s.check(t, "Server speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordGuildID)).header("HX-Redirect"))
	s.check(t, "… gespeichert", discordGuildID, s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1"))
	s.check(t, "… Einladungslink wählt den Server vor", "1",
		has(admin.get(t, "/admin/settings/discord").Body, "guild_id="+discordGuildID))

	// ---------- Schritt 4: Anmeldung mit Discord ----------
	// Die Adresse steht unter Darstellung; Schritt 4 zeigt sie nur an (nie aus dem Host-Header)
	loginPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Adresse nicht gesetzt: Hinweis mit Link zur Darstellung, kein Eingabefeld, nichts aus der Anfrage", "1|1|0|0|1",
		has(loginPage, "Noch nicht gesetzt – die öffentliche Adresse wird unter Darstellung gepflegt.")+"|"+
			has(loginPage, `<a href="/admin/settings/appearance">Jetzt unter Darstellung eintragen</a>`)+"|"+has(loginPage, `name="public_url"`)+"|"+
			has(loginPage, s.baseURL+"/account/discord/callback")+"|"+has(loginPage, "<li>Öffentliche Adresse (Admin → Darstellung)</li>"))
	s.check(t, "Adresse unter Darstellung setzen", "/admin/settings/appearance",
		admin.postHTMX(t, "/admin/settings/appearance/public-url", formValues("public_url", discordPublicURL+"/")).header("HX-Redirect"))
	wrongSecret := admin.postHTMX(t, "/admin/settings/discord/login", formValues("client_secret", "falsches-secret"))
	s.check(t, "Falsches Client Secret: Feldfehler", "1", has(wrongSecret.Body, "Discord lehnt dieses Client Secret ab"))
	s.check(t, "… nichts gespeichert", "", s.queryText(t, "SELECT client_secret_encrypted FROM discord_settings WHERE id=1"))
	s.check(t, "Anmeldung speichern (ein mitgeschicktes public_url wird ignoriert)", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/login", formValues("public_url", "https://evil.example.org", "client_secret", discordtest.DefaultClientSecret)).header("HX-Redirect"))
	storedSecret := s.queryText(t, "SELECT client_secret_encrypted FROM discord_settings WHERE id=1")
	s.check(t, "… Adresse der Darstellung unverändert, Secret verschlüsselt", discordPublicURL+"|1|0",
		s.queryText(t, "SELECT value FROM site_settings WHERE key='site.public_url'")+"|"+boolText(storedSecret != "")+"|"+has(storedSecret, discordtest.DefaultClientSecret))
	savedLoginPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Seite: Adresse der Darstellung mit Link, Weiterleitungsadresse mit Kopier-Knopf, Secret „gesetzt“ und nirgends", "1|1|1|1|1|0|0|0",
		has(savedLoginPage, "<code>"+discordPublicURL+"</code>")+"|"+has(savedLoginPage, `<a href="/admin/settings/appearance">Unter Darstellung ändern</a>`)+"|"+
			has(savedLoginPage, `value="`+discordPublicURL+`/account/discord/callback"`)+"|"+
			has(savedLoginPage, `data-copy-target="discord-redirect-url"`)+"|"+
			has(savedLoginPage, "gesetzt – leer lassen")+"|"+has(savedLoginPage, discordtest.DefaultClientSecret)+"|"+has(savedLoginPage, storedSecret)+"|"+
			has(savedLoginPage, "evil.example.org"))
	s.check(t, "Ohne Secret speichern behält es", "/admin/settings/discord|"+storedSecret,
		admin.postHTMX(t, "/admin/settings/discord/login", nil).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT client_secret_encrypted FROM discord_settings WHERE id=1"))

	// ---------- Schritt 5: Ankündigungen ----------
	optionsPage := admin.get(t, "/admin/settings/discord").Body
	// Nur Schritt 5: die Karte „Discord-Banner“ bietet auch Sprachkanäle an (Einladungen gehen dorthin)
	optionsStep := optionsPage[strings.Index(optionsPage, `id="discord-step-options"`):strings.Index(optionsPage, `id="discord-step-roles"`)]
	s.check(t, "Kanalliste: Textkanäle, kein Sprachkanal, Name nur escaped", "1|0|1|0",
		has(optionsPage, "#turnier-ankuendigungen")+"|"+has(optionsStep, "sprachkanal")+"|"+
			has(optionsPage, "#"+discordXSSEscaped)+"|"+has(optionsPage, discordXSSName))
	for _, channelID := range []string{discordUnknownChannel, discordVoiceChannelID} {
		invalid := admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", channelID))
		s.check(t, "Kanal "+channelID+": Feldfehler", "200|1",
			invalid.code()+"|"+has(invalid.Body, "Diesen Text- oder Ankündigungskanal gibt es"))
	}
	s.check(t, "… nichts gespeichert", "", s.queryText(t, "SELECT announcement_channel_id FROM discord_settings WHERE id=1"))
	s.check(t, "Kanal speichern, Nachrichten aus", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", discordTextChannelID,
			"is_nickname_sync_enabled", "on")).header("HX-Redirect"))
	s.check(t, "… gespeichert, Grundlinie unverändert leer", discordTextChannelID+"|true|false|false|true",
		s.queryText(t, "SELECT announcement_channel_id||'|'||is_nickname_sync_enabled||'|'||notifies_tournament_start||'|'||"+
			"notifies_next_match||'|'||(SELECT enabled_at IS NULL FROM notification_settings WHERE id=1) FROM discord_settings WHERE id=1"))
	s.check(t, "Nachricht zum nächsten Spiel einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", discordTextChannelID,
			"is_nickname_sync_enabled", "on", "notifies_next_match", "on", "notifies_tournament_start", "on")).header("HX-Redirect"))
	s.check(t, "… Grundlinie gesetzt", "true|true",
		s.queryText(t, "SELECT notifies_next_match||'|'||(SELECT enabled_at IS NOT NULL FROM notification_settings WHERE id=1) FROM discord_settings WHERE id=1"))
	// Weiterleitungsadresse im Portal eintragen: danach meldet die Prüfliste kein Problem mehr
	application = fake.Application()
	application.RedirectURIs = []string{discordPublicURL + "/account/discord/callback"}
	fake.SetApplication(application)
	channelChecks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste: Server und Kanal in Ordnung, nichts fehlgeschlagen", "1|1|7|0",
		has(channelChecks, "Server: "+discordGuildName)+"|"+has(channelChecks, "Kanal: #turnier-ankuendigungen")+"|"+
			countLines(channelChecks, "discord-check--ok")+"|"+countLines(channelChecks, "discord-check--failed", "discord-check--unknown"))

	// ---------- Schritt 6: Aktivieren ----------
	s.check(t, "Einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	s.check(t, "… an, Seite bietet Ausschalten", "true|1",
		s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1")+"|"+has(admin.get(t, "/admin/settings/discord").Body, ">Ausschalten</button>"))
	s.check(t, "Ausschalten (ohne HTMX)", "303 /admin/settings/discord", admin.post(t, "/admin/settings/discord/activation", url.Values{}).codeAndRedirect())
	s.check(t, "… aus, Einrichtung bleibt vollständig", "false|"+discordGuildID+"|"+discordPublicURL,
		s.queryText(t, "SELECT is_enabled::text||'|'||guild_id FROM discord_settings WHERE id=1")+"|"+
			s.queryText(t, "SELECT value FROM site_settings WHERE key='site.public_url'"))

	// ---------- Nur discord.manage: Zugang und Kanäle ansehen, nicht ändern ----------
	// Auf einem anderen Server oder in einem anderen Kanal läse jemand die Daten der Tickets mit.
	manager := s.createSettingsManager(t, "DcZugang", "dc-zugang@example.org", "discord.manage")
	managerPage := manager.client.get(t, "/admin/settings/discord")
	s.check(t, "Nur discord.manage: vier Schritte gesperrt mit Hinweis, Rollen und Banner weiter speicherbar", "200|4|4|0|2",
		managerPage.code()+"|"+countLines(managerPage.Body, "Diesen Schritt kann nur ein Administrator ändern.")+"|"+
			countLines(managerPage.Body, `<fieldset class="form__section" disabled>`)+"|"+
			countLines(managerPage.Body, ">Prüfen und speichern</button>")+"|"+countLines(managerPage.Body, ">Speichern</button>"))
	s.check(t, "… Adresse ohne Link zur Darstellung", "1|0",
		has(managerPage.Body, "<code>"+discordPublicURL+"</code>")+"|"+has(managerPage.Body, "Unter Darstellung ändern"))
	const allDiscordSettings = "SELECT row_to_json(discord_settings)::text FROM discord_settings WHERE id=1"
	settingsBefore := s.queryText(t, allDiscordSettings)
	for _, step := range []struct {
		path string
		form url.Values
	}{
		{"/admin/settings/discord/bot", formValues("bot_token", discordtest.DefaultBotToken)},
		{"/admin/settings/discord/server", formValues("guild_id", discordXSSGuildID)},
		{"/admin/settings/discord/login", formValues("client_secret", discordtest.DefaultClientSecret)},
		{"/admin/settings/discord/options", formValues("ticket_channel_id", discordXSSChannelID)},
	} {
		s.checkAdministratorsOnly(t, manager, step.path, step.form)
		s.check(t, "… "+step.path+": nichts gespeichert", settingsBefore, s.queryText(t, allDiscordSettings))
	}
	s.check(t, "… Prüfliste, Intent und Ausschalten weiter möglich", "200|200|/admin/settings/discord",
		manager.client.getHTMX(t, "/admin/settings/discord/checks").code()+"|"+
			manager.client.postHTMX(t, "/admin/settings/discord/intent", nil).code()+"|"+
			manager.client.postHTMX(t, "/admin/settings/discord/activation", nil).header("HX-Redirect"))
	s.deleteSettingsManager(t, manager)
	logText := appLog.String()
	s.check(t, "Protokoll: wer welchen Schritt gespeichert hat", "1|1|1|1",
		has(logText, `msg="discord bot saved" by=`+s.chefID+` application_id=`+discordtest.DefaultApplicationID)+"|"+
			has(logText, `msg="discord server saved" by=`+s.chefID+` guild_id=`+discordGuildID)+"|"+
			has(logText, `msg="discord client secret saved" by=`+s.chefID)+"|"+
			has(logText, `msg="discord options saved" by=`+s.chefID+` announcement_channel_id=`+discordTextChannelID))
	s.check(t, "… ebenso Einschalten durch den Administrator, Intent und Ausschalten mit dem Fachrecht", "1|1|1",
		has(logText, `msg="discord connection switched" by=`+s.chefID+" is_enabled=true")+"|"+
			has(logText, `msg="discord server members intent switched on" by=`+manager.userID+"\n")+"|"+
			has(logText, `msg="discord connection switched" by=`+manager.userID+" is_enabled=false"))
	s.check(t, "… nie Token oder Secret", "0|0", has(logText, discordtest.DefaultBotToken)+"|"+has(logText, discordtest.DefaultClientSecret))

	finalPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Seite enthält weder Token noch Secret", "0|0",
		has(finalPage, discordtest.DefaultBotToken)+"|"+has(finalPage, discordtest.DefaultClientSecret))
	s.check(t, "Fake hat das Token nie in einer Anfrage-URL gesehen", "0", boolText(strings.Contains(fmt.Sprint(fake.Requests()), discordtest.DefaultBotToken)))
}

// ---------- Verknüpfen unter Mein Konto ----------

// Discord-Konten für den Bereich Verknüpfung (eindeutige IDs, nur hier benutzt).
const (
	discordAnnaID   = "750000000000000001"
	discordAnna2ID  = "750000000000000002"
	discordCarlaID  = "750000000000000003"
	discordDoraID   = "750000000000000004"
	discordStateKey = "respawn_discord_state="
)

// startDiscordLinking drückt „Mit Discord verknüpfen“ und liefert die Antwort, den state aus
// der Weiterleitung zu Discord und den Wert des state-Cookies.
func (s *suite) startDiscordLinking(t *testing.T, member *client) (response, string, string) {
	t.Helper()
	connect := member.post(t, "/account/discord/connect", nil)
	authorizeURL, err := url.Parse(connect.Header.Get("Location"))
	if err != nil {
		t.Fatalf("weiterleitung zu discord lesen: %v", err)
	}
	var cookieValue string
	for _, setCookie := range connect.Header.Values("Set-Cookie") {
		if value, isStateCookie := strings.CutPrefix(setCookie, discordStateKey); isStateCookie {
			cookieValue, _, _ = strings.Cut(value, ";")
		}
	}
	return connect, authorizeURL.Query().Get("state"), cookieValue
}

// discordCallbackURL baut die Rückkehr von Discord mit Code und state.
func discordCallbackURL(code, state string) string {
	return "/account/discord/callback?" + url.Values{"code": {code}, "state": {state}}.Encode()
}

// linkDiscordAccount verknüpft ein Konto über den Fake mit einem Discord-Nutzer und liefert
// „STATUS ZIEL“ der Rückkehr.
func (s *suite) linkDiscordAccount(t *testing.T, member *client, user discordtest.OAuthUser) string {
	t.Helper()
	_, state, _ := s.startDiscordLinking(t, member)
	code := s.discordFake.AuthorizeUser(user)
	return member.get(t, discordCallbackURL(code, state)).codeAndRedirect()
}

// testDiscordLinking prüft „Mit Discord verknüpfen“ unter Mein Konto gegen den Fake-Discord:
// state-Cookie, Rückkehr mit allen Fehlerfällen, Auto-Beitritt, Lösen, Turnier-Nachrichten,
// Anzeige und Lösen in der Nutzerverwaltung, Übernahme, XSS und Löschen des Kontos. Baut auf
// testDiscord auf (Einrichtung vollständig, aber aus) und schaltet die Anbindung am Ende wieder aus.
func (s *suite) testDiscordLinking(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.discordFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	s.check(t, "Einrichtung aus testDiscord vollständig", "false|"+discordGuildID,
		s.queryText(t, "SELECT is_enabled::text||'|'||guild_id FROM discord_settings WHERE id=1"))

	// Frische Konten
	anna, _ := s.registerLocally(t, "DcAnna", "dc-anna@example.org")
	bert, _ := s.registerLocally(t, "DcBert", "dc-bert@example.org")
	carla, _ := s.registerLocally(t, "DcCarla", "dc-carla@example.org")
	dora, _ := s.registerLocally(t, "DcDora", "dc-dora@example.org")
	annaID := s.queryText(t, "SELECT id FROM users WHERE email='dc-anna@example.org'")
	requireID(t, "annaID", annaID)
	bertID := s.queryText(t, "SELECT id FROM users WHERE email='dc-bert@example.org'")
	requireID(t, "bertID", bertID)
	carlaID := s.queryText(t, "SELECT id FROM users WHERE email='dc-carla@example.org'")
	requireID(t, "carlaID", carlaID)
	doraID := s.queryText(t, "SELECT id FROM users WHERE email='dc-dora@example.org'")
	requireID(t, "doraID", doraID)
	linkCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id IN ($1, $2, $3, $4)", annaID, bertID, carlaID, doraID)
	}

	// ---------- Anbindung aus ----------
	s.check(t, "Aus: kein Abschnitt Discord und keine Benachrichtigungen unter Mein Konto", "200|0|0",
		anna.get(t, "/account").code()+"|"+has(anna.get(t, "/account").Body, `id="discord-section"`)+"|"+
			has(anna.get(t, "/account").Body, `id="notifications-form"`))
	s.check(t, "Aus: Benachrichtigungen speichern 404", "404", anna.post(t, "/account/notifications", url.Values{}).code())
	s.check(t, "Aus: Verknüpfen 404", "404", anna.post(t, "/account/discord/connect", nil).code())
	s.check(t, "Aus: Rückkehr 404", "404", anna.get(t, discordCallbackURL("x", "y")).code())
	s.checkDiscordLinkingWhileOff(t, anna, annaID)

	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	accountPage := anna.get(t, "/account").Body
	s.check(t, "An: Abschnitt mit Knopf (normales Formular ohne HTMX)", "1|1|0",
		has(accountPage, `id="discord-section"`)+"|"+has(accountPage, "Mit Discord verknüpfen</button>")+"|"+
			has(accountPage, `hx-post="/account/discord/connect"`))
	s.check(t, "… rechts nach den Zugangsdaten und unter den Benachrichtigungen", "1|1",
		appearsBefore(accountPage, `id="password-form"`, `id="notifications-form"`)+"|"+
			appearsBefore(accountPage, `id="notifications-form"`, `id="discord-section"`))
	s.check(t, "An, nicht verknüpft: Benachrichtigungen mit Hinweis statt Schalter", "1|2|0|0",
		has(accountPage, `id="notifications-form"`)+"|"+countLines(accountPage, `href="#discord-section">Discord verknüpfen`)+"|"+
			has(accountPage, `name="is_enabled_tournaments_discord"`)+"|"+has(accountPage, `name="is_enabled_support_discord"`))
	s.check(t, "… speichern ohne Verknüpfung 404, nichts gespeichert", "404|0",
		anna.post(t, "/account/notifications", formValues("is_enabled_support_discord", "on")).code()+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_preferences WHERE user_id=$1", annaID))

	// ---------- Zugriff ----------
	s.check(t, "Anonym: Verknüpfen → Login", "/login?return_to=%2F", anonymous.post(t, "/account/discord/connect", nil).redirectURL())
	s.check(t, "Anonym: Rückkehr → Login", "1",
		boolText(strings.HasPrefix(anonymous.get(t, discordCallbackURL("x", "y")).redirectURL(), "/login?return_to=%2Faccount%2Fdiscord%2Fcallback")))
	s.check(t, "Anonym: Lösen → Login", "/login?return_to=%2F", anonymous.post(t, "/account/discord/unlink", nil).redirectURL())
	s.check(t, "Anonym: Benachrichtigungen → Login", "/login?return_to=%2F", anonymous.post(t, "/account/notifications", nil).redirectURL())
	s.check(t, "Alte Route für Turnier-Nachrichten entfernt", "404",
		anna.post(t, "/account/discord/notifications", formValues("is_notification_enabled", "on")).code())

	// ---------- Verknüpfen: Weiterleitung und Cookie ----------
	connect, state, cookieValue := s.startDiscordLinking(t, anna)
	authorizeURL, _ := url.Parse(connect.Header.Get("Location"))
	query := authorizeURL.Query()
	s.check(t, "Verknüpfen: 303 zu Discord", "303|https://discord.com/oauth2/authorize",
		connect.code()+"|"+authorizeURL.Scheme+"://"+authorizeURL.Host+authorizeURL.Path)
	s.check(t, "… client_id, redirect_uri, scope, response_type, state",
		discordtest.DefaultApplicationID+"|"+discordPublicURL+"/account/discord/callback|identify guilds.join|code|1",
		query.Get("client_id")+"|"+query.Get("redirect_uri")+"|"+query.Get("scope")+"|"+query.Get("response_type")+"|"+
			boolText(len(state) >= 40))
	s.check(t, "… kein Secret in der Weiterleitung", "0", has(connect.Header.Get("Location"), discordtest.DefaultClientSecret))
	stateCookie := ""
	for _, setCookie := range connect.Header.Values("Set-Cookie") {
		if strings.HasPrefix(setCookie, discordStateKey) {
			stateCookie = setCookie
		}
	}
	s.check(t, "… Cookie: Konto-ID.state, Pfad, 10 Minuten, HttpOnly, Lax", annaID+"."+state+"|1|1|1|1",
		cookieValue+"|"+has(stateCookie, "Path=/account/discord")+"|"+has(stateCookie, "Max-Age=600")+"|"+
			has(stateCookie, "HttpOnly")+"|"+has(stateCookie, "SameSite=Lax"))

	// ---------- Rückkehr: Fehlerfälle ----------
	annaUser := discordtest.OAuthUser{ID: discordAnnaID, Username: "anna_dc", GlobalName: "Anna vom Discord"}
	s.check(t, "Ohne Cookie (anderes Konto mit Annas state) → 400", "400",
		bert.get(t, discordCallbackURL(fake.AuthorizeUser(annaUser), state)).code())
	s.check(t, "Falscher state → 400", "400", anna.get(t, discordCallbackURL(fake.AuthorizeUser(annaUser), "falsch")).code())
	s.check(t, "… Cookie danach gelöscht: richtiger state → 400", "400",
		anna.get(t, discordCallbackURL(fake.AuthorizeUser(annaUser), state)).code())
	_, state, cookieValue = s.startDiscordLinking(t, anna)
	s.check(t, "Cookie eines anderen Kontos → 400", "400",
		bert.getWithHeader(t, discordCallbackURL(fake.AuthorizeUser(annaUser), state), "Cookie", discordStateKey+cookieValue).code())
	_, state, _ = s.startDiscordLinking(t, anna)
	s.check(t, "Ohne Code → 400", "400", anna.get(t, "/account/discord/callback?state="+url.QueryEscape(state)).code())
	_, state, _ = s.startDiscordLinking(t, anna)
	s.check(t, "Unbekannter Code → 400", "400", anna.get(t, discordCallbackURL("unbekannter-code", state)).code())
	s.check(t, "… keine Verknüpfung gespeichert", "0", linkCount())
	_, state, _ = s.startDiscordLinking(t, anna)
	s.check(t, "Abgebrochen (access_denied) → /account", "303 /account",
		anna.get(t, "/account/discord/callback?error=access_denied&state="+url.QueryEscape(state)).codeAndRedirect())
	s.check(t, "… Hinweis „abgebrochen“", "1", has(anna.get(t, "/account").Body, "Verknüpfung mit Discord abgebrochen."))
	s.check(t, "… keine Verknüpfung gespeichert", "0", linkCount())

	// ---------- Rückkehr: Erfolg mit Auto-Beitritt ----------
	_, state, _ = s.startDiscordLinking(t, anna)
	successURL := discordCallbackURL(fake.AuthorizeUser(annaUser), state)
	s.check(t, "Richtiger Ablauf → /account", "303 /account", anna.get(t, successURL).codeAndRedirect())
	s.check(t, "… Verknüpfung gespeichert, auf dem Server, keine Benachrichtigungs-Zeilen (= an)",
		discordAnnaID+"|anna_dc|Anna vom Discord|true|0",
		s.queryText(t, "SELECT discord_user_id||'|'||username||'|'||display_name||'|'||is_guild_member FROM discord_links WHERE user_id=$1", annaID)+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_preferences WHERE user_id=$1", annaID))
	_, isMember := fake.GuildMember(discordGuildID, discordAnnaID)
	joinRequests := 0
	for _, request := range fake.Requests() {
		if request.Method == "PUT" && request.Path == "/api/v10/guilds/"+discordGuildID+"/members/"+discordAnnaID &&
			strings.Contains(request.Body, `"access_token":"fake-access-token-`) {
			joinRequests++
		}
	}
	s.check(t, "… Fake: PUT Mitglied mit Access-Token, Anna auf dem Server", "1|1", fmt.Sprint(joinRequests)+"|"+boolText(isMember))
	accountPage = anna.get(t, "/account").Body
	s.check(t, "… Mein Konto: Erfolg, Name, @Nutzername, auf dem Server, Schalter an", "1|1|1|1|1",
		has(accountPage, "Mit Discord verknüpft – du bist jetzt auf dem Discord-Server.")+"|"+
			has(accountPage, "<strong>Anna vom Discord</strong>")+"|"+has(accountPage, "(@anna_dc)")+"|"+
			has(accountPage, "Du bist auf dem Discord-Server.")+"|"+has(accountPage, `name="is_enabled_tournaments_discord" checked`))
	s.check(t, "Denselben state noch einmal → 400", "400", anna.get(t, successURL).code())
	s.check(t, "Access-Token nie im Log", "0", has(appLog.String(), "fake-access-token-"))

	// ---------- Discord-Konto schon vergeben ----------
	s.check(t, "Zweites Konto mit demselben Discord-Konto → 409", "409 ", s.linkDiscordAccount(t, bert, annaUser))
	s.check(t, "… Bert ohne Verknüpfung, Anna unverändert", "0|"+discordAnnaID,
		s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id=$1", bertID)+"|"+
			s.queryText(t, "SELECT discord_user_id FROM discord_links WHERE user_id=$1", annaID))

	// ---------- Mit einem anderen Discord-Konto neu verknüpfen ----------
	s.exec(t, "UPDATE discord_links SET dm_channel_id='760000000000000001', has_blocked_direct_messages=true WHERE user_id=$1", annaID)
	s.check(t, "Hinweis bei blockierten Direktnachrichten", "1", has(anna.get(t, "/account").Body, "keine Direktnachrichten vom Bot"))
	s.check(t, "Neu verknüpfen mit anderem Discord-Konto", "303 /account",
		s.linkDiscordAccount(t, anna, discordtest.OAuthUser{ID: discordAnna2ID, Username: "anna_zwei"}))
	s.check(t, "… ersetzt, DM-Kanal und Sperre zurückgesetzt, Anzeigename leer", discordAnna2ID+"|anna_zwei|||false|true",
		s.queryText(t, "SELECT discord_user_id||'|'||username||'|'||display_name||'|'||dm_channel_id||'|'||"+
			"has_blocked_direct_messages||'|'||is_guild_member FROM discord_links WHERE user_id=$1", annaID))
	accountPage = anna.get(t, "/account").Body
	s.check(t, "… Mein Konto zeigt den Nutzernamen, keinen Hinweis mehr", "1|0",
		has(accountPage, "<strong>anna_zwei</strong>")+"|"+has(accountPage, "keine Direktnachrichten vom Bot"))

	// ---------- Gebannt: Verknüpfung bleibt, Beitritt scheitert ----------
	fake.BanUser(discordGuildID, discordDoraID)
	s.check(t, "Gebanntes Discord-Konto verknüpfen → /account", "303 /account",
		s.linkDiscordAccount(t, dora, discordtest.OAuthUser{ID: discordDoraID, Username: "dora_dc"}))
	s.check(t, "… verknüpft, nicht auf dem Server", discordDoraID+"|false",
		s.queryText(t, "SELECT discord_user_id||'|'||is_guild_member FROM discord_links WHERE user_id=$1", doraID))
	accountPage = dora.get(t, "/account").Body
	s.check(t, "… Warnung und Hinweis „Erneut verknüpfen“", "1|1|1",
		has(accountPage, "der Beitritt zum Discord-Server ist fehlgeschlagen")+"|"+
			has(accountPage, "Du bist nicht auf dem Discord-Server.")+"|"+has(accountPage, "Erneut verknüpfen</button>"))
	s.check(t, "… Warnung im Log ohne Token", "1|0",
		has(appLog.String(), "adding the linked member to the discord server failed")+"|"+has(appLog.String(), "fake-access-token-"))

	// ---------- Benachrichtigungen (Thema × Kanal) ----------
	preferencesOf := func(userID string) string {
		return s.queryText(t, `SELECT coalesce(string_agg(topic||'/'||channel||'='||is_enabled, ',' ORDER BY topic, channel), '')
			FROM notification_preferences WHERE user_id=$1`, userID)
	}
	s.check(t, "Benachrichtigungen: Turniere aus, Support an (ohne HTMX) → /account", "303 /account",
		anna.post(t, "/account/notifications", formValues("is_enabled_support_discord", "on", "is_enabled_news_discord", "on",
			"is_enabled_support_email", "on")).codeAndRedirect())
	s.check(t, "… gespeichert, unbekannte Felder ignoriert", "support/discord=true,tournaments/discord=false", preferencesOf(annaID))
	accountPage = anna.get(t, "/account").Body
	s.check(t, "… Mein Konto zeigt die Einstellung, Speichern-Knopf, kein Hinweis", "1|1|1|0|1",
		has(accountPage, `name="is_enabled_support_discord" checked`)+"|"+has(accountPage, `name="is_enabled_tournaments_discord">`)+"|"+
			has(accountPage, "Benachrichtigungen gespeichert.")+"|"+has(accountPage, `href="#discord-section">Discord verknüpfen`)+"|"+
			has(accountPage, `hx-post="/account/notifications" hx-swap="none"`))
	notificationsOn := anna.postHTMX(t, "/account/notifications", formValues("is_enabled_tournaments_discord", "on", "is_enabled_support_discord", "on"))
	s.check(t, "Beide an (HTMX): Toast", "200|1", notificationsOn.code()+"|"+has(notificationsOn.header("HX-Trigger"), "toast"))
	s.check(t, "… an", "support/discord=true,tournaments/discord=true", preferencesOf(annaID))
	s.check(t, "Ohne Verknüpfung: Benachrichtigungen 404", "404|", bert.post(t, "/account/notifications", url.Values{}).code()+"|"+preferencesOf(bertID))

	// ---------- XSS in Namen von Discord ----------
	s.check(t, "Discord-Konto mit Skript im Namen verknüpfen", "303 /account",
		s.linkDiscordAccount(t, carla, discordtest.OAuthUser{ID: discordCarlaID, Username: discordXSSName, GlobalName: discordXSSName}))
	carlaAccount := carla.get(t, "/account").Body
	carlaAdmin := admin.get(t, "/admin/users/"+carlaID).Body
	s.check(t, "… Mein Konto und Nutzerverwaltung nur escaped", "1|0|1|0",
		has(carlaAccount, discordXSSEscaped)+"|"+has(carlaAccount, discordXSSName)+"|"+
			has(carlaAdmin, discordXSSEscaped)+"|"+has(carlaAdmin, discordXSSName))

	// ---------- Nutzerverwaltung ----------
	annaAdmin := admin.get(t, "/admin/users/"+annaID).Body
	s.check(t, "Admin: Karte Discord mit Name, Server ja, Knopf Lösen", "1|1|1",
		has(annaAdmin, "anna_zwei")+"|"+has(annaAdmin, "<dt>Auf dem Server</dt><dd>ja</dd>")+"|"+
			has(annaAdmin, `action="/admin/users/`+annaID+`/discord/unlink"`))
	s.check(t, "Admin: Dora nicht auf dem Server", "1", has(admin.get(t, "/admin/users/"+doraID).Body, "<dt>Auf dem Server</dt><dd>nein</dd>"))
	s.check(t, "Admin: Bert ohne Verknüpfung ohne Karte", "0", has(admin.get(t, "/admin/users/"+bertID).Body, "/discord/unlink"))
	s.check(t, "Orga (ohne discord.manage): kein Knopf", "0", has(orga.get(t, "/admin/users/"+annaID).Body, "/discord/unlink"))

	// ---------- Ablehnungen mit Text und Cookie ----------
	s.checkDiscordLinkRefusals(t, bert, admin, bertID, discordtest.OAuthUser{ID: discordAnna2ID, Username: "anna_zwei"})

	// ---------- Übernahme ----------
	s.check(t, "Admin übernimmt Anna", "/", admin.postHTMX(t, "/admin/users/"+annaID+"/impersonate", nil).header("HX-Redirect"))
	impersonatedPage := admin.get(t, "/account").Body
	s.check(t, "… Abschnitt zeigt Sperre statt Knöpfen", "1|0|0",
		has(impersonatedPage, "Verknüpfen und Lösen sind während einer Übernahme gesperrt.")+"|"+
			has(impersonatedPage, `action="/account/discord/connect"`)+"|"+has(impersonatedPage, `action="/account/discord/unlink"`))
	s.check(t, "… Verknüpfen 403", "403", admin.post(t, "/account/discord/connect", nil).code())
	s.check(t, "… Rückkehr 403", "403", admin.get(t, discordCallbackURL(fake.AuthorizeUser(annaUser), "egal")).code())
	s.check(t, "… Lösen 403", "403", admin.post(t, "/account/discord/unlink", nil).code())
	s.checkDiscordLinkingDuringTakeover(t, admin, annaID)
	s.check(t, "… Verknüpfung unverändert", discordAnna2ID, s.queryText(t, "SELECT discord_user_id FROM discord_links WHERE user_id=$1", annaID))
	s.check(t, "Übernahme beenden", "303 /admin/users/"+annaID, admin.post(t, "/impersonation/end", nil).codeAndRedirect())

	// ---------- Lösen ----------
	s.check(t, "Eigene Verknüpfung lösen (HTMX) → /account", "/account", anna.postHTMX(t, "/account/discord/unlink", nil).header("HX-Redirect"))
	s.check(t, "… im Log, wer es war", "1", has(appLog.String(), `msg="discord link removed" user_id=`+annaID+" by="+annaID+"\n"))
	s.check(t, "… Zeile weg, Knopf wieder da", "0|1",
		s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id=$1", annaID)+"|"+
			has(anna.get(t, "/account").Body, "Mit Discord verknüpfen</button>"))
	s.check(t, "… noch einmal lösen 404", "404", anna.post(t, "/account/discord/unlink", nil).code())

	doraUnlinkPath := "/admin/users/" + doraID + "/discord/unlink"
	s.check(t, "Anonym: fremde Verknüpfung lösen → Login", "/login?return_to=%2F", anonymous.post(t, doraUnlinkPath, nil).redirectURL())
	s.check(t, "Teilnehmer: fremde Verknüpfung lösen 403", "403", bert.postHTMX(t, doraUnlinkPath, nil).code())
	s.check(t, "Orga: fremde Verknüpfung lösen 403", "403", orga.postHTMX(t, doraUnlinkPath, nil).code())
	s.check(t, "… Dora noch verknüpft", "1", s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id=$1", doraID))
	s.check(t, "Admin: unbekanntes Konto 404", "404", admin.postHTMX(t, "/admin/users/999999/discord/unlink", nil).code())
	s.check(t, "Admin: Konto ohne Verknüpfung 404", "404", admin.postHTMX(t, "/admin/users/"+bertID+"/discord/unlink", nil).code())
	s.check(t, "Admin löst Doras Verknüpfung → Nutzer-Seite", "/admin/users/"+doraID,
		admin.postHTMX(t, doraUnlinkPath, nil).header("HX-Redirect"))
	s.check(t, "… Zeile weg", "0", s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id=$1", doraID))

	// ---------- Konto löschen löscht die Verknüpfung ----------
	s.check(t, "Carla löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+carlaID).header("HX-Redirect"))
	s.check(t, "… Verknüpfung mitgelöscht", "0", s.queryText(t, "SELECT count(*) FROM discord_links WHERE discord_user_id=$1", discordCarlaID))

	// ---------- Ausschalten ----------
	s.check(t, "Anbindung wieder ausschalten", "303 /admin/settings/discord", admin.post(t, "/admin/settings/discord/activation", url.Values{}).codeAndRedirect())
	s.check(t, "… kein Abschnitt mehr", "0", has(anna.get(t, "/account").Body, `id="discord-section"`))
}

// ---------- Rollen-Zuordnung ----------

// Discord-Rollen für den Bereich Rollen-Zuordnung auf dem Server aus testDiscord. Die Bot-Rolle
// (discordBotRoleID, Position 5) wird hier zur verwalteten Rolle der Integration.
const (
	discordLowRoleID     = "720000000000000002" // unter dem Bot
	discordHighRoleID    = "720000000000000003" // über dem Bot
	discordAdminRoleID   = "720000000000000004" // mit Administrator-Recht
	discordXSSRoleID     = "720000000000000005" // heißt wie ein Skript
	discordUnknownRoleID = "729999999999999999"
	discordLowRoleName   = "Spieler (Discord)"
	discordHighRoleName  = "Über dem Bot"
)

// testDiscordRoleMapping prüft Schritt 6 unter Admin → Discord: Rechte, Auswahl ohne @everyone und
// verwaltete Rollen, Speichern mit Feldfehlern, Warnungen, Prüflisten-Punkt role_hierarchy,
// „In Discord anlegen“, XSS in Rollennamen von Discord und das Löschen einer Respawn-Rolle.
// Baut auf testDiscord auf; am Ende zeigen Orga und Teilnehmer auf Discord-Rollen (Teil 3b
// baut darauf auf).
func (s *suite) testDiscordRoleMapping(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.discordFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	s.check(t, "Server aus testDiscord gespeichert", discordGuildID, s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1"))
	administratorRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Administrator'")
	requireID(t, "administratorRoleID", administratorRoleID)
	orgaRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Orga'")
	requireID(t, "orgaRoleID", orgaRoleID)
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	requireID(t, "participantRoleID", participantRoleID)
	field := func(roleID string) string { return "discord_role_id_" + roleID }
	mappingRows := func() string {
		return s.queryText(t, "SELECT coalesce(string_agg(role_id||'='||discord_role_id, ',' ORDER BY role_id), '') FROM discord_role_mappings")
	}

	// Fake vorbereiten: Rollen unter und über dem Bot, mit Administrator-Recht, mit Skript im
	// Namen; die Bot-Rolle gehört der Integration (managed)
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordBotRoleID, Name: "RespawnBot", Position: 5, Permissions: 402672641, IsManaged: true})
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordLowRoleID, Name: discordLowRoleName, Position: 2})
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordHighRoleID, Name: discordHighRoleName, Position: 8})
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordAdminRoleID, Name: "Discord-Admins", Position: 3, Permissions: 1 << 3})
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordXSSRoleID, Name: discordXSSName, Position: 1})

	// ---------- Zugriff ----------
	createPath := "/admin/settings/discord/roles/" + orgaRoleID + "/create"
	for _, path := range []string{"/admin/settings/discord/roles", createPath} {
		form := formValues(field(orgaRoleID), discordLowRoleID)
		s.check(t, "Anonym: POST "+path+" → Login", "/login?return_to=%2F", anonymous.post(t, path, form).redirectURL())
		s.check(t, "Orga: POST "+path+" verboten", "403", orga.postHTMX(t, path, form).code())
	}
	s.check(t, "… nichts gespeichert, keine Rolle in Discord angelegt", "|0",
		mappingRows()+"|"+boolText(slices.ContainsFunc(fake.GuildRoles(discordGuildID), func(role discordtest.Role) bool { return role.Name == "Orga" })))

	// ---------- Seite ----------
	page := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Schritt 6 mit je einer Auswahl pro Respawn-Rolle", "1|"+s.queryText(t, "SELECT count(*) FROM roles"),
		has(page, `id="discord-step-roles"`)+"|"+countLines(page, `name="discord_role_id_`))
	s.check(t, "… Aktivieren ist jetzt Schritt 7", "1", has(page, `<span class="discord-step__number">7</span> Aktivieren`))
	s.check(t, "… angebotene Rollen; verwaltete Bot-Rolle und @everyone nicht", "1|1|0|0",
		has(page, `<option value="`+discordLowRoleID+`">`+discordLowRoleName)+"|"+has(page, `<option value="`+discordHighRoleID+`">`)+"|"+
			has(page, `<option value="`+discordBotRoleID+`"`)+"|"+has(page, ">@everyone</option>"))
	s.check(t, "… Rollenname von Discord nur escaped", "1|0",
		has(page, `<option value="`+discordXSSRoleID+`">`+discordXSSEscaped+"</option>")+"|"+has(page, discordXSSName))
	s.check(t, "… ohne Zuordnung je Zeile „In Discord anlegen“", "1|"+s.queryText(t, "SELECT count(*) FROM roles"),
		has(page, `hx-post="`+createPath+`"`)+"|"+countLines(page, ">In Discord anlegen</button>"))

	// ---------- Speichern: Fehler ----------
	for _, invalid := range []struct{ name, discordRoleID string }{
		{"unbekannte Discord-Rolle", discordUnknownRoleID}, {"@everyone", discordGuildID},
		{"verwaltete Bot-Rolle", discordBotRoleID}, {"keine Snowflake", "abc"},
	} {
		response := admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), invalid.discordRoleID, field(participantRoleID), discordLowRoleID))
		s.check(t, "Speichern mit "+invalid.name+": Feldfehler als Fragment", "200|1|1|0",
			response.code()+"|"+has(response.Body, "Diese Discord-Rolle gibt es auf dem Server nicht")+"|"+
				has(response.Body, `class="discord-role has-error"`)+"|"+has(response.Body, `class="area-nav"`))
	}
	fullPage := admin.post(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordUnknownRoleID))
	s.check(t, "… ohne HTMX: 422 mit ganzer Seite", "422|1", fullPage.code()+"|"+has(fullPage.Body, `class="area-nav"`))
	s.check(t, "… nichts gespeichert", "", mappingRows())

	// ---------- Speichern: Erfolg ----------
	s.check(t, "Feld einer unbekannten Respawn-Rolle wird ignoriert", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field("999999"), discordLowRoleID, field(participantRoleID), " "+discordLowRoleID+" ")).header("HX-Redirect"))
	s.check(t, "… nur Teilnehmer gespeichert", participantRoleID+"="+discordLowRoleID, mappingRows())
	s.check(t, "Zuordnung speichern (ohne HTMX)", "303 /admin/settings/discord",
		admin.post(t, "/admin/settings/discord/roles", formValues(field(administratorRoleID), discordAdminRoleID, field(orgaRoleID), discordHighRoleID,
			field(participantRoleID), discordLowRoleID)).codeAndRedirect())
	s.check(t, "… drei Zeilen", administratorRoleID+"="+discordAdminRoleID+","+orgaRoleID+"="+discordHighRoleID+","+participantRoleID+"="+discordLowRoleID,
		mappingRows())
	s.check(t, "… Meldung", "1", has(admin.get(t, "/admin/settings/discord").Body, "Rollen-Zuordnung gespeichert."))
	s.check(t, "… im Log: wer, und welche Rolle auf welche zeigt", "1", hasRegexp(appLog.String(),
		`(?m)msg="discord role mapping saved" by=`+s.chefID+` mappings=.*RoleID:`+orgaRoleID+` DiscordRoleID:`+discordHighRoleID))

	// ---------- Verwaltungsrechte nur für Administratoren ----------
	// Wer nur admin.access + discord.manage hat, darf keine Discord-Rolle mit Verwaltungsrechten
	// neu zuordnen (sonst würde die eigene Respawn-Rolle in Discord zum Administrator); eine
	// bestehende Zuordnung des Administrators bleibt beim Speichern erhalten.
	s.registerPlayer(t, "DiscordVerwalter", "discordverwalter@example.org")
	discordManagerRoleID := s.queryText(t, "INSERT INTO roles (name) VALUES ('Discord-Verwaltung') RETURNING id")
	requireID(t, "discordManagerRoleID", discordManagerRoleID)
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'admin.access'), ($1, 'discord.manage')", discordManagerRoleID)
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT id, $1 FROM users WHERE email='discordverwalter@example.org'", discordManagerRoleID)
	discordManager := s.loginPlayer(t, "discordverwalter@example.org")
	storedMappings := mappingRows()
	page = discordManager.get(t, "/admin/settings/discord").Body
	s.check(t, "Discord-Verwaltung: Hinweis, Verwaltungsrolle gesperrt, gespeicherte Wahl bleibt wählbar", "1|1|1",
		has(page, "Discord-Rollen mit Verwaltungsrechten dürfen nur Administratoren neu zuordnen")+"|"+
			has(page, `<option value="`+discordAdminRoleID+`" disabled>Discord-Admins (nur Administratoren)</option>`)+"|"+
			has(page, `<option value="`+discordAdminRoleID+`" selected>Discord-Admins (nur Administratoren)</option>`))
	s.check(t, "Administrator: kein Hinweis, nichts gesperrt", "0|0",
		has(admin.get(t, "/admin/settings/discord").Body, "nur Administratoren neu zuordnen")+"|"+has(admin.get(t, "/admin/settings/discord").Body, "(nur Administratoren)"))
	restricted := discordManager.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordAdminRoleID))
	s.check(t, "… Orga auf Verwaltungsrolle legen → 403 mit Meldung", "403|1",
		restricted.code()+"|"+has(restricted.Body, "Discord-Rollen mit Verwaltungsrechten dürfen nur Administratoren zuordnen."))
	s.check(t, "… ohne HTMX ebenso 403", "403", discordManager.post(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordAdminRoleID)).code())
	s.check(t, "… nichts gespeichert", storedMappings, mappingRows())
	s.check(t, "… bestehende Zuordnung behalten und speichern geht", "/admin/settings/discord|"+storedMappings,
		discordManager.postHTMX(t, "/admin/settings/discord/roles", formValues(field(administratorRoleID), discordAdminRoleID, field(orgaRoleID), discordHighRoleID,
			field(participantRoleID), discordLowRoleID)).header("HX-Redirect")+"|"+mappingRows())
	s.checkAdministrativeDiscordRights(t, discordManager, orgaRoleID, discordHighRoleID, mappingRows)
	s.exec(t, "DELETE FROM roles WHERE id=$1", discordManagerRoleID)

	// ---------- Warnungen und Prüfliste ----------
	page = admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Warnung „über der Bot-Rolle“ und „Verwaltungsrechte“ je einmal, gewählte Rollen vorausgewählt", "1|1|1|1",
		countLines(page, "Steht über der Bot-Rolle")+"|"+countLines(page, "Rolle mit Verwaltungsrechten")+"|"+
			has(page, `<option value="`+discordHighRoleID+`" selected>`)+"|"+has(page, `<option value="`+discordAdminRoleID+`" selected>`))
	checks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste: role_hierarchy fehlgeschlagen mit Rollennamen", "1|1|1",
		has(checks, "Bot-Rolle über den zugeordneten Rollen")+"|"+has(checks, "„"+discordHighRoleName+"“")+"|"+
			countLines(checks, "discord-check--failed"))
	fake.SetRolePosition(discordGuildID, discordBotRoleID, 9)
	checks = admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "… Bot-Rolle nach oben gezogen: in Ordnung", "0|0|8",
		countLines(checks, "discord-check--failed")+"|"+has(checks, discordHighRoleName)+"|"+countLines(checks, "discord-check--ok"))
	s.check(t, "… Seite ohne Warnung „über der Bot-Rolle“", "0", has(admin.get(t, "/admin/settings/discord").Body, "Steht über der Bot-Rolle"))

	// ---------- Neu zuordnen ----------
	s.check(t, "Neu zuordnen: Admin aus, Orga auf dieselbe Rolle wie Teilnehmer", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(administratorRoleID), "", field(orgaRoleID), discordLowRoleID,
			field(participantRoleID), discordLowRoleID)).header("HX-Redirect"))
	s.check(t, "… zwei Zeilen auf dieselbe Discord-Rolle", orgaRoleID+"="+discordLowRoleID+","+participantRoleID+"="+discordLowRoleID, mappingRows())
	s.check(t, "Fehlendes Feld behält die gespeicherte Zuordnung", "/admin/settings/discord|"+orgaRoleID+"="+discordLowRoleID+","+participantRoleID+"="+discordLowRoleID,
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(participantRoleID), discordLowRoleID)).header("HX-Redirect")+"|"+mappingRows())

	// ---------- In Discord anlegen ----------
	s.check(t, "Orga zugeordnet: anlegen → 409", "409", admin.postHTMX(t, createPath, nil).code())
	s.check(t, "Orga auf „nicht übertragen“", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), "")).header("HX-Redirect"))
	s.check(t, "Unbekannte Respawn-Rolle → 404", "404|404",
		admin.postHTMX(t, "/admin/settings/discord/roles/999999/create", nil).code()+"|"+admin.postHTMX(t, "/admin/settings/discord/roles/abc/create", nil).code())
	fake.RateLimitNextRequest(time.Minute)
	limited := admin.postHTMX(t, createPath, nil)
	s.check(t, "Anlegen bei Discord-Ausfall (429, langes retry_after) → 503 mit Meldung", "503|1",
		limited.code()+"|"+has(limited.Body, "Discord ist gerade nicht erreichbar"))
	storedBeforeOutage := mappingRows()
	fake.RateLimitNextRequest(time.Minute)
	limited = admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordLowRoleID))
	s.check(t, "Speichern bei Discord-Ausfall → 503 mit Meldung, nichts gespeichert", "503|1|"+storedBeforeOutage,
		limited.code()+"|"+has(limited.Body, "Discord ist gerade nicht erreichbar")+"|"+mappingRows())
	s.check(t, "… keine Zuordnung für Orga gespeichert", "0",
		s.queryText(t, "SELECT count(*) FROM discord_role_mappings WHERE role_id=$1", orgaRoleID))
	s.check(t, "Rolle „Orga“ in Discord anlegen", "/admin/settings/discord", admin.postHTMX(t, createPath, nil).header("HX-Redirect"))
	createdOrgaRoleID, createdOrgaPosition := "", -1
	for _, role := range fake.GuildRoles(discordGuildID) {
		if role.Name == "Orga" {
			createdOrgaRoleID, createdOrgaPosition = role.ID, role.Position
		}
	}
	s.check(t, "… beim Fake an Position 1, Zuordnung zeigt darauf", "1|"+orgaRoleID+"="+createdOrgaRoleID+","+participantRoleID+"="+discordLowRoleID,
		fmt.Sprint(createdOrgaPosition)+"|"+mappingRows())
	createRequests := 0
	for _, request := range fake.Requests() {
		if request.Method == "POST" && request.Path == "/api/v10/guilds/"+discordGuildID+"/roles" {
			createRequests++
			s.check(t, "… Anfrage ohne Rechte, nicht erwähnbar", `{"mentionable":false,"name":"Orga","permissions":"0"}`, request.Body)
		}
	}
	orgaRolesAtFake := 0
	for _, role := range fake.GuildRoles(discordGuildID) {
		if role.Name == "Orga" {
			orgaRolesAtFake++
		}
	}
	s.check(t, "… zwei Anfragen (eine am Rate-Limit gescheitert), genau eine Rolle angelegt", "2|1",
		fmt.Sprint(createRequests)+"|"+fmt.Sprint(orgaRolesAtFake))
	s.check(t, "… Meldung mit Rollenname", "1", has(admin.get(t, "/admin/settings/discord").Body, "Discord-Rolle „Orga“ angelegt und zugeordnet."))
	s.check(t, "… im Log: wer sie angelegt hat", "1",
		has(appLog.String(), `msg="discord role created" by=`+s.chefID+" role_id="+orgaRoleID+" discord_role_id="+createdOrgaRoleID))

	// Die Respawn-Rolle wird gelöscht, während Discord ihre Rolle anlegt: 404 wie bei einer unbekannten. Die Rolle in
	// Discord bleibt stehen, der Bot löscht keine; das Log nennt sie
	mappingsBefore, guildRolesBefore := mappingRows(), fake.GuildRoles(discordGuildID)
	vanishingRoleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('DiscordVerschwindet') RETURNING id")
	vanished := s.duringDeletion(t, deleteRoleSQL, vanishingRoleID, lockSide{"Rolle in Discord anlegen", func(context.Context) string {
		return codeAndError(admin.postHTMX(t, fmt.Sprintf("/admin/settings/discord/roles/%d/create", vanishingRoleID), nil))
	}})
	s.check(t, "In Discord anlegen, während die Rolle gelöscht wird", "404 Diese Rolle gibt es nicht (mehr).", vanished)
	s.check(t, "… keine Zuordnung, Hinweis im Log", mappingsBefore+"|1", mappingRows()+"|"+
		boolText(strings.Contains(appLog.String(), fmt.Sprintf("delete it in discord by hand\" role_id=%d discord_role_id=", vanishingRoleID))))
	// Eine neue Rolle schiebt die anderen nach oben; der Rollenabgleich danach rechnet mit den alten Plätzen
	for _, role := range guildRolesBefore {
		fake.SetRolePosition(discordGuildID, role.ID, role.Position)
	}

	// ---------- Respawn-Rolle löschen löscht die Zuordnung ----------
	s.check(t, "Rolle anlegen", "303", admin.post(t, "/admin/roles", formValues("name", "DiscordWegwerfRolle", "color", "#336699")).code())
	throwawayRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='DiscordWegwerfRolle'")
	requireID(t, "throwawayRoleID", throwawayRoleID)
	s.check(t, "… zuordnen", "/admin/settings/discord|1",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(throwawayRoleID), discordLowRoleID)).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT count(*) FROM discord_role_mappings WHERE role_id=$1", throwawayRoleID))
	s.check(t, "… Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+throwawayRoleID).header("HX-Redirect"))
	s.check(t, "… Zuordnung mitgelöscht, die anderen bleiben", orgaRoleID+"="+createdOrgaRoleID+","+participantRoleID+"="+discordLowRoleID, mappingRows())
}

// ---------- Rollen und Nicknames (discordsync) ----------

// Discord-Konten und -Rollen für den Bereich Rollen-Abgleich (eindeutige IDs, nur hier benutzt).
// discordGuildOwnerID ist der Eigentümer des Servers aus testDiscord.
const (
	discordSyncPiaID        = "751000000000000001"
	discordSyncLongID       = "751000000000000002"
	discordSyncDeletedID    = "751000000000000003"
	discordGuildOwnerID     = "740000000000000001"
	discordSyncNewRoleID    = "721000000000000001" // neue Discord-Rolle für „Teilnehmer“
	discordSyncSoleRoleID   = "721000000000000002" // nur von einer Wegwerf-Rolle benutzt
	discordSyncCreatedOrga  = "800000000000000001" // von „In Discord anlegen“ in testDiscordRoleMapping
	discordSyncLongNickname = "DcSync Überlanger Nickname mit sehr vielen Zeichen"
)

// testDiscordRoleSync prüft den Abgleich von Rollen und Nicknames Respawn → Discord gegen den
// Fake: Verknüpfen, Rollen und Sperre in der Nutzerverwaltung, Nickname unter Mein Konto, voller
// Lauf (fremde Rollen bleiben, unverknüpfte Mitglieder verlieren zugeordnete Rollen, Bot bleibt),
// Nickname-Schalter, Lösen und Löschen, Neu zuordnen, Respawn-Rolle löschen, Rolle über dem Bot,
// Server-Eigentümer, „Jetzt abgleichen“ mit Rechten, is_guild_member und ausgeschaltete Anbindung.
// Baut auf testDiscordRoleMapping auf (Orga und Teilnehmer zugeordnet, Anbindung aus).
func (s *suite) testDiscordRoleSync(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.discordFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	orgaRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Orga'")
	requireID(t, "orgaRoleID", orgaRoleID)
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	requireID(t, "participantRoleID", participantRoleID)
	s.check(t, "Zuordnung aus testDiscordRoleMapping", orgaRoleID+"="+discordSyncCreatedOrga+","+participantRoleID+"="+discordLowRoleID,
		s.queryText(t, "SELECT coalesce(string_agg(role_id||'='||discord_role_id, ',' ORDER BY role_id), '') FROM discord_role_mappings"))
	field := func(roleID string) string { return "discord_role_id_" + roleID }
	// fakeMember liefert „Rollen (sortiert)|Nickname“ eines Mitglieds beim Fake, „-“ ohne Mitglied
	fakeMember := func(discordUserID string) string {
		member, isMember := fake.GuildMember(discordGuildID, discordUserID)
		if !isMember {
			return "-"
		}
		roleIDs := slices.Clone(member.RoleIDs)
		slices.Sort(roleIDs)
		return strings.Join(roleIDs, ",") + "|" + member.Nick
	}
	sortedRoles := func(roleIDs ...string) string {
		slices.Sort(roleIDs)
		return strings.Join(roleIDs, ",")
	}
	fullRun := func() { s.application.SynchronizeDiscordMembers(ctx, s.appLogger) }
	// userForm ist das Formular der Nutzerverwaltung mit Rollen und Status
	userForm := func(nickname, email string, isActive bool, roleIDs ...string) url.Values {
		form := profileForm(nickname, email)
		if isActive {
			form.Set("is_active", "on")
		}
		for _, roleID := range roleIDs {
			form.Add("roles", roleID)
		}
		return form
	}

	// ---------- Anbindung aus: kein Abgleich, keine Karte ----------
	s.check(t, "Aus: „Jetzt abgleichen“ → 409", "409", admin.postHTMX(t, "/admin/settings/discord/sync", nil).code())
	s.check(t, "Aus: keine Karte „Abgleich“", "0", has(admin.get(t, "/admin/settings/discord").Body, `id="discord-sync"`))

	// ---------- Einschalten: voller Lauf, Karte mit letztem Lauf ----------
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	page := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Karte „Abgleich“ mit Knopf und letztem Lauf", "1|1|1|1",
		has(page, `id="discord-sync"`)+"|"+has(page, `hx-post="/admin/settings/discord/sync"`)+"|"+has(page, "Letzter Lauf:")+"|"+
			has(page, "<dt>Mitglieder geprüft</dt>"))
	s.check(t, "Bot behält seine Rolle", discordBotRoleID+"|", fakeMember(discordtest.DefaultApplicationID))

	// ---------- „Jetzt abgleichen“: Rechte ----------
	s.check(t, "Anonym: Abgleich → Login", "/login?return_to=%2F", anonymous.post(t, "/admin/settings/discord/sync", nil).redirectURL())
	s.check(t, "Orga: Abgleich verboten", "403", orga.postHTMX(t, "/admin/settings/discord/sync", nil).code())
	syncNow := admin.postHTMX(t, "/admin/settings/discord/sync", nil)
	s.check(t, "Admin (HTMX): Bericht als Fragment", "200|1|1|0",
		syncNow.code()+"|"+has(syncNow.Body, `id="discord-sync-report"`)+"|"+has(syncNow.Body, "<dt>Rollen vergeben</dt>")+"|"+
			has(syncNow.Body, `class="area-nav"`))
	s.check(t, "… im Log: wer ihn gestartet hat", "1", has(appLog.String(), `msg="discord sync started by hand" by=`+s.chefID+"\n"))
	s.check(t, "Admin ohne HTMX: Weiterleitung mit Meldung", "303 /admin/settings/discord|1",
		admin.post(t, "/admin/settings/discord/sync", nil).codeAndRedirect()+"|"+has(admin.get(t, "/admin/settings/discord").Body, "Abgleich beendet:"))

	// ---------- Verknüpfen: Rolle und Nickname ----------
	pia, _ := s.registerLocally(t, "DcSyncPia", "dc-sync-pia@example.org")
	piaID := s.queryText(t, "SELECT id FROM users WHERE email='dc-sync-pia@example.org'")
	requireID(t, "piaID", piaID)
	s.check(t, "Pia hat nur die Rolle Teilnehmer", participantRoleID,
		s.queryText(t, "SELECT string_agg(role_id::text, ',') FROM user_roles WHERE user_id=$1", piaID))
	s.check(t, "Pia verknüpfen", "303 /account", s.linkDiscordAccount(t, pia, discordtest.OAuthUser{ID: discordSyncPiaID, Username: "pia_dc"}))
	s.check(t, "… Teilnehmer-Rolle und Nickname beim Fake", discordLowRoleID+"|DcSyncPia", fakeMember(discordSyncPiaID))

	long, _ := s.registerLocally(t, discordSyncLongNickname, "dc-sync-lang@example.org")
	longID := s.queryText(t, "SELECT id FROM users WHERE email='dc-sync-lang@example.org'")
	requireID(t, "longID", longID)
	s.check(t, "Langen Nickname verknüpfen", "303 /account", s.linkDiscordAccount(t, long, discordtest.OAuthUser{ID: discordSyncLongID, Username: "lang_dc"}))
	s.check(t, "… Nickname auf 32 Zeichen gekürzt", discordLowRoleID+"|"+string([]rune(discordSyncLongNickname)[:32]), fakeMember(discordSyncLongID))

	// ---------- Rollen in der Nutzerverwaltung ----------
	piaPath := "/admin/users/" + piaID
	s.check(t, "Admin gibt Pia „Orga“", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID, orgaRoleID)).code())
	s.check(t, "… Orga-Rolle beim Fake", sortedRoles(discordLowRoleID, discordSyncCreatedOrga)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	s.check(t, "Admin nimmt „Orga“ wieder weg", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID)).code())
	s.check(t, "… Orga-Rolle entfernt", discordLowRoleID+"|DcSyncPia", fakeMember(discordSyncPiaID))

	// ---------- Sperren und Entsperren ----------
	s.check(t, "Pia sperren", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", false, participantRoleID)).code())
	s.check(t, "… zugeordnete Rollen weg, Nickname zurückgesetzt", "|", fakeMember(discordSyncPiaID))
	s.check(t, "Pia entsperren", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID)).code())
	s.check(t, "… wieder da", discordLowRoleID+"|DcSyncPia", fakeMember(discordSyncPiaID))

	// ---------- Nickname unter Mein Konto ----------
	s.check(t, "Nickname ändern", "200", long.postHTMX(t, "/account/profile", profileForm("DcSyncKurz", "dc-sync-lang@example.org")).code())
	s.check(t, "… beim Fake geändert", discordLowRoleID+"|DcSyncKurz", fakeMember(discordSyncLongID))

	// ---------- Voller Lauf ----------
	fake.SetMemberRoles(discordGuildID, discordSyncPiaID, []string{discordXSSRoleID}) // Teilnehmer-Rolle von Hand weg, fremde dazu
	fake.SetMemberRoles(discordGuildID, discordAnnaID, []string{discordLowRoleID, discordAdminRoleID})
	fullRun()
	s.check(t, "Voller Lauf: Pias Rolle zurück, fremde Rolle bleibt", sortedRoles(discordLowRoleID, discordXSSRoleID)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	s.check(t, "… unverknüpftes Mitglied verliert die zugeordnete Rolle, fremde bleibt", discordAdminRoleID+"|", fakeMember(discordAnnaID))
	s.check(t, "… Bot unverändert", discordBotRoleID+"|", fakeMember(discordtest.DefaultApplicationID))
	run := admin.postHTMX(t, "/admin/settings/discord/sync", nil).Body
	s.check(t, "… danach nichts mehr zu tun, keine Probleme", "1|1|0",
		has(run, "<dt>Rollen vergeben</dt><dd>0</dd>")+"|"+has(run, "<dt>Rollen entfernt</dt><dd>0</dd>")+"|"+has(run, "Probleme"))

	// ---------- Nickname-Schalter ----------
	options := func(isNicknameSyncEnabled bool) url.Values {
		form := formValues("announcement_channel_id", discordTextChannelID, "notifies_next_match", "on")
		if isNicknameSyncEnabled {
			form.Set("is_nickname_sync_enabled", "on")
		}
		return form
	}
	s.check(t, "Nickname übernehmen aus", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/options", options(false)).header("HX-Redirect"))
	long.postHTMX(t, "/account/profile", profileForm("DcSyncNeu", "dc-sync-lang@example.org"))
	fullRun()
	s.check(t, "… Nickname bleibt beim Fake", discordLowRoleID+"|DcSyncKurz", fakeMember(discordSyncLongID))
	s.check(t, "Nickname übernehmen an: voller Lauf übernimmt ihn", "/admin/settings/discord|"+discordLowRoleID+"|DcSyncNeu",
		admin.postHTMX(t, "/admin/settings/discord/options", options(true)).header("HX-Redirect")+"|"+fakeMember(discordSyncLongID))

	// ---------- Lösen und Löschen ----------
	// Lösen, während ein voller Lauf beim Abruf der Mitglieder hängt: Die Anfrage wartet nicht
	// auf den Lauf, der Lauf holt das Aufräumen am Ende nach. Ohne das bliebe der Nickname
	// stehen – der volle Lauf fasst Nicknames unverknüpfter Mitglieder nicht an (Regel 3).
	listReached, releaseList := fake.HoldRequests("GET", "/guilds/"+discordGuildID+"/members")
	safetyRelease := time.AfterFunc(30*time.Second, releaseList)
	fullRunDone := make(chan struct{})
	go func() {
		defer close(fullRunDone)
		fullRun()
	}()
	<-listReached
	unlinkedAt := time.Now()
	s.check(t, "Langes Konto löst die Verknüpfung, während der volle Lauf hängt", "/account",
		long.postHTMX(t, "/account/discord/unlink", nil).header("HX-Redirect"))
	s.check(t, "… Lösen wartet nicht auf den Lauf", "true", fmt.Sprint(time.Since(unlinkedAt) < 10*time.Second))
	s.check(t, "… beim Fake noch unverändert", discordLowRoleID+"|DcSyncNeu", fakeMember(discordSyncLongID))
	releaseList()
	safetyRelease.Stop()
	<-fullRunDone
	s.check(t, "… nach dem Lauf: Rollen weg, Nickname zurückgesetzt", "|", fakeMember(discordSyncLongID))
	deleted, _ := s.registerLocally(t, "DcSyncWeg", "dc-sync-weg@example.org")
	deletedID := s.queryText(t, "SELECT id FROM users WHERE email='dc-sync-weg@example.org'")
	requireID(t, "deletedID", deletedID)
	s.check(t, "Wegwerf-Konto verknüpfen", "303 /account", s.linkDiscordAccount(t, deleted, discordtest.OAuthUser{ID: discordSyncDeletedID, Username: "weg_dc"}))
	s.check(t, "… mit Rolle", discordLowRoleID+"|DcSyncWeg", fakeMember(discordSyncDeletedID))
	s.check(t, "Konto löschen", "/admin/users", admin.deleteHTMX(t, "/admin/users/"+deletedID).header("HX-Redirect"))
	s.check(t, "… Rollen und Nickname beim Fake weg", "|", fakeMember(discordSyncDeletedID))

	// ---------- Neu zuordnen ----------
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordSyncNewRoleID, Name: "Teilnehmer (neu)", Position: 4})
	fake.SetMemberRoles(discordGuildID, discordCarlaID, []string{discordLowRoleID}) // unverknüpft, alte Rolle von Hand
	s.check(t, "Teilnehmer auf neue Discord-Rolle", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(participantRoleID), discordSyncNewRoleID)).header("HX-Redirect"))
	s.check(t, "… Pia: alte Rolle weg, neue da, fremde bleibt", sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	s.check(t, "… alte Rolle auch beim unverknüpften Mitglied weg", "|", fakeMember(discordCarlaID))

	// ---------- Respawn-Rolle löschen ----------
	for _, roleName := range []string{"DcSyncEigeneRolle", "DcSyncGeteilteRolle"} {
		s.check(t, "Rolle "+roleName+" anlegen", "303", admin.post(t, "/admin/roles", formValues("name", roleName, "color", "#336699")).code())
	}
	soleRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='DcSyncEigeneRolle'")
	requireID(t, "soleRoleID", soleRoleID)
	sharedRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='DcSyncGeteilteRolle'")
	requireID(t, "sharedRoleID", sharedRoleID)
	fake.AddRole(discordGuildID, discordtest.Role{ID: discordSyncSoleRoleID, Name: "Nur eine Rolle", Position: 2})
	s.check(t, "Zuordnen: eigene Discord-Rolle und dieselbe wie Orga", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(soleRoleID), discordSyncSoleRoleID, field(sharedRoleID), discordSyncCreatedOrga)).header("HX-Redirect"))
	s.check(t, "Pia bekommt beide Rollen", "303",
		admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID, soleRoleID, sharedRoleID)).code())
	s.check(t, "… beim Fake", sortedRoles(discordSyncNewRoleID, discordXSSRoleID, discordSyncSoleRoleID, discordSyncCreatedOrga)+"|DcSyncPia",
		fakeMember(discordSyncPiaID))
	s.check(t, "Rolle mit eigener Discord-Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+soleRoleID).header("HX-Redirect"))
	s.check(t, "… Discord-Rolle bei allen weg", sortedRoles(discordSyncNewRoleID, discordXSSRoleID, discordSyncCreatedOrga)+"|DcSyncPia",
		fakeMember(discordSyncPiaID))
	s.check(t, "Rolle mit geteilter Discord-Rolle löschen", "/admin/roles", admin.deleteHTMX(t, "/admin/roles/"+sharedRoleID).header("HX-Redirect"))
	s.check(t, "… Pia (nicht Orga) verliert sie, Zuordnung von Orga bleibt", sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia|1",
		fakeMember(discordSyncPiaID)+"|"+s.queryText(t, "SELECT count(*) FROM discord_role_mappings WHERE discord_role_id=$1", discordSyncCreatedOrga))

	// ---------- Rolle über dem Bot ----------
	fake.SetRolePosition(discordGuildID, discordHighRoleID, 10)
	s.check(t, "Pia wird Orga", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID, orgaRoleID)).code())
	s.check(t, "Orga auf die Rolle über dem Bot", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordHighRoleID)).header("HX-Redirect"))
	fake.SetMemberRoles(discordGuildID, discordSyncPiaID, []string{discordXSSRoleID}) // Teilnehmer-Rolle von Hand weg
	fullRun()
	s.check(t, "Voller Lauf: Pia bekommt die Teilnehmer-Rolle trotzdem, nicht die über dem Bot",
		sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	page = admin.get(t, "/admin/settings/discord").Body
	s.check(t, "… Problem auf der Seite", "1|1",
		has(page, "Probleme</h3>")+"|"+has(page, "Rolle „"+discordHighRoleName+"“ für @pia_dc nicht gesetzt"))
	s.check(t, "… Bot-Token nie im Log", "0", has(appLog.String(), discordtest.DefaultBotToken))
	s.check(t, "Orga zurück auf die angelegte Rolle", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordSyncCreatedOrga)).header("HX-Redirect"))
	fake.SetRolePosition(discordGuildID, discordHighRoleID, 8)
	s.check(t, "… Pia hat jetzt die Orga-Rolle", sortedRoles(discordSyncNewRoleID, discordXSSRoleID, discordSyncCreatedOrga)+"|DcSyncPia",
		fakeMember(discordSyncPiaID))

	// ---------- Server-Eigentümer ----------
	fake.AddMember(discordGuildID, discordtest.Member{UserID: discordGuildOwnerID, Username: "owner_dc", Nick: "Serverchef"})
	owner, _ := s.registerLocally(t, "DcSyncOwner", "dc-sync-owner@example.org")
	s.check(t, "Eigentümer verknüpfen", "303 /account", s.linkDiscordAccount(t, owner, discordtest.OAuthUser{ID: discordGuildOwnerID, Username: "owner_dc"}))
	s.check(t, "… Rolle gesetzt, Nickname unverändert", discordSyncNewRoleID+"|Serverchef", fakeMember(discordGuildOwnerID))
	run = admin.postHTMX(t, "/admin/settings/discord/sync", nil).Body
	s.check(t, "… voller Lauf ohne Problem", "0|0|1", has(run, "owner_dc")+"|"+has(run, "Probleme")+"|"+has(run, "<dt>Nicknames geändert</dt><dd>0</dd>"))

	// ---------- is_guild_member ----------
	s.check(t, "Langes Konto wieder verknüpfen", "303 /account", s.linkDiscordAccount(t, long, discordtest.OAuthUser{ID: discordSyncLongID, Username: "lang_dc"}))
	s.check(t, "… auf dem Server", "true", s.queryText(t, "SELECT is_guild_member::text FROM discord_links WHERE user_id=$1", longID))
	fake.RemoveMember(discordGuildID, discordSyncLongID)
	fullRun()
	s.check(t, "Mitglied verlässt den Server: nach vollem Lauf nicht mehr auf dem Server", "false",
		s.queryText(t, "SELECT is_guild_member::text FROM discord_links WHERE user_id=$1", longID))

	// ---------- Zuordnung entfernt: auch der Bot verliert die Rolle ----------
	botMember, isBotOnServer := fake.GuildMember(discordGuildID, discordtest.DefaultApplicationID)
	s.check(t, "Bot auf dem Server", "1", boolText(isBotOnServer))
	botRoleIDs := slices.Clone(botMember.RoleIDs)
	fake.SetMemberRoles(discordGuildID, discordtest.DefaultApplicationID, append(slices.Clone(botRoleIDs), discordSyncCreatedOrga))
	s.check(t, "Orga-Zuordnung entfernen", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), "")).header("HX-Redirect"))
	botMember, _ = fake.GuildMember(discordGuildID, discordtest.DefaultApplicationID)
	s.check(t, "… Bot verliert die nicht mehr zugeordnete Rolle, eigene Rollen bleiben", sortedRoles(botRoleIDs...),
		sortedRoles(botMember.RoleIDs...))
	s.check(t, "… Pia ebenso", sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	s.check(t, "Orga wieder auf die angelegte Rolle", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues(field(orgaRoleID), discordSyncCreatedOrga)).header("HX-Redirect"))
	s.check(t, "… Pia hat sie wieder", sortedRoles(discordSyncNewRoleID, discordXSSRoleID, discordSyncCreatedOrga)+"|DcSyncPia",
		fakeMember(discordSyncPiaID))

	// ---------- Voller Lauf bei Rate-Limit: abgebrochen, keine weiteren Anfragen ----------
	requestsBefore := len(fake.Requests())
	fake.RateLimitNextRequest(time.Minute)
	limitedRun := admin.postHTMX(t, "/admin/settings/discord/sync", nil)
	s.check(t, "„Jetzt abgleichen“ bei 429 mit langem retry_after → 503 mit Meldung", "503|1",
		limitedRun.code()+"|"+has(limitedRun.Body, "Discord ist gerade nicht erreichbar. Der Abgleich ist nicht gelaufen."))
	s.check(t, "… nur die eine Anfrage an Discord", "1", fmt.Sprint(len(fake.Requests())-requestsBefore))
	s.check(t, "… Lauf als abgebrochen vermerkt", "1", has(admin.get(t, "/admin/settings/discord").Body, "(abgebrochen)"))
	fullRun()
	s.check(t, "… nächster Lauf wieder vollständig", "0", has(admin.get(t, "/admin/settings/discord").Body, "(abgebrochen)"))

	// ---------- Fehler zu einem einzelnen Mitglied ----------
	s.checkFailingDiscordMember(t, field(orgaRoleID))

	// ---------- Anbindung aus ----------
	s.check(t, "Anbindung ausschalten", "303 /admin/settings/discord", admin.post(t, "/admin/settings/discord/activation", url.Values{}).codeAndRedirect())
	s.check(t, "Pia verliert „Orga“ in Respawn", "303", admin.saveLoadedPage(t, piaPath, userForm("DcSyncPia", "dc-sync-pia@example.org", true, participantRoleID)).code())
	fullRun()
	s.check(t, "… kommt bei Discord nicht an", sortedRoles(discordSyncNewRoleID, discordXSSRoleID, discordSyncCreatedOrga)+"|DcSyncPia",
		fakeMember(discordSyncPiaID))
	s.check(t, "… „Jetzt abgleichen“ → 409", "409", admin.postHTMX(t, "/admin/settings/discord/sync", nil).code())
}

// ---------- Gateway ----------

// eventually fragt got wiederholt ab (höchstens 5 Sekunden), bis want herauskommt, und prüft das
// Ergebnis dann mit s.check – für alles, was das Gateway im Hintergrund erledigt.
func (s *suite) eventually(t *testing.T, name, want string, got func() string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	value := got()
	for value != want && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		value = got()
	}
	s.check(t, name, want, value)
}

// waitUntilRequestsSettle wartet, bis der Fake-Discord 200 ms lang keine neue Anfrage bekommen hat.
// Jede Änderung von Respawn kommt als Gateway-Ereignis zurück und kann eine weitere Anfrage auslösen
// (das Echo einer Rollenvergabe trägt noch den alten Nickname und fragt deshalb den Server ab). Im Fake
// stimmt der Zustand also schon, während die Echos des Schritts noch bearbeitet werden. Ein Fenster aus
// Anfragen, das danach gemessen wird, darf erst beginnen, wenn sie fertig sind – sonst zählt eine späte
// Anfrage des vorigen Schritts in das Fenster hinein (gemessen: 3 statt 2 Abfragen des Servers).
func (s *suite) waitUntilRequestsSettle(t *testing.T, fake *discordtest.Server) {
	t.Helper()
	const quietPeriod = 200 * time.Millisecond
	deadline := time.Now().Add(5 * time.Second)
	requestCount := len(fake.Requests())
	quietSince := time.Now()
	for time.Since(quietSince) < quietPeriod {
		if time.Now().After(deadline) {
			t.Errorf("FAIL [%s] Anfragen beim Fake kommen nicht zur Ruhe", s.section)
			return
		}
		time.Sleep(20 * time.Millisecond)
		if currentCount := len(fake.Requests()); currentCount != requestCount {
			requestCount, quietSince = currentCount, time.Now()
		}
	}
}

// testDiscordGateway prüft die Dauerverbindung zum Gateway gegen den Fake: Verbindung beim
// Einschalten, Prüfliste, Ereignisse (Beitritt, Rollenänderung bei verknüpften und unverknüpften
// Mitgliedern, Austritt, fremder Server) ohne vollen Lauf, keine Schleife durch eigene Änderungen,
// Trennen beim Ausschalten, Schließcode 4014 ohne Server Members Intent mit Hinweis und kein
// Token im Log. Baut auf testDiscordRoleSync auf (Anbindung aus) und lässt sie aus.
func (s *suite) testDiscordGateway(t *testing.T) {
	admin, fake := s.adminClient, s.discordFake
	if admin == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	s.check(t, "Anbindung aus, Gateway nicht verbunden", "false|0",
		s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1")+"|"+boolText(fake.IsGatewayConnected()))
	fakeMember := func(discordUserID string) string {
		member, isMember := fake.GuildMember(discordGuildID, discordUserID)
		if !isMember {
			return "-"
		}
		roleIDs := slices.Clone(member.RoleIDs)
		slices.Sort(roleIDs)
		return strings.Join(roleIDs, ",") + "|" + member.Nick
	}
	sortedRoles := func(roleIDs ...string) string {
		slices.Sort(roleIDs)
		return strings.Join(roleIDs, ",")
	}
	guildMember := func(discordUserID string) func() string {
		return func() string {
			return s.queryText(t, "SELECT is_guild_member::text FROM discord_links WHERE discord_user_id=$1", discordUserID)
		}
	}
	// requestCount zählt Anfragen beim Fake, deren Methode und Pfad passen
	requestCount := func(method, pathPrefix string) int {
		count := 0
		for _, request := range fake.Requests() {
			if request.Method == method && strings.HasPrefix(request.Path, pathPrefix) {
				count++
			}
		}
		return count
	}
	membersPath := "/api/v10/guilds/" + discordGuildID + "/members"
	// memberListCount zählt volle Läufe (Mitgliederliste des Servers)
	memberListCount := func() int {
		count := 0
		for _, request := range fake.Requests() {
			if request.Method == "GET" && request.Path == membersPath {
				count++
			}
		}
		return count
	}
	// changeCount zählt Änderungen an Mitgliedern (Rollen setzen/entfernen, Nickname)
	changeCount := func() int {
		return requestCount("PUT", membersPath) + requestCount("DELETE", membersPath) + requestCount("PATCH", membersPath)
	}
	// guildLoadCount zählt Abfragen des Servers selbst (GET /guilds/{id} mit Eigentümer und Rollen)
	guildLoadCount := func() int {
		count := 0
		for _, request := range fake.Requests() {
			if request.Method == "GET" && request.Path == "/api/v10/guilds/"+discordGuildID {
				count++
			}
		}
		return count
	}

	// ---------- Runner starten (wie cmd/server) ----------
	ctx, cancel := context.WithCancel(context.Background())
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		s.application.RunDiscordGateway(ctx, s.appLogger)
	}()
	defer func() {
		cancel()
		<-runnerDone
	}()
	identifiesBefore := fake.IdentifyCount()
	listsBefore := memberListCount()

	// ---------- Einschalten: verbunden, Prüfliste ----------
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	s.eventually(t, "Gateway verbunden, genau ein Identify, Präsenz online", "1|1|online", func() string {
		return boolText(fake.IsGatewayConnected()) + "|" + fmt.Sprint(fake.IdentifyCount()-identifiesBefore) + "|" + fake.LastPresenceStatus()
	})
	s.eventually(t, "Prüfliste: Gateway verbunden", "1|1", func() string {
		checks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
		return has(checks, "Bot online (Gateway verbunden)") + "|" + has(checks, "Verbunden seit ")
	})
	// Voller Lauf beim Einschalten und nach READY – danach darf keiner mehr kommen
	s.eventually(t, "Voller Lauf nach READY", "2", func() string { return fmt.Sprint(memberListCount() - listsBefore) })

	// ---------- Beitritt eines verknüpften Mitglieds ----------
	s.check(t, "Langes Konto ist nicht auf dem Server", "-|false", fakeMember(discordSyncLongID)+"|"+guildMember(discordSyncLongID)())
	fake.SendMemberAdd(discordGuildID, discordtest.Member{UserID: discordSyncLongID, Username: "lang_dc"})
	s.eventually(t, "Beitritt: Rolle und Nickname sofort, auf dem Server", discordSyncNewRoleID+"|DcSyncNeu|true", func() string {
		return fakeMember(discordSyncLongID) + "|" + guildMember(discordSyncLongID)()
	})

	// ---------- Rollenänderung bei verknüpften und unverknüpften Mitgliedern ----------
	// Erst die Echos des Beitritts abwarten: Sie fragen den Server ab (altes Nickname im Echo der
	// Rolle) und gehören nicht in das Fenster, das gleich gezählt wird
	s.waitUntilRequestsSettle(t, fake)
	guildLoadsBefore := guildLoadCount()
	s.check(t, "Pia vorher", sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia", fakeMember(discordSyncPiaID))
	fake.SendMemberUpdate(discordGuildID, discordtest.Member{UserID: discordSyncPiaID, Username: "pia_dc",
		RoleIDs: []string{discordXSSRoleID}, Nick: "Von Hand"})
	s.eventually(t, "Update ohne zugeordnete Rolle: Rolle und Nickname zurück", sortedRoles(discordSyncNewRoleID, discordXSSRoleID)+"|DcSyncPia",
		func() string { return fakeMember(discordSyncPiaID) })
	s.check(t, "Anna ist nicht verknüpft", "0", s.queryText(t, "SELECT count(*) FROM discord_links WHERE discord_user_id=$1", discordAnnaID))
	fake.SendMemberUpdate(discordGuildID, discordtest.Member{UserID: discordAnnaID, Username: "anna_dc",
		RoleIDs: []string{discordAdminRoleID, discordSyncCreatedOrga}})
	s.eventually(t, "Unverknüpftes Mitglied verliert die zugeordnete Rolle, fremde bleibt", discordAdminRoleID+"|",
		func() string { return fakeMember(discordAnnaID) })

	// ---------- Keine Schleife ----------
	// Jede eigene Änderung kommt vom Fake als GUILD_MEMBER_UPDATE zurück und findet nichts mehr zu tun
	changes := changeCount()
	time.Sleep(300 * time.Millisecond)
	s.check(t, "Eigene Änderungen lösen keine weiteren aus, kein voller Lauf", fmt.Sprint(changes)+"|2",
		fmt.Sprint(changeCount())+"|"+fmt.Sprint(memberListCount()-listsBefore))
	// Den Server (Eigentümer) braucht nur eine Nickname-Änderung: Pias Ereignis und das Echo ihrer
	// Rollenvergabe (es trägt noch den alten Nickname); Annas Rolle und die übrigen Echos fragen ihn nicht ab
	s.check(t, "… Server nur für Nickname-Änderungen abgefragt", "2", fmt.Sprint(guildLoadCount()-guildLoadsBefore))

	// ---------- Austritt und fremder Server ----------
	fake.SendMemberRemove(discordGuildID, discordSyncPiaID)
	s.eventually(t, "Austritt: nicht mehr auf dem Server", "false", guildMember(discordSyncPiaID))
	otherGuildPath := "/api/v10/guilds/" + discordXSSGuildID + "/members"
	fake.SendMemberAdd(discordXSSGuildID, discordtest.Member{UserID: discordSyncPiaID, Username: "pia_dc"})
	fake.SendMemberUpdate(discordXSSGuildID, discordtest.Member{UserID: discordAnnaID, Username: "anna_dc",
		RoleIDs: []string{discordSyncCreatedOrga}})
	// Markierung auf dem richtigen Server: die Ereignisse laufen der Reihe nach, danach sind die fremden erledigt
	fake.SendMemberAdd(discordGuildID, discordtest.Member{UserID: discordSyncPiaID, Username: "pia_dc"})
	s.eventually(t, "Pia kommt zurück: Rolle, Nickname, auf dem Server", discordSyncNewRoleID+"|DcSyncPia|true", func() string {
		return fakeMember(discordSyncPiaID) + "|" + guildMember(discordSyncPiaID)()
	})
	s.check(t, "Ereignisse des fremden Servers ignoriert", "0|0|0",
		fmt.Sprint(requestCount("PUT", otherGuildPath))+"|"+fmt.Sprint(requestCount("DELETE", otherGuildPath))+"|"+
			fmt.Sprint(requestCount("PATCH", otherGuildPath)))

	// ---------- Ausschalten trennt ----------
	s.check(t, "Anbindung ausschalten", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect"))
	s.eventually(t, "… Gateway getrennt", "0", func() string { return boolText(fake.IsGatewayConnected()) })
	s.check(t, "… Prüfliste: Gateway erst nach dem Einschalten", "1",
		has(admin.getHTMX(t, "/admin/settings/discord/checks").Body, "Erst wenn die Anbindung eingeschaltet ist"))

	// ---------- Ohne Server Members Intent: 4014 ----------
	application := fake.Application()
	application.Flags &^= discordFlagGuildMembersLimited
	fake.SetApplication(application)
	identifiesBefore = fake.IdentifyCount()
	s.check(t, "Intent aus, Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	s.eventually(t, "Prüfliste: Gateway gestoppt mit Hinweis zu 4014", "1", func() string {
		return has(admin.getHTMX(t, "/admin/settings/discord/checks").Body, "Server Members Intent nicht freigeschaltet")
	})
	time.Sleep(100 * time.Millisecond)
	s.check(t, "… kein erneuter Versuch, nicht verbunden", "1|0",
		fmt.Sprint(fake.IdentifyCount()-identifiesBefore)+"|"+boolText(fake.IsGatewayConnected()))

	// ---------- „Einschalten“ in der Prüfliste weckt den Bot ----------
	identifiesBefore = fake.IdentifyCount()
	s.check(t, "Intent über die Prüfliste einschalten", "200",
		admin.postHTMX(t, "/admin/settings/discord/intent", nil).code())
	s.eventually(t, "… Bot ohne Aus/Ein wieder verbunden", "1|1", func() string {
		return fmt.Sprint(fake.IdentifyCount()-identifiesBefore) + "|" + boolText(fake.IsGatewayConnected())
	})

	// ---------- Aufräumen: Anbindung aus ----------
	s.check(t, "Anbindung ausschalten", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect"))
	s.check(t, "Bot-Token nie im Log", "0", has(appLog.String(), discordtest.DefaultBotToken))
	s.check(t, "Gateway-Meldungen im Log", "1|1",
		has(appLog.String(), "discord gateway connected")+"|"+has(appLog.String(), "close_code=4014"))
}

// ---------- Turnier-Nachrichten ----------

// Discord-Konten und Namen für den Bereich Turnier-Nachrichten (eindeutige IDs, nur hier benutzt).
const (
	discordNoteFirstID   = "752000000000000001"
	discordNoteSecondID  = "752000000000000002"
	discordNoteMarkupID  = "752000000000000003"
	discordNoteFourthID  = "752000000000000004"
	discordNoteMutedID   = "752000000000000005"
	discordNoteLockedID  = "752000000000000006"
	discordNoteBlockedID = "752000000000000007"
	// Nickname mit Discord-Markdown und Erwähnung – kommt in den Nachrichten nur maskiert an
	discordNoteMarkupNickname = "@everyone **fett** [link](https://example.org)"
	discordNoteMarkupEscaped  = `@everyone \*\*fett\*\* \[link\]\(https\://example.org\)`
)

// testDiscordNotifications prüft die Turnier-Nachrichten (Paket notifications) gegen den Fake:
// Grundlinie beim Einschalten, Turnierstart als Direktnachricht und im Kanal, nächstes Spiel,
// Maskierung, Empfängerfilter, blockierte Direktnachrichten, vorübergehende Fehler, zu alte und
// überholte Nachrichten, Highscore, Neustart, ausgeschaltete Anbindung und die Seite
// Admin → Discord → Nachrichten. Der Ticker läuft hier nicht; jeder Lauf ist ein direkter Aufruf
// von RunNotificationTasks. Baut auf testDiscordGateway auf (Anbindung aus, Gateway gestoppt) und lässt
// die Anbindung aus.
func (s *suite) testDiscordNotifications(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.discordFake
	if admin == nil || orga == nil || anonymous == nil || fake == nil {
		t.Fatalf("sitzungen oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	s.check(t, "Anbindung aus", "false", s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	// sentSince liefert die Nachrichten, die der Fake seit dem Stand count angenommen hat
	sentSince := func(count int) []discordtest.SentMessage { return fake.SentMessages()[count:] }
	sentCount := func() int { return len(fake.SentMessages()) }
	// recipientsOf liefert die Empfänger sortiert („Kanal“ für Posts im Kanal)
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
	sortedIDs := func(discordUserIDs ...string) string {
		slices.Sort(discordUserIDs)
		return strings.Join(discordUserIDs, ",")
	}
	// queueOf liefert die Zeilen der Warteschlange eines Turniers als „Art:Stand“, sortiert
	queueOf := func(tournamentID string) string {
		return s.queryText(t, `SELECT coalesce(string_agg(kind||':'||CASE WHEN sent_at IS NOT NULL THEN 'sent'
			WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END, ',' ORDER BY kind, sent_at IS NULL, dropped_reason), '')
			FROM notification_messages WHERE tournament_id=$1`, tournamentID)
	}

	// ---------- Vorlagen, Event, Konten ----------
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=DcNotifyKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination&is_third_place_before_final=1"))
	knockoutVersionID := s.templateVersionID(t, "DcNotifyKO")
	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=DcNotifyHS&rules=fair&team_size=1&round_minutes=30&format=highscore&score_kind=points&submission_minutes=90"))
	highscoreVersionID := s.templateVersionID(t, "DcNotifyHS")
	eventID := s.createEvent(t, "Discord-Nachrichten-LAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "eventID", eventID)
	tournamentURL := func(tournamentID string) string { return managementTournamentsURL(eventID) + "/" + tournamentID }
	// account ist ein Konto des Bereichs mit Sitzung, ID und (falls verknüpft) Discord-ID
	type account struct {
		client        *client
		userID        string
		discordUserID string
	}
	newAccount := func(nickname, email, discordUserID string) account {
		member, _ := s.registerLocally(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		s.addAttendee(t, eventID, userID, "paid")
		return account{client: member, userID: userID, discordUserID: discordUserID}
	}
	first := newAccount("DcNoteEins", "dc-note-eins@example.org", discordNoteFirstID)
	second := newAccount("DcNoteZwei", "dc-note-zwei@example.org", discordNoteSecondID)
	markup := newAccount(discordNoteMarkupNickname, "dc-note-markup@example.org", discordNoteMarkupID)
	fourth := newAccount("DcNoteVier", "dc-note-vier@example.org", discordNoteFourthID)
	unlinked := newAccount("DcNoteOhne", "dc-note-ohne@example.org", "")
	muted := newAccount("DcNoteStumm", "dc-note-stumm@example.org", discordNoteMutedID)
	locked := newAccount("DcNoteGesperrt", "dc-note-gesperrt@example.org", discordNoteLockedID)
	blocked := newAccount("DcNoteBlock", "dc-note-block@example.org", discordNoteBlockedID)
	// startTournament legt ein Turnier mit Soloteams an, startet es und lässt Zeitfenster 1 beginnen
	startTournament := func(versionID, name string, members ...account) string {
		tournamentID := s.createTournament(t, eventID, versionID, name, "2030-08-11T12:00", "8", "0")
		for _, member := range members {
			s.addSoloTeam(t, tournamentID, eventID, member.userID, "0")
		}
		s.check(t, name+": starten", tournamentURL(tournamentID), orga.postHTMX(t, tournamentURL(tournamentID)+"/start", nil).header("HX-Redirect"))
		s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", tournamentID)
		return tournamentID
	}
	// beginTimeSlotOf lässt das Zeitfenster eines Spiels beginnen
	beginTimeSlotOf := func(matchID string) {
		s.exec(t, `UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour'
			WHERE (tournament_id, time_slot) = (SELECT tournament_id, time_slot FROM tournament_matches WHERE id=$1)`, matchID)
	}
	confirmResult := func(tournamentID, matchID string) {
		s.check(t, "Ergebnis eintragen (Orga)", "confirmed",
			func() string {
				orga.postMatchForm(t, tournamentURL(tournamentID)+"/matches/"+matchID+"/score", curlForm(t, "score1=1&score2=0"))
				return s.queryText(t, "SELECT status FROM tournament_matches WHERE id=$1", matchID)
			}())
	}

	// ---------- Grundlinie: was vor dem Einschalten läuft, bleibt still ----------
	baselineID := startTournament(knockoutVersionID, "DcNotify Grundlinie", first, second)
	s.check(t, "Kanal und beide Nachrichtenarten einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", discordTextChannelID,
			"is_nickname_sync_enabled", "on", "notifies_tournament_start", "on", "notifies_next_match", "on")).header("HX-Redirect"))
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	s.check(t, "Seite Discord verlinkt die Nachrichten", "1", has(admin.get(t, "/admin/settings/discord").Body, `href="/admin/settings/discord/messages"`))
	for _, member := range []account{first, second, markup, fourth, muted, locked, blocked} {
		s.check(t, "Verknüpfen "+member.discordUserID, "303 /account",
			s.linkDiscordAccount(t, member.client, discordtest.OAuthUser{ID: member.discordUserID, Username: "note_" + member.discordUserID}))
	}
	s.check(t, "Verknüpfte Konten sind auf dem Server", "7",
		s.queryText(t, "SELECT count(*) FROM discord_links WHERE discord_user_id LIKE '752%' AND is_guild_member"))
	s.check(t, "Stumm schaltet Turnier-Benachrichtigungen aus (Support bleibt an)", "303 /account|support/discord=true,tournaments/discord=false",
		muted.client.post(t, "/account/notifications", formValues("is_enabled_support_discord", "on")).codeAndRedirect()+"|"+
			s.queryText(t, `SELECT string_agg(topic||'/'||channel||'='||is_enabled, ',' ORDER BY topic) FROM notification_preferences WHERE user_id=$1`, muted.userID))
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", locked.userID)
	sentBefore := sentCount()
	run()
	s.check(t, "Grundlinie: nichts gesendet, nichts in der Warteschlange, angewendet", "0|0|1|true",
		fmt.Sprint(len(sentSince(sentBefore)))+"|"+s.queryText(t, "SELECT count(*) FROM notification_messages")+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_tournament_announcements WHERE tournament_id=$1", baselineID)+"|"+
			s.queryText(t, "SELECT (baseline_applied_at = enabled_at)::text FROM notification_settings WHERE id=1"))

	// ---------- Turnierstart: Direktnachricht an jeden, Post im Kanal ----------
	knockoutID := s.createTournament(t, eventID, knockoutVersionID, "DcNotify Pokal", "2030-08-11T12:00", "8", "0")
	for _, member := range []account{first, second, markup, fourth} {
		s.addSoloTeam(t, knockoutID, eventID, member.userID, "0")
	}
	orga.postHTMX(t, tournamentURL(knockoutID)+"/start", nil)
	run()
	s.check(t, "Gestartet, Zeitfenster 1 noch nicht begonnen: nichts", "running|0|",
		s.tournamentStatus(t, knockoutID)+"|"+fmt.Sprint(len(sentSince(sentBefore)))+"|"+queueOf(knockoutID))
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", knockoutID)
	run()
	startMessages := sentSince(sentBefore)
	s.check(t, "Start: vier Direktnachrichten und ein Post im Kanal",
		sortedIDs(discordNoteFirstID, discordNoteSecondID, discordNoteMarkupID, discordNoteFourthID, "Kanal:"+discordTextChannelID),
		recipientsOf(startMessages))
	// opponents: Discord-ID → Nickname des Gegners im ersten Spiel
	opponents := map[string]string{}
	for _, line := range s.listIDs(t, `SELECT link.discord_user_id||'|'||opponent.nickname FROM tournament_matches m
		JOIN tournament_teams own ON own.id IN (m.team1_id, m.team2_id)
		JOIN tournament_teams other ON other.id IN (m.team1_id, m.team2_id) AND other.id <> own.id
		JOIN discord_links link ON link.user_id = own.captain_user_id
		JOIN users opponent ON opponent.id = other.captain_user_id
		WHERE m.tournament_id=$1 AND m.stage='bracket' AND m.round=1`, knockoutID) {
		discordUserID, nickname, _ := strings.Cut(line, "|")
		opponents[discordUserID] = nickname
	}
	s.check(t, "… vier Paarungen gelesen", "4", fmt.Sprint(len(opponents)))
	escapeNickname := func(nickname string) string {
		if nickname == discordNoteMarkupNickname {
			return discordNoteMarkupEscaped
		}
		return nickname
	}
	for _, message := range startMessages {
		s.check(t, "… allowed_mentions mit leerer parse-Liste ("+message.RecipientUserID+")", "1|0",
			boolText(message.HasAllowedMentions)+"|"+fmt.Sprint(len(message.AllowedMentionsParse)))
		s.check(t, "… kein ungeschütztes Markdown aus dem Nickname", "0|0",
			has(message.Content, "**fett**")+"|"+has(message.Content, "[link](https://example.org)"))
		if message.RecipientUserID == "" {
			s.check(t, "… Kanal: Name, begonnen, vier Teilnehmer, Link", "1|1|1|1",
				has(message.Content, "**DcNotify Pokal**")+"|"+has(message.Content, "hat begonnen")+"|"+
					has(message.Content, "4 Teilnehmer")+"|"+has(message.Content, discordPublicURL+"/events/"+eventID+"/tournaments/"+knockoutID))
			continue
		}
		s.check(t, "… Direktnachricht "+message.RecipientUserID+": Name, begonnen, Gegner, Spiel", "1|1|1|1",
			has(message.Content, "**DcNotify Pokal**")+"|"+has(message.Content, "hat begonnen")+"|"+
				has(message.Content, "gegen **"+escapeNickname(opponents[message.RecipientUserID])+"**")+"|"+
				has(message.Content, "Halbfinale"))
	}
	s.check(t, "… Gegner des Markdown-Kontos sieht den Nickname maskiert", "1", func() string {
		for _, message := range startMessages {
			if opponents[message.RecipientUserID] == discordNoteMarkupNickname {
				return has(message.Content, discordNoteMarkupEscaped)
			}
		}
		return "kein Gegner gefunden"
	}())
	s.check(t, "… Warteschlange: alles gesendet, kein nächstes Spiel für die ersten Spiele",
		"channel_tournament_started:sent,tournament_started:sent,tournament_started:sent,tournament_started:sent,tournament_started:sent",
		queueOf(knockoutID))
	sentBefore = sentCount()
	run()
	s.check(t, "Zweiter Lauf: nichts Neues", "0", fmt.Sprint(len(sentSince(sentBefore))))

	// ---------- Nächstes Spiel: nur die Finalisten ----------
	semiFinalIDs := s.listIDs(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=1 ORDER BY position", knockoutID)
	finalID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='bracket' AND round=2", knockoutID)
	thirdPlaceID := s.queryText(t, "SELECT id FROM tournament_matches WHERE tournament_id=$1 AND stage='third_place'", knockoutID)
	requireID(t, "finalID", finalID)
	requireID(t, "thirdPlaceID", thirdPlaceID)
	if len(semiFinalIDs) != 2 {
		t.Fatalf("setup kaputt: halbfinals=%v", semiFinalIDs)
	}
	s.check(t, "Spiel um Platz 3 hat ein eigenes Zeitfenster vor dem Finale", "1",
		s.queryText(t, "SELECT count(*) FROM tournament_matches f, tournament_matches p WHERE f.id=$1 AND p.id=$2 AND p.time_slot < f.time_slot", finalID, thirdPlaceID))
	for _, semiFinalID := range semiFinalIDs {
		confirmResult(knockoutID, semiFinalID)
	}
	run()
	s.check(t, "Halbfinals bestätigt, Finale noch nicht begonnen: nichts", "0", fmt.Sprint(len(sentSince(sentBefore))))
	finalistIDs := s.listIDs(t, `SELECT link.discord_user_id FROM tournament_matches m JOIN tournament_teams team ON team.id IN (m.team1_id, m.team2_id)
		JOIN discord_links link ON link.user_id = team.captain_user_id WHERE m.id=$1`, finalID)
	beginTimeSlotOf(finalID)
	run()
	finalMessages := sentSince(sentBefore)
	s.check(t, "Finale begonnen: Direktnachricht an beide Finalisten", sortedIDs(finalistIDs...), recipientsOf(finalMessages))
	for _, message := range finalMessages {
		s.check(t, "… nächstes Spiel, Finale, Turnier ("+message.RecipientUserID+")", "1|1|1|1",
			has(message.Content, "Dein nächstes Spiel in **DcNotify Pokal**")+"|"+has(message.Content, "(Finale)")+"|"+
				boolText(message.HasAllowedMentions)+"|"+boolText(len(message.AllowedMentionsParse) == 0))
	}

	// ---------- Zu alt und überholt ----------
	sentBefore = sentCount()
	fake.FailNextMessages(2, 500)
	beginTimeSlotOf(thirdPlaceID)
	run()
	s.check(t, "Platz 3: Discord 500 → zwei warten, ein Versuch, nächster später", "0|2",
		fmt.Sprint(len(sentSince(sentBefore)))+"|"+
			s.queryText(t, "SELECT count(*) FROM notification_messages WHERE match_id=$1 AND kind='next_match' AND sent_at IS NULL AND dropped_reason='' AND attempt_count=1 AND next_attempt_at > now()", thirdPlaceID))
	waitingPage := admin.get(t, "/admin/settings/discord/messages").Body
	s.check(t, "Seite: wartet mit Versuchen", "1|1|1",
		has(waitingPage, "<dt>Wartend</dt><dd>2</dd>")+"|"+has(waitingPage, ">wartet</span>")+"|"+has(waitingPage, "1 Versuch, nächster "))
	confirmResult(knockoutID, thirdPlaceID)
	s.exec(t, `UPDATE notification_messages SET expires_at = now() - interval '1 minute'
		WHERE id = (SELECT min(id) FROM notification_messages WHERE match_id=$1)`, thirdPlaceID)
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() - interval '1 minute' WHERE match_id=$1", thirdPlaceID)
	run()
	s.check(t, "… danach: eine zu alt, eine überholt, nichts gesendet", "expired,outdated|0",
		s.queryText(t, "SELECT string_agg(dropped_reason, ',' ORDER BY dropped_reason) FROM notification_messages WHERE match_id=$1", thirdPlaceID)+"|"+
			fmt.Sprint(len(sentSince(sentBefore))))

	// ---------- Empfängerfilter und blockierte Direktnachrichten ----------
	fake.BlockDirectMessages(discordNoteBlockedID)
	filterID := startTournament(knockoutVersionID, "DcNotify Filter", unlinked, muted, locked, blocked)
	run()
	s.check(t, "Filter: nur der Post im Kanal kommt an", "Kanal:"+discordTextChannelID, recipientsOf(sentSince(sentBefore)))
	s.check(t, "… Ohne Verknüpfung, stumm und gesperrt: gar nicht eingereiht; blockiert: verworfen",
		"channel_tournament_started:sent,tournament_started:direct_messages_blocked", queueOf(filterID))
	s.check(t, "… blockierte Direktnachrichten am Konto vermerkt", "true",
		s.queryText(t, "SELECT has_blocked_direct_messages::text FROM discord_links WHERE user_id=$1", blocked.userID))

	// ---------- Highscore und vorübergehender Fehler ----------
	sentBefore = sentCount()
	fake.FailNextMessages(1, 500)
	highscoreID := startTournament(highscoreVersionID, discordXSSName, first, second)
	run()
	highscoreMessages := sentSince(sentBefore)
	s.check(t, "Highscore: zwei Direktnachrichten, der Post im Kanal scheitert (500)", sortedIDs(discordNoteFirstID, discordNoteSecondID),
		recipientsOf(highscoreMessages))
	for _, message := range highscoreMessages {
		s.check(t, "… Einreichen bis, Name maskiert ("+message.RecipientUserID+")", "1|1|0",
			has(message.Content, "Werte einreichen bis ")+"|"+has(message.Content, `\<script\>alert\(1\)\</script\>`)+"|"+
				has(message.Content, discordXSSName))
	}
	s.check(t, "… Kanal-Post wartet: ein Versuch, nächster später", "1",
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE tournament_id=$1 AND kind='channel_tournament_started' AND sent_at IS NULL AND dropped_reason='' AND attempt_count=1 AND next_attempt_at > now()", highscoreID))
	run()
	s.check(t, "… vor dem nächsten Versuch: nichts", "2", fmt.Sprint(len(sentSince(sentBefore))))
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() - interval '1 minute' WHERE tournament_id=$1 AND sent_at IS NULL", highscoreID)
	run()
	retriedMessages := sentSince(sentBefore + 2)
	s.check(t, "… nächster Versuch: gesendet", "Kanal:"+discordTextChannelID+"|1|2",
		recipientsOf(retriedMessages)+"|"+func() string {
			if len(retriedMessages) == 0 {
				return "-"
			}
			return has(retriedMessages[0].Content, "Werte einreichen bis ")
		}()+"|"+s.queryText(t, "SELECT attempt_count FROM notification_messages WHERE tournament_id=$1 AND kind='channel_tournament_started'", highscoreID))

	// ---------- Seite Admin → Discord → Nachrichten ----------
	s.check(t, "Anonym: Nachrichten → Login", "/login?return_to=%2Fadmin%2Fsettings%2Fdiscord%2Fmessages",
		anonymous.get(t, "/admin/settings/discord/messages").redirectURL())
	s.check(t, "Orga: Nachrichten verboten", "403", orga.get(t, "/admin/settings/discord/messages").code())
	messagesPage := admin.get(t, "/admin/settings/discord/messages")
	s.check(t, "Admin: Seite mit Zählern (11 gesendet, 3 verworfen)", "200|1|1|1", messagesPage.code()+"|"+
		has(messagesPage.Body, "<dt>Wartend</dt><dd>0</dd>")+"|"+has(messagesPage.Body, "<dt>Gesendet (24 Std.)</dt><dd>11</dd>")+"|"+
		has(messagesPage.Body, "<dt>Verworfen (24 Std.)</dt><dd>3</dd>"))
	s.check(t, "… Arten, Empfänger, Gründe auf Deutsch", "1|1|1|1|1|1|1|1|1", strings.Join([]string{
		has(messagesPage.Body, "Turnierstart im Kanal"), has(messagesPage.Body, "Nächstes Spiel"),
		has(messagesPage.Body, `href="/admin/users/`+first.userID+`">DcNoteEins</a>`),
		has(messagesPage.Body, `href="/management/events/`+eventID+`/tournaments/`+knockoutID+`">DcNotify Pokal</a>`),
		has(messagesPage.Body, ">gesendet</span>"), has(messagesPage.Body, "Direktnachrichten blockiert"),
		has(messagesPage.Body, "zu alt (nicht innerhalb von 2 Stunden versendet)"),
		has(messagesPage.Body, "überholt (Spiel gespielt"), has(messagesPage.Body, "Turnierstart</td>")}, "|"))
	s.check(t, "… Turniername nur escaped, Zurück-Link, Tabelle im Rahmen", "1|0|1|1",
		has(messagesPage.Body, discordXSSEscaped)+"|"+has(messagesPage.Body, discordXSSName)+"|"+
			has(messagesPage.Body, `class="back-link" href="/admin/settings/discord"`)+"|"+has(messagesPage.Body, `class="table-wrap"`))

	// ---------- Zurücksetzen und neu starten: wieder angekündigt ----------
	sentBefore = sentCount()
	s.check(t, "Pokal zurücksetzen", tournamentURL(knockoutID),
		orga.postHTMX(t, tournamentURL(knockoutID)+"/reset", formValues("reason", "Neu auslosen")).header("HX-Redirect"))
	s.check(t, "… neu starten", tournamentURL(knockoutID), orga.postHTMX(t, tournamentURL(knockoutID)+"/start", nil).header("HX-Redirect"))
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", knockoutID)
	run()
	s.check(t, "… Start erneut angekündigt",
		sortedIDs(discordNoteFirstID, discordNoteSecondID, discordNoteMarkupID, discordNoteFourthID, "Kanal:"+discordTextChannelID),
		recipientsOf(sentSince(sentBefore)))
	s.check(t, "… zwei Ankündigungen des Starts", "2", s.queryText(t, "SELECT count(*) FROM notification_tournament_announcements WHERE tournament_id=$1", knockoutID))

	// ---------- Eingeschränktes Event: kein Post im Kanal ----------
	s.exec(t, "UPDATE events SET is_restricted=true WHERE id=$1", eventID)
	sentBefore = sentCount()
	restrictedID := startTournament(knockoutVersionID, "DcNotify Orgarunde", first, second)
	run()
	s.check(t, "Eingeschränkt: Direktnachrichten, aber kein Post im Kanal", sortedIDs(discordNoteFirstID, discordNoteSecondID),
		recipientsOf(sentSince(sentBefore)))
	s.check(t, "… und keiner in der Warteschlange", "tournament_started:sent,tournament_started:sent", queueOf(restrictedID))
	s.exec(t, "UPDATE events SET is_restricted=false WHERE id=$1", eventID)

	// ---------- Verknüpfung ändert sich mittendrin ----------
	s.checkDiscordRelinkWhileSending(t, first.client, first.userID, discordNoteFirstID, func() {
		startTournament(knockoutVersionID, "DcNotify Wechsel", first, second)
		run()
	})
	s.checkDiscordRelinkWhileSyncing(t)
	s.checkDiscordRelinkWhileJoining(t)
	s.checkDiscordLinkSavedButUnfinished(t)

	// ---------- Anbindung aus: nichts ----------
	s.check(t, "Anbindung ausschalten", "/admin/settings/discord", admin.postHTMX(t, "/admin/settings/discord/activation", url.Values{}).header("HX-Redirect"))
	sentBefore = sentCount()
	offID := startTournament(knockoutVersionID, "DcNotify Aus", markup, fourth)
	run()
	s.check(t, "Aus: nichts gesendet, nichts eingereiht", "0|", fmt.Sprint(len(sentSince(sentBefore)))+"|"+queueOf(offID))
	s.check(t, "Aus: Seite sagt es", "1", has(admin.get(t, "/admin/settings/discord/messages").Body, "Die Discord-Anbindung ist ausgeschaltet"))
	s.check(t, "Kein Bot-Token im Log", "0", has(appLog.String(), discordtest.DefaultBotToken))
}

// ---------- Server oder Bot wechseln ----------

// discordOtherApplicationID ist die Application ID einer zweiten Anwendung (anderes Bot-Token).
const discordOtherApplicationID = "760000000000000001"

// testDiscordServerChange prüft, dass ein anderer Server bzw. das Token einer anderen Anwendung
// alles zurücksetzt, was am alten Server hing (Kanäle, erwähnte Rolle, Rollen-Zuordnung; beim Bot
// zusätzlich Client Secret und Server), und dass dieselbe Wahl nichts zurücksetzt. Läuft nach allen
// Discord-Bereichen und stellt am Ende Bot, Client Secret und Server wieder her.
func (s *suite) testDiscordServerChange(t *testing.T) {
	admin, fake := s.adminClient, s.discordFake
	if admin == nil || fake == nil {
		t.Fatalf("admin-sitzung oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name='Teilnehmer'")
	requireID(t, "participantRoleID", participantRoleID)
	dependents := func() string {
		return s.queryText(t, "SELECT announcement_channel_id||'|'||ticket_channel_id||'|'||ticket_mention_role_id FROM discord_settings WHERE id=1") +
			"|" + s.queryText(t, "SELECT count(*) FROM discord_role_mappings")
	}

	// 1. Ausgangslage: Kanal, erwähnte Rolle und eine Zuordnung auf dem Server aus testDiscord
	s.check(t, "Kanäle und erwähnte Rolle setzen", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", formValues("announcement_channel_id", discordTextChannelID,
			"ticket_channel_id", discordTextChannelID, "ticket_mention_role_id", discordLowRoleID)).header("HX-Redirect"))
	s.check(t, "Zuordnung Teilnehmer setzen", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues("discord_role_id_"+participantRoleID, discordLowRoleID)).header("HX-Redirect"))
	before := dependents()
	// Kanal und Einladung des Discord-Banners, wie der Bot sie auf dem alten Server gemerkt hat
	inviteColumns := func() string {
		return s.queryText(t, "SELECT invite_channel_id||'|'||invite_code FROM discord_settings WHERE id=1")
	}
	rememberInvite := func() {
		s.exec(t, "UPDATE discord_settings SET invite_channel_id=$1, invite_code='alteEinladung' WHERE id=1", discordTextChannelID)
	}
	rememberInvite()
	s.check(t, "… gespeichert", discordTextChannelID+"|"+discordTextChannelID+"|"+discordLowRoleID+"|", before[:strings.LastIndex(before, "|")+1])

	// 2. Derselbe Server noch einmal: nichts zurückgesetzt; Hinweis im Schritt 3
	page := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Schritt 3 weist auf das Zurücksetzen hin", "1", has(page, "Ein anderer Server setzt die Kanäle und die erwähnte Rolle"))
	s.check(t, "Gleichen Server speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordGuildID)).header("HX-Redirect"))
	s.check(t, "… nichts zurückgesetzt", before, dependents())
	s.check(t, "… auch die Einladung nicht", discordTextChannelID+"|alteEinladung", inviteColumns())

	// 3. Anderer Server: Kanäle, erwähnte Rolle, Einladung und Zuordnung leer
	s.check(t, "Anderen Server speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordXSSGuildID)).header("HX-Redirect"))
	s.check(t, "… zurückgesetzt", discordXSSGuildID+"||||0",
		s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1")+"|"+dependents())
	s.check(t, "… Einladung und ihr Kanal leer", "|", inviteColumns())
	s.check(t, "Zurück auf den ersten Server", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordGuildID)).header("HX-Redirect"))

	// 4. Token einer anderen Anwendung: Client Secret, Server und Abhängiges leer
	s.check(t, "Zuordnung wieder setzen", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/roles", formValues("discord_role_id_"+participantRoleID, discordLowRoleID)).header("HX-Redirect"))
	s.check(t, "Gleiches Token erneut: nichts zurückgesetzt", "/admin/settings/discord|1|"+discordGuildID+"|1",
		admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", discordtest.DefaultBotToken)).header("HX-Redirect")+"|"+
			s.queryText(t, "SELECT (client_secret_encrypted <> '')::int FROM discord_settings WHERE id=1")+"|"+
			s.queryText(t, "SELECT guild_id FROM discord_settings WHERE id=1")+"|"+s.queryText(t, "SELECT count(*) FROM discord_role_mappings"))
	s.check(t, "Seite weist im Schritt 1 auf das Zurücksetzen hin", "1",
		has(admin.get(t, "/admin/settings/discord").Body, "Das Token einer anderen Anwendung setzt Client Secret"))
	originalApplication := fake.Application()
	otherApplication := originalApplication
	otherApplication.ID = discordOtherApplicationID
	rememberInvite()
	fake.SetApplication(otherApplication)
	s.check(t, "Token der anderen Anwendung speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", discordtest.DefaultBotToken)).header("HX-Redirect"))
	s.check(t, "… Application ID neu, Client Secret und Server leer, Abhängiges zurückgesetzt", discordOtherApplicationID+"|0|||||0",
		s.queryText(t, "SELECT application_id||'|'||(client_secret_encrypted <> '')::int||'|'||guild_id FROM discord_settings WHERE id=1")+"|"+dependents())
	s.check(t, "… Einladung und ihr Kanal leer", "|", inviteColumns())

	// 5. Aufräumen: ursprüngliche Anwendung, Client Secret und Server wieder eintragen
	fake.SetApplication(originalApplication)
	s.check(t, "Ursprüngliches Token, Secret und Server wieder speichern", "/admin/settings/discord|/admin/settings/discord|/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/bot", formValues("bot_token", discordtest.DefaultBotToken)).header("HX-Redirect")+"|"+
			admin.postHTMX(t, "/admin/settings/discord/login", formValues("client_secret", discordtest.DefaultClientSecret)).header("HX-Redirect")+"|"+
			admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordGuildID)).header("HX-Redirect"))

	// 6. Was Gäste vom Banner sehen
	s.checkDiscordInviteAfterServerChange(t)
}
