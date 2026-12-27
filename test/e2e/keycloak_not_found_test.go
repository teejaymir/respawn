//go:build e2e

package e2e

// Teil des Bereichs „Keycloak“: Was eine 404 der Admin-Schnittstelle bedeutet. Antwortet Keycloak selbst, gibt es das Konto
// oder die Gruppe nicht mehr. Kommt sie von einem Proxy davor, weiß Respawn nichts und darf nichts vergessen.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// deletionRefusedMessage ist die Meldung, wenn sich ein verknüpftes Konto gerade nicht löschen lässt.
const deletionRefusedMessage = "das Konto kann gerade nicht gelöscht werden, sonst bliebe der Zugang zu anderen Apps bestehen."

// testKeycloakNotFound prüft Löschen, Austritt und Abschalten der Steuerung, während ein Proxy mit 404 antwortet, und als
// Gegenprobe ein Konto, das jemand in Keycloak von Hand gelöscht hat. Steuerung danach aus.
func (s *suite) testKeycloakNotFound(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	admin := s.adminClient
	participantRoleID := s.queryText(t, "SELECT id FROM roles WHERE name = 'Teilnehmer'")
	fullRun := func() { s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger) }
	hideEverything := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}
	hideChanges := []string{http.MethodPost, http.MethodPut, http.MethodDelete}
	type member struct{ nickname, email, path, subject string }
	createMember := func(nickname, email string) member {
		s.check(t, "Vorbereitung: "+email, "303", admin.post(t, "/admin/users", withValues(profileForm(nickname, email),
			"is_active", "on", "roles", participantRoleID, "roles", teamRoleID, "password", "passwort123")).code())
		return member{nickname, email, "/admin/users/" + s.queryText(t, "SELECT id FROM users WHERE email = $1", email),
			s.queryText(t, "SELECT keycloak_subject FROM users WHERE email = $1", email)}
	}
	leaveTeam := func(leaving member) string {
		return admin.saveLoadedPage(t, leaving.path, withValues(profileForm(leaving.nickname, leaving.email), "is_active", "on", "roles", participantRoleID)).code()
	}
	// state: „Verknüpfung in Respawn|in Keycloak aktiv“, ein gelöschtes Konto hat keine Verknüpfung
	state := func(account member) string {
		keycloakUser, _ := fake.User(account.subject)
		return s.queryText(t, "SELECT coalesce(max(keycloak_subject), '–') FROM users WHERE email = $1", account.email) + "|" + fmt.Sprint(keycloakUser.IsEnabled)
	}
	exists := func(account member) string {
		return s.queryText(t, "SELECT count(*) FROM users WHERE email = $1", account.email)
	}
	s.saveKeycloakSyncSettings(t, fake, true)
	defer fake.HideAdminAPI()

	// ---------- Konto löschen ----------
	deleted := createMember("KcProxyWeg", "kc-proxy-weg@example.org")
	for name, hiddenMethods := range map[string][]string{"alles": hideEverything, "nur Änderungen": hideChanges,
		"nur DELETE, also erst nach dem Sperren": {http.MethodDelete}} {
		fake.HideAdminAPI(hiddenMethods...)
		refused := admin.deleteHTMX(t, deleted.path)
		fake.HideAdminAPI()
		s.check(t, "Proxy antwortet mit 404 ("+name+"): Löschen → 503, Konto bleibt und ist in Keycloak nicht gesperrt",
			"503|1|1|"+deleted.subject+"|true", refused.code()+"|"+has(refused.Body, deletionRefusedMessage)+"|"+exists(deleted)+"|"+state(deleted))
	}
	fake.HideAdminPath("/users/" + deleted.subject)
	refused := admin.deleteHTMX(t, deleted.path)
	fake.HideAdminPath("")
	s.check(t, "Proxy antwortet nur beim Konto mit 404, der Rest geht: Löschen → 503, Konto bleibt",
		"503|1|1|"+deleted.subject+"|true", refused.code()+"|"+has(refused.Body, deletionRefusedMessage)+"|"+exists(deleted)+"|"+state(deleted))
	s.checkKeycloakDeletionAborted(t, fake, deleted.path)
	s.check(t, "… Konto bleibt und ist in Keycloak nicht gesperrt", "1|"+deleted.subject+"|true", exists(deleted)+"|"+state(deleted))
	fake.SetUserEnabled(deleted.subject, false)
	fake.HideAdminAPI(http.MethodDelete)
	refusedCode := admin.deleteHTMX(t, deleted.path).code()
	fake.HideAdminAPI()
	s.check(t, "In Keycloak von Hand gesperrt, Löschen scheitert nach dem Sperren: bleibt gesperrt",
		"503|1|"+deleted.subject+"|false", refusedCode+"|"+exists(deleted)+"|"+state(deleted))
	fake.RemoveUser(deleted.subject)
	s.check(t, "Gegenprobe: In Keycloak von Hand gelöscht, Löschen geht", "/admin/users|0",
		admin.deleteHTMX(t, deleted.path).header("HX-Redirect")+"|"+exists(deleted))

	// ---------- Austritt aus dem Team ----------
	left := createMember("KcProxyAustritt", "kc-proxy-austritt@example.org")
	fake.HideAdminAPI(hideEverything...)
	s.check(t, "Proxy antwortet mit 404: Rolle entfernt, weiter verknüpft", "303|"+left.subject+"|true", leaveTeam(left)+"|"+state(left))
	fullRun()
	fake.HideAdminAPI()
	s.check(t, "… auch nach dem vollen Lauf", left.subject+"|true", state(left))
	fullRun()
	s.check(t, "… sobald Keycloak antwortet: gesperrt und gelöst", "–|false", state(left))
	missing := createMember("KcHandAustritt", "kc-hand-austritt@example.org")
	fake.RemoveUser(missing.subject)
	s.check(t, "Gegenprobe: In Keycloak von Hand gelöscht, Austritt löst", "303|–|false", leaveTeam(missing)+"|"+state(missing))

	// ---------- Steuerung abschalten ----------
	groupCount := func() string {
		return s.queryText(t, "SELECT (count(*) > 0)::text FROM roles WHERE keycloak_group_id IS NOT NULL") + "|" +
			s.queryText(t, "SELECT (group_parent_id <> '')::text FROM keycloak_settings WHERE id = 1")
	}
	fake.HideAdminAPI(hideChanges...)
	s.saveKeycloakSyncSettings(t, fake, false)
	fake.HideAdminAPI()
	_, hasParent := fake.GroupByPath("/Respawn")
	s.check(t, "Proxy antwortet mit 404: Steuerung aus, Respawn merkt sich die Gruppen weiter", "true|true|true", groupCount()+"|"+fmt.Sprint(hasParent))
	fullRun()
	_, hasParent = fake.GroupByPath("/Respawn")
	s.check(t, "… der nächste Lauf räumt sie weg", "false|false|false", groupCount()+"|"+fmt.Sprint(hasParent))

	s.exec(t, "DELETE FROM users WHERE email IN ($1, $2)", left.email, missing.email)
}

