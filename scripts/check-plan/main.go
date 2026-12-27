// Command check-plan is a Claude Code hook (PreToolUse, matcher ExitPlanMode): it sends a
// plan back if one of the mandatory sections is missing or empty. .claude/settings.json
// registers it, .claude/rules/planning.md explains it.
//
// planning.md is also the only source of the sections and of the line that marks a small
// change: the check reads both from there, so that rule and check cannot drift apart
// (and because German text does not belong in Go code).
//
// Input: the JSON of the hook on stdin. The plan is in tool_input.plan or, if that is
// empty, in the file tool_input.planFilePath.
//
// Result:
//   - plan complete or small change: exit code 0, no output;
//   - sections missing or empty: exit code 0 and a "deny" decision as JSON on stdout,
//     whose reason Claude reads. The other way to block, exit code 2, does not work here:
//     "go run" turns every exit code of the program other than 0 into 1;
//   - the check itself cannot work (no plan, broken JSON, planning.md missing or in an
//     unknown form): warning on stderr and exit code 1, which does not block. A broken
//     check must never lock the session into plan mode.
//
// Usage, from the project folder: go run ./scripts/check-plan < hook-input.json
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// rulesPath is the file with the mandatory sections, relative to the project folder.
const rulesPath = ".claude/rules/planning.md"

// hookInput is the part of the hook input that the check needs.
type hookInput struct {
	ToolInput struct {
		Plan         string `json:"plan"`
		PlanFilePath string `json:"planFilePath"`
	} `json:"tool_input"`
}

// hookOutput is the answer of a PreToolUse hook that decides about the tool call.
type hookOutput struct {
	Decision hookDecision `json:"hookSpecificOutput"`
}

// hookDecision is the decision inside hookOutput; the field names are given by Claude Code.
type hookDecision struct {
	HookEventName            string `json:"hookEventName"`
	PermissionDecision       string `json:"permissionDecision"`
	PermissionDecisionReason string `json:"permissionDecisionReason"`
}

func main() {
	if err := runHook(os.Stdin, os.Stdout, rulesPath); err != nil {
		fmt.Fprintln(os.Stderr, "check-plan: plan not checked:", err)
		os.Exit(1)
	}
}

// runHook reads the hook input, checks the plan and writes a decision if the plan has to
// be sent back. An error means that the plan could not be checked.
func runHook(input io.Reader, output io.Writer, planningRulesPath string) error {
	plan, err := readPlan(input)
	if err != nil {
		return err
	}
	rulesText, err := os.ReadFile(planningRulesPath)
	if err != nil {
		return fmt.Errorf("reading the planning rules: %w", err)
	}
	rules, err := parsePlanningRules(string(rulesText))
	if err != nil {
		return fmt.Errorf("%s: %w", planningRulesPath, err)
	}

	reason := checkPlan(plan, rules)
	if reason == "" {
		return nil
	}
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(hookOutput{Decision: hookDecision{
		HookEventName:            "PreToolUse",
		PermissionDecision:       "deny",
		PermissionDecisionReason: reason,
	}})
}

// readPlan returns the plan from the hook input or from the file named there.
func readPlan(input io.Reader) (string, error) {
	var call hookInput
	if err := json.NewDecoder(input).Decode(&call); err != nil {
		return "", fmt.Errorf("reading the hook input: %w", err)
	}
	plan := call.ToolInput.Plan
	if strings.TrimSpace(plan) == "" && call.ToolInput.PlanFilePath != "" {
		content, err := os.ReadFile(call.ToolInput.PlanFilePath)
		if err != nil {
			return "", fmt.Errorf("reading the plan file: %w", err)
		}
		plan = string(content)
	}
	if strings.TrimSpace(plan) == "" {
		return "", errors.New("the hook input has no plan")
	}
	return plan, nil
}
