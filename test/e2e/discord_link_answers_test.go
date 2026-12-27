//go:build e2e

package e2e

// Teil des Bereichs „Discord-Verknüpfung“: was „Mit Discord verknüpfen“, die Rückkehr von Discord und „Lösen“ antworten, wenn sie
// ablehnen, mit Status, Text und state-Cookie. Die Reihenfolge der Prüfungen zählt mit: Übernahme, Cookie löschen, abgebrochen,
// Anbindung aus, state, Code.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// Meldungen der Ablehnungen.
const (
	discordLinkLockedText      = "Während einer Übernahme lässt sich die Discord-Verknüpfung nicht ändern."
	discordLinkDisabledText    = "Die Discord-Anbindung ist nicht eingeschaltet."
	discordLinkStateText       = "Die Verknüpfung ist abgelaufen oder wurde in einem anderen Fenster oder Konto gestartet."
	discordLinkCodeText        = "Discord hat die Anmeldung nicht bestätigt."
	discordLinkTakenText       = "Dieses Discord-Konto ist schon mit einem anderen Respawn-Konto verknüpft."
	discordLinkUnavailableText = "Discord ist gerade nicht erreichbar. Bitte in einer Minute noch einmal verknüpfen."
	discordLinkMissingText     = "Dieses Konto ist nicht mit Discord verknüpft."
)

// Rückkehr von Discord nach „Abbrechen“ und ohne state.
const (
	discordCancelledURL    = "/account/discord/callback?error=access_denied"
	discordMissingStateURL = "/account/discord/callback?code=egal"
)

// stateCookieChange sagt, was eine Antwort mit dem state-Cookie macht: "bleibt", "gelöscht" oder "gesetzt".
func stateCookieChange(answer response) string {
	for _, setCookie := range answer.Header.Values("Set-Cookie") {
		if !strings.HasPrefix(setCookie, discordStateKey) {
			continue
		}
		if strings.HasPrefix(setCookie, discordStateKey+";") && strings.Contains(setCookie, "Max-Age=0") {
			return "gelöscht"
		}
		return "gesetzt"
	}
	return "bleibt"
}

// refusalOf liefert „STATUS|Text steht da|state-Cookie“.
func refusalOf(answer response, text string) string {
	return answer.code() + "|" + has(answer.Body, text) + "|" + stateCookieChange(answer)
}

// returnWithState kehrt mit einem passenden state-Cookie des Kontos userID von Discord zurück (state „geheim“).
func returnWithState(t *testing.T, member *client, userID, callbackURL string) response {
	t.Helper()
	return member.getWithHeader(t, callbackURL, "Cookie", discordStateKey+userID+".geheim")
}

