// Unit tests for check-plan: the Markdown check with short rules made up for the test, the
// hook with files in a temporary folder, and the form of the real planning.md.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// testRulesText is a planning.md with three sections. The numbered list at the top and the
// code block must not count as sections.
const testRulesText = "# Planen\n\n1. Regeln lesen\n2. **Fett** ohne Strich\n\n```\n1. **Beispiel** – im Codeblock\n```\n\n" +
	"1. **Kontext** – Anlass\n2. **Nicht-Ziele** – was nicht\n3. **Prüfung** – Tests,\n   Wiki\n\n" +
	"Text mit `Kleine Änderung: <Grund>` mittendrin.\n\n`Kleine Änderung: <Grund>`\n"

// testRules is what testRulesText should be read as.
var testRules = planningRules{sections: []string{"Kontext", "Nicht-Ziele", "Prüfung"}, smallChangeMarker: "Kleine Änderung:"}

// ---------- Rules ----------

// TestParsePlanningRules checks which lines of planning.md count, and that a file in an
// unknown form is an error.
func TestParsePlanningRules(t *testing.T) {
	rules, err := parsePlanningRules(testRulesText)
	if err != nil || !slices.Equal(rules.sections, testRules.sections) || rules.smallChangeMarker != testRules.smallChangeMarker {
		t.Errorf("got %+v (%v), want %+v", rules, err, testRules)
	}
	for _, text := range []string{"", "# Planen\n\n`Kleine Änderung: <Grund>`\n", "1. **Kontext** – Anlass\n"} {
		if rules, err := parsePlanningRules(text); err == nil {
			t.Errorf("%q: want an error, got %+v", text, rules)
		}
	}
}

// TestRealPlanningRules reads the planning.md of the project: if its form changes, the hook
// would no longer find the sections and silently let every plan pass.
func TestRealPlanningRules(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", rulesPath))
	if err != nil {
		t.Fatal(err)
	}
	rules, err := parsePlanningRules(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.sections) != 10 {
		t.Errorf("want 10 sections, got %q", rules.sections)
	}
	if rules.smallChangeMarker != "Kleine Änderung:" {
		t.Errorf("unexpected marker %q", rules.smallChangeMarker)
	}
	markerCount := 0
	for _, line := range strings.Split(string(text), "\n") {
		if markerRulePattern.MatchString(line) {
			markerCount++
		}
	}
	if markerCount != 1 {
		t.Errorf("want 1 marker, got %d", markerCount)
	}
}

// ---------- Plan ----------

// TestCheckPlanAccepts checks plans that may pass.
func TestCheckPlanAccepts(t *testing.T) {
	cases := []struct{ name, plan string }{
		{"plain headings", "# Titel\n## Kontext\nText\n## Nicht-Ziele\nText\n## Prüfung\nText\n"},
		{"numbers, details, emphasis, case, levels",
			"# 1. Kontext\nText\n### 2) NICHT-ZIELE: keine\n- Text\n## **Prüfung** (Tests)\n1. Text\n"},
		{"more sections and windows line ends", "## Kontext\r\nText\r\n## Extra\r\n## Nicht-Ziele\r\nText\r\n## Prüfung\r\nText\r\n"},
		{"text below a subheading", "## Kontext\n### Anlass\nText\n## Nicht-Ziele\nText\n## Prüfung\nText\n"},
		{"code block as content", "## Kontext\n```sh\n# Kommentar\nmake lint\n```\n## Nicht-Ziele\nText\n## Prüfung\nText\n"},
		{"second heading with content", "## Kontext\n## Kontext\nText\n## Nicht-Ziele\nText\n## Prüfung\nText\n"},
		{"small change", "# Titel\n\nKleine Änderung: Tippfehler im Text\n"},
		{"small change in a list", "- `Kleine Änderung: Tippfehler`\n"},
		{"small change in bold", "> **Kleine Änderung:** Tippfehler in <title>\n"},
		{"small change as heading", "# Kleine Änderung: Tippfehler\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if reason := checkPlan(testCase.plan, testRules); reason != "" {
				t.Errorf("plan sent back: %s", reason)
			}
		})
	}
}

