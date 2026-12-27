// The check itself: reading the rules from planning.md and comparing a plan with them.
package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// planningRules is what planning.md demands of a plan.
type planningRules struct {
	sections          []string // names of the mandatory sections in their order
	smallChangeMarker string   // start of the line that replaces them, including the colon
}

// sectionRulePattern matches a mandatory section in planning.md: "1. **Name** – content".
var sectionRulePattern = regexp.MustCompile(`^\d+\. \*\*([^*]+)\*\* – `)

// markerRulePattern matches the line for small changes in planning.md. It stands alone in
// backticks and ends with a placeholder for the reason.
var markerRulePattern = regexp.MustCompile("^`([^`:]+:) *<[^`>]+>`$")

// parsePlanningRules reads the mandatory sections and the marker from planning.md. Without
// either of them the file has a form the check does not know, and it must not judge.
func parsePlanningRules(text string) (planningRules, error) {
	var rules planningRules
	for _, line := range parseLines(text) {
		if line.isCode {
			continue
		}
		if match := sectionRulePattern.FindStringSubmatch(line.text); match != nil {
			rules.sections = append(rules.sections, strings.TrimSpace(match[1]))
		}
		if match := markerRulePattern.FindStringSubmatch(strings.TrimSpace(line.text)); match != nil {
			rules.smallChangeMarker = match[1]
		}
	}
	if len(rules.sections) == 0 {
		return planningRules{}, errors.New("no mandatory sections found")
	}
	if rules.smallChangeMarker == "" {
		return planningRules{}, errors.New("no line for small changes found")
	}
	return rules, nil
}

// checkPlan returns why the plan has to be sent back, or an empty string if it is fine.
func checkPlan(plan string, rules planningRules) string {
	lines := parseLines(plan)
	if isSmallChange(lines, rules.smallChangeMarker) {
		return ""
	}
	var missing, empty []string
	for _, section := range rules.sections {
		isFound, hasContent := findSection(lines, section)
		switch {
		case !isFound:
			missing = append(missing, section)
		case !hasContent:
			empty = append(empty, section)
		}
	}
	if len(missing) == 0 && len(empty) == 0 {
		return ""
	}

	var reason strings.Builder
	reason.WriteString("the plan is incomplete.")
	if len(missing) > 0 {
		fmt.Fprintf(&reason, " Missing sections: %s.", strings.Join(missing, ", "))
	}
	if len(empty) > 0 {
		fmt.Fprintf(&reason, " Empty sections: %s.", strings.Join(empty, ", "))
	}
	fmt.Fprintf(&reason, " Each needs a heading with exactly this name and some text; if one does not apply, say why in a sentence. "+
		"See %s. Only a small change as defined there may have the line \"%s <reason>\" instead.", rulesPath, rules.smallChangeMarker)
	return reason.String()
}

// ---------- Markdown ----------

// markdownLine is a line of a Markdown text with what the check needs to know about it.
type markdownLine struct {
	text         string
	isCode       bool // inside a fenced code block, or the fence itself
	isFence      bool
	headingLevel int // 1 to 6, 0 if the line is no heading
	headingText  string
}

// fencePattern matches the start or end of a fenced code block. Any indentation is fine,
// because code blocks also stand in list items.
var fencePattern = regexp.MustCompile("^\\s*(`{3,}|~{3,})(.*)$")

// headingPattern matches a heading with "#"; four spaces before it would make it code.
var headingPattern = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*)$`)

// parseLines splits a Markdown text into lines and marks code blocks and headings.
func parseLines(text string) []markdownLine {
	var lines []markdownLine
	openFence := "" // the fence of the current code block, empty outside
	for _, lineText := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := markdownLine{text: lineText, isCode: openFence != ""}
		if match := fencePattern.FindStringSubmatch(lineText); match != nil {
			fence, rest := match[1], match[2]
			switch {
			case openFence == "" && !strings.Contains(rest, "`"):
				openFence, line.isCode, line.isFence = fence, true, true
			// Only a fence of the same kind, at least as long and without a language, ends the block.
			case openFence != "" && strings.HasPrefix(fence, openFence) && strings.TrimSpace(rest) == "":
				openFence, line.isFence = "", true
			}
		}
		if match := headingPattern.FindStringSubmatch(lineText); match != nil && !line.isCode {
			line.headingLevel, line.headingText = len(match[1]), match[2]
		}
		lines = append(lines, line)
	}
	return lines
}

// headingNumberPattern matches what may stand before the name in a heading: a number
// ("2.", "2)") and characters for emphasis.
var headingNumberPattern = regexp.MustCompile("^[*_`]*(\\d+[.)]\\s*)?[*_`]*")

// findSection looks for the headings of a section and reports whether there is one and
// whether one of them has content.
func findSection(lines []markdownLine, section string) (isFound, hasContent bool) {
	for index, line := range lines {
		if line.headingLevel == 0 || !isHeadingOf(line.headingText, section) {
			continue
		}
		isFound = true
		for _, following := range lines[index+1:] {
			if following.headingLevel > 0 {
				if following.headingLevel <= line.headingLevel {
					break
				}
				continue // a heading below this one is no content, but the text after it is
			}
			if !following.isFence && hasLetterOrDigit(following.text) {
				return true, true
			}
		}
	}
	return isFound, false
}

// isHeadingOf reports whether a heading starts with the name of a section. More may follow
// ("Name (details)"), but not the rest of a longer word.
func isHeadingOf(headingText, section string) bool {
	name := strings.ToLower(headingText[len(headingNumberPattern.FindString(headingText)):])
	rest, isMatching := strings.CutPrefix(name, strings.ToLower(section))
	nextRune, _ := utf8.DecodeRuneInString(rest)
	return isMatching && !unicode.IsLetter(nextRune)
}

// emphasisRemover drops the Markdown characters that may surround the marker or the reason.
var emphasisRemover = strings.NewReplacer("*", "", "_", "", "`", "")

// isSmallChange reports whether a line outside of code blocks starts with the marker for
// small changes and gives a reason. A line whose reason starts with a placeholder only quotes
// the rule, even if text follows ("<reason> does not apply, because …").
func isSmallChange(lines []markdownLine, marker string) bool {
	for _, line := range lines {
		if line.isCode {
			continue
		}
		text := strings.TrimLeft(emphasisRemover.Replace(line.text), " \t->+#")
		reason, isMarked := strings.CutPrefix(strings.ToLower(text), strings.ToLower(marker))
		if !isMarked {
			continue
		}
		// Spaces, dashes and quotation marks before the reason do not matter.
		start := strings.IndexFunc(reason, func(character rune) bool { return character == '<' || isLetterOrDigit(character) })
		if start >= 0 && reason[start] != '<' {
			return true
		}
	}
	return false
}

// hasLetterOrDigit reports whether a line says anything; "---" and "…" do not.
func hasLetterOrDigit(text string) bool {
	return strings.ContainsFunc(text, isLetterOrDigit)
}

// isLetterOrDigit reports whether a character is part of a word or number.
func isLetterOrDigit(character rune) bool {
	return unicode.IsLetter(character) || unicode.IsDigit(character)
}
