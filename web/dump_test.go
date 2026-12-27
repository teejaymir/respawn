package web

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// dumpExample is test data with everything dumpTemplateData has to handle.
type dumpExample struct {
	Title    string
	Count    int
	When     time.Time
	Tags     []string
	Scores   map[string]int
	Child    *dumpExample
	Callback func()
	hidden   string
	dumpEmbedded
}

// dumpEmbedded is embedded unexported; its exported field is promoted and reachable.
type dumpEmbedded struct {
	Promoted string
}

// Summary is a method a template can call without arguments.
func (example dumpExample) Summary() string { return "summary of " + example.Title }

// Checked returns a value and an error – also callable from a template.
func (example *dumpExample) Checked() (string, error) { return "checked " + example.Title, nil }

// Failing returns an error.
func (example dumpExample) Failing() (int, error) { return 0, errors.New("failing") }

// WithArgument needs an argument – a template cannot call it without one, so the dump skips it.
func (example dumpExample) WithArgument(word string) string { return "argument " + word }

// TestDumpTemplateData checks that the dump contains exported and promoted fields, map
// entries, list elements and method results, and leaves out unexported fields and methods
// with arguments. Cycles end with "(see above)".
func TestDumpTemplateData(t *testing.T) {
	example := &dumpExample{Title: "Alpha", Count: 3, When: time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC),
		Tags: []string{"x", "y"}, Scores: map[string]int{"b": 2, "a": 1}, hidden: "secret-field",
		dumpEmbedded: dumpEmbedded{Promoted: "promoted-value"}}
	example.Child = example // cycle

	dump := dumpTemplateData(example)
	for _, want := range []string{`"Alpha"`, "Count:", "2026-12-01 18:00:00", `[]string ["x" "y"]`, "[a]", "[b]",
		`"promoted-value"`, `"summary of Alpha"`, `"checked Alpha"`, "Failing():", "(see above)", "(func)"} {
		if !strings.Contains(dump, want) {
			t.Errorf("dump lacks %q:\n%s", want, dump)
		}
	}
	for _, unwanted := range []string{"secret-field", "argument"} {
		if strings.Contains(dump, unwanted) {
			t.Errorf("dump contains %q:\n%s", unwanted, dump)
		}
	}
	if strings.Index(dump, "[a]") > strings.Index(dump, "[b]") {
		t.Errorf("map entries not sorted:\n%s", dump)
	}
	if dumpTemplateData(nil) != "nil\n" {
		t.Errorf("dump of nil = %q", dumpTemplateData(nil))
	}
}
