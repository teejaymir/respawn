//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// unblockURLPattern findet die Adresse hinter „Entsperren“; die ID darin verrät nichts.
var unblockURLPattern = regexp.MustCompile(`hx-post="(/admin/security/blocks/[0-9a-f]{32}/unblock)"`)

// securityRow liefert die erste Tabellenzeile der Seite „Sicherheit“, die alle Texte enthält ("" = keine).
func securityRow(page string, texts ...string) string {
	for _, row := range strings.Split(page, `<tr class="table__row">`)[1:] {
		row, _, _ = strings.Cut(row, "</tr>")
		containsAll := true
		for _, text := range texts {
			containsAll = containsAll && strings.Contains(row, text)
		}
		if containsAll {
			return row
		}
	}
	return ""
}

// unblockURL liefert die Adresse hinter „Entsperren“ der Sperre, deren Zeile alle Texte enthält.
func (s *suite) unblockURL(t *testing.T, admin *client, texts ...string) string {
	t.Helper()
	match := unblockURLPattern.FindStringSubmatch(securityRow(admin.get(t, "/admin/security").Body, texts...))
	if match == nil {
		t.Fatalf("keine aktive sperre mit %q auf der seite", texts)
	}
	return match[1]
}

// hasBlock sagt, ob die Seite eine aktive Sperre mit allen Texten zeigt ("1"/"0").
func (s *suite) hasBlock(t *testing.T, admin *client, texts ...string) string {
	t.Helper()
	return boolText(unblockURLPattern.MatchString(securityRow(admin.get(t, "/admin/security").Body, texts...)))
}

// incidentCount zählt die Vorfälle einer Art aus einem Netz.
func (s *suite) incidentCount(t *testing.T, kind, clientNetwork string) string {
	t.Helper()
	return s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind=$1 AND client_network=$2", kind, clientNetwork)
}

