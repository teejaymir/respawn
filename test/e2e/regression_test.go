//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// TestRegression führt alle Bereiche in fester Reihenfolge aus. Spätere Bereiche
// bauen auf früheren auf (Konten, Sitzungen, IDs) – wie in der Bash-Suite. Fehlt
// eine Voraussetzung, bricht der Bereich mit t.Fatalf ab und die übrigen laufen
// trotzdem (mit entsprechenden Folgefehlern).
func TestRegression(t *testing.T) {
	s := testSuite
	regressionSections := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"Start", s.testStart},
		{"Setup & Login", s.testSetup},
		{"Registrierung & Konto", s.testAccount},
		{"Schutz der Registrierung", s.testRegistrationProtection},
		{"Nutzer & Rollen", s.testUsers},
		{"Mediathek", s.testMedia},
		{"News", s.testNews},
		{"Galerie", s.testGallery},
		{"Artikel", s.testArticles},
		{"Team", s.testTeam},
		{"Darstellung", s.testSite},
		{"Theme", s.testTheme},
		{"Theme-Ordner", s.testThemeFolder},
		{"Farbschema", s.testColorMode},
		{"Installierbare App", s.testInstallableApp},
		{"Events", s.testEvents},
		{"Locations", s.testLocations},
		{"Platzwahl", s.testSeats},
		{"Sperren im Sitzplan", s.testPlanBlocks},
		{"Teamplanung", s.testTeamPlanning},
		{"Turniere", s.testTournaments},
		{"Highscore", s.testHighscore},
		{"Turnier-Zeitplan", s.testTournamentSchedule},
		{"Turnier-Auslosung", s.testTournamentDraw},
		{"Sponsoren", s.testSponsors},
		{"Sponsoren öffentlich", s.testSponsorSidebar},
		{"Support", s.testSupport},
		{"Meine LAN", s.testDashboard},
		{"Übernahme", s.testImpersonation},
		{"Keycloak", s.testKeycloak},
		{"Discord", s.testDiscord},
		{"Discord-Verknüpfung", s.testDiscordLinking},
		{"Discord-Rollen", s.testDiscordRoleMapping},
		{"Discord-Rollenabgleich", s.testDiscordRoleSync},
		{"Discord-Gateway", s.testDiscordGateway},
		{"Discord-Nachrichten", s.testDiscordNotifications},
		{"Support-Discord", s.testSupportDiscord},
		{"Discord-Serverwechsel", s.testDiscordServerChange},
		{"Discord-News-Kanal", s.testDiscordNewsChannel},
		{"Discord-Banner", s.testDiscordServerCard},
		{"E-Mail", s.testMail},
		{"E-Mail-Bestätigung", s.testEmailConfirmation},
		{"Geänderte E-Mail-Adresse", s.testEmailChange},
		{"Unbestätigte Konten aufräumen", s.testUnconfirmedCleanup},
		{"E-Mail-Benachrichtigungen", s.testEmailNotifications},
		{"Rundmails", s.testCirculars},
		{"Rundmail-Empfänger", s.testCircularRecipients},
		{"Rundmail-Versand", s.testCircularSending},
		{"Rundmail-Planung", s.testCircularScheduling},
		{"Rundmail aus News", s.testCircularNews},
		{"Push", s.testPush},
		{"News-Benachrichtigungen", s.testNewsNotifications},
		{"News im Discord-Kanal", s.testNewsDiscordPosts},
		{"Benachrichtigungen zu Gelöschtem", s.testNotificationsOfDeleted},
		{"Nachrichten-Seiten", s.testNotificationMessagePages},
		{"Passwort vergessen", s.testPasswordReset},
		{"Theme-E-Mails", s.testThemeMails},
		{"PayPal", s.testPayPal},
		{"Zahlungen", s.testPayments},
		{"In PayPal erstattet", s.testPayPalRefunds},
		{"Eingeschränkte Events", s.testEventVisibility},
		{"Geheimnisse", s.testUnreadableSecrets},
		// Weit hinten, damit die Konten und Events der Kasse keine Zählungen früherer Bereiche ändern
		{"Check-in-Kasse", s.testCheckIn},
		{"Interne Notiz", s.testInternalNote},
		{"Events ohne Eintritt", s.testFreeEvents},
		{"Menübereiche", s.testManagement},
		{"Sicherheit", s.testSecurity},
		{"Grenze für Adress-Abfragen", s.testAddressLookupLimit},
		{"Sperren und Vorfälle", s.testSecurityOverview},
		{"Bekannte Geräte", s.testKnownDevices},
		{"Zwei-Faktor-Anmeldung", s.testSecondFactor},
		{"Pflicht zum zweiten Faktor", s.testRequiredSecondFactor},
		{"Reihen der Passwortprüfung", s.testPasswordCheckLines},
		{"Tabellen: Zeilen-Knopf", s.testRowActionButtons},
		{"Admin-Übersicht", s.testAdminOverview},
		// Hinter allen Bereichen mit Bildern, prüft deren Verwendungen in der Mediathek
		{"Mediathek: Quellen", s.testMediaUsageSources},
		{"Sperrfolgen", s.testLockOrder},
		{"Routen-Matrix", s.testRouteMatrix},
		// Zuletzt: markiert Geheimnisse und ändert dafür E-Mail-Adressen und Namen aller Konten
		{"Template-Daten", s.testTemplateLeaks},
	}
	for _, regressionSection := range regressionSections {
		t.Run(regressionSection.name, func(t *testing.T) {
			s.section = regressionSection.name
			regressionSection.run(t)
		})
	}

	// Wie "Fehler im Log" in run_regression.sh: Kein Handler darf einen Fehler protokolliert haben
	var errorLines []string
	for _, logLine := range strings.Split(appLog.String(), "\n") {
		if strings.Contains(logLine, "level=ERROR") {
			errorLines = append(errorLines, logLine)
		}
	}
	if len(errorLines) > 0 {
		t.Errorf("Fehler im Log: %d\n%s", len(errorLines), strings.Join(errorLines, "\n"))
	}
}
