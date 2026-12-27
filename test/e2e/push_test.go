//go:build e2e

package e2e

// Bereich „Push“: der Kanal Web-Push des Benachrichtigungs-Kerns gegen einen Fake-Push-Dienst im
// Prozess (webpushtest). Der Fake prüft den VAPID-Nachweis und entschlüsselt jede Nachricht
// unabhängig vom Code der App – was hier ankommt, hätte auch ein Browser lesen können.
//
// Geprüft werden: Admin → Web-Push (Rechte, Eingaben, Schlüssel entstehen beim Einschalten und
// bleiben beim Speichern, der private Schlüssel erscheint nirgends), Mein Konto (Spalte Push,
// Geräte hinzufügen und entfernen mit allen Negativproben: Push aus, fremder Host, ungültige
// Schlüssel, zehn Geräte, fremdes Gerät, Übernahme), die Zustellung (Event-Anmeldung, Turnierstart,
// nächstes Spiel, Support ohne Auszug, Neue Tickets ans Team), die Antworten des Push-Dienstes
// (410 löscht das Gerät, 500 wartet und wiederholt, 403 wird verworfen), ein Gerät mit erfundenem
// Host und ein abgebrochener Versand (beide halten niemanden auf), Geräte enden mit der Sitzung
// (abmelden, abgelaufen, Ende genau beim Hinzufügen), neue Schlüssel entfernen alle Geräte,
// Ausschalten und Einschalten. Nie ein echter
// Push-Dienst.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"respawn/internal/secrets"
	"respawn/internal/webpush"
	"respawn/internal/webpush/webpushtest"
)

// pushPrivateKey liefert den entschlüsselten privaten VAPID-Schlüssel ("" = noch keiner). Nur
// für Tests, die beweisen, dass er nirgends ausgegeben wird.
func (s *suite) pushPrivateKey(t *testing.T) string {
	t.Helper()
	encrypted := s.queryText(t, "SELECT private_key_encrypted FROM push_settings WHERE id=1")
	if encrypted == "" {
		return ""
	}
	box, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatalf("schlüsselkasten: %v", err)
	}
	privateKey, err := box.DecryptOptional(encrypted)
	if err != nil {
		t.Fatalf("privaten push-schlüssel entschlüsseln: %v", err)
	}
	return privateKey
}

