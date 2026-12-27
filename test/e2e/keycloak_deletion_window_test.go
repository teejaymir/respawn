//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Was zwischen dem Sperren in Keycloak und dem Löschen in Respawn geschieht. Bis dahin ist das
// Konto in Respawn noch aktiv, ein Abgleich dazwischen entsperrt es also in Keycloak wieder. Nach dem Löschen findet
// kein Abgleich es mehr, denn die Verknüpfung ist weg: Respawn sperrt es deshalb gleich danach noch einmal.

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"respawn/internal/keycloak/keycloaktest"
)

// keycloakDeletion ist ein Konto, dessen Löschen in Respawn gerade auf eine Sperre wartet (im Betrieb: auf Discord oder eine
// laufende Zahlung); in Keycloak ist es schon gesperrt.
type keycloakDeletion struct {
	userID, subject string
	member          *client     // das Konto selbst, noch angemeldet
	waiterPID       uint32      // Verbindung, die wartet
	done            chan string // Antwort an den Administrator
	proceed         func()      // lässt das Löschen weiterlaufen
}

const keycloakDeletionEmail = "kc-fenster@example.org"

// deleteKeycloakAccount ist die Antwort auf „Konto löschen“ als „Status|Weiterleitung“.
func (s *suite) deleteKeycloakAccount(t *testing.T, userID string) lockSide {
	return lockSide{"Konto löschen", func(context.Context) string {
		answer := s.adminClient.deleteHTMX(t, "/admin/users/"+userID)
		return answer.code() + "|" + answer.header("HX-Redirect")
	}}
}

