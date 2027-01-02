//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/emailconfirm"
	"respawn/internal/keycloak"
	"respawn/internal/keycloak/keycloaktest"
	"respawn/internal/mail"
	"respawn/internal/mail/mailtest"
	"respawn/internal/secondfactor"
	"respawn/internal/secrets"
)

// Die eigene Adresse ändern: Das geht nur mit dem aktuellen Passwort, beendet die anderen Sitzungen und meldet die alte
// Adresse. Mit einer gestohlenen Sitzung allein ließe sich das Konto sonst auf ein anderes Postfach umziehen und von dort
// das Passwort zurücksetzen.

// ownEmailChanger ruft den Dienst direkt auf, verdrahtet wie in internal/app.
type ownEmailChanger struct {
	accounts *auth.Store
	service  *credentials.Service
	// confirmation schickt die Mail an die alte Adresse
	confirmation *emailconfirm.Service
	// reported sind die alten Adressen, die der Hook gemeldet hat
	reported []string
}

// newOwnEmailChanger baut die Dienste mit den gespeicherten Einstellungen von Keycloak und Mailserver.
func (s *suite) newOwnEmailChanger(t *testing.T) *ownEmailChanger {
	t.Helper()
	ctx := context.Background()
	box, err := secrets.New(testSecretKey)
	if err != nil {
		t.Fatalf("schlüssel: %v", err)
	}
	keycloakService, err := keycloak.Load(ctx, s.db, auth.NewStore(s.db), box, s.appLogger)
	if err != nil {
		t.Fatalf("keycloak laden: %v", err)
	}
	mailService, err := mail.Load(ctx, s.db, box,
		mail.Site{Title: func() string { return "Test-LAN" }, PublicURL: func() string { return confirmationPublicURL }}, s.appLogger)
	if err != nil {
		t.Fatalf("mailserver laden: %v", err)
	}
	changer := &ownEmailChanger{accounts: auth.NewStore(s.db)}
	codes := secondfactor.NewService(changer.accounts, box, mailService, func() string { return "Test-LAN" }, s.appLogger)
	changer.service = credentials.NewService(changer.accounts, codes, keycloakService, nil, nil, s.appLogger)
	changer.confirmation = emailconfirm.NewService(s.db, changer.accounts, mailService, s.appLogger)
	changer.service.EmailChanged.Add(func(ctx context.Context, change credentials.EmailChange) error {
		changer.reported = append(changer.reported, change.OldEmail)
		changer.confirmation.NotifyAddressChanged(ctx, change.UserID, change.OldEmail)
		return nil
	})
	return changer
}

// change ändert die Adresse des Kontos email und liefert „ok“ oder den Fehler.
func (changer *ownEmailChanger) change(t *testing.T, email, password, newEmail, keepSession string) string {
	t.Helper()
	user, err := changer.accounts.FindUserByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("konto %s: %v", email, err)
	}
	return outcomeOf(changer.service.ChangeOwnEmail(context.Background(), user, credentials.CurrentPassword{Password: password}, newEmail, keepSession))
}