// testSecurityOverview prüft Admin → Sicherheit: Rechte, die Sperren aller Zähler und ihr Aufheben,
// Vorfälle (einmal je Sperre, zusammengefasst, begrenzt, 90 Tage), Escaping und die Gegenproben.
// Eigene Testadressen 192.0.2.x; die Sperren von Registrierung, Bestätigungsmail, Passwort
// vergessen und Nickname-Suche haben frühere Bereiche ausgelöst.
func (s *suite) testSecurityOverview(t *testing.T) {
	anonymous, admin := s.anonymous, s.adminClient
	if admin == nil || s.orgaRoleID == "" || s.chefID == "" {
		t.Fatalf("sitzungen oder rollen fehlen – vorige bereiche fehlgeschlagen")
	}
	runTasks := func() { s.application.RunSecurityTasks(context.Background(), s.appLogger) }
	login := func(address, email, password string) response {
		return s.newClient(t).postWithHeader(t, "/login", formValues("email", email, "password", password), "X-Forwarded-For", address)
	}

	// ---------- Aufbau: Konten und Rollen ----------
	createAccount := func(nickname, mailbox string) string {
		s.registerPlayer(t, nickname, mailbox+"@sicherheit.example.org")
		userID := s.queryText(t, "SELECT id FROM users WHERE email=$1", mailbox+"@sicherheit.example.org")
		requireID(t, "Konto "+mailbox, userID)
		return userID
	}
	giveRole := func(name, userID string, permissions ...string) {
		roleID := s.queryText(t, "INSERT INTO roles (name) VALUES ($1) RETURNING id", name)
		for _, permission := range permissions {
			s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", roleID, permission)
		}
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
	}
	const victimEmail = "opfer@sicherheit.example.org"
	victimID := createAccount("Sperropfer", "opfer")
	guardID := createAccount("Wachfrau", "wache")
	giveRole("E2E-Sicherheit", guardID, "admin.access", "security.manage")
	giveRole("E2E-Nur-Admin", createAccount("Nuradmin", "nuradmin"), "admin.access")
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", createAccount("Sicherheitsorga", "orga"), s.orgaRoleID)
	guard := s.loginPlayer(t, "wache@sicherheit.example.org")

	// ---------- Rechte ----------
	fakeURL := "/admin/security/blocks/" + strings.Repeat("0", 32) + "/unblock"
	s.check(t, "Keine Rolle bekommt das Recht bei der Migration", "1",
		s.queryText(t, "SELECT count(*) FROM role_permissions WHERE permission='security.manage'"))
	s.check(t, "Ohne Login: Seite und Entsperren → Login", "/login?return_to=%2Fadmin%2Fsecurity|1",
		anonymous.get(t, "/admin/security").redirectURL()+"|"+has(anonymous.post(t, fakeURL, nil).redirectURL(), "/login"))
	for name, viewer := range map[string]*client{"Teilnehmer": s.loginPlayer(t, victimEmail),
		"Nur admin.access": s.loginPlayer(t, "nuradmin@sicherheit.example.org"), "Orga": s.loginPlayer(t, "orga@sicherheit.example.org")} {
		s.check(t, name+": Seite und Entsperren verboten", "403|403",
			viewer.get(t, "/admin/security").code()+"|"+viewer.postHTMX(t, fakeURL, nil).code())
	}
	s.check(t, "Menüpunkt nur mit Recht", "1|0", has(guard.get(t, "/admin").Body, `href="/admin/security"`)+"|"+
		has(s.loginPlayer(t, "nuradmin@sicherheit.example.org").get(t, "/admin").Body, `href="/admin/security"`))
	s.check(t, "Erfundene ID: 404 mit Meldung", "404|1", admin.postHTMX(t, fakeURL, nil).code()+"|"+
		has(admin.postHTMX(t, fakeURL, nil).Body, "Diese Sperre besteht nicht mehr."))
	s.check(t, "GET auf die Entsperren-Adresse gibt es nicht", "404", admin.get(t, fakeURL).code())

	// ---------- Anmeldung je E-Mail und Netz ----------
	const hall = "192.0.2.10"
	for range 4 {
		login(hall, victimEmail, "falsch")
	}
	s.check(t, "Vier Fehlversuche: weder Sperre noch Vorfall", "0|0", s.hasBlock(t, admin, hall)+"|"+s.incidentCount(t, "login_blocked", hall))
	login(hall, victimEmail, "falsch")
	s.check(t, "Fünfter Fehlversuch: Sperre und Vorfall", "1|1", s.hasBlock(t, admin, hall)+"|"+s.incidentCount(t, "login_blocked", hall))
	s.check(t, "… auch das richtige Passwort kommt nicht durch", "429", login(hall, victimEmail, "passwort123").code())
	login(hall, victimEmail, "falsch")
	s.check(t, "… weitere Versuche: kein zweiter Vorfall", "1", s.incidentCount(t, "login_blocked", hall))
	s.check(t, "… Vorfall nennt Konto, Adresse und Zähler", victimID+"|"+victimEmail+"|login_per_account",
		s.queryText(t, "SELECT user_id, subject, detail FROM security_incidents WHERE client_network=$1", hall))
	page := admin.get(t, "/admin/security").Body
	blockRow := securityRow(page, hall, "Entsperren")
	s.check(t, "… Zeile: Art, Adresse, Konto mit Link, Anzahl", "1|1|1|1",
		has(blockRow, "Anmeldung je E-Mail und Netz")+"|"+has(blockRow, victimEmail)+"|"+
			has(blockRow, `href="/admin/users/`+victimID+`">Sperropfer</a>`)+"|"+has(blockRow, "5 Fehlversuche"))
	s.check(t, "… ohne users.view kein Link auf das Konto", "1|0", has(securityRow(guard.get(t, "/admin/security").Body, hall, "Entsperren"), "Sperropfer")+"|"+
		has(guard.get(t, "/admin/security").Body, "/admin/users/"))
	s.check(t, "… Vorfall als aktiv markiert", "1", has(securityRow(page, hall, "Anmeldung gesperrt"), ">aktiv<"))
	hallURL := s.unblockURL(t, admin, hall)
	s.check(t, "… ID verrät weder Adresse noch Netz", "0|0", has(hallURL, "opfer")+"|"+has(hallURL, hall))

	// Während einer Übernahme nicht, auch wenn das übernommene Konto es dürfte
	admin.postHTMX(t, "/admin/users/"+guardID+"/impersonate", nil)
	s.check(t, "Übernahme: Entsperren 403, Sperre bleibt", "403|429", admin.postHTMX(t, hallURL, nil).code()+"|"+login(hall, victimEmail, "passwort123").code())
	admin.post(t, "/impersonation/end", nil)

	unblocked := guard.postHTMX(t, hallURL, nil)
	s.check(t, "Entsperren: zurück zur Seite mit Meldung", "/admin/security|1",
		unblocked.header("HX-Redirect")+"|"+has(guard.get(t, "/admin/security").Body, "Sperre aufgehoben."))
	s.check(t, "… Anmeldung klappt sofort", "303 /", login(hall, victimEmail, "passwort123").codeAndRedirect())
	s.check(t, "… Vorfall „Entsperrt“ mit Konto und Admin", victimID+"|"+guardID+"|"+victimEmail+"|login_per_account",
		s.queryText(t, "SELECT user_id, unblocked_by_user_id, subject, detail FROM security_incidents WHERE kind='unblocked' AND client_network=$1", hall))
	page = admin.get(t, "/admin/security").Body
	s.check(t, "… auf der Seite, alter Vorfall beendet", "1|1|0", has(securityRow(page, hall, "Entsperrt"), "entsperrt von Wachfrau")+"|"+
		has(securityRow(page, hall, "Anmeldung gesperrt"), ">beendet<")+"|"+s.hasBlock(t, admin, hall))
	s.check(t, "… dieselbe ID noch einmal: 404", "404", guard.postHTMX(t, hallURL, nil).code())

	// ---------- Anmeldung je Netz ----------
	const attacker = "192.0.2.11"
	for range 5 {
		login(attacker, victimEmail, "falsch")
	}
	for i := range 45 {
		login(attacker, fmt.Sprintf("probe%d@sicherheit.example.org", i), "falsch")
	}
	s.check(t, "50 Fehlversuche: Sperre des Kontos und des Netzes, je ein Vorfall", "login_per_account\nlogin_per_network",
		s.queryText(t, "SELECT detail FROM security_incidents WHERE kind='login_blocked' AND client_network=$1 ORDER BY detail", attacker))
	s.check(t, "Nachfrage warnt vor dem Aufheben der Netz-Sperre", "1",
		has(securityRow(admin.get(t, "/admin/security").Body, attacker, "Anmeldung je Netz"), "falls dort jemand Passwörter durchprobiert"))
	admin.postHTMX(t, s.unblockURL(t, admin, attacker, victimEmail), nil)
	s.check(t, "Konto entsperrt: die Netz-Sperre bleibt", "0|1|429", s.hasBlock(t, admin, attacker, victimEmail)+"|"+
		s.hasBlock(t, admin, attacker, "Anmeldung je Netz")+"|"+login(attacker, victimEmail, "passwort123").code())
	noScript := admin.post(t, s.unblockURL(t, admin, attacker, "Anmeldung je Netz"), nil)
	s.check(t, "Netz entsperrt (ohne HTMX): Anmeldung klappt", "303 /admin/security|303 /",
		noScript.codeAndRedirect()+"|"+login(attacker, victimEmail, "passwort123").codeAndRedirect())

	// ---------- Die übrigen Zähler (Sperren aus früheren Bereichen) ----------
	const burstAddress, mailAddress, resetAddress = "203.0.113.20", "203.0.113.9", "203.0.113.77"
	s.check(t, "Je abgewiesenem Netz ein Vorfall, auch nach 15 Ablehnungen zugleich", "1|1|1",
		s.incidentCount(t, "registration_blocked", burstAddress)+"|"+s.incidentCount(t, "email_confirmation_blocked", mailAddress)+"|"+
			s.incidentCount(t, "password_reset_blocked", resetAddress))
	newPlayer := withValues(profileForm("Nachzuegler", "nachzuegler@sicherheit.example.org"), "password", "passwort123", "password_confirm", "passwort123")
	requestMail := func() string {
		return anonymous.postWithHeader(t, "/account/confirm-email/request", formValues("email", "niemand@example.org"), "X-Forwarded-For", mailAddress).code()
	}
	requestReset := func() string {
		return anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", "niemand@example.org"), "X-Forwarded-For", resetAddress).code()
	}
	s.check(t, "Gesperrt: Registrierung, Bestätigungsmail, Passwort vergessen", "429|429|429",
		s.newClient(t).registerFrom(t, burstAddress, newPlayer).code()+"|"+requestMail()+"|"+requestReset())
	admin.postHTMX(t, s.unblockURL(t, admin, burstAddress, "Registrierung"), nil)
	admin.postHTMX(t, s.unblockURL(t, admin, mailAddress, "Bestätigungsmail anfordern"), nil)
	admin.postHTMX(t, s.unblockURL(t, admin, resetAddress, "Passwort vergessen"), nil)
	s.check(t, "Entsperrt: Registrierung, Bestätigungsmail, Passwort vergessen", "303|200|200",
		s.newClient(t).registerFrom(t, burstAddress, newPlayer).code()+"|"+requestMail()+"|"+requestReset())

	searcherID := s.queryText(t, "SELECT id FROM users WHERE nickname='ListeSucher'")
	requireID(t, "Konto ListeSucher", searcherID)
	s.check(t, "Nickname-Suche: Vorfall mit Konto, ohne Netz", "||payment_lookup",
		s.queryText(t, "SELECT client_network, subject, detail FROM security_incidents WHERE kind='payment_lookup_blocked' AND user_id=$1", searcherID))
	s.check(t, "… Sperre nennt das Konto", "1", s.hasBlock(t, admin, "Nickname-Suche beim Bezahlen", "ListeSucher"))
	admin.postHTMX(t, s.unblockURL(t, admin, "Nickname-Suche beim Bezahlen", "ListeSucher"), nil)
	s.check(t, "… entsperrt", "0", s.hasBlock(t, admin, "Nickname-Suche beim Bezahlen", "ListeSucher"))

	// Passwortabfrage im Konto: Vorfall und Filter mit Worten für die Art
	s.exec(t, "INSERT INTO security_incidents (occurred_at, kind, user_id, detail) VALUES (now(), 'account_password_blocked', $1, 'account_password')", searcherID)
	accountPasswordPage := admin.get(t, "/admin/security?kind=account_password_blocked").Body
	s.check(t, "Passwortabfrage im Konto: Filter zeigt nur diese Art, in Worten", "1|1|0",
		has(accountPasswordPage, `<option value="account_password_blocked" selected>Passwortabfrage im Konto gesperrt</option>`)+"|"+
			boolText(securityRow(accountPasswordPage, "Passwortabfrage im Konto gesperrt", "Konto ListeSucher", ">beendet<") != "")+"|"+
			boolText(securityRow(accountPasswordPage, "Nickname-Suche gesperrt") != ""))

	// Team-Änderungen: ebenso, mit dem Zähler in den Einzelheiten
	s.exec(t, "INSERT INTO security_incidents (occurred_at, kind, user_id, detail) VALUES (now(), 'team_changes_blocked', $1, 'team_changes')", searcherID)
	teamChangesPage := admin.get(t, "/admin/security?kind=team_changes_blocked").Body
	s.check(t, "Team-Änderungen: Filter zeigt nur diese Art, in Worten", "1|1|0",
		has(teamChangesPage, `<option value="team_changes_blocked" selected>Team-Änderungen gesperrt</option>`)+"|"+
			boolText(securityRow(teamChangesPage, "Team-Änderungen gesperrt", "Konto ListeSucher", "Team-Änderungen bei Turnieren") != "")+"|"+
			boolText(securityRow(teamChangesPage, "Passwortabfrage im Konto gesperrt") != ""))

	// Grenze erreicht, aber noch niemand abgewiesen: steht in der Liste, ist aber kein Vorfall
	const fullHouse = "192.0.2.12"
	for range 20 {
		anonymous.postWithHeader(t, "/account/forgot-password", formValues("email", "niemand@example.org"), "X-Forwarded-For", fullHouse)
	}
	s.check(t, "Grenze erreicht: in der Liste mit Hinweis, kein Vorfall", "1|0",
		has(securityRow(admin.get(t, "/admin/security").Body, fullHouse, "Entsperren"), "noch niemand abgewiesen")+"|"+
			s.incidentCount(t, "password_reset_blocked", fullHouse))

	// ---------- Bots bei der Registrierung ----------
	const bot = "192.0.2.13"
	botForm := withValues(profileForm("Blechkiste", "bot@sicherheit.example.org"), "password", "passwort123", "password_confirm", "passwort123")
	for range 3 {
		s.newClient(t).postWithHeader(t, "/register", withValues(botForm, "website", "https://spam.example"), "X-Forwarded-For", bot)
		s.newClient(t).postWithHeader(t, "/register", botForm, "X-Forwarded-For", bot)
	}
	s.check(t, "Bot: je Grund ein Vorfall, nicht je Versuch", "honeypot|bot@sicherheit.example.org\nstamp_missing|bot@sicherheit.example.org",
		s.queryText(t, "SELECT detail, subject FROM security_incidents WHERE kind='registration_bot_rejected' AND client_network=$1 ORDER BY detail", bot))
	botPage := admin.get(t, "/admin/security?kind=registration_bot_rejected").Body
	s.check(t, "… Gründe in Worten", "1|1", boolText(securityRow(botPage, bot, "verstecktes Feld ausgefüllt") != "")+"|"+
		boolText(securityRow(botPage, bot, "Formular-Stempel fehlt") != ""))

	// PostgreSQL lehnt NUL und kaputtes UTF-8 ab; der Vorfall muss trotzdem in die Liste
	const sneakyBot = "192.0.2.19"
	s.newClient(t).postWithHeader(t, "/register", withValues(profileForm("Schleicher", "schleicher\x00\xff@example.org"), "website", "x"), "X-Forwarded-For", sneakyBot)
	s.check(t, "Bot mit NUL-Zeichen in der E-Mail: Vorfall mit bereinigter Adresse", "schleicher \uFFFD@example.org",
		s.queryText(t, "SELECT subject FROM security_incidents WHERE client_network=$1", sneakyBot))

	// ---------- Eingaben von Angreifern ----------
	const scripter = "192.0.2.14"
	for range 5 {
		login(scripter, xssName, "falsch")
	}
	page = admin.get(t, "/admin/security").Body
	s.check(t, "Skript als E-Mail: Sperre und Vorfall", "1|1", s.hasBlock(t, admin, scripter)+"|"+s.incidentCount(t, "login_blocked", scripter))
	s.checkNoRawPayload(t, "Sicherheit (Sperre, Vorfall, hx-confirm)", page)
	s.check(t, "… maskiert zu sehen", "1|1", has(securityRow(page, scripter, "Entsperren"), "&lt;script&gt;alert(1)")+"|"+
		has(securityRow(page, scripter, "Anmeldung gesperrt"), "&lt;script&gt;alert(1)"))
	const faker = "192.0.2.15"
	for range 5 {
		login(faker, "falsch@sicherheit.example.org\n198.51.100.200", "falsch")
	}
	s.check(t, "Zeilenumbruch in der E-Mail: das Netz bleibt das echte", "1|0", s.incidentCount(t, "login_blocked", faker)+"|"+
		s.incidentCount(t, "login_blocked", "198.51.100.200"))

	// ---------- CSP-Verstöße ----------
	const reporter = "192.0.2.16"
	reportViolation := func(address, blockedURI string) {
		body := fmt.Sprintf(`{"csp-report":{"document-uri":"https://lan.example.org/account/reset-password?token=GEHEIMTOKEN","violated-directive":"img-src","blocked-uri":%q}}`, blockedURI)
		request, err := http.NewRequest(http.MethodPost, s.baseURL+"/csp-report", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Forwarded-For", address)
		anonymous.do(t, request)
	}
	for range 3 {
		reportViolation(reporter, "https://boese.example/bild.png?token=GEHEIMTOKEN")
	}
	s.check(t, "Dreimal derselbe Bericht: ein Vorfall ohne Query-String", "https://lan.example.org/account/reset-password|img-src https://boese.example/bild.png",
		s.queryText(t, "SELECT subject, detail FROM security_incidents WHERE kind='csp_violation' AND client_network=$1", reporter))
	s.check(t, "… Token auch nicht im Log", "0", has(appLog.String(), "GEHEIMTOKEN"))

	// ---------- Filter und Blättern ----------
	filtered := admin.getHTMX(t, "/admin/security?kind=csp_violation")
	s.check(t, "Filter per HTMX: nur die Vorfälle der Art, kein Seitenrahmen", "1|0|0|1", has(filtered.Body, "CSP-Verstoß")+"|"+
		has(filtered.Body, "Anmeldung gesperrt")+"|"+has(filtered.Body, "Aktive Sperren")+"|"+has(filtered.header("Vary"), "HX-Request"))
	s.check(t, "Unbekannte Art: alle", "200|1", admin.get(t, "/admin/security?kind=gibtsnicht").code()+"|"+
		has(admin.get(t, "/admin/security?kind=gibtsnicht").Body, "Anmeldung gesperrt"))

	// ---------- Grenzen: Flut einer Art, Gesamtzahl, Alter ----------
	const flooder, quietHall = "192.0.2.17", "192.0.2.18"
	for i := range 230 {
		reportViolation(flooder, "https://flut.example/"+strconv.Itoa(i))
	}
	runTasks()
	s.check(t, "Flut: höchstens 200 Berichte je Stunde, der Rest in einer Zeile", "true|1",
		s.queryText(t, "SELECT (count(*) <= 200)::text FROM security_incidents WHERE kind='csp_violation'")+"|"+
			s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind='suppressed' AND detail='csp_violation'"))
	suppressedCount := s.queryText(t, "SELECT suppressed_count FROM security_incidents WHERE kind='suppressed' AND detail='csp_violation'")
	reportViolation(flooder, "https://flut.example/mehr")
	runTasks()
	s.check(t, "… weitere zählen in derselben Zeile", "1", s.queryText(t,
		"SELECT suppressed_count - $1::int FROM security_incidents WHERE kind='suppressed' AND detail='csp_violation'", suppressedCount))
	s.check(t, "… im Filter der Art zu sehen, mit zweiter Seite", "1|1",
		has(admin.get(t, "/admin/security?kind=csp_violation").Body, "über der Grenze je Stunde")+"|"+
			has(admin.get(t, "/admin/security?kind=csp_violation").Body, "kind=csp_violation&amp;page=2"))
	for range 5 {
		login(quietHall, victimEmail, "falsch")
	}
	s.check(t, "… die Flut verdeckt keine Login-Sperre", "1", s.incidentCount(t, "login_blocked", quietHall))

	s.exec(t, "INSERT INTO security_incidents (occurred_at, kind, client_network) SELECT now() - interval '2 days', 'csp_violation', '192.0.2.99' FROM generate_series(1, 2100)")
	s.exec(t, "INSERT INTO security_incidents (occurred_at, kind, client_network) VALUES (now() - interval '91 days', 'login_blocked', '192.0.2.91'), (now() - interval '89 days', 'login_blocked', '192.0.2.89')")
	runTasks()
	s.check(t, "Höchstens 2000 je Art, die neuen bleiben", "2000|1", s.queryText(t, "SELECT count(*) FROM security_incidents WHERE kind='csp_violation'")+"|"+
		s.incidentCount(t, "csp_violation", reporter))
	s.check(t, "Nach 90 Tagen gelöscht, vorher nicht", "0|1", s.incidentCount(t, "login_blocked", "192.0.2.91")+"|"+s.incidentCount(t, "login_blocked", "192.0.2.89"))

	// ---------- Gelöschte Konten ----------
	s.check(t, "Konten löschen geht trotz Vorfällen", "200|200", admin.deleteHTMX(t, "/admin/users/"+guardID).code()+"|"+
		admin.deleteHTMX(t, "/admin/users/"+victimID).code())
	s.check(t, "… der Vorfall bleibt ohne Namen", "1", has(securityRow(admin.get(t, "/admin/security?kind=unblocked").Body, hall), "entsperrt von einem gelöschten Konto"))
}
