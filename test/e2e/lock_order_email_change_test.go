//go:build e2e

package e2e

import (
	"context"
	"testing"
)

// Teil des Bereichs „Geänderte E-Mail-Adresse“: die Sperrfolge Konto → Links. Vormerken, Verwerfen, Bestätigen und ein neues Passwort
// treffen dieselben Zeilen, das Löschen des Kontos nimmt sie über die Kaskade mit.

// testLocks lässt je zwei dieser Vorgänge ineinanderlaufen, jeden auch mit „Konto löschen“, und zwar in beiden Reihenfolgen.
func (area *emailChangeArea) testLocks(t *testing.T) {
	s := area.suite
	const newEmail = "wechsel-sperre-neu@example.org"
	noting := func(member *emailChanger) lockSide {
		return lockSide{"Adresse vormerken", func(context.Context) string {
			answer := member.change(t, newEmail)
			return answer.code() + " " + notedIn(answer.Body)
		}}
	}
	discarding := func(member *emailChanger) lockSide {
		return lockSide{"Verwerfen", func(context.Context) string {
			return member.owner.postHTMX(t, "/account/email-change/discard", nil).code()
		}}
	}
	confirming := func(token string) lockSide {
		return lockSide{"Link bestätigen", func(context.Context) string { return area.confirm(t, s.anonymous, token) }}
	}
	settingPassword := func(member *emailChanger) lockSide {
		return lockSide{"Neues Passwort", func(context.Context) string {
			return member.owner.postHTMX(t, "/account/password", formValues("current_password", "passwort123", "password", "neuespw123", "password_confirm", "neuespw123")).code()
		}}
	}
	heldAccount := func(member *emailChanger) heldRow {
		return heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{member.id}}
	}
	heldLinks := func(member *emailChanger) heldRow {
		return heldRow{"SELECT 1 FROM email_confirmation_tokens WHERE user_id = $1 AND purpose = 'change' FOR UPDATE", []any{member.id}}
	}

	// ---------- Mit „Konto löschen“ ----------
	for _, way := range []struct {
		name string
		// side richtet den Vorgang ein; wantFirst und wantAfter sind seine Ergebnisse, wenn er vor bzw. nach dem Löschen dran ist
		side                 func(member *emailChanger) lockSide
		wantFirst, wantAfter string
	}{
		{"Vormerken", noting, "200 " + newEmail, "404 -"},
		{"Verwerfen", func(member *emailChanger) lockSide {
			member.note(t, newEmail)
			return discarding(member)
		}, "200", "404"},
		{"Bestätigen", func(member *emailChanger) lockSide { return confirming(member.note(t, newEmail)) }, "", "404|ungültig"},
	} {
		member := area.newMember(t, "Sperre")
		userID := s.lockID(t, "SELECT id FROM users WHERE id = $1", member.id)
		side := way.side(member)
		result, deletion := s.crossLocks(t, heldAccount(member), side, s.deleteAccount(t, userID))
		if way.wantFirst != "" { // beim Bestätigen kann das Löschen zwischen Beanspruchen und Ersetzen kommen, beides ist richtig
			s.check(t, way.name+" vor „Konto löschen“", way.wantFirst, result)
		}
		s.check(t, way.name+" vor „Konto löschen“: gelöscht", "/admin/users|0", deletion+"|"+s.countUser(t, userID))

		member = area.newMember(t, "Sperre")
		userID = s.lockID(t, "SELECT id FROM users WHERE id = $1", member.id)
		side = way.side(member)
		deletion, result = s.crossLocks(t, s.heldRole(t, userID), s.deleteAccount(t, userID), side)
		s.check(t, way.name+" nach „Konto löschen“", "/admin/users|0|"+way.wantAfter, deletion+"|"+s.countUser(t, userID)+"|"+result)
		s.exec(t, "DELETE FROM roles WHERE name = 'Sperrrolle Sperre'")
	}

	// ---------- Untereinander ----------
	member := area.newMember(t, "Sperre")
	token := member.note(t, newEmail)
	discarded, confirmed := s.crossLocks(t, heldLinks(member), discarding(member), confirming(token))
	s.check(t, "Verwerfen vor Bestätigen: Link zu, alte Adresse gilt", "200|409|benutzt|"+member.email+"|true", discarded+"|"+confirmed+"|"+member.state(t))

	member.makeMailsOlder(t)
	token = member.note(t, newEmail)
	confirmed, discarded = s.crossLocks(t, heldAccount(member), confirming(token), discarding(member))
	s.check(t, "Bestätigen vor Verwerfen: nichts mehr zu verwerfen, neue Adresse gilt", "200|ersetzt|409|"+newEmail+"|true", confirmed+"|"+discarded+"|"+member.state(t))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)

	member = area.newMember(t, "Sperre")
	changed, noted := s.crossLocks(t, heldAccount(member), settingPassword(member), noting(member))
	s.check(t, "Neues Passwort vor Vormerken: mit dem alten wird nichts mehr vorgemerkt", "200|200 -|-", changed+"|"+noted+"|"+member.noted(t))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)

	member = area.newMember(t, "Sperre")
	noted, changed = s.crossLocks(t, heldAccount(member), noting(member), settingPassword(member))
	s.check(t, "Vormerken vor neuem Passwort: gleich wieder beendet", "200 "+newEmail+"|200|-|"+member.email+"|true", noted+"|"+changed+"|"+member.noted(t)+"|"+member.state(t))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)

	// Das Passwort ist gespeichert, bevor es die Links beendet. Der Klick kommt davor oder danach dran, beides ist richtig
	member = area.newMember(t, "Sperre")
	token = member.note(t, newEmail)
	changed, confirmed = s.crossLocks(t, heldAccount(member), settingPassword(member), confirming(token))
	valid := map[string]string{"409|benutzt": member.email, "200|ersetzt": newEmail}[confirmed]
	s.check(t, "Neues Passwort vor Bestätigen: Link zu oder gerade noch ersetzt, das neue Passwort gilt", "200|"+valid+"|true|303",
		changed+"|"+member.state(t)+"|"+area.login(t, valid, "neuespw123"))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)

	member = area.newMember(t, "Sperre")
	token = member.note(t, newEmail)
	confirmed, changed = s.crossLocks(t, heldAccount(member), confirming(token), settingPassword(member))
	s.check(t, "Bestätigen vor neuem Passwort: beides gilt", "200|ersetzt|200|"+newEmail+"|true|303",
		confirmed+"|"+changed+"|"+member.state(t)+"|"+area.login(t, newEmail, "neuespw123"))
	s.exec(t, "DELETE FROM users WHERE id = $1", member.id)
}
