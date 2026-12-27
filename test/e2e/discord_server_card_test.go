//go:build e2e

package e2e

// Bereich „Discord-Banner“: die Karte des Discord-Servers in der Seitenleiste der öffentlichen
// Seiten, über den Sponsoren – Einstellung unter Admin → Discord (Schalter, Kanal für die Einladung),
// Aktualisierung durch den Bot gegen den Fake-Discord (Name, Zahlen, Einladung, Bilder), der Knopf
// je Besucher (Gast, nicht verknüpft, verknüpft, ausgetreten, Übernahme), die Bild-Routen, XSS im
// Servernamen und die Rückfälle (Discord nicht erreichbar, Einladung gelöscht, Vanity-URL). Läuft
// nach „Discord-Serverwechsel“ (Einrichtung vollständig, Anbindung aus) und räumt am Ende alles auf.

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// Werte des Bereichs: Hashes wie Discord sie liefert (32 Hexzeichen, animiert mit a_), der Discord-Nutzer
// des verknüpften Mitglieds und ein Kanal, in dem der Bot keine Einladung erstellen darf.
const (
	discordCardIconHash        = "0123456789abcdef0123456789abcdef"
	discordCardOtherIconHash   = "fedcba9876543210fedcba9876543210"
	discordCardBannerHash      = "a_0123456789abcdef0123456789abcdef"
	discordCardUserID          = "770000000000000001"
	discordCardDeniedChannelID = "730000000000000009"
	discordCardVanityCode      = "respawn-e2e"
	discordCardPath            = "/admin/settings/discord/server-card"
)

