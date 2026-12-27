//go:build e2e

package e2e

import (
	"context"
	"net/url"
	"strconv"
	"testing"

	"respawn/internal/keycloak/keycloaktest"
)

// Alter Stand in der Nutzer- und Rollenverwaltung: Wer ein Formular speichert, das jemand anderes inzwischen gespeichert
// hat, bekommt 409, statt dessen Änderung zu überschreiben. Beim Konto wären das auch eine Sperre oder entzogene Rollen.

// formOutdated ist der Anfang der Meldung zum 409, codeAndOutdated prüft beides.
const formOutdated = "Der Eintrag wurde inzwischen geändert"

func codeAndOutdated(answer response) string {
	return answer.code() + "|" + has(answer.Body, formOutdated)
}

// outdatedFormCase beschreibt ein Formular der Verwaltung für checkOutdatedForm.
type outdatedFormCase struct {
	name string
	path string
	// form ist das Formular mit dem Wert text im Feld field, invalid dasselbe mit einem Feldfehler
	form    func(text string) url.Values
	invalid url.Values
	// stored liest den gespeicherten Wert von field
	stored func() string
	// change speichert daneben, wie es jemand anderes täte (mit der ID als $1)
	change string
	id     int64
}

// checkOutdatedForm prüft, was für jedes Formular mit form_version gilt.
func (s *suite) checkOutdatedForm(t *testing.T, form outdatedFormCase) {
	t.Helper()
	admin := s.adminClient
	withVersion := func(values url.Values, version string) url.Values { return withValues(values, "form_version", version) }

	// ---------- Zwei Tabs ----------
	loaded := admin.formVersion(t, form.path)
	s.check(t, form.name+": das Formular trägt den Stand", "true", strconv.FormatBool(loaded != ""))
	first := admin.postHTMX(t, form.path, withVersion(form.form("Tab eins"), loaded))
	s.check(t, form.name+": erster Tab speichert", "200|Tab eins", first.code()+"|"+form.stored())
	s.check(t, form.name+": zweiter Tab mit altem Stand → 409, nichts gespeichert", "409|1|Tab eins",
		codeAndOutdated(admin.postHTMX(t, form.path, withVersion(form.form("Tab zwei"), loaded)))+"|"+form.stored())
	s.check(t, form.name+": ohne HTMX ebenso", "409|1|Tab eins",
		codeAndOutdated(admin.post(t, form.path, withVersion(form.form("Tab zwei"), loaded)))+"|"+form.stored())
	for _, version := range []string{"", "0", "unsinn", "999999999999999999999"} {
		s.check(t, form.name+": Stand „"+version+"“ zählt als alt", "409|1|Tab eins",
			codeAndOutdated(admin.postHTMX(t, form.path, withVersion(form.form("Tab zwei"), version)))+"|"+form.stored())
	}
	s.check(t, form.name+": ganz ohne Stand auch", "409|1", codeAndOutdated(admin.postHTMX(t, form.path, form.form("Tab zwei"))))

	// ---------- Weiterarbeiten im selben Formular ----------
	current := formVersionIn(first.Body)
	s.check(t, form.name+": nach dem Speichern trägt das Formular den neuen Stand", "true", strconv.FormatBool(current != "" && current != loaded))
	second := admin.postHTMX(t, form.path, withVersion(form.form("Weiter"), current))
	s.check(t, form.name+": … und lässt sich gleich noch einmal speichern", "200|Weiter", second.code()+"|"+form.stored())

	// Ein Feldfehler zeigt den abgeschickten Stand. Mit dem frischen überschriebe der nächste Versuch die andere Änderung
	refused := admin.postHTMX(t, form.path, withVersion(form.invalid, loaded))
	s.check(t, form.name+": Feldfehler mit altem Stand", "200|1|"+loaded, refused.code()+"|"+has(refused.Body, "field__error")+"|"+formVersionIn(refused.Body))
	refused = admin.post(t, form.path, withVersion(form.invalid, loaded))
	s.check(t, form.name+": … ohne HTMX", "422|1|"+loaded, refused.code()+"|"+has(refused.Body, "field__error")+"|"+formVersionIn(refused.Body))

	// ---------- Gleichzeitig ----------
	// Die Seite ist noch frisch geladen, gespeichert wird erst nach dem Warten auf die andere Änderung
	s.check(t, form.name+", während jemand anderes speichert → 409, dessen Stand bleibt", "409|1|Nebenan",
		s.duringChange(t, form.change, form.id, lockSide{form.name, func(context.Context) string {
			return codeAndOutdated(admin.saveLoaded(t, form.path, form.form("Zu spät")))
		}})+"|"+form.stored())
}

