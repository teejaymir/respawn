// Command check-architecture checks that the Go code keeps to the layers handler →
// service → store (part of make lint). The rules and the reasons behind them are in
// .claude/rules/architecture.md.
//
// Known violations are listed in exceptions.txt, and the list only gets shorter: an entry
// without a violation is an error as well.
// That new entries are up to the user is an agreement, not a check – the program accepts
// any entry that matches a violation, so the review has to look at changes of the list.
//
// What it checks, in the Go files below internal/, web/ and cmd/ without unit tests and
// without the fake servers (folders whose name ends in "test"):
//   - handler-store: a …Handler struct holds a store or the connection pool;
//   - handler-store-access: a handler reaches for the store of another type;
//   - store-accessor: a method hands out a store;
//   - request-in-core: a store or service knows the HTTP request or the answer helpers;
//   - sql-outside-store: SQL is run in a file that is not a store file;
//   - file-length, function-length: a file or function is too long.
//
// The first five rules only apply to internal/. The check reads the syntax of one file at
// a time and knows no types: it goes by the names of types and by the imports of the file.
// rules.go holds the rules, exceptions.go the comparison with the list.
//
// Exit codes: 0 everything fine, 1 violations or a wrong list, 2 a file cannot be read.
// Usage: go run ./scripts/check-architecture [-list]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// exceptionsPath is the list of the known violations, relative to the project folder.
const exceptionsPath = "scripts/check-architecture/exceptions.txt"

// checkedRoots are the folders with the code of the application.
var checkedRoots = []string{"internal", "web", "cmd"}

func main() {
	isListing := flag.Bool("list", false, "print all current violations in the format of exceptions.txt and exit with 0")
	flag.Parse()

	projectFiles := os.DirFS(".")
	violations, err := collectViolations(projectFiles)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *isListing {
		fmt.Print(formatAsExceptions(violations))
		return
	}

	list, err := fs.ReadFile(projectFiles, exceptionsPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	exceptions, problems := parseExceptions(string(list))
	problems = append(problems, compareWithExceptions(violations, exceptions)...)
	for _, found := range problems {
		fmt.Println(found)
	}
	if len(problems) > 0 {
		fmt.Printf("%d problem(s) with the architecture (see .claude/rules/architecture.md)\n", len(problems))
		os.Exit(1)
	}
	fmt.Println(summarize(exceptions))
}

// collectViolations checks all Go files below checkedRoots and returns the violations in
// the order of the files. Files that cannot be read or parsed are reported together.
func collectViolations(projectFiles fs.FS) ([]violation, error) {
	var violations []violation
	var unreadable []error
	for _, root := range checkedRoots {
		err := fs.WalkDir(projectFiles, root, func(filePath string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if isSkippedDirectory(filePath) {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(filePath, ".go") || strings.HasSuffix(filePath, "_test.go") {
				return nil
			}
			content, err := fs.ReadFile(projectFiles, filePath)
			if err != nil {
				return err
			}
			found, err := checkFile(filePath, string(content))
			if err != nil {
				unreadable = append(unreadable, err)
			}
			violations = append(violations, found...)
			return nil
		})
		if err != nil {
			unreadable = append(unreadable, err)
		}
	}
	return violations, errors.Join(unreadable...)
}

// isSkippedDirectory reports whether a folder holds no code of the application: hidden
// folders and the fake servers for tests (discordtest, mailtest …).
func isSkippedDirectory(directoryPath string) bool {
	name := path.Base(directoryPath)
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, "test")
}

// summarize returns the line for a successful run: the number of exceptions left, in total
// and per rule. It is the progress counter of the rebuild.
func summarize(exceptions []exception) string {
	countByRule := map[string]int{}
	for _, entry := range exceptions {
		countByRule[entry.rule]++
	}
	var counts []string
	for _, rule := range slices.Concat(layerRules, lengthRules) {
		counts = append(counts, fmt.Sprintf("%s %d", rule, countByRule[rule]))
	}
	return fmt.Sprintf("architecture is fine, %d exception(s) left: %s", len(exceptions), strings.Join(counts, ", "))
}
