//go:build e2e

package e2e

// Teil des Bereichs „Discord-Nachrichten“: Eine Verknüpfung ändert sich, während Respawn auf Discord wartet – beim Senden
// einer Direktnachricht, beim Abgleich und beim Beitritt zum Server. Was Discord über das alte Konto gesagt hat, darf nie am
// neuen stehen, und das frühere Konto wird immer aufgeräumt. Voraussetzung: Anbindung an, Nickname übernehmen an.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/discord/discordtest"
)

// Discord-Konten nur für diese Prüfungen (eigener Bereich 758…, 753… gehört „Support-Discord“).
const (
	discordRelinkedID      = "758000000000000001"
	discordSyncFormerID    = "758000000000000002"
	discordSyncNextID      = "758000000000000003"
	discordJoinFormerID    = "758000000000000004"
	discordJoinFirstID     = "758000000000000005"
	discordJoinSecondID    = "758000000000000006"
	discordFailFormerID    = "758000000000000007"
	discordFailNextID      = "758000000000000008"
	discordAbortNextID     = "758000000000000009"
	discordAbortSavedID    = "758000000000000011"
	discordDeletedMemberID = "758000000000000010"
)

// discordLinkOf liefert die Verknüpfung eines Kontos als „Discord-ID|auf dem Server|DM-Kanal gemerkt|DMs blockiert“.
func (s *suite) discordLinkOf(t *testing.T, userID string) string {
	t.Helper()
	return s.queryText(t, `SELECT discord_user_id||'|'||is_guild_member||'|'||(dm_channel_id<>'')||'|'||has_blocked_direct_messages
		FROM discord_links WHERE user_id=$1`, userID)
}

// discordNicknameOf liefert den Server-Nickname beim Fake; leer heißt: Respawn hat dort aufgeräumt.
func (s *suite) discordNicknameOf(discordUserID string) string {
	member, _ := s.discordFake.GuildMember(discordGuildID, discordUserID)
	return member.Nick
}

// whileDiscordWaits hält die Anfragen method path beim Fake fest, startet action und führt change aus, sobald die erste
// ankommt. Zurück kommt das Ergebnis von action nach dem Loslassen.
func (s *suite) whileDiscordWaits(t *testing.T, method, path string, action func() string, change func()) string {
	t.Helper()
	reached, release := s.discordFake.HoldRequests(method, path)
	defer release()
	done := make(chan string, 1)
	go func() { done <- action() }()
	select {
	case <-reached:
	case result := <-done:
		t.Fatalf("%s %s kam nie an, ergebnis %q", method, path, result)
	case <-time.After(10 * time.Second):
		t.Fatalf("%s %s kam nie an", method, path)
	}
	change()
	release()
	select {
	case result := <-done:
		return result
	case <-time.After(30 * time.Second):
		t.Fatalf("%s %s: der vorgang endet nicht", method, path)
		return ""
	}
}

// checkDiscordRelinkWhileSending: member verknüpft ein anderes Discord-Konto, während eine Direktnachricht an das bisherige
// (discordUserID) unterwegs ist, das keine annimmt. send reiht die Nachricht ein und versendet sie.
func (s *suite) checkDiscordRelinkWhileSending(t *testing.T, member *client, userID, discordUserID string, send func()) {
	t.Helper()
	s.exec(t, "UPDATE discord_links SET dm_channel_id='' WHERE user_id=$1", userID)
	s.discordFake.BlockDirectMessages(discordUserID)
	s.whileDiscordWaits(t, http.MethodPost, "/users/@me/channels", func() string { send(); return "" }, func() {
		s.check(t, "Während des Sendens ein anderes Discord-Konto verknüpfen", "303 /account",
			s.linkDiscordAccount(t, member, discordtest.OAuthUser{ID: discordRelinkedID, Username: "relinked_dc"}))
	})
	s.check(t, "… neues Konto ohne Kanal und ohne „blockiert“ des alten", discordRelinkedID+"|true|false|false", s.discordLinkOf(t, userID))
}

// checkDiscordRelinkWhileSyncing: Die Verknüpfung wechselt, während der Einzelabgleich das Mitglied bei Discord nachschlägt.
func (s *suite) checkDiscordRelinkWhileSyncing(t *testing.T) {
	t.Helper()
	member, userID := s.registerDiscordMember(t, "DcRaceSync", discordSyncFormerID)
	s.exec(t, "UPDATE discord_links SET is_guild_member=false WHERE user_id=$1", userID)
	saved := s.whileDiscordWaits(t, http.MethodGet, "/guilds/"+discordGuildID+"/members/"+discordSyncFormerID,
		func() string {
			return member.postHTMX(t, "/account/profile", profileForm("DcRaceSyncNeu", "DcRaceSync@example.org")).code()
		},
		func() {
			s.exec(t, "UPDATE discord_links SET discord_user_id=$2 WHERE user_id=$1", userID, discordSyncNextID)
		})
	s.check(t, "Verknüpfung wechselt während des Abgleichs: neues Konto gilt nicht als auf dem Server", "200|"+discordSyncNextID+"|false|false|false",
		saved+"|"+s.discordLinkOf(t, userID))
}

