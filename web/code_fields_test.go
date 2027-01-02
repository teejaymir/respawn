package web

import (
	"regexp"
	"strings"
	"testing"
)

var inputPattern = regexp.MustCompile(`(?s)<input\b[^>]*>`)

// TestCodeFieldsAreRecognisable checks that password managers find the fields for one-time codes. autocomplete="one-time-code" is not enough: In Firefox
// input.autocomplete is empty for it, and Bitwarden (2026.11.3) reads that. It then looks for known names, among them these two in the id, and it
// leaves out fields that say "recovery" or "backup" anywhere. A plain "code" got no suggestion. The test only sees fields that have the autocomplete value,
// and not their labels and hints, where Bitwarden looks for those two words as well.
func TestCodeFieldsAreRecognisable(t *testing.T) {
	checkedFields := 0
	for name, markup := range flattenTemplates(t) {
		for _, tag := range inputPattern.FindAllString(markup, -1) {
			attributes := readAttributes(tag)
			if attributes["autocomplete"] != "one-time-code" {
				continue
			}
			checkedFields++
			if id := attributes["id"]; !strings.Contains(id, "one-time-code") && !strings.Contains(id, "second-factor") {
				t.Errorf(`%s: the id of %s needs "one-time-code" or "second-factor", otherwise Bitwarden does not recognise the field in Firefox`, name, tag)
			}
			for _, excluded := range []string{"recovery", "backup"} {
				if strings.Contains(strings.ToLower(tag), excluded) {
					t.Errorf("%s: %s contains %q, Bitwarden leaves out such fields", name, tag, excluded)
				}
			}
		}
	}
	if checkedFields == 0 {
		t.Error("no field for a code found")
	}
}