// testOutdatedUserForm prüft das Nutzerformular, auch dass ein alter Tab eine Sperre nicht aufhebt.
func (s *suite) testOutdatedUserForm(t *testing.T) {
	admin := s.adminClient
	userID := s.lockUser(t, "StandNutzer")
	userPath := "/admin/users/" + strconv.FormatInt(userID, 10)
	form := func(clan string) url.Values {
		return withValues(profileForm("StandNutzer", "standnutzer@sperren.example.org"), "is_active", "on", "clan", clan)
	}
	s.checkOutdatedForm(t, outdatedFormCase{
		name: "Nutzerformular", path: userPath, form: form, invalid: withValues(form("Tab"), "lan_card_id", "04 A1"),
		stored: func() string { return s.queryText(t, "SELECT clan FROM users WHERE id = $1", userID) },
		change: "UPDATE users SET clan = 'Nebenan', updated_at = now() WHERE id = $1", id: userID,
	})
	s.check(t, "Nutzer anlegen: kein Stand im Formular", "", admin.formVersion(t, "/admin/users/new"))

	loaded := admin.formVersion(t, userPath)
	locked := form("Tab")
	locked.Del("is_active")
	s.check(t, "Konto sperren", "200", admin.saveLoaded(t, userPath, locked).code())
	s.check(t, "Alter Tab mit Haken „Konto aktiv“ → 409, bleibt gesperrt", "409|1|f",
		codeAndOutdated(admin.postHTMX(t, userPath, withValues(form("Tab"), "form_version", loaded)))+"|"+
			s.queryText(t, "SELECT is_active FROM users WHERE id = $1", userID))

	// Was daneben auf derselben Seite geändert wird, macht das Formular nicht alt
	loaded = admin.formVersion(t, userPath)
	s.check(t, "Notiz speichern", "200", admin.postHTMX(t, userPath+"/internal-note", formValues("internal_note", "steht daneben")).code())
	s.check(t, "… danach lässt sich das Nutzerformular noch speichern", "200",
		admin.postHTMX(t, userPath, withValues(form("Tab"), "form_version", loaded)).code())
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}

// testOutdatedRoleForm prüft das Rollenformular.
func (s *suite) testOutdatedRoleForm(t *testing.T) {
	roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Standrolle') RETURNING id")
	form := func(description string) url.Values {
		return formValues("name", "Standrolle", "color", "#336699", "description", description)
	}
	invalid := form("Tab")
	invalid.Set("name", "")
	s.checkOutdatedForm(t, outdatedFormCase{
		name: "Rollenformular", path: "/admin/roles/" + strconv.FormatInt(roleID, 10), form: form, invalid: invalid,
		stored: func() string { return s.queryText(t, "SELECT description FROM roles WHERE id = $1", roleID) },
		change: "UPDATE roles SET description = 'Nebenan', updated_at = now() WHERE id = $1", id: roleID,
	})
	s.check(t, "Rolle anlegen: kein Stand im Formular", "", s.adminClient.formVersion(t, "/admin/roles/new"))
	s.exec(t, "DELETE FROM roles WHERE id = $1", roleID)
}