// startKeycloakDeletion legt ein verknüpftes Team-Konto an und löscht es bis zu dem Punkt, an dem Respawn auf die Zeile wartet.
func (s *suite) startKeycloakDeletion(t *testing.T, ctx context.Context, fake *keycloaktest.Server, teamRoleID string) keycloakDeletion {
	t.Helper()
	s.check(t, "Vorbereitung: Konto", "303", s.adminClient.post(t, "/admin/users", withValues(profileForm("KcFenster", keycloakDeletionEmail),
		"is_active", "on", "roles", teamRoleID, "password", "passwort123")).code())
	deletion := keycloakDeletion{userID: s.queryText(t, "SELECT id FROM users WHERE email = $1", keycloakDeletionEmail),
		subject: s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1", keycloakDeletionEmail), member: s.newClient(t)}
	fake.SetPassword(deletion.subject, "passwort123")
	s.check(t, "Vorbereitung: angemeldet", "303", deletion.member.post(t, "/login", formValues("email", keycloakDeletionEmail, "password", "passwort123")).code())
	s.waitInDeletion(t, ctx, &deletion)
	s.check(t, "Löschen wartet in Respawn, in Keycloak ist das Konto gesperrt", "false", isEnabledAt(fake, deletion.subject))
	return deletion
}

// waitInDeletion löscht das Konto bis zu dem Punkt, an dem Respawn auf die Zeile wartet. Wer sie nur ändert, etwa beim Verknüpfen, wartet nicht.
func (s *suite) waitInDeletion(t *testing.T, ctx context.Context, deletion *keycloakDeletion) {
	t.Helper()
	holder := s.holdRow(t, ctx, heldRow{"SELECT 1 FROM users WHERE id = $1 FOR KEY SHARE", []any{deletion.userID}})
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	deletion.proceed = holder.release
	deletion.done = startSide(ctx, s.deleteKeycloakAccount(t, deletion.userID))
	deletion.waiterPID = waitBlockedBy(t, ctx, observer, holder.pid, deletion.done)
	s.check(t, "Löschen wartet in Respawn", "true", fmt.Sprint(deletion.waiterPID != 0))
}

// isEnabledAt sagt, ob ein Konto beim Fake-Keycloak aktiv ist ("true" oder "false").
func isEnabledAt(fake *keycloaktest.Server, subject string) string {
	keycloakUser, _ := fake.User(subject)
	return fmt.Sprint(keycloakUser.IsEnabled)
}

// testKeycloakDeletionWindow prüft das Fenster. Steuerung danach aus.
func (s *suite) testKeycloakDeletionWindow(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	fullRun := func(keycloakDeletion) string {
		s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
		return ""
	}
	saveProfile := func(deletion keycloakDeletion) string {
		return deletion.member.postHTMX(t, "/account/profile", profileForm("KcFensterNeu", keycloakDeletionEmail)).code()
	}
	countAccounts := func() string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", keycloakDeletionEmail)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*lockSideTimeout)
	defer cancel()

	// ---------- Abgleich dazwischen ----------
	for _, testCase := range []struct {
		name          string
		isSyncEnabled bool
		synchronize   func(deletion keycloakDeletion) string
		want          string // Antwort des Abgleichs|danach in Keycloak aktiv
	}{
		{"voller Lauf", true, fullRun, "|true"},
		{"Profil gespeichert", true, saveProfile, "200|true"},
		{"voller Lauf ohne Steuerung", false, fullRun, "|false"},
	} {
		s.saveKeycloakSyncSettings(t, fake, testCase.isSyncEnabled)
		deletion := s.startKeycloakDeletion(t, ctx, fake, teamRoleID)
		answer := testCase.synchronize(deletion)
		s.check(t, testCase.name+" während des Löschens", testCase.want, answer+"|"+isEnabledAt(fake, deletion.subject))
		deletion.proceed()
		s.check(t, "… gelöscht und in Keycloak gesperrt", "200|/admin/users|0|false",
			<-deletion.done+"|"+countAccounts()+"|"+isEnabledAt(fake, deletion.subject))
		fake.RemoveUser(deletion.subject)
	}
	s.saveKeycloakSyncSettings(t, fake, true)
	s.checkKeycloakDeletedTwice(t, ctx, fake, teamRoleID, fullRun)

	// ---------- Keycloak fällt dazwischen aus ----------
	deletion := s.startKeycloakDeletion(t, ctx, fake, teamRoleID)
	fullRun(deletion)
	logLengthBefore := len(appLog.String())
	fake.SetAdminUnavailable(true)
	deletion.proceed()
	answer := <-deletion.done
	fake.SetAdminUnavailable(false)
	warning := s.transferLogLine("keycloak sync: a deleted account may still be enabled in keycloak", logLengthBefore)
	s.check(t, "Keycloak fällt nach dem Sperren aus: gelöscht, eine Warnung nennt das Konto ohne Adresse", "200|/admin/users|0|1|1|0",
		answer+"|"+countAccounts()+"|"+has(warning, "user_id="+deletion.userID)+"|"+has(warning, "subject="+deletion.subject)+"|"+
			has(warning, keycloakDeletionEmail))
	fake.RemoveUser(deletion.subject)

	s.checkKeycloakRelinkedAfterDeletion(t, ctx, fake, teamRoleID)
	s.checkKeycloakRelinkedWhileDisabling(t, ctx, fake, teamRoleID)
	s.checkKeycloakLinkedDuringDeletion(t, ctx, fake, teamRoleID)
	s.saveKeycloakSyncSettings(t, fake, false)
}

// checkKeycloakDeletedTwice: Zwei Administratoren löschen dasselbe Konto, dazwischen kommt ein Abgleich.
func (s *suite) checkKeycloakDeletedTwice(t *testing.T, ctx context.Context, fake *keycloaktest.Server, teamRoleID string, synchronize func(keycloakDeletion) string) {
	t.Helper()
	deletion := s.startKeycloakDeletion(t, ctx, fake, teamRoleID)
	observer := s.connectForLocks(t, ctx)
	defer observer.Close(context.Background())
	second := startSide(ctx, s.deleteKeycloakAccount(t, deletion.userID))
	waitBlockedBy(t, ctx, observer, deletion.waiterPID, second)
	synchronize(deletion)
	s.check(t, "Zweimal gleichzeitig löschen, Abgleich dazwischen", "true", isEnabledAt(fake, deletion.subject))
	deletion.proceed()
	s.check(t, "… einer löscht, der andere findet es nicht mehr, in Keycloak gesperrt", "200|/admin/users|404||false",
		<-deletion.done+"|"+<-second+"|"+isEnabledAt(fake, deletion.subject))
	fake.RemoveUser(deletion.subject)
}

// linkSuccessor verknüpft ein neues Team-Konto mit dem Keycloak-Konto und schaltet es dort ein, wie es das Verknüpfen täte.
func (s *suite) linkSuccessor(t *testing.T, fake *keycloaktest.Server, teamRoleID, email, subject string) {
	s.exec(t, `INSERT INTO users (nickname, email, first_name, last_name, street, postal_code, city, email_confirmed_at, keycloak_subject)
		VALUES ('KcNachfolger', $1, 'Nach', 'Folger', 'Weg 1', '12345', 'Ort', now(), $2)`, email, subject)
	s.giveRole(t, email, teamRoleID)
	fake.SetUserEnabled(subject, true)
}

// checkKeycloakRelinkedWhileDisabling: Das Keycloak-Konto wird erst neu verknüpft, nachdem das zweite Sperren nachgesehen hat, dass es niemandem
// gehört (#243, Fall 7). Es bleibt eingeschaltet, sonst käme das neue Konto ohne Steuerung nie mehr hinein.
func (s *suite) checkKeycloakRelinkedWhileDisabling(t *testing.T, ctx context.Context, fake *keycloaktest.Server, teamRoleID string) {
	t.Helper()
	const newEmail = "kc-nachfolger@example.org"
	interruption, end := s.interruptKeycloak(t, fake, false)
	deletion := s.startKeycloakDeletion(t, ctx, fake, teamRoleID)
	interruption.set(http.MethodGet, "/users/"+deletion.subject, false, func() { s.linkSuccessor(t, fake, teamRoleID, newEmail, deletion.subject) })
	deletion.proceed()
	s.check(t, "Während des zweiten Sperrens neu verknüpft: gelöscht, das Keycloak-Konto bleibt eingeschaltet", "200|/admin/users|1|true",
		<-deletion.done+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE keycloak_subject = $1", deletion.subject)+"|"+isEnabledAt(fake, deletion.subject))
	s.exec(t, "DELETE FROM users WHERE email = $1", newEmail)
	fake.RemoveUser(deletion.subject)
	end()
}

// checkKeycloakLinkedDuringDeletion löscht ein Team-Mitglied ohne Verknüpfung, das im selben Moment ein Keycloak-Konto bekommt (#243, Fall 9). Danach ist
// die Verknüpfung weg, das Keycloak-Konto muss also gleich gesperrt werden.
func (s *suite) checkKeycloakLinkedDuringDeletion(t *testing.T, ctx context.Context, fake *keycloaktest.Server, teamRoleID string) {
	t.Helper()
	for number, way := range []struct {
		name          string
		isSyncEnabled bool
		link          func(member *movingMember)
	}{
		{"voller Lauf mit Steuerung", true, func(*movingMember) { s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger) }},
		{"Login ohne Steuerung", false, func(member *movingMember) { member.login(t, "passwort123") }},
	} {
		var fields []string
		if way.isSyncEnabled {
			fields = []string{"is_account_sync_enabled", "on", "group_parent_name", "Respawn"}
		}
		// ---------- Das Verknüpfen ist schneller ----------
		interruption, end := s.interruptKeycloakWith(t, fake, fields...)
		member := s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcFensterNeu%d", number), true)
		deletion := keycloakDeletion{userID: strconv.FormatInt(member.id, 10)}
		s.waitInDeletion(t, ctx, &deletion)
		way.link(member)
		subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", member.id)
		s.check(t, way.name+" während des Löschens: verknüpft", "true|true", fmt.Sprint(subject != "")+"|"+isEnabledAt(fake, subject))
		deletion.proceed()
		s.check(t, "… gelöscht, das neue Keycloak-Konto ist gesperrt", "200|/admin/users|0|false",
			<-deletion.done+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE id = $1", member.id)+"|"+isEnabledAt(fake, subject))
		fake.RemoveUser(subject)

		// ---------- Das Löschen ist schneller ----------
		member = s.newMovingMember(t, fake, teamRoleID, fmt.Sprintf("KcFensterWeg%d", number), true)
		deleted := ""
		interruption.set(http.MethodPost, "/users", true, func() {
			deleted = s.adminClient.deleteHTMX(t, "/admin/users/"+strconv.FormatInt(member.id, 10)).code()
		})
		way.link(member)
		subject = fake.UserIDByEmail(member.email)
		s.check(t, way.name+", nach dem Anlegen in Keycloak gelöscht: Das Keycloak-Konto ist gesperrt", "200|true|false",
			deleted+"|"+fmt.Sprint(subject != "")+"|"+isEnabledAt(fake, subject))
		fake.RemoveUser(subject)
		end()
	}
}

// checkKeycloakRelinkedAfterDeletion: Ein voller Lauf hält das zweite Sperren auf, das Löschen wartet nicht darauf. Bis der Lauf
// endet, ist das Keycloak-Konto mit einem neuen Konto in Respawn verknüpft. Es gehört dann diesem und bleibt aktiv.
func (s *suite) checkKeycloakRelinkedAfterDeletion(t *testing.T, ctx context.Context, fake *keycloaktest.Server, teamRoleID string) {
	t.Helper()
	const newEmail = "kc-nachfolger@example.org"
	deletion := s.startKeycloakDeletion(t, ctx, fake, teamRoleID)
	reached, release := fake.BlockUserList()
	defer release()
	isRunDone := make(chan struct{})
	go func() {
		defer close(isRunDone)
		s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
	}()
	select {
	case <-reached:
	case <-isRunDone:
		t.Fatal("der volle lauf endet, ohne die nutzer zu lesen")
	case <-time.After(10 * time.Second):
		t.Fatal("der volle lauf liest die nutzer nicht")
	}
	logLengthBefore := len(appLog.String())
	deletion.proceed()
	s.check(t, "Löschen wartet nicht auf den vollen Lauf", "200|/admin/users", <-deletion.done)
	s.check(t, "… vorgemerkt: das Log nennt das Keycloak-Konto schon jetzt", "1",
		has(s.transferLogLine("keycloak sync: disabling a deleted account once more", logLengthBefore), "subject="+deletion.subject))
	s.linkSuccessor(t, fake, teamRoleID, newEmail, deletion.subject)
	release()
	<-isRunDone
	s.check(t, "… inzwischen neu verknüpft: bleibt aktiv", "true", isEnabledAt(fake, deletion.subject))
	s.exec(t, "DELETE FROM users WHERE email = $1", newEmail)
	fake.RemoveUser(deletion.subject)
}
