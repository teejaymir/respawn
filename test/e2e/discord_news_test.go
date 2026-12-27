//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// testDiscordNewsChannel prüft die News-Optionen in Schritt 5 (Admin → Discord): Auswahlfelder
// und Schalter auf der Seite, Feldfehler bei ungültigen und unbekannten IDs, Speichern, die
// Einträge der Prüfliste, die Grundlinie beim Einschalten, das Zurücksetzen beim Serverwechsel
// und die Zugriffsprüfung. Am Ende steht alles wieder auf dem Stand vor dem Bereich.
func (s *suite) testDiscordNewsChannel(t *testing.T) {
	admin, anonymous, gast := s.adminClient, s.anonymous, s.gastClient
	if admin == nil || anonymous == nil || gast == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	// options baut das Formular von Schritt 5; die News-Felder kommen dazu
	options := func(extra ...string) url.Values {
		return formValues(append([]string{"is_nickname_sync_enabled", "on"}, extra...)...)
	}
	newsState := func() string {
		return s.queryText(t, "SELECT news_channel_id||'|'||news_mention_role_id||'|'||notifies_news_published FROM discord_settings WHERE id=1")
	}

	// Frühere Bereiche speichern Schritt 5 ohne den Schalter, er steht also auf aus; der Bereich
	// merkt sich den Stand und stellt ihn am Ende wieder her
	initialSwitch := s.queryText(t, "SELECT notifies_news_published::text FROM discord_settings WHERE id=1")

	// ---------- Seite: Auswahlfelder, Schalter ----------
	page := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Schritt 5: News-Kanal, Rolle und Schalter", "1|1|1|1|1|1",
		has(page, `id="discord-news-channel"`)+"|"+has(page, `id="discord-news-mention-role"`)+"|"+
			has(page, `name="notifies_news_published"`)+"|"+has(page, "Neue News im Kanal")+"|"+
			has(page, "keine Posts zu News")+"|"+has(page, `name="news_channel_id"`))

	// ---------- Feldfehler ----------
	for _, invalid := range []struct{ name, field, value, message string }{
		{"News-Kanal keine Snowflake", "news_channel_id", "abc", "Bitte einen Kanal aus der Liste"},
		{"News-Kanal unbekannt", "news_channel_id", discordUnknownChannel, "Diesen Text- oder Ankündigungskanal gibt es"},
		{"News-Kanal Sprachkanal", "news_channel_id", discordVoiceChannelID, "Diesen Text- oder Ankündigungskanal gibt es"},
		{"News-Rolle keine Snowflake", "news_mention_role_id", "@everyone", "Bitte eine Rolle aus der Liste"},
		{"News-Rolle unbekannt", "news_mention_role_id", "720000000000000099", "Diese Rolle gibt es auf dem Server nicht"},
		{"News-Rolle @everyone", "news_mention_role_id", discordGuildID, "Diese Rolle gibt es auf dem Server nicht"},
		{"News-Rolle des Bots", "news_mention_role_id", discordBotRoleID, "Diese Rolle gibt es auf dem Server nicht"},
	} {
		response := admin.postHTMX(t, "/admin/settings/discord/options", options(invalid.field, invalid.value))
		s.check(t, "Schritt 5: "+invalid.name+" → Feldfehler", "200|1", response.code()+"|"+has(response.Body, invalid.message))
	}
	s.check(t, "… nichts gespeichert (Schalter bleibt am Standard)", "||"+initialSwitch, newsState())

	// ---------- Zugriff ----------
	valid := options("news_channel_id", discordTextChannelID, "news_mention_role_id", discordLowRoleID, "notifies_news_published", "on")
	s.check(t, "Anonym: Speichern → Login", "/login?return_to=%2F",
		anonymous.post(t, "/admin/settings/discord/options", valid).redirectURL())
	s.check(t, "Teilnehmer: Speichern verboten", "403", gast.postHTMX(t, "/admin/settings/discord/options", valid).code())
	s.check(t, "… nichts gespeichert", "||"+initialSwitch, newsState())

	// ---------- Speichern: Schalter aus, dann an ----------
	s.check(t, "Kanal und Rolle speichern, Schalter aus", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options",
			options("news_channel_id", discordTextChannelID, "news_mention_role_id", discordLowRoleID)).header("HX-Redirect"))
	s.check(t, "… gespeichert", discordTextChannelID+"|"+discordLowRoleID+"|false", newsState())
	s.exec(t, "UPDATE notification_settings SET enabled_at = now() - interval '1 day' WHERE id = 1")
	s.check(t, "Schalter einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", valid).header("HX-Redirect"))
	s.check(t, "… gespeichert, Grundlinie auf jetzt gesetzt", discordTextChannelID+"|"+discordLowRoleID+"|true|true",
		newsState()+"|"+s.queryText(t, "SELECT (enabled_at > now() - interval '1 hour')::text FROM notification_settings WHERE id=1"))
	s.check(t, "Gleiche Einstellung noch einmal: Grundlinie bleibt", "true",
		func() string {
			s.exec(t, "UPDATE notification_settings SET enabled_at = now() - interval '1 day' WHERE id = 1")
			admin.postHTMX(t, "/admin/settings/discord/options", valid)
			return s.queryText(t, "SELECT (enabled_at < now() - interval '1 hour')::text FROM notification_settings WHERE id=1")
		}())

	// ---------- Seite und Prüfliste nach dem Speichern ----------
	page = admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Schritt 5: Kanal und Rolle gewählt, Schalter an", "1|1|1",
		has(page, `value="`+discordTextChannelID+`" selected>#turnier-ankuendigungen`)+"|"+
			has(page, `value="`+discordLowRoleID+`" selected>@`)+"|"+
			has(page, `name="notifies_news_published" checked`))
	checks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste: News-Kanal und erwähnte Rolle", "1|1",
		has(checks, "News-Kanal beschreibbar")+"|"+has(checks, "Erwähnte Rolle wird benachrichtigt"))

	// ---------- Serverwechsel leert Kanal und Rolle, der Schalter bleibt ----------
	s.check(t, "Anderen Server speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordXSSGuildID)).header("HX-Redirect"))
	s.check(t, "… News-Kanal und Rolle leer, Schalter bleibt", "||true", newsState())
	s.check(t, "Zurück auf den ersten Server", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/server", formValues("guild_id", discordGuildID)).header("HX-Redirect"))
	checks = admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste ohne News-Kanal", "0|0",
		has(checks, "News-Kanal beschreibbar")+"|"+has(checks, "Erwähnte Rolle wird benachrichtigt"))

	// ---------- Aufräumen: Schalter wie vorher, Kanal und Rolle leer ----------
	s.check(t, "Schritt 5 ohne News-Felder speichern", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/options", options()).header("HX-Redirect"))
	s.check(t, "… Stand wie vorher", "||false", newsState())
}