// checkDiscordRelinkWhileJoining: Zwei Browser desselben Kontos. Der erste wartet beim Beitritt zum Server, im zweiten wird
// ein anderes Discord-Konto verknüpft bzw. die Verknüpfung gelöst. Der spätere gewinnt, der frühere meldet keinen Fehler.
func (s *suite) checkDiscordRelinkWhileJoining(t *testing.T) {
	t.Helper()
	firstBrowser, userID := s.registerDiscordMember(t, "DcRaceJoin", discordJoinFormerID)
	secondBrowser := s.newClient(t)
	secondBrowser.post(t, "/login", formValues("email", "DcRaceJoin@example.org", "password", "respawn123"))
	linkFirst := func() string {
		return s.linkDiscordAccount(t, firstBrowser, discordtest.OAuthUser{ID: discordJoinFirstID, Username: "first_dc"})
	}
	joinPath := "/guilds/" + discordGuildID + "/members/" + discordJoinFirstID

	// 1. Der zweite Browser verknüpft ein anderes Discord-Konto
	s.check(t, "Vorher: Nickname am bisherigen Discord-Konto", "DcRaceJoin", s.discordNicknameOf(discordJoinFormerID))
	first := s.whileDiscordWaits(t, http.MethodPut, joinPath, linkFirst, func() {
		s.check(t, "Zweiter Browser verknüpft ein anderes Discord-Konto", "303 /account",
			s.linkDiscordAccount(t, secondBrowser, discordtest.OAuthUser{ID: discordJoinSecondID, Username: "second_dc"}))
	})
	s.check(t, "… der erste meldet keinen Fehler, der zweite gewinnt", "303 /account|"+discordJoinSecondID+"|true|false|false",
		first+"|"+s.discordLinkOf(t, userID))
	s.check(t, "… beide Änderungen kamen an: bisheriges Konto aufgeräumt, neues mit Nickname", "||DcRaceJoin",
		s.discordNicknameOf(discordJoinFormerID)+"|"+s.discordNicknameOf(discordJoinFirstID)+"|"+s.discordNicknameOf(discordJoinSecondID))

	// 2. Der zweite Browser löst die Verknüpfung
	first = s.whileDiscordWaits(t, http.MethodPut, joinPath, linkFirst, func() {
		s.check(t, "Zweiter Browser löst die Verknüpfung während des Beitritts", "303 /account",
			secondBrowser.post(t, "/account/discord/unlink", nil).codeAndRedirect())
	})
	s.check(t, "… der erste meldet keinen Fehler, die Verknüpfung bleibt gelöst", "303 /account|",
		first+"|"+s.discordLinkOf(t, userID))
	s.check(t, "… das Discord-Konto davor ist aufgeräumt", "", s.discordNicknameOf(discordJoinSecondID))
}

// registerDiscordMember registriert ein Konto (E-Mail nickname@example.org) und verknüpft es mit einem Discord-Konto.
func (s *suite) registerDiscordMember(t *testing.T, nickname, discordUserID string) (*client, string) {
	t.Helper()
	member, _ := s.registerLocally(t, nickname, nickname+"@example.org")
	userID := s.queryText(t, "SELECT id FROM users WHERE nickname=$1", nickname)
	requireID(t, nickname, userID)
	s.check(t, nickname+" verknüpfen", "303 /account",
		s.linkDiscordAccount(t, member, discordtest.OAuthUser{ID: discordUserID, Username: "dc_" + discordUserID}))
	return member, userID
}

