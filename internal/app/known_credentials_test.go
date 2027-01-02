package app

import (
	"os"
	"regexp"
	"testing"
)

// TestPublishedDatabasePasswords checks that the warning knows every database password in the files of the development system, so it
// follows if somebody changes one there.
func TestPublishedDatabasePasswords(t *testing.T) {
	databaseAddress := regexp.MustCompile(`postgres://\w+:([^@\s]+)@`)
	containerPassword := regexp.MustCompile(`POSTGRES_PASSWORD(?:: |=)(\w+)`)
	for _, path := range []string{"../../compose.dev.yaml", "../../Makefile"} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var passwords []string
		for _, pattern := range []*regexp.Regexp{databaseAddress, containerPassword} {
			for _, match := range pattern.FindAllStringSubmatch(string(content), -1) {
				passwords = append(passwords, match[1])
			}
		}
		if len(passwords) < 2 {
			t.Errorf("found only %d database passwords in %s", len(passwords), path)
		}
		for _, password := range passwords {
			if !isPublishedDatabasePassword(password) {
				t.Errorf("%s publishes the database password %q, but nobody is warned of it", path, password)
			}
		}
	}
	for password, want := range map[string]bool{"respawn": true, "Respawn": false, "": false, "kV7pQ2xT9mLw": false} {
		if got := isPublishedDatabasePassword(password); got != want {
			t.Errorf("isPublishedDatabasePassword(%q) = %v, want %v", password, got, want)
		}
	}
}
