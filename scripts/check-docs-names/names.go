// Collecting names: from the pages on one side, from the code on the other.
package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ---------- Documentation ----------

// mention is a name in a page.
type mention struct {
	path string
	line int
	name string
}

// codeFencePattern matches the line that opens or closes a code block.
var codeFencePattern = regexp.MustCompile("^[ \t]*(```|~~~)")

// inlineCodePattern matches inline code and captures its content.
var inlineCodePattern = regexp.MustCompile("`([^`]+)`")

// identifierPattern matches everything that is written like a name in Go or JavaScript. The characters
// around it are looked at separately (isPartOfOther).
var identifierPattern = regexp.MustCompile(`[\p{L}_][\p{L}0-9_]*`)

// camelCasePattern matches a lower-case letter that is followed by an upper-case letter, directly or after
// digits, inside a name. Names of environment variables ("E2E_PORT") have no lower-case letter.
var camelCasePattern = regexp.MustCompile(`[a-z][0-9]*[A-Z]`)

// collectMentions returns the names in all pages below a folder.
func collectMentions(folder string) ([]mention, error) {
	var mentions []mention
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		mentions = append(mentions, findMentions(path, string(content))...)
		return nil
	})
	return mentions, err
}

// findMentions returns the names in the inline code of a page; code blocks hold examples.
func findMentions(path, content string) []mention {
	var mentions []mention
	isInCodeBlock := false
	for index, line := range strings.Split(content, "\n") {
		if codeFencePattern.MatchString(line) {
			isInCodeBlock = !isInCodeBlock
			continue
		}
		if isInCodeBlock {
			continue
		}
		for _, match := range inlineCodePattern.FindAllStringSubmatch(line, -1) {
			for _, name := range findNames(match[1]) {
				mentions = append(mentions, mention{path: path, line: index + 1, name: name})
			}
		}
	}
	return mentions
}

// findNames returns the names of functions and types in one piece of inline code. Only a word with an
// inner capital letter counts ("loadMember", "SyncUsagesInTx"): a single word such as "Store" or "Create"
// exists somewhere in every project, so checking it would prove nothing. Addresses, file names and
// shortened names ("TestBunkerWeb…") are left out.
func findNames(inlineCode string) []string {
	var names []string
	for _, position := range identifierPattern.FindAllStringIndex(inlineCode, -1) {
		name := inlineCode[position[0]:position[1]]
		if camelCasePattern.MatchString(name) && !isPartOfOther(inlineCode[:position[0]], inlineCode[position[1]:]) {
			names = append(names, name)
		}
	}
	return names
}

// isPartOfOther reports whether the text around a word makes it something else than a name: part of an
// address or a file path, an attribute or option with hyphens, a file name or a shortened name.
func isPartOfOther(before, after string) bool {
	for _, prefix := range []string{"/", "-", "…", "%", "$"} {
		if strings.HasSuffix(before, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"/", "-", "…", "*"} {
		if strings.HasPrefix(after, suffix) {
			return true
		}
	}
	return false
}

// ---------- Code ----------

// skippedFolders hold no code of this project.
var skippedFolders = map[string]bool{".git": true, ".claude": true, "docs": true, "graphify-out": true, "data": true, "tmp": true, "check-docs-names": true}

// collectCodeNames returns every name the Go and JavaScript files below a folder declare or use. Used
// names count too, because the pages also mention pgx or the standard library ("BeginFunc"). Comments do
// not count: a comment about a deleted function must not keep it alive.
func collectCodeNames(root string) (map[string]bool, error) {
	names := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skippedFolders[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		isJavaScript := strings.HasSuffix(path, ".js")
		if !isJavaScript && !strings.HasSuffix(path, ".go") {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if isJavaScript {
			addJavaScriptNames(names, string(content))
		} else {
			addGoNames(names, content)
		}
		return nil
	})
	return names, err
}

// addGoNames adds the identifiers of a Go file, and strings that are nothing but a name: the functions of
// the templates are registered that way ("staticURL").
func addGoNames(names map[string]bool, content []byte) {
	var tokens scanner.Scanner
	files := token.NewFileSet()
	tokens.Init(files.AddFile("", files.Base(), len(content)), content, nil, 0)
	for {
		_, kind, literal := tokens.Scan()
		switch kind {
		case token.EOF:
			return
		case token.IDENT:
			names[literal] = true
		case token.STRING:
			if text := strings.Trim(literal, "\"`"); identifierPattern.FindString(text) == text {
				names[text] = true
			}
		}
	}
}

// javaScriptCommentPattern matches a line that is only a comment, and block comments.
var javaScriptCommentPattern = regexp.MustCompile(`(?m)^\s*//.*$|(?s:/\*.*?\*/)`)

// addJavaScriptNames adds all words of a JavaScript file outside of comments.
func addJavaScriptNames(names map[string]bool, content string) {
	for _, name := range identifierPattern.FindAllString(javaScriptCommentPattern.ReplaceAllString(content, ""), -1) {
		names[name] = true
	}
}

// ---------- Exceptions ----------

// parseExceptions reads exceptions.txt: a name and the reason per line. Empty lines and lines starting
// with "#" are skipped; a missing reason or a repeated name is an error.
func parseExceptions(content string) (map[string]bool, error) {
	exceptions := map[string]bool{}
	for index, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, reason, hasReason := strings.Cut(line, " # ")
		name = strings.TrimSpace(name)
		if !hasReason || strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("line %d of the exceptions: %q needs a reason after \" # \"", index+1, name)
		}
		if exceptions[name] {
			return nil, fmt.Errorf("line %d of the exceptions: %q stands there twice", index+1, name)
		}
		exceptions[name] = true
	}
	return exceptions, nil
}
