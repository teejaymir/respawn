//go:build e2e

package e2e

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"respawn/internal/auth"
	"respawn/internal/linktoken"
)

// testAccountVersion prüft, was den Stand eines Kontos (users.updated_at) ändert: nur, was im Formular der
// Nutzerverwaltung steht. Alles andere – Passwort, Verknüpfung, Bestätigung, Farbschema, Notiz – geschieht nebenher und
// darf ein offenes Formular nicht veralten lassen. Außerdem schreibt das Formular die Zeile nur einmal.
func (s *suite) testAccountVersion(t *testing.T) {
	ctx := context.Background()
	store := auth.NewStore(s.db)
	userID := s.lockUser(t, "StandKonto")
	userPath := "/admin/users/" + strconv.FormatInt(userID, 10)
	user, err := store.GetUser(ctx, userID)
	if err != nil {
		t.Fatalf("konto laden: %v", err)
	}
	passwordHash, err := auth.HashPassword(ctx, "passwort123")
	if err != nil {
		t.Fatalf("passwort hashen: %v", err)
	}
	token, tokenHash, err := linktoken.New()
	if err != nil {
		t.Fatalf("token erzeugen: %v", err)
	}
	s.exec(t, `INSERT INTO email_confirmation_tokens (token_hash, user_id, email, purpose, expires_at) VALUES ($1, $2, $3, 'registration', now() + interval '1 hour')`,
		tokenHash, userID, user.Email)
	linkedUser := user // so, wie das Konto nach „Keycloak-Verknüpfung“ geladen würde
	linkedUser.KeycloakSubject = "stand-subject"
	linkUsed := "" // ob die Bestätigung per Link wirklich lief
	mustChange := func(isChanged bool, err error) error {
		if err == nil && !isChanged {
			return errors.New("nichts geändert")
		}
		return err
	}
	status := func(answer response) error {
		if answer.Status >= 400 {
			t.Errorf("anfrage abgelehnt: %s", answer.code())
		}
		return nil
	}

	for _, change := range []struct {
		name       string
		isNewStand bool
		run        func() error
	}{
		{"Passwort-Hash", false, func() error {
			_, err := store.SetLocalPassword(ctx, userID, passwordHash, auth.WaivedPasswordProof())
			return err
		}},
		{"Passwort ändern", false, func() error { return store.ChangePassword(ctx, user, passwordHash, auth.WaivedPasswordProof(), "") }},
		{"Keycloak-Verknüpfung", false, func() error {
			return store.LinkKeycloakSubject(ctx, user, "stand-subject", auth.WaivedPasswordProof())
		}},
		{"Passwort-Hash folgt Keycloak", false, func() error { return store.FollowKeycloakPassword(ctx, linkedUser, passwordHash, true) }},
		{"Passwort-Hash entfernen", false, func() error {
			_, err := store.ClearLocalPassword(ctx, linkedUser, auth.WaivedPasswordProof())
			return err
		}},
		{"Verknüpfung lösen", false, func() error { return mustChange(store.UnlinkFormerMember(ctx, userID, "stand-subject")) }},
		{"Verknüpfung als Team-Mitglied", false, func() error {
			s.exec(t, "INSERT INTO user_roles (user_id, role_id) SELECT $1, min(id) FROM roles WHERE is_team AND NOT is_superuser", userID)
			defer s.exec(t, "DELETE FROM user_roles WHERE user_id = $1", userID)
			return mustChange(store.LinkTeamMember(ctx, user, "stand-subject"))
		}},
		{"Adresse durch Keycloak bestätigt", false, func() error { return mustChange(store.MarkEmailConfirmed(ctx, userID, user.Email)) }},
		{"Adresse per Link bestätigt", false, func() error {
			err := status(s.anonymous.post(t, "/account/confirm-email", formValues("token", token)))
			linkUsed = s.queryText(t, "SELECT count(*) FROM email_confirmation_tokens WHERE user_id = $1 AND used_at IS NOT NULL", userID)
			return err
		}},
		{"Adresse von Hand bestätigt", false, func() error {
			return status(s.adminClient.postHTMX(t, userPath+"/email-confirmed", formValues("email", user.Email)))
		}},
		{"Farbschema", false, func() error { return store.SetColorMode(ctx, userID, auth.ColorModeDark) }},
		{"Notiz", false, func() error { return store.SetInternalNote(ctx, userID, "steht daneben") }},
		{"Login", false, func() error { return store.RecordLogin(ctx, userID, auth.WaivedPasswordProof()) }},
		{"Profil", true, func() error { return store.UpdateProfile(ctx, userID, user.Profile) }},
		{"E-Mail-Adresse", true, func() error { return store.UpdateEmail(ctx, linkedUser, user.Email) }},
		{"Angaben an der Kasse", true, func() error {
			return store.UpdateIdentityDetails(ctx, userID, auth.IdentityDetails{FirstName: "Sperr", LastName: "Folge", BirthDate: user.BirthDate})
		}},
		{"Formular der Verwaltung", true, func() error {
			return status(s.adminClient.saveLoaded(t, userPath, withValues(profileForm("StandKonto", user.Email), "is_active", "on")))
		}},
	} {
		s.exec(t, "UPDATE users SET updated_at = '2020-01-01' WHERE id = $1", userID)
		if err := change.run(); err != nil {
			t.Errorf("%s: %v", change.name, err)
		}
		s.check(t, "Stand des Kontos nach: "+change.name, boolText(change.isNewStand),
			s.queryText(t, "SELECT CASE WHEN updated_at > '2020-01-02' THEN 1 ELSE 0 END FROM users WHERE id = $1", userID))
	}

	s.check(t, "der Link wurde eingelöst, bevor jemand von Hand bestätigte", "1", linkUsed)

	// Ein Trigger zählt, wie oft das Formular die Zeile schreibt
	s.exec(t, "CREATE TABLE e2e_user_writes (user_id BIGINT)")
	s.exec(t, `CREATE FUNCTION e2e_count_user_write() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN INSERT INTO e2e_user_writes VALUES (NEW.id); RETURN NULL; END $$`)
	s.exec(t, "CREATE TRIGGER e2e_count_user_write AFTER UPDATE ON users FOR EACH ROW EXECUTE FUNCTION e2e_count_user_write()")
	s.check(t, "Konto speichern", "200", s.adminClient.saveLoaded(t, userPath, withValues(profileForm("StandKonto", user.Email), "is_active", "on")).code())
	s.check(t, "… schreibt die Zeile einmal", "1", s.queryText(t, "SELECT count(*) FROM e2e_user_writes WHERE user_id = $1", userID))
	s.exec(t, "DROP TRIGGER e2e_count_user_write ON users")
	s.exec(t, "DROP FUNCTION e2e_count_user_write()")
	s.exec(t, "DROP TABLE e2e_user_writes")
	s.exec(t, "DELETE FROM users WHERE id = $1", userID)
}