// testKeycloakOutdatedForm prüft verknüpfte Konten. Ein alter Stand fällt auf, bevor sich in Keycloak etwas ändert. Veraltet
// er erst danach, hat Keycloak die neue Adresse schon und Respawn die alte: Ohne Kontenabgleich zieht die nächste Anmeldung
// sie nach, mit Abgleich setzt der nächste Lauf Keycloak zurück.
func (s *suite) testKeycloakOutdatedForm(t *testing.T, fake *keycloaktest.Server, teamRoleID string) {
	admin := s.adminClient
	const email, firstEmail, secondEmail, thirdEmail = "kc-stand@example.org", "kc-stand1@example.org", "kc-stand2@example.org", "kc-stand3@example.org"
	form := func(address, password string) url.Values {
		return withValues(profileForm("KcStand", address), "is_active", "on", "roles", teamRoleID, "password", password)
	}
	s.saveKeycloakSyncSettings(t, fake, false)
	s.check(t, "Vorbereitung: verknüpftes Konto", "303", admin.post(t, "/admin/users", form(email, "passwort123")).code())
	userID := s.lockID(t, "SELECT id FROM users WHERE email = $1", email)
	userPath := "/admin/users/" + strconv.FormatInt(userID, 10)
	subject := s.queryText(t, "SELECT keycloak_subject FROM users WHERE id = $1", userID)
	// state: „Adresse in Keycloak|Passwort in Keycloak|Adresse in Respawn“
	state := func() string {
		keycloakUser, _ := fake.User(subject)
		return keycloakUser.Email + "|" + keycloakUser.Password + "|" + s.queryText(t, "SELECT email FROM users WHERE id = $1", userID)
	}
	saveTooLate := func(address string) string {
		return s.duringChange(t, "UPDATE users SET clan = 'Nebenan', updated_at = now() WHERE id = $1", userID,
			lockSide{"Verknüpftes Konto speichern", func(context.Context) string {
				return codeAndOutdated(admin.saveLoaded(t, userPath, form(address, "")))
			}})
	}

	// ---------- Schon beim Absenden alt ----------
	s.check(t, "Verknüpft, alter Stand → 409, in Keycloak nichts geändert", "409|1|"+email+"|passwort123|"+email,
		codeAndOutdated(admin.postHTMX(t, userPath, withValues(form(firstEmail, "neuespw123"), "form_version", "1")))+"|"+state())

	// ---------- Keycloak nimmt die Adresse, aber nicht das Passwort ----------
	// Wer danach abbricht, muss sich weiter anmelden können: Keycloak bekommt die gespeicherte Adresse zurück
	login := func(address, password string) string {
		return s.newClient(t).post(t, "/login", formValues("email", address, "password", password)).code()
	}
	loaded := admin.formVersion(t, userPath)
	fake.SetMinimumPasswordLength(20)
	refused := admin.postHTMX(t, userPath, withValues(form(firstEmail, "neuespw123"), "form_version", loaded))
	fake.SetMinimumPasswordLength(0)
	s.check(t, "Verknüpft, Passwort abgelehnt: Feldfehler", "200|1", refused.code()+"|"+has(refused.Body, "von Keycloak abgelehnt"))
	s.check(t, "… Keycloak hat wieder die alte Adresse", email+"|passwort123|"+email, state())
	s.check(t, "… Anmeldung mit der alten Adresse geht, mit der neuen nicht", "303|401", login(email, "passwort123")+"|"+login(firstEmail, "passwort123"))

	// Nur die Antwort ging verloren: Das Passwort gilt schon, die Adresse passt trotzdem wieder zu Respawn
	fake.SetLosesPasswordAnswers(true)
	lost := admin.postHTMX(t, userPath, withValues(form(firstEmail, "neuespw234"), "form_version", loaded))
	fake.SetLosesPasswordAnswers(false)
	s.check(t, "Verknüpft, Antwort zum Passwort verloren: Meldung, alte Adresse auf beiden Seiten", "200|1|"+email+"|neuespw234|"+email,
		lost.code()+"|"+has(lost.Body, "nicht erreichbar")+"|"+state())
	s.check(t, "… Anmeldung mit der alten Adresse geht", "303", login(email, "neuespw234"))

	s.check(t, "… dasselbe Formular lässt sich danach speichern", "200|"+firstEmail+"|neuespw456|"+firstEmail,
		admin.postHTMX(t, userPath, withValues(form(firstEmail, "neuespw456"), "form_version", formVersionIn(refused.Body))).code()+"|"+state())

	// ---------- Ohne Kontenabgleich in letzter Sekunde veraltet ----------
	s.check(t, "Verknüpft, Stand veraltet nach Keycloak → 409, nur Keycloak hat die neue Adresse", "409|1|"+secondEmail+"|neuespw456|"+firstEmail,
		saveTooLate(secondEmail)+"|"+state())
	s.check(t, "… ohne Abgleich zieht die nächste Anmeldung sie nach", "303|"+secondEmail+"|neuespw456|"+secondEmail,
		login(secondEmail, "neuespw456")+"|"+state())

	// ---------- Mit Kontenabgleich ----------
	s.saveKeycloakSyncSettings(t, fake, true)
	s.check(t, "Mit Abgleich: Adresse ändern, dort und hier neu", "200|"+thirdEmail+"|neuespw456|"+thirdEmail,
		admin.saveLoaded(t, userPath, form(thirdEmail, "")).code()+"|"+state())
	s.check(t, "Mit Abgleich, Stand veraltet nach Keycloak → 409, nur Keycloak hat die neue Adresse", "409|1|"+email+"|neuespw456|"+thirdEmail,
		saveTooLate(email)+"|"+state())
	s.application.SynchronizeKeycloakAccounts(context.Background(), s.appLogger)
	s.check(t, "… der nächste Lauf setzt Keycloak auf die Adresse in Respawn", thirdEmail+"|neuespw456|"+thirdEmail, state())

	s.saveKeycloakSyncSettings(t, fake, false)
	s.check(t, "Konto löschen", "/admin/users", admin.deleteHTMX(t, userPath).header("HX-Redirect"))
}
