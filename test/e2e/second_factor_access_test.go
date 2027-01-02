//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/mail"
	"respawn/internal/secondfactor"
)

// Teil des Bereichs „Zwei-Faktor-Anmeldung“: wer an die Routen kommt, das Entfernen durch die Orga und die Mails.

// removeForOtherPath ist die Adresse, mit der die Orga den Code eines Kontos entfernt.
func removeForOtherPath(userID string) string {
	return "/admin/users/" + userID + "/second-factor/remove"
}

// secondFactorCardTitle steht auf der Seite eines Kontos nur, wenn die Karte da ist.
const secondFactorCardTitle = "Zwei-Faktor-Anmeldung</h2>"

// lockedCardPattern findet die Karte „Zwei-Faktor-Anmeldung“ während einer Übernahme.
var lockedCardPattern = regexp.MustCompile(`Zwei-Faktor-Anmeldung</h2>\s*<p class="alert alert--info">Während einer Übernahme gesperrt\.`)

// testAccess prüft alle Routen ohne Anmeldung, ohne Zugang zu einem Bereich und während einer Übernahme.
func (area *secondFactorArea) testAccess(t *testing.T) {
	owner := area.newOwnerWithCode(t, area.managementRoleID)
	changePaths := []string{secondFactorPath, newRecoveryCodesPath, removeSecondFactorPath}
	area.check(t, "Ohne Anmeldung: Seite", "303|1", area.anonymous.get(t, secondFactorPath).code()+"|"+has(area.anonymous.get(t, secondFactorPath).redirectURL(), "/login"))
	for _, path := range append(changePaths, removeForOtherPath(owner.id)) {
		area.check(t, "Ohne Anmeldung: "+path, "1", has(area.anonymous.post(t, path, owner.changeForm(owner.recoveryCodes[0])).redirectURL(), "/login"))
	}

	// ---------- Teilnehmer ----------
	participant := area.newOwner(t, "")
	area.check(t, "Teilnehmer: keine Karte, keine Seite", "0|403|1", has(participant.browser.get(t, "/account").Body, secondFactorPath)+"|"+
		codeAndMessage(participant.browser.get(t, secondFactorPath), secondFactorNotOffered))
	// Mit einem gültigen Formularwert: Nur das fehlende Recht hält ihn auf
	area.giveRole(t, participant.email, area.managementRoleID)
	form := participant.openSetup(t)
	area.exec(t, "DELETE FROM user_roles WHERE user_id = $1", participant.id)
	area.check(t, "Teilnehmer mit gültigem Formularwert: abgelehnt, nichts gespeichert", "403|1|0|0|nicht belegt",
		codeAndMessage(participant.browser.post(t, secondFactorPath, form), secondFactorNotOffered)+"|"+participant.state(t))
	for _, path := range changePaths[1:] {
		area.check(t, "Teilnehmer ohne Code: "+path, "409|1", codeAndMessage(participant.browser.post(t, path, participant.changeForm("123456")), secondFactorMissing))
	}
	area.check(t, "Teilnehmer entfernt den Code eines anderen: kein Recht", "403|1|10|app_code", participant.browser.post(t, removeForOtherPath(owner.id), nil).code()+"|"+owner.state(t))

	// ---------- Übernahme ----------
	impersonator := area.newClient(t)
	impersonator.post(t, "/login", formValues("email", "chef@example.org", "password", "geheim123"))
	impersonator.postHTMX(t, "/admin/users/"+owner.id+"/impersonate", nil)
	card := impersonator.get(t, "/account").Body
	area.check(t, "Übernahme: Karte gesperrt, ohne Stand", "1|0|0", boolText(lockedCardPattern.MatchString(card))+"|"+
		has(card, "Ersatzcodes")+"|"+has(card, secondFactorPath))
	area.check(t, "Übernahme: Seite", "403|1", codeAndMessage(impersonator.get(t, secondFactorPath), lockedWhileImpersonated))
	for _, path := range changePaths {
		area.check(t, "Übernahme: "+path, "403|1", codeAndMessage(impersonator.post(t, path, owner.changeForm(owner.freshCode(t))), lockedWhileImpersonated))
	}
	impersonator.post(t, "/impersonation/end", nil)
	area.check(t, "… nichts geändert", "1|10|app_code", owner.state(t))

	manager, weaker := area.newOwner(t, area.adminRoleID), owner
	area.giveRole(t, manager.email, area.managementRoleID)
	impersonator.postHTMX(t, "/admin/users/"+manager.id+"/impersonate", nil)
	viewed := impersonator.get(t, "/admin/users/"+weaker.id)
	area.check(t, "Übernahme von jemandem mit dem Recht: Seite des Kontos ohne Karte", "200|1|0", codeAndMessage(viewed, weaker.email)+"|"+has(viewed.Body, secondFactorCardTitle))
	area.check(t, "Übernahme von jemandem mit dem Recht: Code eines anderen entfernen geht nicht", "403|1|1|10|app_code",
		codeAndMessage(impersonator.post(t, removeForOtherPath(weaker.id), nil), "Während einer Übernahme kannst du keine Konten")+"|"+weaker.state(t))
	impersonator.post(t, "/impersonation/end", nil)
}