// testOwnEmailChange prüft ein lokales Konto, der Mailserver ist danach aus. mailForm schaltet ihn, waitForMails wartet auf Mails.
func (s *suite) testOwnEmailChange(t *testing.T, mailForm func(isEnabled, requiresConfirmation bool) url.Values,
	waitForMails func(recipient string, count int) []mailtest.Message) {
	const oldEmail, newEmail, takenEmail = "adresse-alt@example.org", "adresse-neu@example.org", "adresse-belegt@example.org"
	s.registerPlayer(t, "AdresseBelegt", takenEmail)
	s.registerPlayer(t, "AdresseWechsel", oldEmail)
	owner := s.loginPlayer(t, oldEmail)
	ownSession := s.queryText(t, `SELECT token_hash FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE email = $1 ORDER BY sessions.created_at DESC LIMIT 1`, oldEmail)
	other := s.loginPlayer(t, oldEmail)
	accountCodes := func() string { return owner.get(t, "/account").code() + "|" + other.get(t, "/account").code() }
	changer := s.newOwnEmailChanger(t)

	s.check(t, "Eigene Adresse, Passwort falsch: abgelehnt", credentials.ErrInvalidCredentials.Error(),
		changer.change(t, oldEmail, "falsch1234", newEmail, ownSession))
	s.check(t, "… vergebene Adresse mit falschem Passwort: verrät nichts", credentials.ErrInvalidCredentials.Error(),
		changer.change(t, oldEmail, "falsch1234", takenEmail, ownSession))
	s.check(t, "… vergebene Adresse mit richtigem Passwort", credentials.ErrEmailTaken.Error(),
		changer.change(t, oldEmail, "passwort123", takenEmail, ownSession))
	s.check(t, "… beide Sitzungen gelten, nichts gemeldet", "200|200|0", accountCodes()+"|"+strconv.Itoa(len(changer.reported)))

	s.check(t, "Eigene Adresse, Passwort richtig", "ok", changer.change(t, oldEmail, "passwort123", newEmail, ownSession))
	s.check(t, "… nur die eigene Sitzung bleibt, die alte Adresse gemeldet", "200|303|"+oldEmail, accountCodes()+"|"+strings.Join(changer.reported, " "))
	received := waitForMails(oldEmail, 1)
	if len(received) != 1 {
		t.Fatalf("FAIL [%s] mails an die alte adresse: %d statt 1", s.section, len(received))
	}
	message := received[0]
	content := message.Header("Subject") + message.Text() + message.HTML()
	s.check(t, "… Mail an die alte Adresse mit Hinweis auf die Orga", "1|1|1", has(message.Header("Subject"), "E-Mail-Adresse deines Kontos bei Test-LAN")+
		"|"+has(message.Text(), "wende dich sofort an die Orga")+"|"+has(message.HTML(), "wende dich sofort an die Orga"))
	s.check(t, "… ohne neue Adresse und ohne Nickname, keine Mail an die neue", "0|0|0",
		has(content, newEmail)+"|"+has(content, "AdresseWechsel")+"|"+strconv.Itoa(len(waitForMails(newEmail, 0))))
	s.check(t, "Nur Groß- und Kleinschreibung geändert: gespeichert, nicht gemeldet", "ok|1",
		changer.change(t, newEmail, "passwort123", "Adresse-Neu@example.org", ownSession)+"|"+strconv.Itoa(len(changer.reported)))

	s.testOwnEmailForm(t, waitForMails)
	s.testAddressNoticeLimits(t, waitForMails)
	s.testFollowedAddressNotice(t, waitForMails)
	s.testSimilarEmailCorrected(t, waitForMails)

	s.adminClient.postHTMX(t, "/admin/settings/mail", mailForm(false, true))
	withoutMail := s.newOwnEmailChanger(t)
	s.check(t, "Mailserver aus: Adresse trotzdem geändert, nur ohne Mail", "ok|1|1", withoutMail.change(t, newEmail, "passwort123", oldEmail, ownSession)+
		"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", oldEmail)+"|"+strconv.Itoa(len(withoutMail.reported)))
	s.exec(t, "DELETE FROM users WHERE email IN ($1, $2)", oldEmail, takenEmail)
}

