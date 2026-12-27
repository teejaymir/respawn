//go:build e2e

package e2e

// Teil des Bereichs „Discord-Rollenabgleich“: Antwortet Discord zu einem einzelnen Mitglied mit einem Fehler, hält das den Abgleich
// der anderen nicht auf (#253). Bei einem Ausfall und bei zu vielen Anfragen endet er weiterhin sofort.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"respawn/internal/discord/discordtest"
)

// checkFailingDiscordMember läuft am Ende von testDiscordRoleSync und hinterlässt Mitglieder und Zuordnung wie vorgefunden. Anna
// (nicht verknüpft) kommt vor Pia dran, orgaField ist das Formularfeld für die Discord-Rolle der Orga.
func (s *suite) checkFailingDiscordMember(t *testing.T, orgaField string) {
	fake, admin := s.discordFake, s.adminClient
	defer fake.FailMemberChanges(nil)
	const abortedMessage = "(abgebrochen)"
	const failedMessage = " konnte nicht vollständig abgeglichen werden: Discord meldete einen Fehler (Details im Log)."
	roleIDsOf := func(discordUserID string) []string {
		member, _ := fake.GuildMember(discordGuildID, discordUserID)
		return member.RoleIDs
	}
	hasRole := func(discordUserID, roleID string) string {
		return fmt.Sprint(slices.Contains(roleIDsOf(discordUserID), roleID))
	}
	run := func() string {
		s.application.SynchronizeDiscordMembers(context.Background(), s.appLogger)
		return admin.get(t, "/admin/settings/discord").Body
	}
	rolesOfAnna := roleIDsOf(discordAnnaID)
	pia, _ := fake.GuildMember(discordGuildID, discordSyncPiaID)
	// disarrange: Anna hat eine zugeordnete Rolle, die ihr nicht zusteht, Pia fehlen ihre Rollen und der Nickname
	disarrange := func() {
		fake.FailMemberChanges(nil)
		fake.SetMemberRoles(discordGuildID, discordAnnaID, append(slices.Clone(rolesOfAnna), discordSyncNewRoleID))
		fake.AddMember(discordGuildID, discordtest.Member{UserID: pia.UserID, Username: pia.Username})
	}
	failFor := func(discordUserID string, status int) {
		fake.FailMemberChanges(func(userID, _ string) int {
			if userID == discordUserID {
				return status
			}
			return 0
		})
	}

	// ---------- Voller Lauf ----------
	disarrange()
	failFor(discordAnnaID, http.StatusInternalServerError)
	page := run()
	s.check(t, "Discord meldet zu einem Mitglied einen Fehler: das nächste bekommt seine Rollen", "true|true|true",
		hasRole(discordAnnaID, discordSyncNewRoleID)+"|"+hasRole(discordSyncPiaID, discordSyncNewRoleID)+"|"+hasRole(discordSyncPiaID, discordSyncCreatedOrga))
	s.check(t, "… der Bericht nennt das eine, der Lauf ist nicht abgebrochen", "1|0",
		has(page, "@anna_dc"+failedMessage)+"|"+has(page, abortedMessage))

	// Eine Rolle und der Nickname scheitern: die andere Rolle kommt an, und das Mitglied steht nur einmal im Bericht
	disarrange()
	fake.FailMemberChanges(func(userID, roleID string) int {
		if userID == discordSyncPiaID && roleID != discordSyncCreatedOrga {
			return http.StatusServiceUnavailable
		}
		return 0
	})
	page = run()
	s.check(t, "Eine Rolle und der Nickname scheitern, die andere Rolle kommt an", "false|true|1|0",
		hasRole(discordSyncPiaID, discordSyncNewRoleID)+"|"+hasRole(discordSyncPiaID, discordSyncCreatedOrga)+"|"+
			fmt.Sprint(strings.Count(page, "@pia_dc"+failedMessage))+"|"+has(page, abortedMessage))

	// ---------- Gegenprobe: zu viele Anfragen ----------
	disarrange()
	failFor(discordAnnaID, http.StatusTooManyRequests)
	page = run()
	s.check(t, "Gegenprobe: Discord bremst mitten im Lauf: abgebrochen, das nächste Mitglied wird nicht mehr versucht", "1|false",
		has(page, abortedMessage)+"|"+hasRole(discordSyncPiaID, discordSyncNewRoleID))

	// ---------- Zuordnung entfernt ----------
	// Der volle Lauf holt das nicht nach: Eine Rolle ohne Zuordnung gehört Respawn nicht mehr
	mapOrga := func(discordRoleID string) string {
		return admin.postHTMX(t, "/admin/settings/discord/roles", formValues(orgaField, discordRoleID)).header("HX-Redirect")
	}
	restore := func() {
		fake.FailMemberChanges(nil)
		s.check(t, "Orga wieder auf ihre Discord-Rolle", "/admin/settings/discord", mapOrga(discordSyncCreatedOrga))
		fake.SetMemberRoles(discordGuildID, discordAnnaID, append(slices.Clone(rolesOfAnna), discordSyncCreatedOrga))
		fake.AddMember(discordGuildID, pia)
	}
	const stoppedMessage = "discord sync: stopped removing unmapped roles, some members may still have them"
	restore()
	failFor(discordAnnaID, http.StatusInternalServerError)
	logLength := len(appLog.String())
	s.check(t, "Zuordnung entfernen, während Discord zu einem Mitglied einen Fehler meldet", "/admin/settings/discord", mapOrga(""))
	s.check(t, "… alle anderen verlieren die Rolle, das eine steht im Log", "true|false|1|0",
		hasRole(discordAnnaID, discordSyncCreatedOrga)+"|"+hasRole(discordSyncPiaID, discordSyncCreatedOrga)+"|"+
			has(appLog.String()[logLength:], `msg="discord sync: removing an unmapped role failed" discord_user_id=`+discordAnnaID)+"|"+
			has(appLog.String()[logLength:], stoppedMessage))
	restore()
	failFor(discordAnnaID, http.StatusTooManyRequests)
	logLength = len(appLog.String())
	s.check(t, "Zuordnung entfernen, während Discord bremst", "/admin/settings/discord", mapOrga(""))
	s.check(t, "… bricht ab, und das Log nennt die Rolle, die jemand von Hand wegnehmen muss", "true|1", hasRole(discordSyncPiaID, discordSyncCreatedOrga)+"|"+
		has(appLog.String()[logLength:], `msg="`+stoppedMessage+`" discord_role_ids=`+discordSyncCreatedOrga))
	restore()

	fake.SetMemberRoles(discordGuildID, discordAnnaID, rolesOfAnna)
	page = run()
	s.check(t, "Danach läuft der Abgleich wieder ohne Fehler", "0|0", has(page, failedMessage)+"|"+has(page, abortedMessage))
}