// testDiscordServerCard prüft die Server-Karte von der Einstellung bis zur Seitenleiste.
func (s *suite) testDiscordServerCard(t *testing.T) {
	admin, orga, gast, anonymous, fake := s.adminClient, s.orgaClient, s.gastClient, s.anonymous, s.discordFake
	if admin == nil || orga == nil || gast == nil || anonymous == nil || fake == nil || s.application == nil {
		t.Fatalf("sitzungen, app oder fake-discord fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	// refresh ersetzt den Ticker aus cmd/server: Der Test stößt die Aktualisierung selbst an
	refresh := func() { s.application.RefreshDiscordServerCard(ctx) }
	hasCard := func(page string) string { return has(page, `class="discord-card"`) }
	settings := func() string {
		return s.queryText(t, "SELECT is_server_card_enabled::text||'|'||invite_channel_id||'|'||invite_code FROM discord_settings WHERE id=1")
	}
	// saveCardWithHeader sendet das Formular der Karte wie der Browser: die Wahl für oben auf der Karte ist immer dabei
	saveCardWithHeader := func(isEnabled bool, channelID, header string) response {
		form := formValues("invite_channel_id", channelID, "server_card_header", header)
		if isEnabled {
			form.Set("is_server_card_enabled", "on")
		}
		return admin.postHTMX(t, discordCardPath, form)
	}
	saveCard := func(isEnabled bool, channelID string) response {
		return saveCardWithHeader(isEnabled, channelID, "logo_white")
	}
	storedHeader := func() string { return s.queryText(t, "SELECT server_card_header FROM discord_settings WHERE id=1") }
	iconPath := "/discord/server-icon/" + discordCardIconHash
	bannerPath := "/discord/server-banner/" + discordCardBannerHash

	// ---------- Ausgangslage und Zugriff ----------
	s.check(t, "Einrichtung aus den vorigen Bereichen vollständig, Anbindung aus", "false|"+discordGuildID,
		s.queryText(t, "SELECT is_enabled::text||'|'||guild_id FROM discord_settings WHERE id=1"))
	s.check(t, "Ausgangslage: Karte aus, ohne Kanal und Einladung", "false||", settings())
	s.check(t, "… oben auf der Karte das weiße Logo (Standard der Migration)", "logo_white", storedHeader())
	s.check(t, "Startseite ohne Karte", "0", hasCard(anonymous.get(t, "/").Body))

	form := formValues("is_server_card_enabled", "on", "invite_channel_id", discordTextChannelID)
	s.check(t, "Anonym: Speichern → Login", "/login?return_to=%2F", anonymous.post(t, discordCardPath, form).redirectURL())
	s.check(t, "Teilnehmer: Speichern verboten", "403", gast.postHTMX(t, discordCardPath, form).code())
	s.check(t, "Orga: Speichern verboten", "403", orga.postHTMX(t, discordCardPath, form).code())
	s.check(t, "Die Route gibt es nur für POST (GET: 404)", "404", admin.get(t, discordCardPath).code())
	s.check(t, "… nichts gespeichert", "false||", settings())
	s.check(t, "Bilder ohne Karte: 404", "404|404", anonymous.get(t, iconPath).code()+"|"+anonymous.get(t, bannerPath).code())

	// ---------- Der Server in Discord ----------
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash = discordCardIconHash, discordCardBannerHash
		guild.MemberCount, guild.OnlineCount = 318, 42
	})
	fake.AddChannel(discordGuildID, discordtest.Channel{ID: discordCardDeniedChannelID, Name: "gesperrt", Type: 0, Position: 9,
		Overwrites: []discordtest.Overwrite{{ID: discordtest.DefaultApplicationID, Type: 1, Deny: 1}}}) // Bit 0: Einladung erstellen

	// ---------- Speichern: Prüfungen ----------
	adminPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Admin-Seite: Karte „Discord-Banner“ mit Schalter und Kanalliste (Sprachkanal ja, Skriptname escaped)", "1|1|1|1|0",
		has(adminPage, `id="discord-step-server-card"`)+"|"+has(adminPage, `name="is_server_card_enabled"`)+"|"+
			has(adminPage, `<option value="`+discordVoiceChannelID+`">#sprachkanal</option>`)+"|"+
			has(adminPage, `<option value="`+discordXSSChannelID+`">#`+discordXSSEscaped+`</option>`)+"|"+has(adminPage, discordXSSName))

	notSnowflake := saveCard(true, "abc")
	s.check(t, "Kanal keine ID: Feldfehler als Fragment (HTMX 200)", "200|1|1",
		notSnowflake.code()+"|"+has(notSnowflake.Body, "Bitte einen Kanal aus der Liste auswählen.")+"|"+has(notSnowflake.Body, `id="discord-step-server-card"`))
	s.check(t, "… ohne HTMX: 422 mit ganzer Seite", "422|1",
		admin.post(t, discordCardPath, formValues("is_server_card_enabled", "on", "server_card_header", "logo_white", "invite_channel_id", "abc")).code()+"|"+
			has(admin.post(t, discordCardPath, formValues("server_card_header", "logo_white", "invite_channel_id", "abc")).Body, `class="area-nav"`))
	s.check(t, "Kanal gibt es nicht: Feldfehler", "200|1",
		saveCard(true, discordUnknownChannel).code()+"|"+has(saveCard(true, discordUnknownChannel).Body, "Zu diesem Kanal gibt es auf dem Server keine Einladung"))
	s.check(t, "Kanal, in dem der Bot keine Einladung erstellen darf: Feldfehler", "1",
		has(saveCard(true, discordCardDeniedChannelID).Body, "Der Bot darf in diesem Kanal keine Einladung erstellen"))
	s.check(t, "… nichts gespeichert, keine Einladung erstellt", "false||0", settings()+strconv.Itoa(len(fake.Invites(discordGuildID))))

	// ---------- Speichern bei ausgeschalteter Anbindung: gespeichert, aber keine Karte ----------
	s.check(t, "Karte einschalten mit Textkanal → Weiterleitung", "/admin/settings/discord", saveCard(true, discordTextChannelID).header("HX-Redirect"))
	s.check(t, "… gespeichert, noch keine Einladung (Anbindung aus, nichts gefragt)", "true|"+discordTextChannelID+"|", settings())
	s.check(t, "… im Log: wer das Banner gespeichert hat", "1", hasRegexp(appLog.String(),
		`(?m)msg="discord server card saved" by=`+s.chefID+` is_enabled=true header=\S+ invite_channel_id=`+discordTextChannelID+`$`))
	refresh()
	s.check(t, "Anbindung aus: keine Karte, keine Einladung erstellt", "0|0", hasCard(anonymous.get(t, "/").Body)+"|"+strconv.Itoa(len(fake.Invites(discordGuildID))))
	waitingPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Admin-Seite: wartet auf die Anbindung, keine Vorschau", "1|0",
		has(waitingPage, "wartet auf die Anbindung (Schritt 7)")+"|"+has(waitingPage, "Vorschau für Gäste"))

	// ---------- Anbindung einschalten: Aufwecken und erste Karte ----------
	for len(s.application.DiscordServerCardWakeups()) > 0 { // frühere Weckrufe verwerfen
		<-s.application.DiscordServerCardWakeups()
	}
	s.check(t, "Anbindung einschalten", "/admin/settings/discord",
		admin.postHTMX(t, "/admin/settings/discord/activation", formValues("is_enabled", "on")).header("HX-Redirect"))
	select {
	case <-s.application.DiscordServerCardWakeups():
	case <-time.After(2 * time.Second):
		t.Errorf("FAIL [%s] Speichern weckt den Ticker der Karte: kein Weckruf", s.section)
	}
	s.check(t, "Vor der Aktualisierung zeigt die Seite noch keine Karte", "0", hasCard(anonymous.get(t, "/").Body))
	refresh()
	s.check(t, "Der Bot hat im Textkanal eine Einladung erstellt und sie gemerkt", "fakeInvite1|true|"+discordTextChannelID+"|fakeInvite1",
		inviteCodes(fake.Invites(discordGuildID))+"|"+settings())

	// ---------- Seitenleiste für Gäste ----------
	for _, path := range []string{"/", "/news", "/events/" + s.eventID} {
		page := anonymous.get(t, path).Body
		s.check(t, "Gast sieht Name, Zahlen, Icon (kein Banner: oben steht das weiße Logo) und den Einladungslink: "+path, "1|1|1|1|1|0|1|1",
			hasCard(page)+"|"+has(page, discordGuildName)+"|"+has(page, "318 Mitglieder")+"|"+has(page, "42 online")+"|"+
				has(page, `src="`+iconPath+`"`)+"|"+has(page, `src="`+bannerPath+`"`)+"|"+
				has(page, `href="https://discord.gg/fakeInvite1" target="_blank" rel="noopener"`)+"|"+has(page, `class="site-sidebar"`))
	}
	home := anonymous.get(t, "/").Body
	cardAt, sponsorsAt := strings.Index(home, `class="discord-card"`), strings.Index(home, `class="sponsor-sidebar"`)
	s.check(t, "Die Karte steht über den Sponsoren (sofern es welche gibt)", "1",
		boolText(cardAt >= 0 && (sponsorsAt < 0 || cardAt < sponsorsAt)))
	for _, path := range []string{"/login", "/register", "/admin/settings/appearance"} {
		s.check(t, "Seiten ohne Seitenleiste zeigen die Karte nicht: "+path, "0", hasCard(admin.get(t, path).Body))
	}
	s.check(t, "Gast: kein Formular zum Verknüpfen auf der Karte", "0", has(home, `action="/account/discord/connect"`))

	// ---------- Bilder ----------
	icon, banner := anonymous.get(t, iconPath), anonymous.get(t, bannerPath)
	s.check(t, "Icon: PNG aus dem Cache des Servers, ein Jahr zu behalten", "200|image/png|1|1",
		icon.code()+"|"+icon.header("Content-Type")+"|"+boolText(strings.Contains(icon.header("Cache-Control"), "immutable"))+"|"+
			boolText(icon.Body == string(discordtest.IconPNG())))
	s.check(t, "Banner: im Standard (weißes Logo oben) nicht ausgeliefert", "404", banner.code())
	s.check(t, "Andere Hashes und Pfadtricks: 404", "404|404|404|404",
		anonymous.get(t, "/discord/server-icon/"+discordCardOtherIconHash).code()+"|"+anonymous.get(t, "/discord/server-banner/"+discordCardIconHash).code()+"|"+
			anonymous.get(t, "/discord/server-icon/..%2f..%2fetc%2fpasswd").code()+"|"+anonymous.get(t, "/discord/server-icon/").code())
	s.check(t, "Nur lesen: POST auf ein Bild gibt es nicht", "404", anonymous.post(t, iconPath, nil).code())

	// ---------- Discord-Logo: eine statische Datei von Respawn, kein Kontakt zu Discord ----------
	whiteLogo, blurpleLogo := anonymous.get(t, "/static/img/discord-logo-white.svg"), anonymous.get(t, "/static/img/discord-logo-blurple.svg")
	s.check(t, "Gast: Karte mit dem weißen Discord-Logo aus der eigenen Auslieferung", "1|1|0|0",
		has(home, `<img class="discord-card__logo" src="/static/img/discord-logo-white.svg?v=`)+"|"+has(home, `alt="Discord"`)+"|"+
			has(home, "discord.com/assets")+"|"+has(home, "discord-card__banner"))
	s.check(t, "Beide Logos: SVG aus der eigenen Auslieferung, in verschiedenen Farben", "200|image/svg+xml|1|200|image/svg+xml|1|1|1",
		whiteLogo.code()+"|"+whiteLogo.header("Content-Type")+"|"+boolText(strings.Contains(whiteLogo.Body, "<svg"))+"|"+
			blurpleLogo.code()+"|"+blurpleLogo.header("Content-Type")+"|"+boolText(strings.Contains(blurpleLogo.Body, "<svg"))+"|"+
			boolText(strings.Contains(whiteLogo.Body, `fill="white"`))+"|"+boolText(strings.Contains(blurpleLogo.Body, `fill="#5865F2"`)))

	// ---------- Oben auf der Karte: die Auswahl im Admin ----------
	headerAdminPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Admin-Seite: drei Möglichkeiten für oben auf der Karte, das weiße Logo ist gewählt", "1|1|1|0|0",
		has(headerAdminPage, `name="server_card_header" value="logo_white" checked`)+"|"+
			has(headerAdminPage, `name="server_card_header" value="logo_blurple"`)+"|"+
			has(headerAdminPage, `name="server_card_header" value="banner"`)+"|"+
			has(headerAdminPage, `value="logo_blurple" checked`)+"|"+has(headerAdminPage, `value="banner" checked`))

	// Blaues Logo: gespeichert, sofort auf der Seite, das Banner wird dabei nicht ausgeliefert
	s.check(t, "Blaues Logo wählen → Weiterleitung, gespeichert", "/admin/settings/discord|logo_blurple",
		saveCardWithHeader(true, discordTextChannelID, "logo_blurple").header("HX-Redirect")+"|"+storedHeader())
	blurpleHome := anonymous.get(t, "/").Body
	s.check(t, "Gast: blaues Logo oben, weder weißes Logo noch Banner", "1|0|0",
		has(blurpleHome, `<img class="discord-card__logo" src="/static/img/discord-logo-blurple.svg?v=`)+"|"+
			has(blurpleHome, "discord-logo-white.svg")+"|"+has(blurpleHome, "discord-card__banner"))
	blurpleAdminPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "… Admin-Seite: blaues Logo gewählt, die Vorschau zeigt es", "1|1",
		has(blurpleAdminPage, `value="logo_blurple" checked`)+"|"+has(blurpleAdminPage, "discord-logo-blurple.svg"))
	s.check(t, "… die Banner-Route liefert nichts aus", "404", anonymous.get(t, bannerPath).code())

	// Server-Banner: statt eines Logos, das Bild kommt von Respawn selbst
	s.check(t, "Server-Banner wählen → Weiterleitung, gespeichert", "/admin/settings/discord|banner",
		saveCardWithHeader(true, discordTextChannelID, "banner").header("HX-Redirect")+"|"+storedHeader())
	bannerHome := anonymous.get(t, "/").Body
	s.check(t, "Gast: Banner oben, kein Logo", "1|0|0",
		has(bannerHome, `<img class="discord-card__banner" src="`+bannerPath+`"`)+"|"+has(bannerHome, "discord-card__logo")+"|"+
			has(bannerHome, "discord-card__brand"))
	bannerImage := anonymous.get(t, bannerPath)
	s.check(t, "Banner-Route im Banner-Modus: PNG, anderes Bild als das Icon, ein Jahr zu behalten", "200|image/png|1|1",
		bannerImage.code()+"|"+bannerImage.header("Content-Type")+"|"+boolText(bannerImage.Body == string(discordtest.BannerPNG()))+"|"+
			boolText(strings.Contains(bannerImage.header("Cache-Control"), "immutable")))
	bannerAdminPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "… Admin-Seite: Banner gewählt, kein Hinweis (der Server hat eins), Vorschau mit Banner", "1|0|1",
		has(bannerAdminPage, `value="banner" checked`)+"|"+has(bannerAdminPage, "Der Server hat kein Banner")+"|"+
			has(bannerAdminPage, `<img class="discord-card__banner" src="`+bannerPath+`"`))

	// Ungültige Wahl: Feldfehler, nichts gespeichert, der Wert wird nirgends zurückgegeben
	savedSettings := "true|" + discordTextChannelID + "|fakeInvite1"
	for _, badHeader := range []string{"logo_black", "", "BANNER", "banner ", "<script>alert(1)</script>"} {
		rejected := saveCardWithHeader(true, discordTextChannelID, badHeader)
		s.check(t, "Ungültige Wahl "+strconv.Quote(badHeader)+": Feldfehler als Fragment (HTMX 200), Banner bleibt gewählt, nichts gespeichert",
			"200|1|1|1|0|banner|"+savedSettings,
			rejected.code()+"|"+has(rejected.Body, "Bitte eine der Möglichkeiten auswählen.")+"|"+has(rejected.Body, `id="discord-step-server-card"`)+"|"+
				has(rejected.Body, `value="banner" checked`)+"|"+has(rejected.Body, "<script>alert(1)")+"|"+storedHeader()+"|"+settings())
	}
	s.check(t, "Ungültige Wahl ohne HTMX: 422 mit ganzer Seite", "422|1",
		admin.post(t, discordCardPath, formValues("is_server_card_enabled", "on", "server_card_header", "logo_black", "invite_channel_id", discordTextChannelID)).code()+"|"+
			has(admin.post(t, discordCardPath, formValues("server_card_header", "logo_black")).Body, `class="area-nav"`))
	s.check(t, "Das Feld fehlt ganz (kein Browser lässt es weg): 422, nichts geändert", "422|banner",
		admin.post(t, discordCardPath, formValues("is_server_card_enabled", "on", "invite_channel_id", discordTextChannelID)).code()+"|"+storedHeader())

	// Der Server hat kein Banner (Discord gibt eins erst ab Boost-Stufe 2): das weiße Logo steht dort, der Admin erfährt es
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.BannerHash = "" })
	refresh()
	noBannerHome := anonymous.get(t, "/").Body
	noBannerAdminPage := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Banner gewählt, Server ohne Banner: weißes Logo oben, Hinweis im Admin, Wahl bleibt gespeichert", "1|0|1|banner",
		has(noBannerHome, `<img class="discord-card__logo" src="/static/img/discord-logo-white.svg?v=`)+"|"+has(noBannerHome, "discord-card__banner")+"|"+
			has(noBannerAdminPage, "Der Server hat kein Banner")+"|"+storedHeader())
	s.check(t, "… die Banner-Route liefert nichts aus", "404", anonymous.get(t, bannerPath).code())
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.BannerHash = discordCardBannerHash })
	refresh()
	s.check(t, "Hat der Server wieder ein Banner, steht es wieder oben (ohne neue Wahl)", "1|0",
		has(anonymous.get(t, "/").Body, `<img class="discord-card__banner" src="`+bannerPath+`"`)+"|"+
			has(admin.get(t, "/admin/settings/discord").Body, "Der Server hat kein Banner"))

	// Zurück zum Standard für die folgenden Abschnitte
	s.check(t, "Wieder das weiße Logo wählen", "/admin/settings/discord|logo_white|"+savedSettings,
		saveCard(true, discordTextChannelID).header("HX-Redirect")+"|"+storedHeader()+"|"+settings())

	// ---------- Der Knopf je Besucher ----------
	member, _ := s.registerLocally(t, "DcBanner", "dc-banner@example.org")
	memberID := s.queryText(t, "SELECT id FROM users WHERE email='dc-banner@example.org'")
	requireID(t, "memberID", memberID)
	memberPage := member.get(t, "/").Body
	s.check(t, "Angemeldet ohne Verknüpfung: „Mit Discord verknüpfen“ (normales Formular), kein Einladungslink", "1|1|0|0",
		hasCard(memberPage)+"|"+has(memberPage, `<form action="/account/discord/connect" method="post">`)+"|"+
			has(memberPage, "discord.gg/")+"|"+has(memberPage, `hx-post="/account/discord/connect"`))
	s.check(t, "Verknüpfen (Auto-Beitritt)", "303 /account",
		s.linkDiscordAccount(t, member, discordtest.OAuthUser{ID: discordCardUserID, Username: "dc_banner"}))
	memberPage = member.get(t, "/").Body
	s.check(t, "Verknüpft und auf dem Server: „Server öffnen“ ohne Formular", "1|0|1",
		has(memberPage, `href="https://discord.com/channels/`+discordGuildID+`" target="_blank" rel="noopener"`)+"|"+
			has(memberPage, `action="/account/discord/connect"`)+"|"+has(memberPage, "Server öffnen"))
	s.check(t, "Der Gast sieht weiter den Einladungslink", "1|0",
		has(anonymous.get(t, "/").Body, "https://discord.gg/fakeInvite1")+"|"+has(anonymous.get(t, "/").Body, "Server öffnen"))

	// Übernahme: der Administrator sieht als übernommenes Konto den Gästeknopf (Verknüpfen ist gesperrt)
	s.check(t, "Admin übernimmt das Mitglied", "/", admin.postHTMX(t, "/admin/users/"+memberID+"/impersonate", nil).header("HX-Redirect"))
	impersonatedPage := admin.get(t, "/").Body
	s.check(t, "… die Karte zeigt den Einladungslink, kein Formular", "1|1|0",
		hasCard(impersonatedPage)+"|"+has(impersonatedPage, "https://discord.gg/fakeInvite1")+"|"+has(impersonatedPage, `action="/account/discord/connect"`))
	s.check(t, "Übernahme beenden", "303 /admin/users/"+memberID, admin.post(t, "/impersonation/end", nil).codeAndRedirect())

	// Ausgetreten: der nächste Abgleich merkt es, die Karte bietet das erneute Verknüpfen an
	fake.RemoveMember(discordGuildID, discordCardUserID)
	s.check(t, "Abgleich", "200", admin.postHTMX(t, "/admin/settings/discord/sync", nil).code())
	leftPage := member.get(t, "/").Body
	s.check(t, "Ausgetreten: „Erneut verknüpfen“ statt „Server öffnen“", "1|0",
		has(leftPage, "Erneut verknüpfen</button>")+"|"+has(leftPage, "Server öffnen"))

	// Lösen: wieder „Mit Discord verknüpfen“
	s.check(t, "Verknüpfung lösen", "/account", member.postHTMX(t, "/account/discord/unlink", nil).header("HX-Redirect"))
	s.check(t, "… die Karte bietet wieder das Verknüpfen an", "1|0",
		has(member.get(t, "/").Body, "Mit Discord verknüpfen</button>")+"|"+has(member.get(t, "/").Body, "Erneut verknüpfen"))

	// Eine Verknüpfung, die an Respawn vorbei in der Tabelle steht, übernimmt die nächste Aktualisierung
	s.queryText(t, `INSERT INTO discord_links (user_id, discord_user_id, username, is_guild_member) VALUES ($1, $2, 'dc_banner', true) RETURNING user_id`,
		memberID, discordCardUserID)
	refresh()
	s.check(t, "Verknüpfung direkt in der Tabelle: nach der Aktualisierung „Server öffnen“", "1",
		has(member.get(t, "/").Body, "Server öffnen"))
	s.queryText(t, "DELETE FROM discord_links WHERE user_id=$1 RETURNING user_id", memberID)
	refresh()
	s.check(t, "… und wieder gelöscht: „Mit Discord verknüpfen“", "1",
		has(member.get(t, "/").Body, "Mit Discord verknüpfen</button>"))

	// ---------- Admin-Seite: Status, Vorschau, Prüfliste ----------
	adminPage = admin.get(t, "/admin/settings/discord").Body
	s.check(t, "Admin-Seite: Status, Zahlen, Einladung und Vorschau für Gäste", "1|1|1|1|1",
		has(adminPage, "wird angezeigt")+"|"+has(adminPage, "318, davon 42 online")+"|"+
			has(adminPage, `href="https://discord.gg/fakeInvite1"`)+"|"+has(adminPage, "Vorschau für Gäste")+"|"+hasCard(adminPage))
	checks := admin.getHTMX(t, "/admin/settings/discord/checks").Body
	s.check(t, "Prüfliste: Einladung im Banner-Kanal möglich", "1|1",
		has(checks, "Einladung im Banner-Kanal möglich")+"|"+has(checks, "Kanal: #turnier-ankuendigungen"))

	// ---------- Rückfälle ----------
	// Einladung in Discord gelöscht: die nächste Aktualisierung legt eine neue an
	fake.DeleteInvite("fakeInvite1")
	refresh()
	s.check(t, "Einladung gelöscht → neue Einladung, Link folgt", "fakeInvite2|1|0",
		inviteCodes(fake.Invites(discordGuildID))+"|"+has(anonymous.get(t, "/").Body, "https://discord.gg/fakeInvite2")+"|"+
			has(anonymous.get(t, "/").Body, "fakeInvite1"))

	// Vanity-URL hat Vorrang
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.VanityURLCode = discordCardVanityCode })
	refresh()
	s.check(t, "Vanity-URL des Servers hat Vorrang", "1", has(anonymous.get(t, "/").Body, "https://discord.gg/"+discordCardVanityCode))
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.VanityURLCode = "" })

	// Neues Icon: neue Adresse, die alte gibt es nicht mehr
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.IconHash = discordCardOtherIconHash })
	refresh()
	s.check(t, "Neues Icon: neue Adresse auf der Seite, die alte 404", "1|404|200",
		has(anonymous.get(t, "/").Body, `src="/discord/server-icon/`+discordCardOtherIconHash+`"`)+"|"+anonymous.get(t, iconPath).code()+"|"+
			anonymous.get(t, "/discord/server-icon/"+discordCardOtherIconHash).code())
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.IconHash = discordCardIconHash })

	// Discord nicht erreichbar: die Karte bleibt, die Admin-Seite meldet es
	fake.RateLimitNextRequest(time.Hour)
	refresh()
	s.check(t, "Discord nicht erreichbar: letzte Karte bleibt, Admin-Seite meldet es", "1|1",
		hasCard(anonymous.get(t, "/").Body)+"|"+has(admin.get(t, "/admin/settings/discord").Body, "Discord war beim letzten Versuch nicht erreichbar"))
	refresh()
	s.check(t, "… beim nächsten Mal wieder in Ordnung", "0", has(admin.get(t, "/admin/settings/discord").Body, "Discord war beim letzten Versuch nicht erreichbar"))

	// Servername mit Skript: nur maskiert
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.Name = discordXSSName })
	refresh()
	xssHome := anonymous.get(t, "/").Body
	s.check(t, "Servername mit <script>: nur maskiert, nirgends roh", "1|0",
		has(xssHome, discordXSSEscaped)+"|"+has(xssHome, discordXSSName))
	xssAdmin := admin.get(t, "/admin/settings/discord").Body
	s.check(t, "… auch in Status und Vorschau der Admin-Seite", "1|0", has(xssAdmin, discordXSSEscaped)+"|"+has(xssAdmin, "<script>alert(1)"))
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) { guild.Name = discordGuildName })
	refresh()

	// Ohne Kanal und ohne Vanity-URL: Karte ohne Knopf für Gäste, Hinweis in der Admin-Seite
	s.check(t, "Kanal entfernen → Weiterleitung", "/admin/settings/discord", saveCard(true, "").header("HX-Redirect"))
	noInvite := anonymous.get(t, "/").Body
	s.check(t, "Ohne Einladung: Karte ohne Knopf für Gäste", "1|0|0",
		hasCard(noInvite)+"|"+has(noInvite, "discord-card__button")+"|"+has(noInvite, "discord.gg/"))
	s.check(t, "… die Admin-Seite sagt, was fehlt", "1", has(admin.get(t, "/admin/settings/discord").Body, "Ohne Einladung zeigt der Banner Gästen keinen Knopf"))
	s.check(t, "… Kanal und Code gespeichert als leer", "true||", settings())

	// ---------- Ausschalten ----------
	s.check(t, "Kanal wieder wählen", "/admin/settings/discord", saveCard(true, discordTextChannelID).header("HX-Redirect"))
	s.check(t, "Karte ausschalten (Kanal bleibt)", "/admin/settings/discord", saveCard(false, discordTextChannelID).header("HX-Redirect"))
	s.check(t, "Aus: keine Karte, Bilder 404 – sofort, ohne Aktualisierung", "0|404|404",
		hasCard(anonymous.get(t, "/").Body)+"|"+anonymous.get(t, iconPath).code()+"|"+anonymous.get(t, bannerPath).code())
	s.check(t, "… Admin-Seite: ausgeschaltet", "1", has(admin.get(t, "/admin/settings/discord").Body, "ausgeschaltet"))
	refresh()
	// Das Speichern aktualisiert die Karte vor der Weiterleitung: Sie ist gleich danach da
	s.check(t, "Karte wieder an: gleich nach dem Speichern da", "1",
		hasCard(func() string { saveCard(true, discordTextChannelID); return anonymous.get(t, "/").Body }()))
	s.check(t, "Anbindung aus: Karte sofort weg (Einstellung bleibt)", "0|true",
		func() string {
			admin.postHTMX(t, "/admin/settings/discord/activation", nil)
			return hasCard(anonymous.get(t, "/").Body) + "|" + s.queryText(t, "SELECT is_server_card_enabled::text FROM discord_settings WHERE id=1")
		}())

	// ---------- Aufräumen: Karte und Kanal aus, Server wie vorher ----------
	saveCard(false, "")
	fake.UpdateGuild(discordGuildID, func(guild *discordtest.Guild) {
		guild.IconHash, guild.BannerHash, guild.MemberCount, guild.OnlineCount = "", "", 0, 0
	})
	s.check(t, "Aufgeräumt: Karte aus, ohne Kanal, oben wieder das weiße Logo", "false|||logo_white",
		settings()+"|"+storedHeader())
	s.check(t, "… Anbindung aus", "false", s.queryText(t, "SELECT is_enabled::text FROM discord_settings WHERE id=1"))
}

// inviteCodes fasst die Codes der Einladungen eines Servers zu einem Text zusammen (durch Komma getrennt).
func inviteCodes(invites []discordtest.Invite) string {
	codes := make([]string, 0, len(invites))
	for _, invite := range invites {
		codes = append(codes, invite.Code)
	}
	return strings.Join(codes, ",")
}