// testOwnEmailForm prüft das Formular unter „Mein Konto“ an der laufenden App: Ohne das aktuelle Passwort ändert sich nichts,
// mit ihm enden die anderen Sitzungen, und die alte Adresse bekommt eine Mail (Verdrahtung in internal/app/services.go).
func (s *suite) testOwnEmailForm(t *testing.T, waitForMails func(recipient string, count int) []mailtest.Message) {
	const oldEmail, newEmail = "formular-alt@example.org", "formular-neu@example.org"
	s.registerPlayer(t, "FormularWechsel", oldEmail)
	owner, thief := s.loginPlayer(t, oldEmail), s.loginPlayer(t, oldEmail)
	storedEmail := func() string { return s.queryText(t, "SELECT email FROM users WHERE nickname = 'FormularWechsel'") }
	form := func(password ...string) url.Values {
		values := formValues("email", newEmail, "email_confirm", newEmail)
		if len(password) > 0 {
			values.Set("current_password", password[0])
		}
		return values
	}

	page := owner.get(t, "/account").Body
	s.check(t, "Formular fragt nach dem aktuellen Passwort", "1", has(page, `id="email-current-password" name="current_password"`))
	s.check(t, "Adresse ändern ohne Passwort: abgelehnt", "422|1|"+oldEmail, func() string {
		answer := thief.post(t, "/account/email", form())
		return answer.code() + "|" + has(answer.Body, "Das aktuelle Passwort ist falsch.") + "|" + storedEmail()
	}())
	s.check(t, "… mit falschem Passwort (HTMX): Feldfehler", "200|1|"+oldEmail, func() string {
		answer := thief.postHTMX(t, "/account/email", form("falsch1234"))
		return answer.code() + "|" + has(answer.Body, "Das aktuelle Passwort ist falsch.") + "|" + storedEmail()
	}())
	s.check(t, "… beide Sitzungen gelten noch", "200|200", owner.get(t, "/account").code()+"|"+thief.get(t, "/account").code())

	changed := owner.postHTMX(t, "/account/email", form("passwort123"))
	s.check(t, "… mit richtigem Passwort: geändert, Passwort nicht in der Antwort", "1|0|"+newEmail,
		has(changed.header("HX-Trigger"), "E-Mail-Adresse ge")+"|"+has(changed.Body, "passwort123")+"|"+storedEmail())
	s.check(t, "… nur die eigene Sitzung bleibt", "200|303", owner.get(t, "/account").code()+"|"+thief.get(t, "/account").code())
	s.check(t, "… Mail an die alte Adresse", "1", strconv.Itoa(len(waitForMails(oldEmail, 1))))

	// Ohne Passwort, etwa aus Keycloak entlassen: Dann hilft nur „Passwort vergessen?“, und kein Versuch zählt
	s.exec(t, "UPDATE users SET password_hash = NULL, keycloak_subject = NULL WHERE email = $1", newEmail)
	const noPassword = "Für dein Konto ist kein Passwort gesetzt."
	for _, requestPath := range []string{"/account/email", "/account/password"} {
		values := withValues(formValues("current_password", "irgendwas1", "password", "neuespw123", "password_confirm", "neuespw123"),
			"email", oldEmail, "email_confirm", oldEmail)
		s.check(t, "Konto ohne Passwort, "+requestPath+": Hinweis auf „Passwort vergessen?“", "422|1",
			owner.post(t, requestPath, values).code()+"|"+has(owner.postHTMX(t, requestPath, values).Body, noPassword))
	}
	s.exec(t, "DELETE FROM users WHERE nickname = 'FormularWechsel'")
}

// testAddressNoticeLimits prüft die Grenzen der Mail an die alte Adresse: höchstens zehn am Tag je Adresse und je Konto. Sonst
// ließe sich durch Hin- und Herwechseln ein fremdes Postfach füllen und durch Weiterwechseln eine Mail an beliebig viele
// fremde Adressen schicken. Sie hängen nicht an der Datenbank, deshalb genügen erfundene Konten.
func (s *suite) testAddressNoticeLimits(t *testing.T, waitForMails func(recipient string, count int) []mailtest.Message) {
	refusedCount := func() int {
		return strings.Count(appLog.String(), "notice about a changed e-mail address refused by the limit")
	}
	const strangerEmail, noticeCount = "adresse-fremd@example.org", 12
	perAddress, perAccount := s.newOwnEmailChanger(t).confirmation, s.newOwnEmailChanger(t).confirmation

	refusedBefore := refusedCount()
	for number := range noticeCount {
		perAddress.NotifyAddressChanged(context.Background(), int64(1000+number), strangerEmail)
	}
	s.check(t, "Zwölf Konten verlassen dieselbe Adresse: zehn Mails, zwei abgelehnt", "10|2",
		strconv.Itoa(len(waitForMails(strangerEmail, 10)))+"|"+strconv.Itoa(refusedCount()-refusedBefore))

	refusedBefore = refusedCount()
	for number := range noticeCount {
		perAccount.NotifyAddressChanged(context.Background(), 1000, fmt.Sprintf("adresse-kette-%d@example.org", number))
	}
	receivedCount := 0
	for number := range noticeCount - refusedCount() + refusedBefore {
		receivedCount += len(waitForMails(fmt.Sprintf("adresse-kette-%d@example.org", number), 1))
	}
	s.check(t, "Ein Konto verlässt zwölf Adressen: zehn Mails, zwei abgelehnt", "10|2",
		strconv.Itoa(receivedCount)+"|"+strconv.Itoa(refusedCount()-refusedBefore))
}