// testRemovedByOrga prüft das Entfernen für andere: nur bei Konten, die man verwalten darf, nie beim eigenen, und danach ist die Person überall abgemeldet.
func (area *secondFactorArea) testRemovedByOrga(t *testing.T) {
	orga, owner := area.newOwnerWithCode(t, area.adminRoleID), area.newOwnerWithCode(t, "")
	card := func(userID string) string { return orga.browser.get(t, "/admin/users/"+userID).Body }
	const button = `/second-factor/remove" hx-swap="none"`
	area.check(t, "Seite des Kontos: Stand und Knopf", "1|1|1", has(card(owner.id), "eingerichtet am ")+"|"+has(card(owner.id), "noch 10 Ersatzcodes")+"|"+has(card(owner.id), button))
	area.check(t, "… beim eigenen Konto keine Karte", "0|0", has(card(orga.id), secondFactorCardTitle)+"|"+has(card(orga.id), button))
	without := area.newOwner(t, "")
	area.check(t, "… ohne Code: kein Knopf", "1|0", has(card(without.id), "nicht eingerichtet")+"|"+has(card(without.id), button))

	// Wer mehr Rechte hat
	stronger := area.newOwnerWithCode(t, area.administratorRoleID)
	area.check(t, "Konto mit mehr Rechten: keine Karte, abgelehnt, nichts geändert", "0|403|1|1|10|app_code", has(card(stronger.id), secondFactorCardTitle)+"|"+
		codeAndMessage(orga.browser.post(t, removeForOtherPath(stronger.id), nil), "Du darfst dieses Konto nicht verwalten.")+"|"+stronger.state(t))
	area.check(t, "Eigenes Konto: abgelehnt", "403|1|1|10|app_code", codeAndMessage(orga.browser.post(t, removeForOtherPath(orga.id), nil), "Deinen eigenen Code entfernst du unter")+
		"|"+orga.state(t))
	area.check(t, "Konto ohne Code", "409|1", codeAndMessage(orga.browser.post(t, removeForOtherPath(without.id), nil), "Für dieses Konto ist kein Code eingerichtet."))
	area.check(t, "Unbekanntes Konto und kaputte Kennung", "404|404", orga.browser.post(t, removeForOtherPath("999999999"), nil).code()+"|"+
		orga.browser.post(t, removeForOtherPath("abc"), nil).code())
	viewer := area.newOwner(t, "")
	viewRoleID := area.queryText(t, "INSERT INTO roles (name) VALUES ('Zweitcode Ansicht') RETURNING id")
	area.exec(t, "INSERT INTO role_permissions (role_id, permission) SELECT $1, unnest(ARRAY['admin.access', 'users.view'])", viewRoleID)
	area.giveRole(t, viewer.email, viewRoleID)
	for name, viewedOwner := range map[string]*codeOwner{"mit Code": owner, "ohne Code": without} {
		viewed := viewer.browser.get(t, "/admin/users/"+viewedOwner.id)
		area.check(t, "Nur ansehen, Konto "+name+": Seite ja, kein Wort zum zweiten Faktor", "200|1|0|0", codeAndMessage(viewed, viewedOwner.email)+"|"+
			has(viewed.Body, secondFactorCardTitle)+"|"+has(viewed.Body, "Ersatzcode"))
	}
	area.check(t, "… Entfernen verboten", "403|1|10|app_code", viewer.browser.post(t, removeForOtherPath(owner.id), nil).code()+"|"+owner.state(t))
	area.exec(t, "DELETE FROM roles WHERE id = $1", viewRoleID)

	// Erlaubt
	owner.secondBrowser(t)
	logBefore := len(appLog.String())
	removed := orga.browser.postHTMX(t, removeForOtherPath(owner.id), nil)
	area.check(t, "Entfernt: Faktor, Ersatzcodes und alle Sitzungen weg", "200|/admin/users/"+owner.id+"|0|0|keine", removed.code()+"|"+removed.header("HX-Redirect")+"|"+owner.state(t))
	area.check(t, "… Meldung mit Namen", "1", has(card(owner.id), "Der Code von "+owner.nickname+" ist entfernt."))
	area.check(t, "… im Log: wer und bei wem", "1", boolText(len(submatches(appLog.String()[logBefore:], `(msg="one-time code removed" user_id=`+owner.id+` by=`+orga.id+`)\b`)) == 1))
	area.check(t, "… die Person ist abgemeldet und kommt mit dem Passwort wieder hinein", "303|303", owner.browser.get(t, "/account").code()+"|"+
		area.newClient(t).post(t, "/login", formValues("email", owner.email, "password", owner.password)).code())
	area.check(t, "Noch einmal: keiner eingerichtet", "409", orga.browser.post(t, removeForOtherPath(owner.id), nil).code())
}

