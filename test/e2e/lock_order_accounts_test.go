//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/webpush"
)

// deleteRoleSQL löscht eine Rolle neben der App her (duringDeletion).
const deleteRoleSQL = "DELETE FROM roles WHERE id = $1"

// outcomeOfRoleDeletion löscht eine Rolle über den Store und liefert das Ergebnis für einen lockSide.
func outcomeOfRoleDeletion(ctx context.Context, store *auth.Store, roleID int64) string {
	_, _, err := store.DeleteRole(ctx, roleID)
	return outcomeOf(err)
}

// testLocksAccounts speichert Konten und die Discord-Zuordnung, während jemand eine Rolle löscht. Alle halten die Rollen,
// bevor sie anfassen, was auf sie verweist: Das Löschen nimmt die Rolle zuerst und ihre Zuordnungen danach.
func (s *suite) testLocksAccounts(t *testing.T) {
	store := auth.NewStore(s.db)
	stayingRoleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Sperrkonto bleibt') RETURNING id")
	createRole := func(name string) int64 {
		return s.lockID(t, "INSERT INTO roles (name) VALUES ('Sperrkonto ' || $1) RETURNING id", name)
	}
	deleteRole := func(roleID int64) lockSide {
		return lockSide{"Rolle löschen", func(ctx context.Context) string { return outcomeOfRoleDeletion(ctx, store, roleID) }}
	}

	// ---------- Konto ----------
	userID := s.lockUser(t, "SperreRollen")
	saveUser := func(roleIDs ...int64) lockSide {
		user, err := store.GetUser(context.Background(), userID)
		if err != nil {
			t.Fatalf("konto laden: %v", err)
		}
		input := auth.UserInput{Profile: user.Profile, IsActive: true, RoleIDs: roleIDs}
		return lockSide{"Konto speichern", func(ctx context.Context) string {
			_, err := store.UpdateUser(ctx, user, user.UpdatedAt, input, auth.PasswordHash{}, true, "")
			return outcomeOf(err)
		}}
	}
	rolesOf := func(email string) string {
		return s.queryText(t, `SELECT coalesce(string_agg(r.name, ',' ORDER BY r.name), '') FROM users u
			JOIN user_roles ur ON ur.user_id = u.id JOIN roles r ON r.id = ur.role_id WHERE u.email = $1`, email)
	}
	const userEmail = "sperrerollen@sperren.example.org"
	for _, isSaveFirst := range []bool{true, false} {
		roleID := createRole("geht " + strconv.FormatBool(isSaveFirst))
		s.exec(t, "DELETE FROM user_roles WHERE user_id = $1", userID)
		s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", userID, roleID)
		held := heldRow{"SELECT 1 FROM user_roles WHERE user_id = $1 AND role_id = $2 FOR UPDATE", []any{userID, roleID}}
		first, second := saveUser(roleID, stayingRoleID), deleteRole(roleID)
		if !isSaveFirst {
			first, second = second, first
		}
		firstResult, secondResult := s.crossLocks(t, held, first, second)
		s.check(t, first.name+" und "+second.name+": beides klappt, nur die andere Rolle bleibt", "ok|ok|Sperrkonto bleibt",
			firstResult+"|"+secondResult+"|"+rolesOf(userEmail))
	}
	roleID := createRole("geht beim Speichern")
	s.check(t, "Konto speichern, während eine neu gewählte Rolle gelöscht wird: gespeichert ohne sie", "ok|Sperrkonto bleibt",
		s.duringDeletion(t, deleteRoleSQL, roleID, saveUser(roleID, stayingRoleID))+"|"+rolesOf(userEmail))
	roleID = createRole("geht beim Anlegen")
	newUser := auth.UserInput{Profile: auth.Profile{Nickname: "SperreRollenNeu", Email: "sperrerollenneu@sperren.example.org"},
		IsActive: true, RoleIDs: []int64{roleID, stayingRoleID}}
	created := s.duringDeletion(t, deleteRoleSQL, roleID, lockSide{"Konto anlegen", func(ctx context.Context) string {
		_, err := store.CreateUser(ctx, newUser, auth.PasswordHash{})
		return outcomeOf(err)
	}})
	s.check(t, "Konto anlegen, während eine gewählte Rolle gelöscht wird: angelegt ohne sie", "ok|Sperrkonto bleibt", created+"|"+rolesOf(newUser.Email))

	// ---------- Discord-Zuordnung ----------
	// Was der Bereich Discord-Rollen hinterlassen hat, steht danach wieder da
	mappingsBefore := s.queryText(t, "SELECT coalesce(json_agg(discord_role_mappings), '[]')::text FROM discord_role_mappings")
	defer func() {
		s.exec(t, "DELETE FROM discord_role_mappings")
		s.exec(t, "INSERT INTO discord_role_mappings SELECT * FROM json_populate_recordset(NULL::discord_role_mappings, $1::json)", mappingsBefore)
	}()
	discordStore := discord.NewStore(s.db)
	const discordRoleID, otherDiscordRoleID = "900000000000000001", "900000000000000002"
	saveMappings := func(roleID int64) lockSide {
		return lockSide{"Discord-Zuordnung speichern", func(ctx context.Context) string {
			_, err := discordStore.SaveRoleMappings(ctx, []discord.RoleMapping{
				{RoleID: roleID, DiscordRoleID: discordRoleID}, {RoleID: stayingRoleID, DiscordRoleID: otherDiscordRoleID}})
			return outcomeOf(err)
		}}
	}
	mappings := func() string {
		return s.queryText(t, `SELECT coalesce(string_agg(name || '=' || discord_role_id, ',' ORDER BY name), '')
			FROM discord_role_mappings JOIN roles ON roles.id = role_id`)
	}
	const wantMappings = "Sperrkonto bleibt=" + otherDiscordRoleID
	for _, isSaveFirst := range []bool{true, false} {
		roleID := createRole("Discord " + strconv.FormatBool(isSaveFirst))
		s.exec(t, "DELETE FROM discord_role_mappings")
		s.exec(t, "INSERT INTO discord_role_mappings (role_id, discord_role_id) VALUES ($1, $2)", roleID, discordRoleID)
		held := heldRow{"SELECT 1 FROM discord_role_mappings WHERE role_id = $1 FOR UPDATE", []any{roleID}}
		first, second := saveMappings(roleID), deleteRole(roleID)
		if !isSaveFirst {
			first, second = second, first
		}
		firstResult, secondResult := s.crossLocks(t, held, first, second)
		s.check(t, first.name+" und "+second.name+": beides klappt, nur die andere Zuordnung bleibt", "ok|ok|"+wantMappings,
			firstResult+"|"+secondResult+"|"+mappings())
	}
	roleID = createRole("Discord beim Speichern")
	s.check(t, "Discord-Zuordnung speichern, während eine neu gewählte Rolle gelöscht wird: gespeichert ohne sie", "ok|"+wantMappings,
		s.duringDeletion(t, deleteRoleSQL, roleID, saveMappings(roleID))+"|"+mappings())
	roleID = createRole("Discord einzeln")
	s.check(t, "Einzelne Rolle zuordnen, während sie gelöscht wird: nicht gefunden, Rest unverändert", auth.ErrNotFound.Error()+"|"+wantMappings,
		s.duringDeletion(t, deleteRoleSQL, roleID, lockSide{"Rolle zuordnen", func(ctx context.Context) string {
			_, err := discordStore.SetRoleMapping(ctx, roleID, discordRoleID)
			return outcomeOf(err)
		}})+"|"+mappings())

	s.exec(t, "DELETE FROM roles WHERE name LIKE 'Sperrkonto %'")
	s.exec(t, "DELETE FROM users WHERE email LIKE 'sperrerollen%'")
}