// testOwnEmailChangeKeycloak prüft ein verknüpftes Konto: Das Passwort prüft Keycloak, die Adresse ändert sich dort und hier.
func (s *suite) testOwnEmailChangeKeycloak(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	const oldEmail, newEmail, takenEmail, password = "kc-adresse-alt@example.org", "kc-adresse-neu@example.org", "kc-adresse-belegt@example.org", "passwort123"
	s.check(t, "Vorbereitung: verknüpftes Konto", "303", s.adminClient.post(t, "/admin/users",
		withValues(profileForm("KcAdresse", oldEmail), "is_active", "on", "roles", teamRoleID, "password", password)).code())
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1", oldEmail)
	fake.AddUser(keycloaktest.User{Email: takenEmail, Password: password, IsEnabled: true, IsEmailVerified: true})
	member := s.loginPlayer(t, oldEmail)
	addresses := func() string {
		keycloakUser, _ := fake.User(subject)
		return keycloakUser.Email + "|" + s.queryText(t, "SELECT email FROM users WHERE keycloak_subject = $1", subject)
	}
	changer := s.newOwnEmailChanger(t)

	s.check(t, "Verknüpft, Passwort falsch: abgelehnt", credentials.ErrInvalidCredentials.Error(), changer.change(t, oldEmail, "falsch1234", newEmail, ""))
	s.check(t, "Verknüpft, Adresse in Keycloak vergeben", credentials.ErrEmailTaken.Error(), changer.change(t, oldEmail, password, takenEmail, ""))
	fake.SetUnavailable(true)
	s.check(t, "Verknüpft, Keycloak aus", credentials.ErrUnavailable.Error(), changer.change(t, oldEmail, password, newEmail, ""))
	fake.SetUnavailable(false)
	s.check(t, "… nichts geändert, nichts gemeldet, Sitzung gilt", oldEmail+"|"+oldEmail+"|0|200",
		addresses()+"|"+strconv.Itoa(len(changer.reported))+"|"+member.get(t, "/account").code())
	s.check(t, "Verknüpft, Passwort richtig: Adresse dort und hier neu, Sitzung beendet", "ok|"+newEmail+"|"+newEmail+"|"+oldEmail+"|303",
		changer.change(t, oldEmail, password, newEmail, "")+"|"+addresses()+"|"+strings.Join(changer.reported, " ")+"|"+member.get(t, "/account").code())

	// Keycloak hat die neue Adresse schon, danach scheitert die Datenbank: Die alte Adresse erfährt es trotzdem
	id := s.lockID(t, "SELECT id FROM users WHERE email = $1", newEmail)
	s.check(t, "Verknüpft, Konto währenddessen gelöscht", auth.ErrNotFound.Error(),
		s.duringDeletion(t, "DELETE FROM users WHERE id = $1", id, lockSide{"Adresse ändern", func(context.Context) string {
			return changer.change(t, newEmail, password, oldEmail, "")
		}}))
	s.check(t, "… auch das gemeldet", oldEmail+" "+newEmail, strings.Join(changer.reported, " "))
}