// testMails prüft die Mail beim Einrichten und beim Entfernen. Der Mailserver ist nur hier an.
func (area *secondFactorArea) testMails(t *testing.T) {
	const setUpSubject, removedSubject = "Zwei-Faktor-Anmeldung bei ", "entfernt"
	area.mails.setPublicURL(t, confirmationPublicURL)
	area.mails.saveMailSettings(t, true, false)
	defer func() {
		area.mails.saveMailSettings(t, false, false)
		area.mails.setPublicURL(t, discordPublicURL)
	}()
	// received wartet auf count Mails an das Konto und liefert „Zahl|Betreff endet auf …|Text der letzten enthält …“
	received := func(owner *codeOwner, count int, subjectEnd, text string) string {
		mails := area.mails.mailsTo(owner.email, setUpSubject, count)
		if len(mails) == 0 {
			return "0"
		}
		last := mails[len(mails)-1]
		inHTML := strings.Join(strings.Fields(last.HTML()), " ")
		return fmt.Sprintf("%d|%s|%s|%s", len(mails), boolText(strings.HasSuffix(last.Header("Subject"), subjectEnd)),
			has(strings.Join(strings.Fields(last.Text()), " "), text), has(inHTML, text))
	}

	owner := area.newOwnerWithCode(t, area.managementRoleID)
	area.check(t, "Mail beim Einrichten, mit nächstem Schritt", "1|1|1|1", received(owner, 1, "eingerichtet", "Dann kennt jemand dein Passwort. Leg zuerst ein neues fest, über „Passwort vergessen?“ auf der Anmeldeseite. Das meldet alle Geräte ab. "+
		"Bitte erst danach die Orga, den Code zu entfernen"))
	area.check(t, "Neue Ersatzcodes", replaced, owner.replace(t, owner.password, owner.freshCode(t)))
	area.check(t, "… falscher Code", replaceRefused, owner.replaceWrong(t))
	owner.browser.post(t, removeSecondFactorPath, owner.changeForm(owner.freshCode(t)))
	area.check(t, "Mail beim Entfernen, keine für neue Ersatzcodes", "2|1|1|1", received(owner, 2, removedSubject, "Dann kennt jemand dein Passwort. Leg sofort ein neues fest, über „Passwort vergessen?“ auf der Anmeldeseite."))
	owner.setUp(t)
	received(owner, 3, "", "")
	area.adminClient.post(t, removeForOtherPath(owner.id), nil)
	area.check(t, "Mail beim Entfernen durch die Orga", "4|1|1|1", received(owner, 4, removedSubject, "und wer dein Passwort kennt, kommt jetzt hinein. Leg sofort ein neues fest, über „Passwort vergessen?“ auf der Anmeldeseite."))
	leaked := 0
	for _, message := range area.mails.mails.MessagesTo(owner.email) {
		for _, secret := range area.secrets {
			if strings.Contains(message.Text()+message.HTML(), secret) {
				leaked++
			}
		}
	}
	area.check(t, "Keine Mail enthält Schlüssel oder Ersatzcode", "0", fmt.Sprint(leaked))
	area.testNoticeLimits(t)

	area.mails.saveMailSettings(t, false, false)
	quiet := area.newOwnerWithCode(t, area.managementRoleID)
	quiet.browser.post(t, removeSecondFactorPath, quiet.changeForm(quiet.freshCode(t)))
	area.check(t, "Mailserver aus: eingerichtet und entfernt ohne Mail", "0|0|nicht belegt|0", quiet.state(t)+"|"+fmt.Sprint(len(area.mails.mails.MessagesTo(quiet.email))))
}

