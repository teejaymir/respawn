//go:build e2e

package e2e

// Teil des Bereichs „Geänderte E-Mail-Adresse“: Das Konto ändert sich genau dann, wenn eine Adresse vorgemerkt oder ersetzt wird.

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/emailconfirm"
)

// testChangedMeanwhile prüft Konten ohne Keycloak.
func (area *emailChangeArea) testChangedMeanwhile(t *testing.T) {
	s := area.suite
	noting := area.newMember(t, "Vormerkrennen")
	const newEmail = "wechsel-vormerkrennen-neu@example.org"
	result := s.duringChange(t, "UPDATE users SET email = 'wechsel-vormerkrennen-orga@example.org' WHERE id = $1", s.lockID(t, "SELECT id FROM users WHERE id = $1", noting.id),
		lockSide{"Vormerken", func(context.Context) string {
			answer := noting.change(t, newEmail)
			return answer.code() + "|" + has(answer.Body, "inzwischen geändert")
		}})
	s.check(t, "Orga trägt während des Vormerkens eine andere Adresse ein: abgelehnt, nichts vorgemerkt, keine Mail", "409|1|-|0",
		result+"|"+noting.noted(t)+"|"+area.countMails(newEmail, changeSubject, 0))

	// Zwischen dem Beanspruchen des Links und dem Ersetzen: Der Dienst wird direkt aufgerufen, damit die Änderung genau dort liegt
	for _, meanwhile := range []struct{ name, change, wantError, wantState string }{
		{"Andereadresse", "UPDATE users SET email = 'wechsel-andereadresse-orga@example.org' WHERE id = $1", emailconfirm.ErrAddressChanged.Error(), "wechsel-andereadresse-orga@example.org|true"},
		{"Sperrung", "UPDATE users SET is_active = false WHERE id = $1", "emailconfirm: account locked", "wechsel-sperrung@example.org|true"},
		{"Loeschung", "DELETE FROM users WHERE id = $1", emailconfirm.ErrTokenUnknown.Error(), ""},
	} {
		member := area.newMember(t, meanwhile.name)
		token := member.note(t, "wechsel-rennen-neu@example.org")
		changer := s.newOwnEmailChanger(t)
		wasReached := false
		changer.confirmation.SetAddressChanger(func(ctx context.Context, userID int64, oldEmail, email, keepSession string) error {
			s.exec(t, meanwhile.change, userID)
			wasReached = true
			return changer.service.ReplaceWithConfirmedEmail(ctx, userID, oldEmail, email, keepSession)
		})
		_, err := changer.confirmation.Confirm(context.Background(), token, "")
		s.check(t, meanwhile.name+" nach dem Beanspruchen des Links: abgelehnt, nichts gemeldet", "true|"+meanwhile.wantError+"|"+meanwhile.wantState+"|0",
			fmt.Sprint(wasReached)+"|"+outcomeOf(err)+"|"+member.state(t)+"|"+strconv.Itoa(len(changer.reported)))
		s.check(t, "… der Link ist verbraucht", "0", s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND purpose = 'change' AND used_at IS NULL", member.id))
	}
}

// testUsedOnce prüft, dass von zwei Links zur selben neuen Adresse nur einer gilt. Sonst ersetzte der zweite eine Adresse, die die Orga danach
// wieder eingetragen hat.
func (area *emailChangeArea) testUsedOnce(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Zweilinks")
	const newEmail = "wechsel-zweilinks-neu@example.org"
	firstToken := member.note(t, newEmail)
	member.makeMailsOlder(t)
	secondToken := member.note(t, newEmail)
	s.check(t, "Zwei Links zur selben Adresse: einer benutzt, beide zu", "200|ersetzt|409|benutzt|409|benutzt",
		area.confirm(t, s.anonymous, secondToken)+"|"+area.confirm(t, s.anonymous, firstToken)+"|"+area.confirm(t, s.anonymous, secondToken))
	s.exec(t, "UPDATE users SET email = $2 WHERE id = $1", member.id, member.email)
	s.check(t, "… auch wenn das Konto wieder die alte Adresse hat", "409|benutzt|"+member.email+"|true", area.confirm(t, s.anonymous, firstToken)+"|"+member.state(t))
}

// testLinkedMeanwhile prüft verknüpfte Konten: Zuerst ändert sich Keycloak, dann lehnt die Datenbank ab, oder das Konto ist keins von Keycloak mehr.
func (linked *linkedChangeArea) testLinkedMeanwhile(t *testing.T) {
	s, fake := linked.suite, linked.fake
	moved := linked.newLinked(t, "Orga")
	token := moved.note(t)
	linked.interruption.onceStoredInKeycloak(fake, moved.subject, moved.newEmail, func() {
		s.exec(t, "UPDATE users SET email = 'kcwechsel-orga-direkt@example.org', email_confirmed_at = NULL WHERE id = $1", moved.id)
	})
	s.check(t, "Orga trägt eine andere ein, während Keycloak die neue schon hat: deren Adresse gilt auf beiden Seiten", "409|geändert|"+both("kcwechsel-orga-direkt@example.org", "false", "false"),
		linked.confirm(t, s.anonymous, token)+"|"+moved.state(t))
	s.check(t, "… niemand meldet der alten einen Wechsel", "0", linked.countMails(moved.email, changedSubject, 0))

	released := linked.newLinked(t, "Austritt")
	token = released.note(t)
	linked.interruption.onceStoredInKeycloak(fake, released.subject, released.newEmail, func() {
		s.exec(t, "UPDATE users SET keycloak_subject = NULL WHERE id = $1", released.id)
	})
	s.check(t, "Aus dem Team genommen, während Keycloak die neue schon hat: hier ersetzt, dort wieder die alte", "200|ersetzt|"+released.email+" true|"+released.newEmail+" true",
		linked.confirm(t, s.anonymous, token)+"|"+released.state(t))

	// Schon anders, bevor Keycloak gefragt wird: Dort ändert sich nichts
	locked := linked.newLinked(t, "Sperrung")
	token = locked.note(t)
	changer := s.newOwnEmailChanger(t)
	changer.confirmation.SetAddressChanger(func(ctx context.Context, userID int64, oldEmail, email, keepSession string) error {
		s.exec(t, "UPDATE users SET is_active = false WHERE id = $1", userID)
		return changer.service.ReplaceWithConfirmedEmail(ctx, userID, oldEmail, email, keepSession)
	})
	requestsBefore := fake.UserUpdateRequests()
	_, err := changer.confirmation.Confirm(context.Background(), token, "")
	s.check(t, "Gesperrt, bevor Keycloak die Adresse bekommt: Keycloak bleibt unberührt", "emailconfirm: account locked|0|"+both(locked.email, "true", "true"),
		outcomeOf(err)+"|"+strconv.Itoa(fake.UserUpdateRequests()-requestsBefore)+"|"+locked.state(t))

	// Das Konto wurde verknüpft, nachdem die Anfrage es geladen hat, und sein Passwort ist seitdem nur noch in Keycloak
	late := linked.newLinked(t, "Spaet")
	accounts := auth.NewStore(s.db)
	loaded, err := accounts.FindUserByEmail(context.Background(), late.email)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}
	loaded.KeycloakSubject, loaded.HasLocalPassword = "", true
	_, err = changer.service.CheckNewEmail(context.Background(), loaded, credentials.CurrentPassword{Password: "passwort123"}, late.newEmail)
	s.check(t, "Gerade erst verknüpft: Passwort und Adresse werden mit dem neuen Stand geprüft", "ok", outcomeOf(err))

	// Fällt Keycloak aus, wenn die neue Adresse geprüft wird, ist nichts vorgemerkt
	down := linked.newLinked(t, "Pruefausfall")
	linked.interruption.set(http.MethodPost, "/token", true, func() { fake.SetAdminUnavailable(true) })
	refused := down.owner.postHTMX(t, "/account/email", changeForm(down.newEmail))
	fake.SetAdminUnavailable(false)
	s.check(t, "Keycloak fällt beim Vormerken aus: nichts vorgemerkt, keine Mail", "503|-|0",
		refused.code()+"|"+notedIn(down.owner.get(t, "/account").Body)+"|"+linked.countMails(down.newEmail, changeSubject, 0))
}

