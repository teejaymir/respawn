//go:build e2e

package e2e

// Teil des Bereichs „Discord-Serverwechsel“: Der Knopf „Discord beitreten“ führt nach einem Wechsel nie mehr auf den alten
// Server – auch nicht bei Installationen, deren Datenbank noch Kanal und Einladung des alten Servers enthält.

import (
	"context"
	"strconv"
	"testing"

	"respawn/internal/discord/discordtest"
)

// checkDiscordInviteAfterServerChange wechselt mit eingeschaltetem Banner den Server und stellt danach den Altbestand direkt
// in der Datenbank her. Die Einladung legt der Test selbst beim Fake an, damit der Bereich „Discord-Banner“ seine erste
// Einladung weiter selbst erstellt. Am Ende sind Anbindung und Banner aus und der erste Server gewählt.
func (s *suite) checkDiscordInviteAfterServerChange(t *testing.T) {
	t.Helper()
	admin, anonymous, fake := s.adminClient, s.anonymous, s.discordFake
	const formerInviteCode = "alteEinladung"
	refresh := func() { s.application.RefreshDiscordServerCard(context.Background()) }
	save := func(path string, form ...string) string {
		return admin.postHTMX(t, "/admin/settings/discord/"+path, formValues(form...)).header("HX-Redirect")
	}
	// guestCard: Karte sichtbar | Knopf | Link auf die alte Einladung
	guestCard := func() string {
		page := anonymous.get(t, "/").Body
		return has(page, `class="discord-card"`) + "|" + has(page, "discord-card__button") + "|" + has(page, "discord.gg/"+formerInviteCode)
	}
	inviteRequests := func() string {
		count := 0
		for _, request := range fake.Requests() {
			if request.Method == "POST" && request.Path == "/api/v10/channels/"+discordTextChannelID+"/invites" {
				count++
			}
		}
		return strconv.Itoa(count)
	}

	// 1. Banner auf dem ersten Server mit Einladung
	fake.AddInvite(discordtest.Invite{Code: formerInviteCode, GuildID: discordGuildID, ChannelID: discordTextChannelID})
	defer fake.DeleteInvite(formerInviteCode)
	s.check(t, "Anbindung und Banner einschalten", "/admin/settings/discord|/admin/settings/discord", save("activation", "is_enabled", "on")+"|"+
		save("server-card", "is_server_card_enabled", "on", "server_card_header", "logo_white", "invite_channel_id", discordTextChannelID))
	s.check(t, "Gast sieht den Knopf mit der Einladung", "1|1|1", guestCard())
	requestsBefore := inviteRequests()

	// 2. Serverwechsel: weder Knopf noch alte Angaben, vor und nach der Aktualisierung
	s.check(t, "Anderen Server speichern", "/admin/settings/discord", save("server", "guild_id", discordXSSGuildID))
	s.check(t, "… Kanal und Einladung leer", "|", s.queryText(t, "SELECT invite_channel_id||'|'||invite_code FROM discord_settings WHERE id=1"))
	s.check(t, "… sofort keine Karte des alten Servers, auch nicht im Admin", "0|0|0|0",
		guestCard()+"|"+has(admin.get(t, "/admin/settings/discord").Body, "discord.gg/"+formerInviteCode))
	refresh()
	s.check(t, "… danach die Karte des neuen Servers ohne Knopf", "1|0|0", guestCard())

	// 3. Altbestand: Kanal und Einladung des alten Servers stehen noch in der Datenbank
	s.exec(t, "UPDATE discord_settings SET invite_channel_id=$1, invite_code=$2 WHERE id=1", discordTextChannelID, formerInviteCode)
	s.check(t, "Einstellungen neu laden", "/admin/settings/discord", save("activation", "is_enabled", "on"))
	refresh()
	s.check(t, "Altbestand: Karte ohne Knopf", "1|0|0", guestCard())
	s.check(t, "… der Admin erfährt, dass der Kanal neu zu wählen ist", "1",
		has(admin.get(t, "/admin/settings/discord").Body, "Im gespeicherten Kanal ist keine Einladung möglich"))
	fake.DeleteInvite(formerInviteCode)
	refresh()
	s.check(t, "Alte Einladung in Discord gelöscht: weiter kein Knopf", "1|0|0", guestCard())
	s.check(t, "… und nie eine neue Einladung auf dem alten Server", requestsBefore+"|", inviteRequests()+"|"+inviteCodes(fake.Invites(discordGuildID)))

	// 4. Zurück: erster Server, Anbindung und Banner aus
	s.check(t, "Zurück auf den ersten Server, Anbindung und Banner aus", "/admin/settings/discord|/admin/settings/discord|/admin/settings/discord",
		save("server", "guild_id", discordGuildID)+"|"+save("server-card", "server_card_header", "logo_white")+"|"+save("activation"))
	s.check(t, "… nichts übrig", "false|false||", s.queryText(t,
		"SELECT is_enabled||'|'||is_server_card_enabled||'|'||invite_channel_id||'|'||invite_code FROM discord_settings WHERE id=1"))
}
