package config

import (
	"encoding/hex"
	"os"
	"regexp"
	"strings"
	"testing"
)

const (
	exampleComposePath     = "../../deploy/compose.example.yaml"
	exampleEnvironmentPath = "../../deploy/.env.example"
	developmentComposePath = "../../compose.dev.yaml"
	makefilePath           = "../../Makefile"
	changelogPath          = "../../CHANGELOG.md"
)

var (
	commentLine = regexp.MustCompile(`(?m)^\s*#.*$`)
	// variableUse matches a variable in a compose file, "$NAME" or "${NAME…"; "$$" is an escaped dollar sign.
	variableUse = regexp.MustCompile(`(\$+)\{?(\w+)`)
	// activeLine matches a line of .env that sets a variable, also to nothing.
	activeLine = regexp.MustCompile(`(?m)^(\w+)=`)
	// secretKeyValue matches the key in compose.dev.yaml ("APP_SECRET_KEY: …") and in the Makefile ("APP_SECRET_KEY=…").
	secretKeyValue = regexp.MustCompile(`APP_SECRET_KEY(?::\s*|=)([0-9a-fA-F]+)`)
	// publishedPort matches a line of a ports list in a compose file, e.g. - "127.0.0.1:5432:5432".
	publishedPort = regexp.MustCompile(`(?m)^\s*- "([^"]*:\d+)"$`)
	// releaseHeading matches the heading of a version in the changelog, e.g. "## [0.7.1] – 2026-12-27".
	releaseHeading = regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`)
)

// TestExampleEnvironmentSetsEveryVariable checks that .env.example has an active line for every variable of the example compose
// file. If a line is missing or commented out, podman-compose 1.3 (Debian 13) puts "${NAME:-default}" into the container word for
// word. That way a new installation did not start: the app got "${APP_TRUSTED_PROXIES:-}" as the address of a proxy.
func TestExampleEnvironmentSetsEveryVariable(t *testing.T) {
	compose, err := os.ReadFile(exampleComposePath)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := os.ReadFile(exampleEnvironmentPath)
	if err != nil {
		t.Fatal(err)
	}

	// RESPAWN_IMAGE is only for images built by yourself. It names the image and never reaches a container, there the default works.
	isSetOrOptional := map[string]bool{"RESPAWN_IMAGE": true}
	for _, match := range activeLine.FindAllStringSubmatch(string(environment), -1) {
		isSetOrOptional[match[1]] = true
	}
	uses := variableUse.FindAllStringSubmatch(commentLine.ReplaceAllString(string(compose), ""), -1)
	if len(uses) == 0 {
		t.Fatal("found no variable in the example compose file")
	}
	for _, match := range uses {
		dollars, name := match[1], match[2]
		if len(dollars)%2 == 1 && !isSetOrOptional[name] {
			t.Errorf("%s has no active line in .env.example: podman-compose would hand on the placeholder itself; add %q", name, name+"=")
		}
	}
}

// TestExampleEnvironmentPresetsNewestVersion checks that .env.example installs the newest version of the changelog and not "latest". The
// pull request of a release changes both. If the example were forgotten, new installations would get the version before, with every
// gap that was closed since.
func TestExampleEnvironmentPresetsNewestVersion(t *testing.T) {
	changelog, err := os.ReadFile(changelogPath)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := os.ReadFile(exampleEnvironmentPath)
	if err != nil {
		t.Fatal(err)
	}
	newest := releaseHeading.FindStringSubmatch(string(changelog))
	if newest == nil {
		t.Fatal("found no version in the changelog")
	}
	if line := "RESPAWN_VERSION=" + newest[1]; !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(line) + `$`).Match(environment) {
		t.Errorf(".env.example must have the line %q, the newest version of the changelog", line)
	}
}

// TestPublishedKeysAreRefused checks that every key in the files of the development system is the one that production refuses. If
// somebody changes the key there, the check has to follow.
func TestPublishedKeysAreRefused(t *testing.T) {
	for _, path := range []string{developmentComposePath, makefilePath} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		matches := secretKeyValue.FindAllStringSubmatch(string(content), -1)
		if len(matches) == 0 {
			t.Errorf("found no APP_SECRET_KEY in %s", path)
		}
		for _, match := range matches {
			secretKey, err := hex.DecodeString(match[1])
			if err != nil || !isDevelopmentSecretKey(secretKey) {
				t.Errorf("%s publishes the key %s, but production does not refuse it", path, match[1])
			}
		}
	}
}

// TestExampleEnvironmentHasNoSecrets checks that .env.example leaves password and key empty. A placeholder would work: whoever forgets to
// replace it runs with a password everybody can read. Empty, compose stops and names the variable.
func TestExampleEnvironmentHasNoSecrets(t *testing.T) {
	environment, err := os.ReadFile(exampleEnvironmentPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"POSTGRES_PASSWORD", "APP_SECRET_KEY"} {
		if !regexp.MustCompile(`(?m)^` + name + `=$`).Match(environment) {
			t.Errorf(".env.example must have the line %q without a value", name+"=")
		}
	}
}

// TestExampleLogLimitIsOnlyOffered checks that every service of the example compose file offers the limit for its log, but does not switch
// it on, because no driver works everywhere: Podman does not know "local", Docker refuses "journald" on a server without a journal, and a
// block without a driver makes podman-compose leave the journal. In the first two cases the container would not even start.
// The lines have no space after the "#": whoever removes only the "#" must get the right indentation.
func TestExampleLogLimitIsOnlyOffered(t *testing.T) {
	compose, err := os.ReadFile(exampleComposePath)
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s*logging:`).Match(compose) {
		t.Error("the example compose file has an active logging block, which breaks Podman")
	}
	services := regexp.MustCompile(`(?m)^    image: .*\n`).FindAllIndex(compose, -1)
	if len(services) == 0 {
		t.Fatal("found no service in the example compose file")
	}
	offer := regexp.MustCompile(`\A    restart: always\n(?:    # .*\n)+    #logging:\n    #  driver: local\n`)
	for _, service := range services {
		if !offer.Match(compose[service[1]:]) {
			t.Errorf("the service with %q does not offer the log limit for Docker right below its restart line", strings.TrimSpace(string(compose[service[0]:service[1]])))
		}
	}
}

// TestDevelopmentPortsAreLocal checks that every service of the development system listens on this computer only. Its passwords are
// published, also the one of the administrator. The app may be opened to other devices, but only on purpose.
func TestDevelopmentPortsAreLocal(t *testing.T) {
	compose, err := os.ReadFile(developmentComposePath)
	if err != nil {
		t.Fatal(err)
	}
	ports := publishedPort.FindAllStringSubmatch(string(compose), -1)
	if len(ports) != 5 { // app, database, Keycloak, Mailpit, Adminer
		t.Errorf("found %d published ports in compose.dev.yaml, want 5: %q", len(ports), ports)
	}
	for _, port := range ports {
		if !strings.HasPrefix(port[1], "127.0.0.1:") && !strings.HasPrefix(port[1], "${DEV_ADDRESS:-127.0.0.1}:") {
			t.Errorf("compose.dev.yaml publishes %q to the whole network", port[1])
		}
	}
	makefile, err := os.ReadFile(makefilePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"APP_ADDR=$(or $(DEV_ADDRESS),127.0.0.1):8080 ", "-p 127.0.0.1:$(E2E_PORT):5432 "} {
		if !strings.Contains(string(makefile), line) {
			t.Errorf("the Makefile lacks %q", line)
		}
	}
}