// testAlreadyThere prüft einen Link zu einer Adresse, die das Konto inzwischen hat, weil die Orga sie eingetragen hat: Er bestätigt sie nur. Die
// Seite darf dann weder vorher noch nachher sagen, dass andere Geräte abgemeldet werden.
func (area *emailChangeArea) testAlreadyThere(t *testing.T) {
	s := area.suite
	member := area.newMember(t, "Schonda")
	const newEmail = "wechsel-schonda-neu@example.org"
	token := member.note(t, newEmail)
	s.check(t, "Orga trägt die vorgemerkte Adresse selbst ein", "1|"+newEmail+"|false", area.saveAsAdmin(t, member, newEmail, true)+"|"+member.state(t))
	page := s.anonymous.get(t, "/account/confirm-email?token="+token)
	s.check(t, "Konto hat die Adresse schon: die Seite bietet nur das Bestätigen an", "200|1|0|0",
		page.code()+"|"+has(page.Body, "Adresse bestätigen</button>")+"|"+has(page.Body, "ersetzt")+"|"+has(page.Body, "abgemeldet"))
	answer := s.anonymous.post(t, "/account/confirm-email", formValues("token", token))
	s.check(t, "… der Klick bestätigt sie, von Abmelden ist keine Rede", "200|bestätigt|0|"+newEmail+"|true", describeLinkAnswer(answer)+"|"+has(answer.Body, "abgemeldet")+"|"+member.state(t))
	s.check(t, "… die Sitzungen bleiben, eine Mail an die alte geht nicht hinaus", "200|0", member.owner.get(t, "/account").code()+"|"+area.countMails(member.email, changedSubject, 0))

	// Eine dritte Adresse, vorgemerkt genau zwischen dem Ersetzen und dem Schließen der übrigen Links, bleibt vorgemerkt
	next := area.newMember(t, "Dritte")
	token = next.note(t, "wechsel-dritte-neu@example.org")
	changer := s.newOwnEmailChanger(t)
	changer.confirmation.SetAddressChanger(func(ctx context.Context, userID int64, oldEmail, email, keepSession string) error {
		err := changer.service.ReplaceWithConfirmedEmail(ctx, userID, oldEmail, email, keepSession)
		next.owner = s.loginPlayer(t, email)
		next.note(t, "wechsel-dritte-weiter@example.org")
		return err
	})
	_, err := changer.confirmation.Confirm(context.Background(), token, "")
	s.check(t, "Schon die nächste vorgemerkt, während der Klick zu Ende läuft: sie bleibt es", "ok|wechsel-dritte-weiter@example.org", outcomeOf(err)+"|"+next.noted(t))
}