// testLocksDeletedAccounts löscht ein Konto oder eine Rolle, während jemand genau das bearbeitet oder sich damit anmeldet:
// Wer nach dem Warten nichts mehr findet, antwortet wie bei einem Aufruf danach.
func (s *suite) testLocksDeletedAccounts(t *testing.T) {
	admin := s.adminClient
	const deleteUserSQL = "DELETE FROM users WHERE id = $1"
	const adminNotFound = "404 Nicht gefunden."

	// ---------- Konto in der Nutzerverwaltung ----------
	for _, action := range []struct {
		name string
		send func(userPath string) response
	}{
		{"Konto speichern", func(userPath string) response {
			return admin.saveLoaded(t, userPath, withValues(profileForm("SperreWegNeu", "sperrewegneu@example.org"), "is_active", "on"))
		}},
		{"Notiz speichern", func(userPath string) response {
			return admin.postHTMX(t, userPath+"/internal-note", formValues("internal_note", "zu spät"))
		}},
		{"Konto löschen", func(userPath string) response { return admin.deleteHTMX(t, userPath) }},
		{"Konto übernehmen", func(userPath string) response { return admin.postHTMX(t, userPath+"/impersonate", nil) }},
	} {
		userID := s.lockUser(t, "SperreWeg")
		userPath := "/admin/users/" + strconv.FormatInt(userID, 10)
		s.check(t, action.name+", während jemand es löscht", adminNotFound, s.duringDeletion(t, deleteUserSQL, userID,
			lockSide{action.name, func(context.Context) string { return codeAndError(action.send(userPath)) }}))
	}

	// ---------- Eigenes Konto ----------
	for _, action := range []struct {
		name, path string
		form       url.Values
	}{
		{"Eigenes Profil speichern", "/account/profile", profileForm("SperreSelbstNeu", "sperreselbst@example.org")},
		{"Eigene Adresse ändern", "/account/email", formValues("email", "sperreneu@example.org", "email_confirm", "sperreneu@example.org", "current_password", "passwort123")},
		{"Eigenes Passwort ändern", "/account/password", formValues("current_password", "passwort123", "password", "neuespw123", "password_confirm", "neuespw123")},
	} {
		s.registerPlayer(t, "SperreSelbst", "sperreselbst@example.org")
		player := s.loginPlayer(t, "sperreselbst@example.org")
		userID := s.lockID(t, "SELECT id FROM users WHERE email = 'sperreselbst@example.org'")
		s.check(t, action.name+", während jemand das Konto löscht", accountGone, s.duringDeletion(t, deleteUserSQL, userID,
			lockSide{action.name, func(context.Context) string { return codeAndError(player.postHTMX(t, action.path, action.form)) }}))
	}

	// ---------- Anmelden ----------
	login := func(email string) response {
		return s.newClient(t).post(t, "/login", formValues("email", email, "password", "passwort123"))
	}
	s.registerPlayer(t, "SperreLogin", "sperrelogin@example.org")
	userID := s.lockID(t, "SELECT id FROM users WHERE email = 'sperrelogin@example.org'")
	unknown := login("sperregibtesnicht@example.org")
	s.check(t, "Login mit unbekannter Adresse", "401|1", unknown.code()+"|"+has(unknown.Body, "alert--error"))
	var gone response
	s.duringDeletion(t, deleteUserSQL, userID, lockSide{"Anmelden", func(context.Context) string {
		gone = login("sperrelogin@example.org")
		return gone.code()
	}})
	s.check(t, "Login, während jemand das Konto löscht: Antwort wie bei einer unbekannten Adresse", unknown.code()+"|true",
		gone.code()+"|"+strconv.FormatBool(strings.ReplaceAll(gone.Body, "sperrelogin@", "sperregibtesnicht@") == unknown.Body))
	// Gelöscht erst zwischen der Prüfung des Passworts und der Sitzung
	s.registerPlayer(t, "SperreSitzung", "sperresitzung@example.org")
	userID = s.lockID(t, "SELECT id FROM users WHERE email = 'sperresitzung@example.org'")
	s.check(t, "Sitzung zu einem gelöschten Konto: nicht gefunden", auth.ErrNotFound.Error(),
		s.duringDeletion(t, deleteUserSQL, userID, lockSide{"Sitzung anlegen", func(ctx context.Context) string {
			return outcomeOf(auth.NewStore(s.db).CreateSession(ctx, "sperre-sitzung", userID, auth.WaivedPasswordProof(), auth.SecondFactorProof{}, time.Now().Add(time.Hour), "", ""))
		}}))

	// ---------- Rolle ----------
	for _, action := range []struct {
		name string
		send func(rolePath string) response
	}{
		{"Rolle speichern", func(rolePath string) response {
			return admin.saveLoaded(t, rolePath, formValues("name", "Sperrrolle neu", "color", "#336699"))
		}},
		{"Rolle löschen", func(rolePath string) response { return admin.deleteHTMX(t, rolePath) }},
	} {
		roleID := s.lockID(t, "INSERT INTO roles (name) VALUES ('Sperrrolle') RETURNING id")
		rolePath := "/admin/roles/" + strconv.FormatInt(roleID, 10)
		s.check(t, action.name+", während jemand sie löscht", adminNotFound, s.duringDeletion(t, deleteRoleSQL, roleID,
			lockSide{action.name, func(context.Context) string { return codeAndError(action.send(rolePath)) }}))
	}
}