// checkDiscordLinkSavedButUnfinished: Die Verknüpfung ist gespeichert, danach geht etwas schief. Das bisherige Discord-Konto
// verliert trotzdem, was Respawn ihm gegeben hat. Zuletzt: Das Konto selbst wird beim Speichern gelöscht.
func (s *suite) checkDiscordLinkSavedButUnfinished(t *testing.T) {
	t.Helper()
	member, userID := s.registerDiscordMember(t, "DcRaceFail", discordFailFormerID)

	// 1. Die Datenbank nimmt „auf dem Server“ nicht an
	s.exec(t, `CREATE FUNCTION refuse_guild_member() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`)
	s.exec(t, `CREATE TRIGGER refuse_guild_member BEFORE UPDATE ON discord_links FOR EACH ROW
		WHEN (NEW.is_guild_member AND NEW.discord_user_id = '`+discordFailNextID+`') EXECUTE FUNCTION refuse_guild_member()`)
	linked := s.linkDiscordAccount(t, member, discordtest.OAuthUser{ID: discordFailNextID, Username: "next_dc"})
	s.exec(t, "DROP TRIGGER refuse_guild_member ON discord_links")
	s.exec(t, "DROP FUNCTION refuse_guild_member()")
	s.check(t, "Mitgliedschaft nicht speicherbar: verknüpft, bisheriges Konto aufgeräumt, neues mit Nickname",
		"303 /account|"+discordFailNextID+"|false|false|false||DcRaceFail",
		linked+"|"+s.discordLinkOf(t, userID)+"|"+s.discordNicknameOf(discordFailFormerID)+"|"+s.discordNicknameOf(discordFailNextID))

	// 2. Der Browser bricht ab, während Discord das Mitglied aufnimmt. Die Anfrage geht ohne Netz an die App: So ist ihr
	//    Context mit abort() sofort beendet, und es gibt nichts abzuwarten
	_, state, _ := s.startDiscordLinking(t, member)
	callbackURL := s.baseURL + discordCallbackURL(s.discordFake.AuthorizeUser(discordtest.OAuthUser{ID: discordAbortNextID, Username: "abort_dc"}), state)
	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	request := httptest.NewRequestWithContext(requestContext, http.MethodGet, callbackURL, nil)
	for _, cookie := range member.httpClient.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	s.whileDiscordWaits(t, http.MethodPut, "/guilds/"+discordGuildID+"/members/"+discordAbortNextID, func() string {
		s.application.Handler.ServeHTTP(recorder, request)
		return ""
	}, abort)
	s.check(t, "Browser bricht beim Beitritt ab: trotzdem fertig verknüpft, bisheriges Konto aufgeräumt, neues mit Nickname",
		"303|"+discordAbortNextID+"|true|false|false||DcRaceFail", strconv.Itoa(recorder.Code)+"|"+s.discordLinkOf(t, userID)+"|"+
			s.discordNicknameOf(discordFailNextID)+"|"+s.discordNicknameOf(discordAbortNextID))
	s.checkDiscordLinkSavedAfterAbort(t, userID)

	// 3. Das Konto wird gelöscht, während die Verknüpfung gespeichert wird
	deleted, _ := s.registerLocally(t, "DcRaceWeg", "DcRaceWeg@example.org")
	deletedID, err := strconv.ParseInt(s.queryText(t, "SELECT id FROM users WHERE nickname='DcRaceWeg'"), 10, 64)
	if err != nil {
		t.Fatalf("konto DcRaceWeg: %v", err)
	}
	_, state, _ = s.startDiscordLinking(t, deleted)
	code := s.discordFake.AuthorizeUser(discordtest.OAuthUser{ID: discordDeletedMemberID, Username: "deleted_dc"})
	s.check(t, "Konto beim Verknüpfen gelöscht → 404 mit Meldung, nicht auf dem Server", "404|1|0|0",
		s.duringDeletion(t, "DELETE FROM users WHERE id=$1", deletedID, lockSide{"Discord verknüpfen", func(context.Context) string {
			answer := deleted.get(t, discordCallbackURL(code, state))
			return answer.code() + "|" + has(answer.Body, "Dieses Konto gibt es nicht (mehr).")
		}})+"|"+s.queryText(t, "SELECT count(*) FROM discord_links WHERE discord_user_id=$1", discordDeletedMemberID)+"|"+
			func() string {
				_, isMember := s.discordFake.GuildMember(discordGuildID, discordDeletedMemberID)
				return boolText(isMember)
			}())
}

// checkDiscordLinkSavedAfterAbort: Die Anfrage ist schon beendet, wenn die Verknüpfung gespeichert bzw. gelöst wird. Hinge
// das Speichern an ihr, könnte der COMMIT gelungen sein, während der Aufrufer nur den Abbruch sieht und LinkChanged
// ausbleibt. Ein eigener Service auf derselben Datenbank zählt die Ereignisse, ohne den Fake zu fragen.
func (s *suite) checkDiscordLinkSavedAfterAbort(t *testing.T, userID string) {
	t.Helper()
	service, err := discord.Load(context.Background(), s.db, auth.NewStore(s.db), nil, s.discordFake.URL(), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("discord-service laden: %v", err)
	}
	var changes string
	service.LinkChanged.Add(func(_ context.Context, change discord.LinkChange) error {
		changes += change.PreviousDiscordUserID + "→" + change.CurrentDiscordUserID
		return nil
	})
	linkedID := s.lockID(t, "SELECT id FROM users WHERE id=$1", userID)
	abortedContext, abort := context.WithCancel(context.Background())
	abort()

	previousDiscordUserID, err := service.SaveLink(abortedContext, linkedID, discord.User{ID: discordAbortSavedID, Username: "saved_dc"})
	s.check(t, "Anfrage beim Speichern der Verknüpfung beendet: gespeichert, bisheriges Konto bekannt", "ok|"+discordAbortNextID+"|"+discordAbortSavedID+"|false|false|false",
		outcomeOf(err)+"|"+previousDiscordUserID+"|"+s.discordLinkOf(t, userID))
	err = service.SetGuildMember(abortedContext, linkedID, discordAbortSavedID, true)
	s.check(t, "… Mitgliedschaft auch", "ok|"+discordAbortSavedID+"|true|false|false", outcomeOf(err)+"|"+s.discordLinkOf(t, userID))
	err = service.Unlink(abortedContext, linkedID)
	s.check(t, "Anfrage beim Lösen beendet: gelöst, Ereignis gemeldet", "ok||"+discordAbortSavedID+"→",
		outcomeOf(err)+"|"+s.discordLinkOf(t, userID)+"|"+changes)
}
