//go:build e2e

package e2e

// Teil des Bereichs „Discord-Rollen“: Welche Rechte eine Discord-Rolle zur Verwaltungsrolle machen, die nur
// Administratoren zuordnen dürfen. Aufgerufen aus testDiscordRoleMapping.

import (
	"fmt"
	"testing"

	"respawn/internal/discord/discordtest"
)

// checkAdministrativeDiscordRights gibt einer freien Discord-Rolle nacheinander jedes Verwaltungsrecht und lässt manager
// (nur admin.access und discord.manage) sie zuordnen: immer 403. roleID ist die Respawn-Rolle, deren Zuordnung sich ändern
// soll, mappingRows der gespeicherte Stand. Am Ende sind Zuordnung und Discord-Rolle wie vorher.
func (s *suite) checkAdministrativeDiscordRights(t *testing.T, manager *client, roleID, storedDiscordRoleID string, mappingRows func() string) {
	t.Helper()
	fake, field, storedMappings := s.discordFake, "discord_role_id_"+roleID, mappingRows()
	setPermission := func(permission uint64) {
		fake.AddRole(discordGuildID, discordtest.Role{ID: discordXSSRoleID, Name: discordXSSName, Position: 1, Permissions: permission})
	}
	save := func(sender *client, discordRoleID string) response {
		return sender.postHTMX(t, "/admin/settings/discord/roles", formValues(field, discordRoleID))
	}

	// 1. Jedes Recht für sich, mit den Bits aus der Dokumentation von Discord
	for _, right := range []struct {
		name string
		bit  uint
	}{
		{"Kicken", 1}, {"Bannen", 2}, {"Nachrichten verwalten", 13}, {"Webhooks verwalten", 29},
		{"Emojis und Sticker verwalten", 30}, {"Threads verwalten", 34}, {"Timeout", 40},
	} {
		setPermission(uint64(1) << right.bit)
		refused := save(manager, discordXSSRoleID)
		s.check(t, "Rolle mit „"+right.name+"“ zuordnen ohne Administrator → 403 mit Meldung, nichts gespeichert", "403|1|"+storedMappings,
			refused.code()+"|"+has(refused.Body, "Discord-Rollen mit Verwaltungsrechten dürfen nur Administratoren zuordnen.")+"|"+mappingRows())
	}

	// 2. Was der Administrator zugeordnet hat, bleibt für alle speicherbar und trägt den roten Hinweis
	s.check(t, "Administrator ordnet die Rolle mit Timeout zu", "/admin/settings/discord", save(s.adminClient, discordXSSRoleID).header("HX-Redirect"))
	administratorMappings := mappingRows()
	s.check(t, "… gespeichert, zwei rote Hinweise (Discord-Admins und diese)", "1|2",
		has(administratorMappings, roleID+"="+discordXSSRoleID)+"|"+
			fmt.Sprint(countLines(manager.get(t, "/admin/settings/discord").Body, "Rolle mit Verwaltungsrechten:")))
	s.check(t, "… unverändert speichern geht auch ohne Administrator", "/admin/settings/discord|"+administratorMappings,
		save(manager, discordXSSRoleID).header("HX-Redirect")+"|"+mappingRows())

	// 3. „@everyone erwähnen“ bringen neue Discord-Rollen oft schon mit: kein Verwaltungsrecht
	setPermission(1 << 17)
	save(s.adminClient, storedDiscordRoleID)
	s.check(t, "Rolle mit „@everyone erwähnen“ zuordnen geht ohne Administrator", "/admin/settings/discord|1",
		save(manager, discordXSSRoleID).header("HX-Redirect")+"|"+has(mappingRows(), roleID+"="+discordXSSRoleID))

	// 4. Zurück zum Ausgangsstand
	setPermission(0)
	save(s.adminClient, storedDiscordRoleID)
	s.check(t, "Zuordnung wie vorher", storedMappings, mappingRows())
}