// testNoticeLimits prüft die Grenzen der Mail: höchstens zehn am Tag je Konto und je Adresse. Der Dienst läuft direkt, verdrahtet wie in internal/app.
func (area *secondFactorArea) testNoticeLimits(t *testing.T) {
	ctx := context.Background()
	box := area.lockSecretBox(t)
	mailService, err := mail.Load(ctx, area.db, box, mail.Site{Title: func() string { return "Test-LAN" }, PublicURL: func() string { return confirmationPublicURL }}, area.appLogger)
	if err != nil {
		t.Fatalf("mailserver laden: %v", err)
	}
	const strangerEmail, changeCount = "zweitcode-fremd@example.org", 12
	refusedCount := func() int { return strings.Count(appLog.String(), "notice about a one-time code refused by the limit") }
	// removeFor entfernt zwölfmal einen Code; owner nennt Konto und Adresse der Mail
	removeFor := func(owner func(number int) auth.User) (refused int) {
		service := secondfactor.NewService(auth.NewStore(area.db), box, mailService, func() string { return "Test-LAN" }, area.appLogger)
		before := refusedCount()
		for number := range changeCount {
			user := owner(number)
			area.exec(t, "INSERT INTO user_second_factors (user_id, secret_ciphertext, last_used_step) VALUES ($1, 'x', 0)", user.ID)
			if err := service.RemoveForAccount(ctx, user); err != nil {
				t.Fatalf("code entfernen: %v", err)
			}
		}
		return refusedCount() - before
	}
	accountIDs := make([]int64, changeCount)
	for number := range accountIDs {
		accountIDs[number] = area.lockUser(t, fmt.Sprintf("ZweitcodeMail%d", number))
	}
	defer area.exec(t, "DELETE FROM users WHERE id = ANY($1)", accountIDs)

	refused := removeFor(func(number int) auth.User {
		return auth.User{ID: accountIDs[number], Profile: auth.Profile{Email: strangerEmail}}
	})
	area.check(t, "Zwölf Konten mit derselben Adresse: zehn Mails, zwei abgelehnt", "10|2",
		fmt.Sprintf("%s|%d", area.mails.countMails(strangerEmail, "Zwei-Faktor-Anmeldung", 10), refused))
	chainEmail := func(number int) string { return fmt.Sprintf("zweitcode-kette-%d@example.org", number) }
	refused = removeFor(func(number int) auth.User {
		return auth.User{ID: accountIDs[0], Profile: auth.Profile{Email: chainEmail(number)}}
	})
	receivedCount := 0
	for number := range changeCount - refused {
		receivedCount += len(area.mails.mailsTo(chainEmail(number), "Zwei-Faktor-Anmeldung", 1))
	}
	area.check(t, "Ein Konto mit zwölf Adressen: zehn Mails, zwei abgelehnt", "10|2", fmt.Sprintf("%d|%d", receivedCount, refused))
}
