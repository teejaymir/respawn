//go:build e2e

package e2e

// Bereich „Übernahme“: Administrator bzw. Konto mit users.impersonate übernimmt
// ein anderes Konto (Recht users.impersonate), Sperren während der Übernahme und
// automatisches Ende bei entzogenem Recht, gesperrtem oder gelöschtem Konto.

import (
	"testing"
)

// testImpersonation prüft Knöpfe, Rechte, Leiste und Sperren während der
// Übernahme, das Beenden, die Fehlerfälle und die Logzeilen.
func (s *suite) testImpersonation(t *testing.T) {
	admin, orga := s.adminClient, s.orgaClient
	if admin == nil || orga == nil || s.gastID == "" || s.chefID == "" || s.lisaID == "" || s.participantRoleID == "" {
		t.Fatalf("sitzungen oder konten fehlen – vorige bereiche fehlgeschlagen")
	}
	gastID, chefID, lisaID := s.gastID, s.chefID, s.lisaID
	gastImpersonateURL := "/admin/users/" + gastID + "/impersonate"
	// Wie curl -c $D/orga: Lisa meldet sich in der Orga-Sitzung neu an
	orga.post(t, "/login", formValues("email", "lisa@example.org", "password", "passwort123"))

	// ---------- Knöpfe und Rechte ----------
	s.check(t, "Orga ohne Recht: kein Knopf", "0", has(orga.get(t, "/admin/users").Body, "/impersonate"))
	s.check(t, "Admin: Knopf beim Gast", "1", has(admin.get(t, "/admin/users").Body, gastImpersonateURL))
	s.check(t, "Admin: kein Knopf bei sich selbst", "0", has(admin.get(t, "/admin/users").Body, "/admin/users/"+chefID+"/impersonate"))
	s.check(t, "Nutzer-Seite: Knopf", "1", has(admin.get(t, "/admin/users/"+gastID).Body, "Übernehmen</button>"))
	s.check(t, "Orga ohne Recht: übernehmen 403", "403", orga.postHTMX(t, gastImpersonateURL, nil).code())

	// ---------- Admin übernimmt den Gast ----------
	loginBefore := s.queryText(t, "SELECT COALESCE(last_login_at::text,'-') FROM users WHERE id=$1", gastID)
	s.check(t, "Admin übernimmt Gast → /", "/", admin.postHTMX(t, gastImpersonateURL, nil).header("HX-Redirect"))
	s.check(t, "… Mein Konto zeigt Gast", "1", has(admin.get(t, "/account").Body, "gast@example.org"))
	page := admin.get(t, "/account").Body
	s.check(t, "… Leiste, Rahmen, kein Abmelden", "1|1|0",
		has(page, "impersonation-bar")+"|"+has(page, "impersonation-frame")+"|"+has(page, `action="/logout"`))
	s.check(t, "… Leiste nennt echten Nutzer", "1", has(page, "angemeldet als Chef"))
	s.check(t, "… Formulare E-Mail/Passwort ersetzt", "0|0|2",
		has(page, `id="email-form"`)+"|"+has(page, `action="/account/password"`)+"|"+countLines(page, "Während einer Übernahme gesperrt."))
	s.check(t, "… Farbschema rechts nach den gesperrten Boxen", "1", appearsBefore(page, "E-Mail ändern</h2>", `id="color-mode-form"`))
	s.check(t, "… kein Admin-Zugang", "403", admin.get(t, "/admin").code())
	s.check(t, "… E-Mail ändern gesperrt", "403",
		admin.post(t, "/account/email", formValues("email", "x@example.org", "email_confirm", "x@example.org", "current_password", "neuespw123")).code())
	s.check(t, "… Passwort ändern gesperrt", "403",
		admin.post(t, "/account/password", formValues("current_password", "neuespw123", "password", "abcdefgh1", "password_confirm", "abcdefgh1")).code())
	s.check(t, "… E-Mail unverändert", "1", s.queryText(t, "SELECT count(*) FROM users WHERE email='gast@example.org'"))
	s.check(t, "… last_login_at des Gasts unverändert", loginBefore,
		s.queryText(t, "SELECT COALESCE(last_login_at::text,'-') FROM users WHERE id=$1", gastID))
	s.check(t, "… keine verschachtelte Übernahme", "403", admin.postHTMX(t, "/admin/users/"+lisaID+"/impersonate", nil).code())

	// ---------- Beenden und Fehlerfälle ----------
	s.check(t, "Beenden → Nutzer-Seite", "303 /admin/users/"+gastID, admin.post(t, "/impersonation/end", nil).codeAndRedirect())
	s.check(t, "… wieder Admin", "200", admin.get(t, "/admin").code())
	page = admin.get(t, "/account").Body
	s.check(t, "… keine Leiste, Abmelden da", "0|1", has(page, "impersonation-bar")+"|"+has(page, `action="/logout"`))
	s.check(t, "Beenden ohne Übernahme → /", "303 /", admin.post(t, "/impersonation/end", nil).codeAndRedirect())
	s.check(t, "sich selbst übernehmen 409", "409", admin.postHTMX(t, "/admin/users/"+chefID+"/impersonate", nil).code())
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", gastID)
	s.check(t, "gesperrtes Konto 409", "409", admin.postHTMX(t, gastImpersonateURL, nil).code())
	s.exec(t, "UPDATE users SET is_active=true WHERE id=$1", gastID)
	s.check(t, "unbekanntes Konto 404", "404", admin.postHTMX(t, "/admin/users/999999/impersonate", nil).code())

	// ---------- Lisa bekommt per SQL eine Rolle mit dem Recht ----------
	impersonationRoleID := s.queryText(t, "INSERT INTO roles (name, color, description) VALUES ('Übernahme', '#336699', '') RETURNING id")
	for _, permission := range []string{"admin.access", "users.view", "users.impersonate"} {
		s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, $2)", impersonationRoleID, permission)
	}
	s.exec(t, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)", lisaID, impersonationRoleID)

	// ---------- Während einer Übernahme keine Konten anlegen oder bearbeiten ----------
	// Lisa darf Konten bearbeiten; wer sie übernimmt, setzt darüber trotzdem keine Passwörter.
	s.exec(t, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'users.manage')", impersonationRoleID)
	s.check(t, "Admin übernimmt Lisa", "/", admin.postHTMX(t, "/admin/users/"+lisaID+"/impersonate", nil).header("HX-Redirect"))
	lisaHash := s.queryText(t, "SELECT password_hash FROM users WHERE id=$1", lisaID)
	lisaEditPage := admin.get(t, "/admin/users/"+gastID).Body
	s.check(t, "… Formular mit Hinweis, ohne Speichern", "1|0",
		has(lisaEditPage, "Während einer Übernahme kannst du hier nichts speichern")+"|"+has(lisaEditPage, ">Speichern</button>"))
	s.check(t, "… eigenes Konto bearbeiten → 403", "403",
		admin.postHTMX(t, "/admin/users/"+lisaID, withValues(profileForm("Lisa Muster", "lisa@example.org"), "is_active", "on", "password", "uebernommen1")).code())
	s.check(t, "… fremdes Konto bearbeiten → 403", "403",
		admin.postHTMX(t, "/admin/users/"+gastID, withValues(profileForm("Gast Gustav", "gast@example.org"), "is_active", "on", "password", "uebernommen1")).code())
	s.check(t, "… Konto anlegen → 403", "403",
		admin.postHTMX(t, "/admin/users", withValues(profileForm("Uebernommen", "uebernommen@example.org"), "is_active", "on", "password", "uebernommen1")).code())
	s.check(t, "… nichts geändert", lisaHash+"|0",
		s.queryText(t, "SELECT password_hash FROM users WHERE id=$1", lisaID)+"|"+s.queryText(t, "SELECT count(*) FROM users WHERE email='uebernommen@example.org'"))
	admin.post(t, "/impersonation/end", nil)
	s.exec(t, "DELETE FROM role_permissions WHERE role_id=$1 AND permission='users.manage'", impersonationRoleID)
	page = orga.get(t, "/admin/users").Body
	s.check(t, "Lisa: Knopf beim Gast, nicht beim Administrator", "1|0",
		has(page, gastImpersonateURL)+"|"+has(page, "/admin/users/"+chefID+"/impersonate"))
	s.check(t, "Lisa: Administrator übernehmen 403", "403", orga.postHTMX(t, "/admin/users/"+chefID+"/impersonate", nil).code())
	s.check(t, "Lisa übernimmt Gast", "/", orga.postHTMX(t, gastImpersonateURL, nil).header("HX-Redirect"))
	s.check(t, "… Mein Konto zeigt Gast", "1", has(orga.get(t, "/account").Body, "gast@example.org"))
	s.exec(t, "DELETE FROM user_roles WHERE user_id=$1 AND role_id=$2", lisaID, impersonationRoleID)
	s.check(t, "Recht entzogen → Übernahme endet", "200", orga.get(t, "/admin").code())
	s.check(t, "… Sitzung ohne Übernahme", "",
		s.queryText(t, "SELECT impersonated_user_id FROM sessions WHERE user_id=$1 AND impersonated_user_id IS NOT NULL", lisaID))

	// ---------- Automatisches Ende bei Sperre und Löschen ----------
	admin.postHTMX(t, gastImpersonateURL, nil)
	s.exec(t, "UPDATE users SET is_active=false WHERE id=$1", gastID)
	s.check(t, "Gast gesperrt → Übernahme endet", "200", admin.get(t, "/admin").code())
	s.check(t, "… keine Leiste", "0", has(admin.get(t, "/").Body, "impersonation-bar"))
	s.exec(t, "UPDATE users SET is_active=true WHERE id=$1", gastID)
	admin.post(t, "/admin/users", withValues(profileForm("Wegwerf", "wegwerf@example.org"), "password", "passwort123", "is_active", "on", "roles", s.participantRoleID))
	disposableUserID := s.queryText(t, "SELECT id FROM users WHERE email='wegwerf@example.org'")
	admin.postHTMX(t, "/admin/users/"+disposableUserID+"/impersonate", nil)
	s.check(t, "… Wegwerf übernommen", "403", admin.get(t, "/admin").code())
	s.exec(t, "DELETE FROM users WHERE id=$1", disposableUserID)
	s.check(t, "Konto gelöscht → Übernahme endet", "200", admin.get(t, "/admin").code())

	// ---------- Protokoll ----------
	appLogText := appLog.String()
	s.check(t, "Protokoll: übernommen", "1", has(appLogText, "user impersonated"))
	s.check(t, "Protokoll: beendet", "1", has(appLogText, "impersonation ended"))
}
