// Command check-docs-names reports names of functions and types in the wiki (docs/) and in the rules for
// Claude Code (.claude/rules) that the code does not have (part of make lint). A renamed or deleted
// function otherwise stays in the documentation, and whoever follows it looks for something that is gone.
//
// What counts as a name is described at findNames, what counts as existing at collectCodeNames.
// Abbreviations and examples stand in exceptions.txt next to this file, one per line with the reason
// after " # ". An exception nobody needs any more is an error as well.
//
// Output per unknown name: file:line: name. Exit code 1 if there are any, 2 if the check could not run.
// Usage (from the project directory): go run ./scripts/check-docs-names
package main

import (
	"fmt"
	"os"
	"slices"
)

// exceptionsPath is the list of names that need no counterpart in the code.
const exceptionsPath = "scripts/check-docs-names/exceptions.txt"

// documentFolders hold the pages that are checked.
var documentFolders = []string{"docs", ".claude/rules"}

func main() {
	problems, err := checkProject()
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-docs-names:", err)
		os.Exit(2)
	}
	for _, problem := range problems {
		fmt.Println(problem)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr, "%d problem(s) with names in the documentation\n", len(problems))
		os.Exit(1)
	}
	fmt.Println("all names in the documentation exist")
}

// checkProject compares the documentation with the code of the working directory.
func checkProject() ([]string, error) {
	codeNames, err := collectCodeNames(".")
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(exceptionsPath)
	if err != nil {
		return nil, err
	}
	exceptions, err := parseExceptions(string(content))
	if err != nil {
		return nil, err
	}
	var mentions []mention
	for _, folder := range documentFolders {
		found, err := collectMentions(folder)
		if err != nil {
			return nil, err
		}
		mentions = append(mentions, found...)
	}
	return compare(mentions, codeNames, exceptions), nil
}

// compare returns a line per mentioned name the code does not have, and per superfluous exception.
func compare(mentions []mention, codeNames, exceptions map[string]bool) []string {
	var problems []string
	usedExceptions := map[string]bool{}
	for _, mention := range mentions {
		switch {
		case codeNames[mention.name]:
		case exceptions[mention.name]:
			usedExceptions[mention.name] = true
		default:
			problems = append(problems, fmt.Sprintf("%s:%d: %s does not exist in the code", mention.path, mention.line, mention.name))
		}
	}
	var superfluous []string
	for name := range exceptions {
		if !usedExceptions[name] {
			superfluous = append(superfluous, fmt.Sprintf("%s: %s is superfluous, remove it", exceptionsPath, name))
		}
	}
	slices.Sort(superfluous)
	return append(problems, superfluous...)
}