// testLocksNewSession legt eine Sitzung an, während jemand das Passwort ersetzt, das Konto sperrt, löscht oder ein Push-Gerät
// hinzufügt. Die Sitzung hält das Konto (FOR SHARE): Kommt sie zuerst, findet die Änderung sie und beendet sie, sonst entsteht sie gar nicht.
func (s *suite) testLocksNewSession(t *testing.T) {
	store := auth.NewStore(s.db)
	hashFor := func(password string) auth.PasswordHash {
		passwordHash, err := auth.HashPassword(context.Background(), password)
		if err != nil {
			t.Fatalf("passwort hashen: %v", err)
		}
		return passwordHash
	}
	oldHash, newHash := hashFor("passwort123"), hashFor("neuespw123")
	countSessions := func(userID int64) string {
		return s.queryText(t, "SELECT count(*) FROM sessions WHERE user_id = $1", userID)
	}

	changes := []struct {
		name string
		run  func(ctx context.Context, user auth.User) error
	}{
		{"Passwort ersetzen", func(ctx context.Context, user auth.User) error {
			return store.ChangePassword(ctx, user, newHash, auth.WaivedPasswordProof(), "")
		}},
		{"Konto sperren", func(ctx context.Context, user auth.User) error {
			_, err := store.UpdateUser(ctx, user, user.UpdatedAt, auth.UserInput{Profile: user.Profile}, auth.PasswordHash{}, true, "")
			return err
		}},
		{"Konto löschen", func(_ context.Context, user auth.User) error {
			if target := s.deleteAccount(t, user.ID).run(context.Background()); target != "/admin/users" {
				return fmt.Errorf("weiterleitung nach %q", target)
			}
			return nil
		}},
	}
	for _, change := range changes {
		for _, isSessionFirst := range []bool{true, false} {
			userID := s.lockUser(t, "SperreNeueSitzung")
			proof, err := store.SetLocalPassword(context.Background(), userID, oldHash, auth.PasswordProof{})
			if err != nil {
				t.Fatalf("passwort setzen: %v", err)
			}
			user, err := store.GetUser(context.Background(), userID)
			if err != nil {
				t.Fatalf("konto laden: %v", err)
			}
			first := lockSide{"Sitzung anlegen", func(ctx context.Context) string {
				return outcomeOf(store.CreateSession(ctx, "sperre-neue-sitzung", userID, proof, auth.SecondFactorProof{}, time.Now().Add(time.Hour), "", ""))
			}}
			second := lockSide{change.name, func(ctx context.Context) string { return outcomeOf(change.run(ctx, user)) }}
			want := "ok|ok|0"
			if !isSessionFirst {
				first, second = second, first
				want = "ok|" + auth.ErrNotFound.Error() + "|0"
			}
			firstResult, secondResult := s.crossLocks(t, heldAccount(userID), first, second)
			s.check(t, first.name+", dann "+second.name+": keine Sitzung bleibt", want, firstResult+"|"+secondResult+"|"+countSessions(userID))
			s.exec(t, "DELETE FROM users WHERE id = $1", userID)
		}
	}

	// Ein Push-Gerät hält das Konto und wartet dann auf seine Sitzung, die es schon gibt: Beides klappt in jeder Reihenfolge
	pushStore := webpush.NewStore(s.db)
	for _, isSessionFirst := range []bool{true, false} {
		userID := s.lockUser(t, "SperreGeraetSitzung")
		device := s.pushFake.NewDevice()
		s.exec(t, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('sperre-geraet', $1, now() + interval '1 hour')", userID)
		first := lockSide{"Sitzung anlegen", func(ctx context.Context) string {
			return outcomeOf(store.CreateSession(ctx, "sperre-neben-geraet", userID, auth.PasswordProof{}, auth.SecondFactorProof{}, time.Now().Add(time.Hour), "", ""))
		}}
		second := lockSide{"Push-Gerät hinzufügen", func(ctx context.Context) string {
			_, err := pushStore.AddSubscription(ctx, userID, "sperre-geraet", webpush.NewSubscription{Endpoint: device.Endpoint, PublicKey: device.PublicKey, AuthSecret: device.AuthSecret})
			return outcomeOf(err)
		}}
		if !isSessionFirst {
			first, second = second, first
		}
		firstResult, secondResult := s.crossLocks(t, heldAccount(userID), first, second)
		s.check(t, first.name+", dann "+second.name+": beides klappt", "ok|ok|2", firstResult+"|"+secondResult+"|"+countSessions(userID))
		s.exec(t, "DELETE FROM users WHERE id = $1", userID)
	}
}

// heldAccount hält die Zeile eines Kontos.
func heldAccount(userID int64) heldRow {
	return heldRow{"SELECT 1 FROM users WHERE id = $1 FOR UPDATE", []any{userID}}
}