// checkKeycloakDeletionAborted löscht das Konto unter path. Der Browser bricht ab, sobald es in Keycloak gesperrt ist und seine
// Gruppen verlassen soll: Das Zurücknehmen darf nicht an der beendeten Anfrage hängen. Die Anfrage geht ohne Netz an die
// App, so ist ihr Context mit dem Abbruch sofort beendet.
func (s *suite) checkKeycloakDeletionAborted(t *testing.T, fake *keycloaktest.Server, path string) {
	t.Helper()
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", strings.TrimPrefix(path, "/admin/users/"))
	groupsOf := func() string {
		var paths []string
		for _, group := range fake.Groups() {
			if slices.Contains(group.MemberIDs, subject) {
				paths = append(paths, group.Path)
			}
		}
		slices.Sort(paths)
		return strings.Join(paths, ",")
	}
	groupsBefore := groupsOf()

	requestContext, abort := context.WithCancel(context.Background())
	defer abort()
	isDisabled := false
	fake.BeforeGroupRemoval(func() {
		if requestContext.Err() == nil {
			keycloakUser, _ := fake.User(subject)
			isDisabled = !keycloakUser.IsEnabled
			abort()
		}
	})
	request := httptest.NewRequestWithContext(requestContext, http.MethodDelete, s.baseURL+path, nil)
	for _, cookie := range s.adminClient.httpClient.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	s.application.Handler.ServeHTTP(recorder, request)
	fake.BeforeGroupRemoval(nil)
	s.check(t, "Browser bricht nach dem Sperren in Keycloak ab: 503, Gruppen wie vorher", "true|503|true|"+groupsBefore,
		fmt.Sprint(isDisabled)+"|"+strconv.Itoa(recorder.Code)+"|"+fmt.Sprint(groupsBefore != "")+"|"+groupsOf())
}
