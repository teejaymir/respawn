// Unit tests for the German detection of check-language: each case is a small file
// as checkFile sees it, so the tests cover the file type dispatch as well.
package main

import "testing"

// TestCheckFileFindsGerman checks that German text in the supported places is reported.
func TestCheckFileFindsGerman(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		content string
	}{
		{"js template literal", "web/static/js/app.js", "showToast(\"error\", `Fehler ${request.status}`);\n"},
		{"js placeholder string", "web/static/js/app.js", "const label = selection || \"Linktext\";\n"},
		{"go lower-case error", "internal/database/postgres.go", "package database\n\nvar err = fmt.Errorf(\"pool erstellen: %w\", cause)\n"},
		{"go reading error", "internal/database/migrate.go", "package database\n\nvar err = fmt.Errorf(\"schema_migrations lesen: %w\", cause)\n"},
		{"go sentinel error", "internal/articles/articles.go", "package articles\n\nvar ErrSlugTaken = errors.New(\"kurzadresse vergeben\")\n"},
		{"go page title", "internal/gallery/public.go", "package gallery\n\nvar title = fmt.Sprintf(\"%s – Bild %d\", name, number)\n"},
		{"sample data comment", "internal/sampledata/x.go", "package sampledata\n\n// Startet den Lauf und misst die Dauer.\nfunc f() {}\n"},
		{"go suffix word", "internal/teamplan/teamplan.go", "package teamplan\n\nvar err = errors.New(\"kleiner als belegung\")\n"},
		{"css comment", "web/static/css/layout.css", "a { align-items: center; /* einzeilig: vertikal mittig */ }\n"},
		{"shell comment", "scripts/build.sh", "#!/usr/bin/env bash\n# Baut das Image und lädt es hoch\n"},
		{"shell echo text", "scripts/build.sh", "#!/usr/bin/env bash\necho \"Image wird gebaut\"\n"},
		{"shell parameter message", "scripts/build.sh", ": \"${GIT_REF:?GIT_REF fehlt (z. B. refs/heads/develop)}\"\n"},
		{"python string", "scripts/proxy.py", "self.send_error(502, \"App nicht erreichbar: %s\" % error)\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if findings := checkFile(testCase.path, testCase.content); len(findings) == 0 {
				t.Errorf("no finding in %q", testCase.content)
			}
		})
	}
}

// TestCheckFileAcceptsEnglish checks that English text, technical strings and the
// allowed references to the German UI cause no false alarm.
func TestCheckFileAcceptsEnglish(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		content string
	}{
		{"js template literal", "web/static/js/app.js", "const placeholder = `![${clientMessage(\"upload_placeholder\")}]()`;\n"},
		{"go error", "internal/database/postgres.go", "package database\n\nvar err = fmt.Errorf(\"creating pool: %w\", cause)\n"},
		{"go log keys", "internal/admin/users.go", "package admin\n\nfunc f() { log.Info(\"user impersonated\", \"target_id\", id) }\n"},
		{"go links", "internal/articles/links.go", "package articles\n\n// Links returns the current links of the footer.\nfunc Links() {}\n"},
		{"go menu path in comment", "internal/auth/permission.go", "package auth\n\n// PermissionInfo describes a permission for display under Admin → Rollen & Rechte.\ntype PermissionInfo struct{}\n"},
		{"go menu name in comment", "internal/emailconfirm/x.go", "package emailconfirm\n\n// Called from Mein Konto and from Mein Konto again.\nfunc f() {}\n"},
		{"go menu path in log", "internal/notifications/x.go", "package notifications\n\nvar message = \"e-mail notification waits for the public address (Admin → Darstellung)\"\n"},
		{"go quoted UI text in comment", "internal/admin/x.go", "package admin\n\n// Shows „Als bestätigt markieren“ only for unconfirmed accounts.\nfunc f() {}\n"},
		{"go file path in comment", "scripts/x.go", "package main\n\n// Writes the screenshots to docs/bilder/*.png in the wiki.\nfunc f() {}\n"},
		{"go young word", "internal/x/x.go", "package x\n\nvar text = \"the strung bits\"\n"},
		{"go product names", "internal/webpush/label.go", "package webpush\n\nvar names = []string{\"Samsung Internet\", \"Mac OS X\"}\n"},
		{"shell english echo", "scripts/build.sh", "#!/usr/bin/env bash\n# Builds the image\necho \"Build finished\"\nfail \"REGISTRY missing (or set IMAGE_NAME)\"\n"},
		{"sample data strings", "internal/sampledata/x.go", "package sampledata\n\nvar name = \"Sommer-LAN mit Turnier\"\n"},
		{"docs screenshot strings", "scripts/docs-screenshots.sh", "#!/usr/bin/env bash\npost \"note=Screenshot liegt beim Turnierleiter\"\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if findings := checkFile(testCase.path, testCase.content); len(findings) > 0 {
				t.Errorf("unexpected findings %v", findings)
			}
		})
	}
}
