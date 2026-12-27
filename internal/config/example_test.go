package config

import (
	"os"
	"regexp"
	"testing"
)

const (
	exampleComposePath     = "../../deploy/compose.example.yaml"
	exampleEnvironmentPath = "../../deploy/.env.example"
)

var (
	commentLine = regexp.MustCompile(`(?m)^\s*#.*$`)
	// variableUse matches a variable in a compose file, "$NAME" or "${NAME…"; "$$" is an escaped dollar sign.
	variableUse = regexp.MustCompile(`(\$+)\{?(\w+)`)
	// activeLine matches a line of .env that sets a variable, also to nothing.
	activeLine = regexp.MustCompile(`(?m)^(\w+)=`)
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