// testPush prüft Web-Push von der Einrichtung bis zur Zustellung.
func (s *suite) testPush(t *testing.T) {
	admin, orga, anonymous, fake := s.adminClient, s.orgaClient, s.anonymous, s.pushFake
	if admin == nil || orga == nil || anonymous == nil || s.orgaRoleID == "" || fake == nil {
		t.Fatalf("sitzungen fehlen – vorige bereiche fehlgeschlagen")
	}
	ctx := context.Background()
	run := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }

	const pushURL = "/admin/settings/push"
	const contact = "mailto:orga@respawn.test"
	accountURL := "/account"
	subscriptionsURL := "/account/push/subscriptions"

	// account ist ein Konto des Bereichs mit Sitzung, ID und Adresse
	type account struct {
		client *client
		userID string
		email  string
	}
	newAccount := func(nickname, email string) account {
		member, _ := s.registerLocally(t, nickname, email)
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", email)
		requireID(t, nickname, userID)
		return account{client: member, userID: userID, email: email}
	}
	// subscribe meldet ein Gerät des Fake-Push-Dienstes so an, wie es das Skript der Seite tut
	subscribe := func(member account, device webpushtest.Device) response {
		return member.client.postHTMX(t, subscriptionsURL, formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey, "auth", device.AuthSecret))
	}
	// addDevice legt ein Gerät an und meldet es an; ein Fehlschlag bricht den Bereich ab
	addDevice := func(member account) webpushtest.Device {
		t.Helper()
		device := fake.NewDevice()
		if result := subscribe(member, device); result.code() != "204" {
			t.Fatalf("gerät anmelden für %s: %s %s", member.email, result.code(), result.Body)
		}
		return device
	}
	setPreferences := func(member account, fieldNames ...string) response {
		form := url.Values{}
		for _, fieldName := range fieldNames {
			form.Set(fieldName, "on")
		}
		return member.client.postHTMX(t, "/account/notifications", form)
	}
	deviceCount := func(member account) string {
		return s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=$1", member.userID)
	}
	// stateOf liefert den Stand der neuesten Push-Zeile einer Art an ein Konto
	stateOf := func(kind, userID string) string {
		return s.queryText(t, `SELECT coalesce((SELECT CASE WHEN sent_at IS NOT NULL THEN 'sent' WHEN dropped_reason<>'' THEN dropped_reason ELSE 'waiting' END
			FROM notification_messages WHERE channel='push' AND kind=$1 AND recipient_user_id=$2 ORDER BY id DESC LIMIT 1), 'keine Zeile')`, kind, userID)
	}
	pushRows := func() string {
		return s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='push'")
	}
	// lastMessage liefert die neueste Nachricht, die ein Gerät erreicht hat (leer, wenn keine kam)
	lastMessage := func(device webpushtest.Device) webpushtest.Message {
		received := fake.MessagesFor(device.ID)
		if len(received) == 0 {
			return webpushtest.Message{}
		}
		return received[len(received)-1]
	}
	// checkMessage prüft eine Nachricht: Titel, Text und Link; die Zustellhinweise stehen darin
	checkMessage := func(name string, message webpushtest.Message, title, bodyPart, link string) {
		t.Helper()
		s.check(t, name+": Titel, Text, Link", "1|1|1", strings.Join([]string{
			boolText(message.Title == title), boolText(strings.Contains(message.Body, bodyPart)), boolText(message.URL == link)}, "|"))
		s.check(t, name+": Kontakt, Schlüssel aus den Einstellungen, TTL zwischen 1 Minute und 1 Tag", "1|1|1", strings.Join([]string{
			boolText(message.Contact == contact), boolText(message.PublicKey == s.queryText(t, "SELECT public_key FROM push_settings WHERE id=1")),
			boolText(message.TimeToLive >= 60 && message.TimeToLive <= 86400)}, "|"))
	}

	// ---------- Konten ----------
	player := newAccount("PshSpieler", "psh-spieler@example.org")
	opponent := newAccount("PshGegner", "psh-gegner@example.org")
	deviceless := newAccount("PshOhneGeraet", "psh-ohne-geraet@example.org")
	muted := newAccount("PshStumm", "psh-stumm@example.org")
	author := newAccount("PshAutor", "psh-autor@example.org")
	staff := newAccount("PshTeam", "psh-team@example.org")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", staff.userID, s.orgaRoleID)

	// ---------- Zugriff ----------
	s.check(t, "Admin: Seite", "200", admin.get(t, pushURL).code())
	s.check(t, "Orga: Seite, Speichern, Schlüssel, Test, Nachrichten verboten", "403|403|403|403|403", strings.Join([]string{
		orga.get(t, pushURL).code(), orga.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", contact)).code(),
		orga.postHTMX(t, pushURL+"/keys", nil).code(), orga.postHTMX(t, pushURL+"/test", nil).code(), orga.get(t, pushURL+"/messages").code()}, "|"))
	s.check(t, "Anonym: Login-Weiterleitung", "/login?return_to=%2Fadmin%2Fsettings%2Fpush", anonymous.get(t, pushURL).redirectURL())
	s.check(t, "Anonym: Schlüssel und Test → Login", "1|1",
		has(anonymous.post(t, pushURL+"/keys", nil).redirectURL(), "/login")+"|"+has(anonymous.post(t, pushURL+"/test", nil).redirectURL(), "/login"))
	s.check(t, "Menü: Admin sieht Web-Push, Orga nicht", "1|0",
		has(admin.get(t, "/admin").Body, `href="/admin/settings/push"`)+"|"+has(orga.get(t, "/admin").Body, `href="/admin/settings/push"`))
	s.check(t, "Nachrichten-Seite des Admins", "200|1", admin.get(t, pushURL+"/messages").code()+"|"+has(admin.get(t, pushURL+"/messages").Body, "Push-Nachrichten"))

	// ---------- Vor dem Einschalten: kein Block, keine Wege, keine Zeilen ----------
	s.check(t, "Push aus und ohne Schlüssel", "false||0", s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id=1")+"|"+
		s.queryText(t, "SELECT public_key FROM push_settings WHERE id=1")+"|"+s.queryText(t, "SELECT count(*) FROM push_subscriptions"))
	s.check(t, "Mein Konto ohne Push-Geräte", "0", has(player.client.get(t, accountURL).Body, `id="push-devices"`))
	s.check(t, "Gerät hinzufügen bei Push aus: 404", "404", subscribe(player, fake.NewDevice()).code())
	s.check(t, "Speichern der Spalte Push bei Push aus: 404", "404", setPreferences(player, "is_enabled_events_push").code())
	s.check(t, "Anonym: Gerät hinzufügen → Login", "1", has(anonymous.post(t, subscriptionsURL, nil).redirectURL(), "/login"))
	s.check(t, "Testnachricht ohne Einrichtung: Hinweis", "1", has(admin.postHTMX(t, pushURL+"/test", nil).header("HX-Trigger"), "Web-Push ist nicht"))
	offEventID := s.createEvent(t, "PshAusLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "offEventID", offEventID)
	player.client.postHTMX(t, "/events/"+offEventID+"/attendance", nil)
	s.check(t, "Anmeldung bei Push aus: nichts eingereiht", "0", pushRows())

	// ---------- Einstellungen: Eingaben ----------
	for name, form := range map[string]url.Values{
		"Kontakt fehlt":            formValues("is_enabled", "on"),
		"Kontakt ohne mailto":      formValues("is_enabled", "on", "contact", "orga@example.org"),
		"Kontakt: http":            formValues("is_enabled", "on", "contact", "http://example.org"),
		"Kontakt: Zeilenumbruch":   formValues("is_enabled", "on", "contact", "mailto:orga@example.org\r\nBcc: x@example.org"),
		"Kontakt: Skript":          formValues("is_enabled", "on", "contact", "javascript:alert(1)"),
		"Kontakt: zu lang":         formValues("is_enabled", "on", "contact", "mailto:"+strings.Repeat("a", 250)+"@example.org"),
		"Kontakt: https ohne Host": formValues("is_enabled", "on", "contact", "https://"),
	} {
		invalid := admin.postHTMX(t, pushURL, form)
		s.check(t, "Ungültig ("+name+"): Formular mit 200 und Fehler, nichts gespeichert", "200|1|false",
			invalid.code()+"|"+has(invalid.Body, `class="field__error"`)+"|"+s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id=1"))
	}
	s.check(t, "… ohne HTMX 422", "422", admin.post(t, pushURL, formValues("is_enabled", "on", "contact", "kein-mailto")).code())

	// ---------- Einschalten: Schlüssel entstehen ----------
	s.check(t, "Einschalten → Seite", pushURL, admin.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", contact)).header("HX-Redirect"))
	publicKey := s.queryText(t, "SELECT public_key FROM push_settings WHERE id=1")
	privateKey := s.pushPrivateKey(t)
	s.check(t, "Push an, Kontakt, Schlüssel (87 und 43 Zeichen), privater Schlüssel nur verschlüsselt", "true|"+contact+"|87|43|1", strings.Join([]string{
		s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id=1"), s.queryText(t, "SELECT contact FROM push_settings WHERE id=1"),
		strconv.Itoa(len(publicKey)), strconv.Itoa(len(privateKey)),
		s.queryText(t, "SELECT (private_key_encrypted <> '' AND position($1 in private_key_encrypted) = 0)::int FROM push_settings WHERE id=1", privateKey)}, "|"))
	page := admin.get(t, pushURL).Body
	s.check(t, "Seite: aktiv, Schlüssel angelegt, weder öffentlicher noch privater Schlüssel im HTML", "1|1|0|0",
		has(page, `>Aktiv</span>`)+"|"+has(page, "Die Schlüssel sind angelegt.")+"|"+has(page, publicKey)+"|"+has(page, privateKey))
	admin.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", "https://respawn.test/kontakt"))
	s.check(t, "Erneut speichern: neuer Kontakt, gleiche Schlüssel", "https://respawn.test/kontakt|1",
		s.queryText(t, "SELECT contact FROM push_settings WHERE id=1")+"|"+s.queryText(t, "SELECT (public_key=$1)::int FROM push_settings WHERE id=1", publicKey))
	admin.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", contact))
	run() // Grundlinie

	// ---------- Mein Konto: Spalte Push und Geräte ----------
	page = player.client.get(t, accountURL).Body
	s.check(t, "Mein Konto: Block Geräte mit öffentlichem Schlüssel, Spalte Push an (Standard), keine Geräte", "1|1|1|1", strings.Join([]string{
		has(page, `id="push-devices"`), has(page, `data-push-public-key="`+publicKey+`"`),
		has(page, `name="is_enabled_events_push" checked`), has(page, "Noch kein Gerät hinzugefügt")}, "|"))
	s.check(t, "… Neue Tickets ans Team nur für die Orga", "0|1",
		has(page, `is_enabled_support_team_push`)+"|"+has(staff.client.get(t, accountURL).Body, `name="is_enabled_support_team_push" checked`))
	s.check(t, "… der private Schlüssel nirgends", "0", has(page, privateKey))
	s.check(t, "… Zugangsdaten links, rechts Benachrichtigungen vor den Geräten", "1|1",
		appearsBefore(page, `id="password-form"`, `id="notifications-form"`)+"|"+
			appearsBefore(page, `id="notifications-form"`, `id="push-devices"`))
	// Mit Discord steht dessen Abschnitt rechts zwischen Benachrichtigungen und Geräten (die Anbindung stammt aus den Discord-Bereichen)
	const discordActivationURL = "/admin/settings/discord/activation"
	s.check(t, "Discord dazu einschalten", "/admin/settings/discord",
		admin.postHTMX(t, discordActivationURL, formValues("is_enabled", "on")).header("HX-Redirect"))
	withDiscord := player.client.get(t, accountURL).Body
	s.check(t, "… Discord rechts zwischen Benachrichtigungen und Geräten", "1|1",
		appearsBefore(withDiscord, `id="notifications-form"`, `id="discord-section"`)+"|"+
			appearsBefore(withDiscord, `id="discord-section"`, `id="push-devices"`))
	admin.postHTMX(t, discordActivationURL, url.Values{})

	// ---------- Gerät hinzufügen: Negativproben ----------
	validDevice := fake.NewDevice()
	for name, form := range map[string]url.Values{
		"fremder Host":   formValues("endpoint", "https://evil.example/push/x", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Host im Pfad":   formValues("endpoint", "https://evil.example/"+fake.Host(), "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Benutzerangabe": formValues("endpoint", "http://"+fake.Host()+"@evil.example/x", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		// Eine Adresse im eigenen Netz, deren Zone wie ein erlaubter Host endet: Go verbände sich mit 127.0.0.1
		"IP mit Zone": formValues("endpoint", "http://[::ffff:127.0.0.1%25x.push.invalid]/x", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		// %C4%B0 ist İ, daraus wird beim Kleinschreiben ein gewöhnliches i: Der Host sähe aus wie x.push.invalid
		"Buchstabe außerhalb von ASCII": formValues("endpoint", "https://x.push.%C4%B0nvalid/x", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Platzhalter selbst":            formValues("endpoint", "https://*.push.invalid/x", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Leerzeichen":                   formValues("endpoint", validDevice.Endpoint+"?a b", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Byte 0xff":                     formValues("endpoint", validDevice.Endpoint+"\xff", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret),
		"Schlüssel zu kurz":             formValues("endpoint", validDevice.Endpoint, "p256dh", validDevice.PublicKey[:40], "auth", validDevice.AuthSecret),
		"Schlüssel kein Punkt":          formValues("endpoint", validDevice.Endpoint, "p256dh", strings.Repeat("A", 87), "auth", validDevice.AuthSecret),
		"auth zu kurz":                  formValues("endpoint", validDevice.Endpoint, "p256dh", validDevice.PublicKey, "auth", "abc"),
		"leer":                          url.Values{},
	} {
		result := player.client.postHTMX(t, subscriptionsURL, form)
		s.check(t, "Gerät ("+name+"): 422 mit Meldung und nichts gespeichert", "422|1|0",
			result.code()+"|"+has(result.Body, "Die Angaben des Geräts sind ungültig.")+"|"+deviceCount(player))
	}
	// Die Zeichenfolge %FF ist dagegen gewöhnlicher Text: Niemand dekodiert den Endpunkt vor dem Speichern
	s.check(t, "Gerät mit der Zeichenfolge %FF in der Adresse: gespeichert, wie geschickt", "204|1", player.client.postHTMX(t, subscriptionsURL,
		formValues("endpoint", validDevice.Endpoint+"%FF", "p256dh", validDevice.PublicKey, "auth", validDevice.AuthSecret)).code()+"|"+
		s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=$1 AND endpoint=$2", player.userID, validDevice.Endpoint+"%FF"))
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", player.userID)

	// ---------- Gerät hinzufügen ----------
	playerDevice := fake.NewDevice()
	added := subscribe(player, playerDevice)
	s.check(t, "Gerät hinzufügen: 204", "204", added.code())
	s.check(t, "… Zeile mit Konto, Sitzung und Bezeichnung", "1|1|Browser",
		deviceCount(player)+"|"+s.queryText(t, `SELECT count(*) FROM push_subscriptions p JOIN sessions s ON s.token_hash = p.session_token_hash
			WHERE p.user_id=$1 AND s.user_id=$1`, player.userID)+"|"+s.queryText(t, "SELECT device_label FROM push_subscriptions WHERE user_id=$1", player.userID))
	page = player.client.get(t, accountURL).Body
	s.check(t, "Mein Konto: Gerät mit Markierung, Meldung, kein Endpunkt und keine Schlüssel", "1|1|0|0|0", strings.Join([]string{
		has(page, "dieses Gerät"), has(page, "Dieses Gerät erhält jetzt Push-Nachrichten."),
		has(page, playerDevice.ID), has(page, playerDevice.PublicKey), has(page, playerDevice.AuthSecret)}, "|"))
	subscribe(player, playerDevice)
	s.check(t, "Dasselbe Gerät noch einmal: bleibt eines", "1", deviceCount(player))
	s.check(t, "Fremder User-Agent wird nur zur Bezeichnung (kein Skript in der Seite)", "204|1|0", func() string {
		device := fake.NewDevice()
		result := player.client.postWithHeader(t, subscriptionsURL, formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey, "auth", device.AuthSecret),
			"User-Agent", "<script>alert(3)</script> Mozilla/5.0 (X11; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0")
		accountPage := player.client.get(t, accountURL).Body
		return result.code() + "|" + has(accountPage, "Firefox (Linux)") + "|" + has(accountPage, "<script>alert(3)")
	}())
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1 AND device_label <> 'Browser'", player.userID)

	// ---------- Ein Browser, zwei Konten: das Gerät gehört dem, der gerade angemeldet ist ----------
	sharedDevice := fake.NewDevice()
	subscribe(deviceless, sharedDevice)
	s.check(t, "Gerät bei Konto A", "1|0", deviceCount(deviceless)+"|"+deviceCount(muted))
	subscribe(muted, sharedDevice)
	s.check(t, "Gleicher Browser, anderes Konto: Gerät wechselt (kein Doppel)", "0|1", deviceCount(deviceless)+"|"+deviceCount(muted))
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id IN ($1, $2)", deviceless.userID, muted.userID)

	// ---------- Grenze: höchstens zehn Geräte ----------
	limited := newAccount("PshZehn", "psh-zehn@example.org")
	var limitedDevices []webpushtest.Device
	for range 10 {
		limitedDevices = append(limitedDevices, addDevice(limited))
	}
	eleventh := subscribe(limited, fake.NewDevice())
	s.check(t, "Elftes Gerät: 422 mit Meldung, zehn bleiben", "422|1|10", eleventh.code()+"|"+has(eleventh.Body, "Du hast schon 10 Geräte")+"|"+deviceCount(limited))
	s.check(t, "Ein vorhandenes Gerät erneut anmelden geht auch am Limit", "204|10", subscribe(limited, limitedDevices[0]).code()+"|"+deviceCount(limited))
	s.check(t, "Mein Konto am Limit: kein Knopf, Hinweis", "0|1", func() string {
		limitedPage := limited.client.get(t, accountURL).Body
		return has(limitedPage, "data-push-subscribe") + "|" + has(limitedPage, "das ist das Maximum")
	}())

	// ---------- Gerät entfernen ----------
	limitedDeviceID := s.queryText(t, "SELECT id FROM push_subscriptions WHERE user_id=$1 ORDER BY id LIMIT 1", limited.userID)
	foreignRemoval := player.client.postHTMX(t, subscriptionsURL+"/"+limitedDeviceID+"/delete", nil)
	s.check(t, "Fremdes Gerät entfernen: 404, bleibt", "404|10", foreignRemoval.code()+"|"+deviceCount(limited))
	s.check(t, "… die Meldung spricht vom Gerät", "1", has(foreignRemoval.Body, "Dieses Gerät gibt es nicht (mehr)."))
	s.check(t, "Unbekannte Nummer: 404", "404", player.client.postHTMX(t, subscriptionsURL+"/999999/delete", nil).code())
	s.check(t, "Anonym entfernen → Login", "1", has(anonymous.post(t, subscriptionsURL+"/"+limitedDeviceID+"/delete", nil).redirectURL(), "/login"))
	removed := limited.client.postHTMX(t, subscriptionsURL+"/"+limitedDeviceID+"/delete", nil)
	s.check(t, "Eigenes Gerät entfernen (HTMX): Liste und Meldung, neun bleiben", "200|1|9|1",
		removed.code()+"|"+has(removed.Body, `id="push-devices"`)+"|"+deviceCount(limited)+"|"+has(removed.header("HX-Trigger"), "Ger"))
	otherRemoved := limited.client.post(t, subscriptionsURL+"/"+s.queryText(t, "SELECT id FROM push_subscriptions WHERE user_id=$1 ORDER BY id LIMIT 1", limited.userID)+"/delete", nil)
	s.check(t, "Entfernen ohne HTMX: Weiterleitung auf Mein Konto", "303 /account|8", otherRemoved.codeAndRedirect()+"|"+deviceCount(limited))
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", limited.userID)

	// ---------- Übernahme: kein Gerät für ein übernommenes Konto ----------
	admin.postHTMX(t, discordActivationURL, formValues("is_enabled", "on"))
	s.check(t, "Admin übernimmt Spieler", "/", admin.postHTMX(t, "/admin/users/"+player.userID+"/impersonate", nil).header("HX-Redirect"))
	impersonatedDevice := fake.NewDevice()
	s.check(t, "Übernommen: Gerät hinzufügen → 403, nichts gespeichert", "403|1", admin.postHTMX(t, subscriptionsURL,
		formValues("endpoint", impersonatedDevice.Endpoint, "p256dh", impersonatedDevice.PublicKey, "auth", impersonatedDevice.AuthSecret)).code()+"|"+deviceCount(player))
	s.check(t, "Übernommen: Mein Konto sperrt den Knopf", "1|0", has(admin.get(t, accountURL).Body, "Während einer Übernahme gesperrt.")+"|"+
		has(admin.get(t, accountURL).Body, "data-push-subscribe"))
	s.check(t, "… Discord und Geräte rechts nach den gesperrten Zugangsdaten", "1|1", func() string {
		impersonatedPage := admin.get(t, accountURL).Body
		return appearsBefore(impersonatedPage, "E-Mail ändern</h2>", `id="discord-section"`) + "|" +
			appearsBefore(impersonatedPage, `id="discord-section"`, `id="push-devices"`)
	}())
	admin.post(t, "/impersonation/end", nil)
	admin.postHTMX(t, discordActivationURL, url.Values{})
	s.check(t, "Übernahme beendet: Admin hat keine Geräte des Spielers", "0", s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=(SELECT id FROM users WHERE email='chef@example.org')"))

	// ---------- Testnachricht an die Geräte des Admins ----------
	s.check(t, "Testnachricht ohne eigenes Gerät: Hinweis", "1", has(admin.postHTMX(t, pushURL+"/test", nil).header("HX-Trigger"), "kein Ger"))
	adminAccount := account{client: admin, userID: s.queryText(t, "SELECT id FROM users WHERE email='chef@example.org'"), email: "chef@example.org"}
	adminDevice := addDevice(adminAccount)
	testResult := admin.postHTMX(t, pushURL+"/test", nil)
	s.check(t, "Testnachricht: gesendet, Status ohne Fehler", "200|1|1", testResult.code()+"|"+has(testResult.header("HX-Trigger"), "Testnachricht an 1")+"|"+
		has(testResult.Body, "Kein Fehler seit dem letzten erfolgreichen Versand."))
	testMessage := lastMessage(adminDevice)
	s.check(t, "… beim Gerät: Titel, Text, Link auf Mein Konto, Kontakt, Schlüssel", "Testnachricht|1|/account|1|1", strings.Join([]string{
		testMessage.Title, has(testMessage.Body, "So melden sich Benachrichtigungen"), testMessage.URL,
		boolText(testMessage.Contact == contact), boolText(testMessage.PublicKey == publicKey)}, "|"))
	s.check(t, "… Zeit der letzten Zustellung gemerkt", "1", s.queryText(t, "SELECT (last_success_at IS NOT NULL)::int FROM push_subscriptions WHERE user_id=$1", adminAccount.userID))
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", adminAccount.userID)

	// ---------- Event-Anmeldung ----------
	const eventName = "PshLAN <script>alert(1)</script>"
	eventID := s.createEvent(t, eventName, "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "eventID", eventID)
	opponentDevice := addDevice(opponent)
	setPreferences(muted, "is_enabled_support_push")
	mutedDevice := addDevice(muted)
	attendanceURL := "/events/" + eventID + "/attendance"
	player.client.postHTMX(t, attendanceURL, nil)
	opponent.client.postHTMX(t, attendanceURL, nil)
	muted.client.postHTMX(t, attendanceURL, nil)
	deviceless.client.postHTMX(t, attendanceURL, nil)
	s.check(t, "Angemeldet: Zeile für Konten mit Gerät und Schalter, keine ohne Gerät, keine bei Schalter aus", "waiting|waiting|keine Zeile|keine Zeile",
		stateOf("event_registered", player.userID)+"|"+stateOf("event_registered", opponent.userID)+"|"+
			stateOf("event_registered", deviceless.userID)+"|"+stateOf("event_registered", muted.userID))
	run()
	s.check(t, "… nach dem Lauf gesendet", "sent|sent", stateOf("event_registered", player.userID)+"|"+stateOf("event_registered", opponent.userID))
	checkMessage("Event-Anmeldung", lastMessage(playerDevice), "Du bist angemeldet", eventName+" · ", "/events/"+eventID)
	s.check(t, "… Status im Text, Eingabe unverändert (Klartext, kein Markup), Dringlichkeit normal", "1|1",
		has(lastMessage(playerDevice).Body, "Status: angemeldet")+"|"+boolText(lastMessage(playerDevice).Urgency == "normal"))
	s.check(t, "Stummes Konto: keine Nachricht", "0", strconv.Itoa(len(fake.MessagesFor(mutedDevice.ID))))
	before := len(fake.MessagesFor(playerDevice.ID))
	run()
	s.check(t, "Zweiter Lauf: nichts doppelt", strconv.Itoa(before), strconv.Itoa(len(fake.MessagesFor(playerDevice.ID))))

	// ---------- Turnierstart und nächstes Spiel (Standard für Push: an) ----------
	for _, participant := range []account{player, opponent} {
		orga.postHTMX(t, "/management/events/"+eventID+"/attendees/"+participant.userID+"/status", formValues("status", "paid"))
	}

	// ---------- Platz durch die Orga: der Grund steht im Push-Text, ohne Grund nicht ----------
	seatLocationID, seatPlanID := s.createSeatingPlanInSQL(t, "PshHalle", "PshReihe", seatHallCells, seatHallGroups, 5)
	s.exec(t, "UPDATE events SET location_id=$1, seating_plan_id=$2 WHERE id=$3", seatLocationID, seatPlanID, eventID)
	seatsURL := "/management/events/" + eventID + "/seats"
	seatLink := "/events/" + eventID + "#event-seats"
	orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-02", "reason", "Nahe am Eingang <b>"))
	run()
	checkMessage("Platz durch die Orga mit Grund", lastMessage(playerDevice), "Dein Platz: A-02", "Grund: Nahe am Eingang <b>", seatLink)
	orga.postHTMX(t, seatsURL, formValues("user_id", player.userID, "seat", "A-03"))
	run()
	checkMessage("Platz durch die Orga ohne Grund", lastMessage(playerDevice), "Dein Platz: A-03", "Platz A-03 gegeben.", seatLink)
	s.check(t, "… ohne Grund kein Wort darüber", "0", has(lastMessage(playerDevice).Body, "Grund"))
	orga.deleteHTMX(t, seatsURL+"/"+player.userID)

	orga.postHTMX(t, tournamentTemplatesURL, curlForm(t, "name=PshKO&rules=fair&team_size=1&round_minutes=30&format=single_elimination"))
	versionID := s.templateVersionID(t, "PshKO")
	tournamentID := s.createTournament(t, eventID, versionID, "PshPokal", "2030-08-11T12:00", "8", "0")
	s.addSoloTeam(t, tournamentID, eventID, player.userID, "0")
	s.addSoloTeam(t, tournamentID, eventID, opponent.userID, "0")
	tournamentLink := "/events/" + eventID + "/tournaments/" + tournamentID
	orga.postHTMX(t, managementTournamentsURL(eventID)+"/"+tournamentID+"/start", nil)
	s.exec(t, "UPDATE tournament_time_slots SET starts_at = now() - interval '1 hour' WHERE tournament_id=$1 AND time_slot=1", tournamentID)
	run()
	startMessage := lastMessage(playerDevice)
	checkMessage("Turnierstart", startMessage, "PshPokal hat begonnen", "gegen", tournamentLink)
	s.check(t, "… dringend, TTL mindestens eine Stunde (Spiel in der Zukunft)", "high|1", startMessage.Urgency+"|"+boolText(startMessage.TimeToLive >= 3600))
	s.check(t, "… auch der Gegner (Standard an), Link relativ", "PshPokal hat begonnen|1", lastMessage(opponentDevice).Title+"|"+
		boolText(strings.HasPrefix(lastMessage(opponentDevice).URL, "/")))
	s.exec(t, "DELETE FROM notification_match_announcements WHERE match_id IN (SELECT id FROM tournament_matches WHERE tournament_id=$1)", tournamentID)
	run()
	nextMessage := lastMessage(playerDevice)
	checkMessage("Nächstes Spiel", nextMessage, "Dein nächstes Spiel in PshPokal", "gegen", tournamentLink)
	s.check(t, "… dringend", "high", nextMessage.Urgency)

	// ---------- Support: nur Nummer und Betreff, nie der Text ----------
	technikID := s.queryText(t, "SELECT id FROM support_categories WHERE name='Technik & Netzwerk'")
	requireID(t, "technikID", technikID)
	authorDevice := addDevice(author)
	staffDevice := addDevice(staff)
	const ticketSubject = "Hilfe <script>alert(2)</script> PshTicket"
	const ticketBody = "GEHEIMER-TICKETTEXT Mein PC startet nicht."
	author.client.postHTMX(t, "/support/new", formValues("subject", ticketSubject, "category_id", technikID, "body", ticketBody))
	ticketID := s.queryText(t, "SELECT id FROM support_tickets WHERE subject=$1", ticketSubject)
	requireID(t, "ticketID", ticketID)
	run()
	teamMessage := lastMessage(staffDevice)
	checkMessage("Neues Ticket ans Team", teamMessage, "Neues Support-Ticket #"+ticketID, ticketSubject, "/management/support/"+ticketID)
	s.check(t, "… der Autor bekommt nichts zu seinem eigenen Ticket", "0", strconv.Itoa(len(fake.MessagesFor(authorDevice.ID))))
	const staffReplyText = "GEHEIME-ANTWORT des Teams"
	orga.postHTMX(t, "/management/support/"+ticketID+"/replies", formValues("body", staffReplyText))
	run()
	replyMessage := lastMessage(authorDevice)
	checkMessage("Antwort des Teams", replyMessage, "Antwort auf dein Ticket #"+ticketID, ticketSubject, "/support/"+ticketID)
	s.check(t, "… weder Ticket- noch Antworttext auf dem Sperrbildschirm", "0|0", has(replyMessage.Title+replyMessage.Body, "GEHEIM")+"|"+
		has(teamMessage.Title+teamMessage.Body, "GEHEIM"))

	// ---------- Antworten des Push-Dienstes ----------
	goneEventID := s.createEvent(t, "PshAntwortenLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "goneEventID", goneEventID)
	goneURL := "/events/" + goneEventID + "/attendance"

	// 410: das Gerät ist weg – gelöscht, Nachricht verworfen
	gone := newAccount("PshWeg", "psh-weg@example.org")
	goneDevice := addDevice(gone)
	fake.SetStatus(goneDevice.ID, 410)
	gone.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "410: Gerät gelöscht, Nachricht als „kein Gerät“ verworfen", "0|not_subscribed", deviceCount(gone)+"|"+stateOf("event_registered", gone.userID))
	s.check(t, "… die Nachrichten-Seite erklärt es", "1", has(admin.get(t, pushURL+"/messages").Body, "kein Gerät (mehr) hinzugefügt"))

	// 410 bei einem von zwei Geräten: gesendet, das tote Gerät verschwindet
	pair := newAccount("PshZwei", "psh-zwei@example.org")
	deadDevice, liveDevice := addDevice(pair), addDevice(pair)
	fake.SetStatus(deadDevice.ID, 410)
	pair.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "Zwei Geräte, eines gone: gesendet, eines bleibt, das lebende bekam die Nachricht", "sent|1|1",
		stateOf("event_registered", pair.userID)+"|"+deviceCount(pair)+"|"+strconv.Itoa(len(fake.MessagesFor(liveDevice.ID))))

	// 500: wartet, nächster Versuch klappt
	busy := newAccount("PshBusy", "psh-busy@example.org")
	busyDevice := addDevice(busy)
	fake.SetStatus(busyDevice.ID, 500)
	busy.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "500: wartet mit einem Versuch, Gerät bleibt", "waiting|1|1", stateOf("event_registered", busy.userID)+"|"+
		s.queryText(t, "SELECT attempt_count FROM notification_messages WHERE channel='push' AND recipient_user_id=$1", busy.userID)+"|"+deviceCount(busy))
	s.check(t, "… Fehler unter Admin → Web-Push", "1", boolText(!strings.Contains(admin.get(t, pushURL).Body, "Kein Fehler seit dem letzten erfolgreichen Versand.")))
	fake.SetStatus(busyDevice.ID, 0)
	s.exec(t, "UPDATE notification_messages SET next_attempt_at = now() WHERE channel='push' AND recipient_user_id=$1", busy.userID)
	run()
	s.check(t, "Nächster Versuch: gesendet, Fehler verschwindet", "sent|1", stateOf("event_registered", busy.userID)+"|"+
		has(admin.get(t, pushURL).Body, "Kein Fehler seit dem letzten erfolgreichen Versand."))

	// 403: der Push-Dienst lehnt ab – verworfen, Gerät bleibt, Fehler sichtbar
	refused := newAccount("PshAbgelehnt", "psh-abgelehnt@example.org")
	refusedDevice := addDevice(refused)
	fake.SetStatus(refusedDevice.ID, 403)
	refused.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "403: verworfen als „abgelehnt“, Gerät bleibt, Fehler sichtbar", "rejected|1|1", stateOf("event_registered", refused.userID)+"|"+deviceCount(refused)+"|"+
		boolText(!strings.Contains(admin.get(t, pushURL).Body, "Kein Fehler seit dem letzten erfolgreichen Versand.")))
	fake.SetStatus(refusedDevice.ID, 0)

	// ---------- Gerät mit erfundenem Host ----------
	// Unter den Platzhaltern der Liste (*.push.apple.com, hier *.push.invalid) bestimmt das Mitglied den Host. Ist er
	// nicht erreichbar, betrifft das nur dieses Gerät: Die anderen bekommen ihre Nachricht, und die Admin-Seite meldet nichts.
	lastPushError := func() string { return s.queryText(t, "SELECT last_error FROM push_settings WHERE id=1") }
	addInventedDevice := func(member account) {
		t.Helper()
		device := fake.NewDevice()
		device.Endpoint = "https://geraet.push.invalid/" + device.ID
		if result := subscribe(member, device); result.code() != "204" {
			t.Fatalf("erfundenes gerät anmelden für %s: %s %s", member.email, result.code(), result.Body)
		}
	}
	invented, following := newAccount("PshErfunden", "psh-erfunden@example.org"), newAccount("PshDanach", "psh-danach@example.org")
	addInventedDevice(invented)
	followingDevice := addDevice(following)
	refusalError := lastPushError()
	invented.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "Erfundener Host: Nachricht wartet, der frühere Fehler (403) bleibt stehen", "waiting|1|1", stateOf("event_registered", invented.userID)+"|"+
		has(refusalError, "status 403")+"|"+boolText(lastPushError() == refusalError))
	following.client.postHTMX(t, goneURL, nil)
	run()
	s.check(t, "Eine Zustellung danach löscht ihn", "sent|", stateOf("event_registered", following.userID)+"|"+lastPushError())
	inventedEventID := s.createEvent(t, "PshErfundenLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "inventedEventID", inventedEventID)
	inventedURL := "/events/" + inventedEventID + "/attendance"
	invented.client.postHTMX(t, inventedURL, nil)
	following.client.postHTMX(t, inventedURL, nil)
	run()
	s.check(t, "Erfundener Host vorn in der Schlange: Die Nachricht dahinter kommt im selben Lauf an, kein letzter Fehler", "waiting|sent|2|",
		stateOf("event_registered", invented.userID)+"|"+stateOf("event_registered", following.userID)+"|"+
			strconv.Itoa(len(fake.MessagesFor(followingDevice.ID)))+"|"+lastPushError())
	mixed := newAccount("PshGemischt", "psh-gemischt@example.org")
	addInventedDevice(mixed)
	mixedDevice := addDevice(mixed)
	mixed.client.postHTMX(t, inventedURL, nil)
	run()
	s.check(t, "Ein erfundenes und ein echtes Gerät: gesendet, kein letzter Fehler", "sent|1|",
		stateOf("event_registered", mixed.userID)+"|"+strconv.Itoa(len(fake.MessagesFor(mixedDevice.ID)))+"|"+lastPushError())
	addInventedDevice(adminAccount)
	unreachableTest := admin.postHTMX(t, pushURL+"/test", nil)
	s.check(t, "Testnachricht an ein erfundenes Gerät: „nicht erreichbar“ statt „kein Gerät“, kein letzter Fehler", "200|1|0|", unreachableTest.code()+"|"+
		has(unreachableTest.header("HX-Trigger"), "Der Push-Dienst ist nicht erreichbar")+"|"+has(unreachableTest.header("HX-Trigger"), "kein Ger")+"|"+lastPushError())
	s.exec(t, "DELETE FROM notification_messages WHERE recipient_user_id=$1", invented.userID)
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id IN ($1, $2, $3)", invented.userID, mixed.userID, adminAccount.userID)

	s.testPushAbortedRequest(t, following.userID)
	s.testPushStoredForeignAddress(t, adminAccount.userID, admin)

	// ---------- Vor dem Senden geprüft ----------
	recheck := newAccount("PshPruefung", "psh-pruefung@example.org")
	addDevice(recheck)
	recheck.client.postHTMX(t, goneURL, nil)
	setPreferences(recheck, "is_enabled_support_push")
	run()
	s.check(t, "Schalter vor dem Senden aus: verworfen", "notifications_off", stateOf("event_registered", recheck.userID))
	lockedEventID := s.createEvent(t, "PshGesperrtLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "lockedEventID", lockedEventID)
	recheckLocked := newAccount("PshGesperrt", "psh-gesperrt@example.org")
	addDevice(recheckLocked)
	recheckLocked.client.postHTMX(t, "/events/"+lockedEventID+"/attendance", nil)
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", recheckLocked.userID)
	run()
	s.check(t, "Konto vor dem Senden gesperrt: verworfen", "account_inactive", stateOf("event_registered", recheckLocked.userID))
	s.exec(t, "UPDATE users SET is_active=true WHERE id=$1", recheckLocked.userID)

	// ---------- Die Sitzung beendet das Gerät ----------
	leaving := newAccount("PshAbmelder", "psh-abmelder@example.org")
	addDevice(leaving)
	s.check(t, "Gerät vor dem Abmelden", "1", deviceCount(leaving))
	leaving.client.post(t, "/logout", nil)
	s.check(t, "Nach dem Abmelden ist das Gerät weg", "0", deviceCount(leaving))
	relogin := s.newClient(t)
	relogin.post(t, "/login", formValues("email", leaving.email, "password", "respawn123"))
	s.check(t, "Neue Anmeldung bringt das Gerät nicht zurück", "0", deviceCount(leaving))

	// ---------- Abgelaufene Sitzung ----------
	// Die Zeile einer abgelaufenen Sitzung löscht erst die nächste Anmeldung von irgendwem. Bis dahin zählt ihr Gerät
	// nirgends mehr: keine Nachricht, nicht in der Liste, nicht an der Grenze.
	expiring := newAccount("PshAbgelaufen", "psh-abgelaufen@example.org")
	expiredDevice := addDevice(expiring)
	expiring.client.postHTMX(t, inventedURL, nil)
	s.check(t, "Vor dem Ablauf: Nachricht eingereiht", "waiting", stateOf("event_registered", expiring.userID))
	expiredSession := s.queryText(t, "SELECT session_token_hash FROM push_subscriptions WHERE user_id=$1", expiring.userID)
	secondLogin := account{client: s.newClient(t), userID: expiring.userID, email: expiring.email}
	secondLogin.client.post(t, "/login", formValues("email", expiring.email, "password", "respawn123"))
	for range 9 {
		addDevice(expiring)
	}
	fullPage := secondLogin.client.get(t, accountURL).Body
	s.check(t, "Zweite Anmeldung sieht die zehn Geräte der ersten: Grenze erreicht", "10|1|422", deviceCount(expiring)+"|"+
		has(fullPage, "das ist das Maximum")+"|"+subscribe(secondLogin, fake.NewDevice()).code())
	countOnAdminPage := func() string {
		counts := submatches(admin.get(t, pushURL).Body, `· (\d+) Geräte? insgesamt`)
		if len(counts) == 0 {
			return "keine Zahl"
		}
		return counts[0]
	}
	validDeviceCount := func() string {
		return s.queryText(t, "SELECT count(*) FROM push_subscriptions JOIN sessions ON token_hash = session_token_hash WHERE expires_at > now()")
	}
	s.check(t, "Admin-Seite zählt sie mit", validDeviceCount(), countOnAdminPage())
	s.exec(t, "UPDATE sessions SET expires_at = now() - interval '1 minute' WHERE token_hash=$1", expiredSession)
	run()
	s.check(t, "Abgelaufen: keine Nachricht, verworfen als „kein Gerät“, Zeilen noch da", "0|not_subscribed|10",
		strconv.Itoa(len(fake.MessagesFor(expiredDevice.ID)))+"|"+stateOf("event_registered", expiring.userID)+"|"+deviceCount(expiring))
	secondLogin.client.postHTMX(t, goneURL, nil)
	s.check(t, "… nichts Neues eingereiht", "1",
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='push' AND recipient_user_id=$1", expiring.userID))
	s.check(t, "… kein Gerät in der Liste, Knopf zum Hinzufügen wieder da", "1|1", func() string {
		accountPage := secondLogin.client.get(t, accountURL).Body
		return has(accountPage, "Noch kein Gerät hinzugefügt") + "|" + has(accountPage, "data-push-subscribe")
	}())
	s.check(t, "… Admin-Seite zählt sie nicht", validDeviceCount(), countOnAdminPage())
	s.check(t, "… und zählt nicht für die Grenze", "204|11", subscribe(secondLogin, fake.NewDevice()).code()+"|"+deviceCount(expiring))
	hiddenDeviceID := s.queryText(t, "SELECT id FROM push_subscriptions WHERE session_token_hash=$1 ORDER BY id LIMIT 1", expiredSession)
	s.check(t, "… entfernen lässt es sich trotzdem", "200|10",
		secondLogin.client.postHTMX(t, subscriptionsURL+"/"+hiddenDeviceID+"/delete", nil).code()+"|"+deviceCount(expiring))
	s.testPushSessionEnds(t)

	// ---------- Neue Schlüssel: alle Geräte weg ----------
	devicesBefore := s.queryText(t, "SELECT count(*) FROM push_subscriptions")
	s.check(t, "Vor den neuen Schlüsseln gibt es Geräte", "1", boolText(devicesBefore != "0"))
	regenerated := admin.postHTMX(t, pushURL+"/keys", nil)
	newPublicKey := s.queryText(t, "SELECT public_key FROM push_settings WHERE id=1")
	s.check(t, "Neue Schlüssel: Weiterleitung, anderer öffentlicher und privater Schlüssel, keine Geräte mehr, weiter an", "/admin/settings/push|1|1|0|true",
		regenerated.header("HX-Redirect")+"|"+boolText(newPublicKey != publicKey && len(newPublicKey) == 87)+"|"+boolText(s.pushPrivateKey(t) != privateKey)+"|"+
			s.queryText(t, "SELECT count(*) FROM push_subscriptions")+"|"+s.queryText(t, "SELECT is_enabled::text FROM push_settings WHERE id=1"))
	s.check(t, "Mein Konto nennt den neuen Schlüssel", "1", has(player.client.get(t, accountURL).Body, `data-push-public-key="`+newPublicKey+`"`))
	fake.ExpectPublicKey(newPublicKey)
	renewedDevice := addDevice(player)
	adminDeviceAgain := addDevice(adminAccount)
	admin.postHTMX(t, pushURL+"/test", nil)
	s.check(t, "Testnachricht mit dem neuen Schlüssel kommt an (der Fake lehnt jeden anderen Schlüssel ab)", "1|1",
		boolText(len(fake.MessagesFor(adminDeviceAgain.ID)) == 1)+"|"+boolText(lastMessage(adminDeviceAgain).PublicKey == newPublicKey))
	fake.ExpectPublicKey("")
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", adminAccount.userID)

	// ---------- Protokoll ----------
	pushLog := appLog.String()
	savedBy := `(?m)msg="push settings saved" by=` + adminAccount.userID
	s.check(t, "Protokoll: wer was geändert hat (Einschalten, Kontakt, neue Schlüssel)", "1|1|1", strings.Join([]string{
		hasRegexp(pushLog, savedBy+` changed="\[is_enabled contact keys\]" is_enabled=true$`),
		hasRegexp(pushLog, savedBy+` changed=\[contact\] is_enabled=true$`),
		hasRegexp(pushLog, `(?m)msg="push keys regenerated" by=`+adminAccount.userID+`$`)}, "|"))
	s.check(t, "… weder Schlüssel noch Geräteadressen im Protokoll", "0|0|0|0|0|0", strings.Join([]string{
		has(pushLog, privateKey), has(pushLog, s.pushPrivateKey(t)), has(pushLog, publicKey), has(pushLog, newPublicKey),
		has(pushLog, playerDevice.ID), has(pushLog, playerDevice.AuthSecret)}, "|"))

	// ---------- Ausschalten und wieder einschalten ----------
	s.check(t, "Ausschalten", pushURL, admin.postHTMX(t, pushURL, formValues("contact", contact)).header("HX-Redirect"))
	s.check(t, "Aus: keine Spalte Push, keine neuen Geräte, Seite sagt „Ausgeschaltet“", "0|404|1",
		has(player.client.get(t, accountURL).Body, `id="push-devices"`)+"|"+subscribe(player, fake.NewDevice()).code()+"|"+has(admin.get(t, pushURL).Body, "Ausgeschaltet"))
	disabledEventID := s.createEvent(t, "PshAusgeschaltetLAN", "max_participants=50&min_age=0&max_tournament_tokens=20")
	requireID(t, "disabledEventID", disabledEventID)
	player.client.postHTMX(t, "/events/"+disabledEventID+"/attendance", nil)
	run()
	s.check(t, "Aus: nichts eingereiht und nichts gesendet", "0|0",
		s.queryText(t, "SELECT count(*) FROM notification_messages WHERE channel='push' AND event_id=$1", disabledEventID)+"|"+
			strconv.Itoa(len(fake.MessagesFor(renewedDevice.ID))))
	s.check(t, "Aus: Nachrichten-Seite erklärt es", "1", has(admin.get(t, pushURL+"/messages").Body, "Web-Push ist ausgeschaltet"))
	s.check(t, "Wieder an: gleiche Schlüssel", "1", func() string {
		admin.postHTMX(t, pushURL, formValues("is_enabled", "on", "contact", contact))
		return s.queryText(t, "SELECT (public_key=$1 AND is_enabled)::int FROM push_settings WHERE id=1", newPublicKey)
	}())
	run()

	// ---------- Sicherheit der Antworten ----------
	s.check(t, "Der private Schlüssel steht in keiner Seite von Admin und Konto", "0|0|0", has(admin.get(t, pushURL).Body, s.pushPrivateKey(t))+"|"+
		has(admin.get(t, pushURL+"/messages").Body, s.pushPrivateKey(t))+"|"+has(player.client.get(t, accountURL).Body, s.pushPrivateKey(t)))
}

// testPushAbortedRequest prüft, was ein Abbruch hinterlässt: Bricht der Aufrufer ab, während der Push-Dienst nicht
// antwortet, ist das kein Ausfall und wird nicht als letzter Fehler gespeichert, eine abgelaufene Frist schon.
func (s *suite) testPushAbortedRequest(t *testing.T, userID string) {
	t.Helper()
	// 1. Ein Push-Dienst, der die Anfrage annimmt und nie antwortet, und ein Gerät dort
	arrived := make(chan struct{}, 2)
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived <- struct{}{}
		<-r.Context().Done()
	}))
	defer hanging.Close()
	device := s.pushFake.NewDevice()
	s.exec(t, "UPDATE push_subscriptions SET endpoint=$2, p256dh=$3, auth=$4 WHERE user_id=$1", userID, hanging.URL+"/push/x", device.PublicKey, device.AuthSecret)
	pushService, err := webpush.Load(context.Background(), s.db, s.lockSecretBox(t),
		webpush.Options{AllowedHosts: []string{s.pushFake.Host()}, AreInsecureEndpointsAllowed: true}, s.appLogger)
	if err != nil {
		t.Fatalf("web-push laden: %v", err)
	}
	accountID, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		t.Fatalf("konto %q: %v", userID, err)
	}
	send := func(ctx context.Context) string {
		report, err := pushService.SendToUser(ctx, accountID, []byte("{}"), webpush.SendOptions{})
		return outcomeOf(err) + "|" + strconv.Itoa(report.Unreachable) + "|" +
			s.queryText(t, "SELECT (last_error <> '')::int FROM push_settings WHERE id=1")
	}

	// 2. Abbruch durch den Aufrufer, danach eine abgelaufene Frist
	aborted, abort := context.WithCancel(context.Background())
	go func() {
		<-arrived
		abort()
	}()
	s.check(t, "Aufrufer bricht ab: nicht erreicht, aber kein letzter Fehler", "ok|1|0", send(aborted))
	limited, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	s.check(t, "Frist des Aufrufers abgelaufen: letzter Fehler gesetzt", "ok|1|1", send(limited))
	s.exec(t, "UPDATE push_settings SET last_error='', last_error_at=NULL WHERE id=1")
	s.exec(t, "DELETE FROM push_subscriptions WHERE user_id=$1", userID)
}

// testPushStoredForeignAddress prüft eine Zeile, die vor der strengeren Prüfung gespeichert wurde: eine Adresse im eigenen
// Netz, deren Zone wie ein erlaubter Host endet. Beim Senden wird sie gelöscht, und niemand verbindet sich mit ihr.
func (s *suite) testPushStoredForeignAddress(t *testing.T, adminID string, admin *client) {
	t.Helper()
	var requestCount atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requestCount.Add(1) }))
	defer inside.Close()
	insideURL, err := url.Parse(inside.URL)
	if err != nil {
		t.Fatalf("adresse des servers: %v", err)
	}
	device := s.pushFake.NewDevice()
	s.exec(t, `INSERT INTO push_subscriptions (user_id, session_token_hash, endpoint, p256dh, auth)
		SELECT user_id, token_hash, $2, $3, $4 FROM sessions WHERE user_id=$1 AND expires_at > now() ORDER BY created_at DESC LIMIT 1`,
		adminID, "http://[::ffff:127.0.0.1%25x.push.invalid]:"+insideURL.Port()+"/x", device.PublicKey, device.AuthSecret)
	s.check(t, "Gespeicherte Adresse im eigenen Netz: eine Zeile", "1", s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=$1", adminID))
	result := admin.postHTMX(t, "/admin/settings/push/test", nil)
	s.check(t, "… Senden: „kein Gerät“, gelöscht, keine Verbindung", "1|0|0", has(result.header("HX-Trigger"), "kein Ger")+"|"+
		s.queryText(t, "SELECT count(*) FROM push_subscriptions WHERE user_id=$1", adminID)+"|"+strconv.Itoa(int(requestCount.Load())))
}