// checkDiscordLinkingWhileOff: Die Anbindung ist aus. „Abgebrochen“ geht trotzdem mit einem Hinweis zurück.
func (s *suite) checkDiscordLinkingWhileOff(t *testing.T, member *client, userID string) {
	t.Helper()
	s.check(t, "Aus: Verknüpfen 404 mit Meldung, kein Cookie", "404|1|bleibt",
		refusalOf(member.post(t, "/account/discord/connect", nil), discordLinkDisabledText))
	s.check(t, "Aus: Rückkehr mit passendem state 404 mit Meldung, Cookie gelöscht", "404|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordCallbackURL("egal", "geheim")), discordLinkDisabledText))
	s.check(t, "Aus: Rückkehr ohne state meldet „aus“, nicht „abgelaufen“", "404|1|bleibt",
		refusalOf(member.get(t, discordMissingStateURL), discordLinkDisabledText))
	cancelled := returnWithState(t, member, userID, discordCancelledURL)
	s.check(t, "Aus: Abgebrochen → /account, Cookie gelöscht", "303 /account|gelöscht", cancelled.codeAndRedirect()+"|"+stateCookieChange(cancelled))
	s.check(t, "… mit Hinweis", "1", has(member.get(t, "/account").Body, "Verknüpfung mit Discord abgebrochen."))
}

// checkDiscordLinkRefusals: Die Anbindung ist an. member (Konto userID) hat keine Verknüpfung, takenUser gehört einem anderen
// Konto. Am Ende ist nichts gespeichert.
func (s *suite) checkDiscordLinkRefusals(t *testing.T, member, admin *client, userID string, takenUser discordtest.OAuthUser) {
	t.Helper()
	// 1. state und Code
	s.check(t, "Rückkehr ohne state → 400 mit Meldung, Cookie gelöscht", "400|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordMissingStateURL), discordLinkStateText))
	s.check(t, "Rückkehr mit falschem state → 400 mit Meldung, Cookie gelöscht", "400|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordCallbackURL("egal", "falsch")), discordLinkStateText))
	s.check(t, "Rückkehr mit state eines anderen Kontos → 400 mit Meldung, Cookie gelöscht", "400|1|gelöscht",
		refusalOf(returnWithState(t, member, "1"+userID, discordCallbackURL("egal", "geheim")), discordLinkStateText))
	s.check(t, "Rückkehr ohne Cookie → 400 mit Meldung", "400|1|bleibt",
		refusalOf(member.get(t, discordCallbackURL("egal", "geheim")), discordLinkStateText))
	s.check(t, "Rückkehr ohne Code → 400 mit Meldung, Cookie gelöscht", "400|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, "/account/discord/callback?state=geheim"), discordLinkStateText))
	s.check(t, "Abgebrochen mit falschem state → trotzdem /account", "303 /account",
		returnWithState(t, member, userID, discordCancelledURL+"&state=falsch").codeAndRedirect())

	// 2. Discord lehnt ab oder antwortet nicht
	s.check(t, "Unbekannter Code → 400 mit Meldung", "400|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordCallbackURL("unbekannter-code", "geheim")), discordLinkCodeText))
	s.check(t, "… Code nicht im Log", "0", has(appLog.String(), "unbekannter-code"))
	s.discordFake.RateLimitNextRequest(10 * time.Minute)
	s.check(t, "Discord antwortet nicht → 503 mit Meldung", "503|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordCallbackURL("spaeter-code", "geheim")), discordLinkUnavailableText))
	s.check(t, "… Warnung im Log, ohne den Code", "1|0",
		has(appLog.String(), "discord token exchange failed")+"|"+has(appLog.String(), "spaeter-code"))
	s.check(t, "Discord-Konto schon vergeben → 409 mit Meldung", "409|1|gelöscht",
		refusalOf(returnWithState(t, member, userID, discordCallbackURL(s.discordFake.AuthorizeUser(takenUser), "geheim")), discordLinkTakenText))
	s.check(t, "… nichts gespeichert", "0", s.queryText(t, "SELECT count(*) FROM discord_links WHERE user_id=$1", userID))

	// 3. Lösen ohne Verknüpfung
	s.check(t, "Eigene Verknüpfung lösen ohne Verknüpfung → 404 mit Meldung", "404|1|bleibt",
		refusalOf(member.post(t, "/account/discord/unlink", nil), discordLinkMissingText))
	s.check(t, "Admin löst eine, die es nicht gibt → 404 mit Meldung", "404|1|bleibt",
		refusalOf(admin.post(t, "/admin/users/"+userID+"/discord/unlink", nil), discordLinkMissingText))
	s.check(t, "Admin löst bei einem unbekannten Konto → 404 mit eigener Meldung", "404|1|bleibt",
		refusalOf(admin.post(t, "/admin/users/999999/discord/unlink", nil), "Nutzer nicht gefunden."))
	s.check(t, "… ebenso bei einer ungültigen ID", "404|1|bleibt",
		refusalOf(admin.post(t, "/admin/users/keine-id/discord/unlink", nil), "Nutzer nicht gefunden."))
}

// checkDiscordLinkingDuringTakeover: impersonator hat das Konto userID übernommen. Alles ist gesperrt, bevor das state-Cookie
// gelesen wird: Es bleibt stehen, auch nach „Abbrechen“ bei Discord. Discord wird nicht gefragt.
func (s *suite) checkDiscordLinkingDuringTakeover(t *testing.T, impersonator *client, userID string) {
	t.Helper()
	requestCount := func() int {
		count := 0
		for _, request := range s.discordFake.Requests() {
			if request.Method == http.MethodPost && request.Path == "/api/v10/oauth2/token" {
				count++
			}
		}
		return count
	}
	before := requestCount()
	s.check(t, "Übernahme: Verknüpfen 403 mit Meldung, kein Cookie", "403|1|bleibt",
		refusalOf(impersonator.post(t, "/account/discord/connect", nil), discordLinkLockedText))
	s.check(t, "Übernahme: Rückkehr mit passendem state 403 mit Meldung, Cookie bleibt", "403|1|bleibt",
		refusalOf(returnWithState(t, impersonator, userID, discordCallbackURL("egal", "geheim")), discordLinkLockedText))
	s.check(t, "Übernahme: Rückkehr nach „Abbrechen“ 403 mit Meldung, Cookie bleibt", "403|1|bleibt",
		refusalOf(returnWithState(t, impersonator, userID, discordCancelledURL), discordLinkLockedText))
	s.check(t, "Übernahme: Lösen 403 mit Meldung", "403|1|bleibt",
		refusalOf(impersonator.post(t, "/account/discord/unlink", nil), discordLinkLockedText))
	s.check(t, "… kein Code bei Discord eingelöst", "0", boolText(requestCount() != before))
}