// TestCheckPlanRefuses checks plans that are sent back, and that the reason names the
// missing and the empty sections.
func TestCheckPlanRefuses(t *testing.T) {
	cases := []struct {
		name, plan string
		wantParts  []string
	}{
		{"nothing there", "# Titel\nText\n", []string{"Missing sections: Kontext, Nicht-Ziele, Prüfung."}},
		{"one missing", "## Kontext\nText\n## Prüfung\nText\n", []string{"Missing sections: Nicht-Ziele."}},
		{"longer word", "## Kontext\nText\n## Nicht-Ziele\nText\n## Prüfungen\nText\n", []string{"Missing sections: Prüfung."}},
		{"name not at the start", "## Der Kontext\nText\n## Nicht-Ziele\nText\n## Prüfung\nText\n", []string{"Missing sections: Kontext."}},
		{"heading in a code block", "## Kontext\nText\n````md\n```\n## Prüfung\nText\n```\n````\n## Nicht-Ziele\nText\n", []string{"Missing sections: Prüfung."}},
		{"heading without space", "## Kontext\nText\n## Nicht-Ziele\nText\n##Prüfung\nText\n", []string{"Missing sections: Prüfung."}},
		{"empty sections", "## Kontext\n\n## Nicht-Ziele\n---\n…\n## Prüfung\n### Tests\n```\n```\n",
			[]string{"Empty sections: Kontext, Nicht-Ziele, Prüfung."}},
		{"empty code block with language", "## Kontext\nText\n## Nicht-Ziele\n```go\n\n```\n## Prüfung\nText\n", []string{"Empty sections: Nicht-Ziele."}},
		{"indented heading", "## Kontext\nText\n## Nicht-Ziele\nText\n\n    ## Prüfung\nText\n", []string{"Missing sections: Prüfung."}},
		{"missing and empty", "## Kontext\nText\n# Prüfung\n", []string{"Missing sections: Nicht-Ziele.", "Empty sections: Prüfung."}},
		{"small change without reason", "Kleine Änderung:\n", []string{"Missing sections"}},
		{"small change with placeholder", "`Kleine Änderung: <Grund>`\n", []string{"Missing sections"}},
		{"rule quoted at the start of a line", "`Kleine Änderung: <Grund>` trifft nicht zu, weil es eine Migration gibt.\n", []string{"Missing sections"}},
		{"rule quoted in a list", "- `Kleine Änderung: <Grund>` trifft nicht zu, weil es eine Migration gibt.\n", []string{"Missing sections"}},
		{"small change in a code block", "```\nKleine Änderung: Tippfehler\n```\n", []string{"Missing sections"}},
		{"small change inside a sentence", "Das ist keine Kleine Änderung: Es gibt eine Migration.\n", []string{"Missing sections"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			reason := checkPlan(testCase.plan, testRules)
			for _, part := range append(testCase.wantParts, rulesPath, `"Kleine Änderung: <reason>"`) {
				if !strings.Contains(reason, part) {
					t.Errorf("reason %q does not contain %q", reason, part)
				}
			}
		})
	}
}

// ---------- Hook ----------

// writeTestFile creates a file in a temporary folder and returns its path.
func writeTestFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.md")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunHook checks the decisions: no output for a good plan, "deny" for an incomplete
// one, whether the plan comes directly or from its file.
func TestRunHook(t *testing.T) {
	const completePlan = "## Kontext\nText\n## Nicht-Ziele\nText\n## Prüfung\nText\n"
	planningRulesPath := writeTestFile(t, testRulesText)
	planInput := func(plan, planFilePath string) string {
		return `{"tool_name":"ExitPlanMode","tool_input":{"plan":` + strconv.Quote(plan) + `,"planFilePath":` + strconv.Quote(planFilePath) + `}}`
	}
	cases := []struct {
		name, input string
		isDenied    bool
	}{
		{"complete plan", planInput(completePlan, ""), false},
		{"incomplete plan", planInput("## Kontext\nText\n", ""), true},
		{"complete plan from file", planInput("", writeTestFile(t, completePlan)), false},
		{"incomplete plan from file", planInput(" \n", writeTestFile(t, "Text")), true},
		{"plan before file", planInput(completePlan, "/does/not/exist.md"), false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output strings.Builder
			if err := runHook(strings.NewReader(testCase.input), &output, planningRulesPath); err != nil {
				t.Fatal(err)
			}
			if !testCase.isDenied {
				if output.Len() > 0 {
					t.Errorf("unexpected output %q", output.String())
				}
				return
			}
			// Decoded without the types of the program, so that a wrong field name shows up.
			var answer map[string]map[string]string
			if err := json.Unmarshal([]byte(output.String()), &answer); err != nil {
				t.Fatalf("output %q: %v", output.String(), err)
			}
			decision := answer["hookSpecificOutput"]
			if decision["hookEventName"] != "PreToolUse" || decision["permissionDecision"] != "deny" ||
				!strings.Contains(decision["permissionDecisionReason"], "Missing sections") {
				t.Errorf("unexpected decision %q", decision)
			}
		})
	}
}

// TestRunHookCannotCheck checks that a broken input or rule file is an error without a
// decision, so that it never blocks.
func TestRunHookCannotCheck(t *testing.T) {
	const incompletePlan = `{"tool_input":{"plan":"Text"}}`
	planningRulesPath := writeTestFile(t, testRulesText)
	cases := []struct{ name, input, planningRulesPath string }{
		{"no input", "", planningRulesPath},
		{"broken JSON", `{"tool_input":`, planningRulesPath},
		{"no plan", `{"tool_input":{"plan":""}}`, planningRulesPath},
		{"missing plan file", `{"tool_input":{"planFilePath":"/does/not/exist.md"}}`, planningRulesPath},
		{"empty plan file", `{"tool_input":{"planFilePath":` + strconv.Quote(writeTestFile(t, "\n")) + `}}`, planningRulesPath},
		{"missing rules", incompletePlan, "/does/not/exist.md"},
		{"rules without sections", incompletePlan, writeTestFile(t, "# Planen\n")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output strings.Builder
			if err := runHook(strings.NewReader(testCase.input), &output, testCase.planningRulesPath); err == nil || output.Len() > 0 {
				t.Errorf("want an error and no output, got %v and %q", err, output.String())
			}
		})
	}
}
