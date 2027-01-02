// Command check-docs-anchors checks the anchors of the links in README.md, CLAUDE.md, SECURITY.md, the rules and
// agents for Claude Code (.claude/rules, .claude/agents) and the wiki (docs/**/*.md): for
// [text](#section) and [text](page.md#section) the target page must have a heading whose anchor is
// "section". scripts/check-docs-links.sh calls it after checking that
// the linked files exist, so make lint covers both.
//
// Anchors are formed the way Gitea (and GitHub) render them – checked against the renderer of
// Gitea: the heading text in lower case, every character that is not a letter, digit, mark,
// underscore, hyphen or space dropped, every space turned into a hyphen. Umlauts stay
// ("Event löschen" becomes "event-löschen").
//
// Skipped like in check-docs-links.sh: external links, code blocks (``` and ~~~) and inline
// code. Links to files that do not exist are left to check-docs-links.sh.
//
// Output per broken anchor: file:line: target. Exit code 1 if there are any.
// Usage (from the project directory): go run ./scripts/check-docs-anchors
package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// headingPattern matches an ATX heading ("## Title") and captures its text.
var headingPattern = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+(.*?)[ \t]*#*[ \t]*$`)

// linkTargetPattern matches the target of a Markdown link or image: ](target) – like the
// grep in check-docs-links.sh.
var linkTargetPattern = regexp.MustCompile(`\]\(([^)]+)\)`)

// inlineLinkPattern matches a link or image inside a heading, so its anchor is formed from
// the visible text only.
var inlineLinkPattern = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)

// inlineCodePattern matches inline code (`…`), which never holds real links.
var inlineCodePattern = regexp.MustCompile("`[^`]*`")

// codeFencePattern matches the line that opens or closes a code block.
var codeFencePattern = regexp.MustCompile("^[ \t]*(```|~~~)")

// markdownLine is one line of a Markdown file outside code blocks, with its line number.
type markdownLine struct {
	number int
	text   string
}

func main() {
	markdownFiles, err := listMarkdownFiles()
	if err != nil {
		fmt.Fprintln(os.Stderr, "check-docs-anchors:", err)
		os.Exit(2)
	}

	// 1. Collect the anchors of every page once
	anchorsByFile := map[string]map[string]bool{}
	linesByFile := map[string][]markdownLine{}
	for _, markdownFile := range markdownFiles {
		lines, err := readLinesOutsideCode(markdownFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, "check-docs-anchors:", err)
			os.Exit(2)
		}
		linesByFile[markdownFile] = lines
		anchorsByFile[markdownFile] = collectHeadingAnchors(lines)
	}

	// 2. Check every link with an anchor against the anchors of its target page
	brokenAnchorCount := 0
	for _, markdownFile := range markdownFiles {
		for _, line := range linesByFile[markdownFile] {
			for _, target := range findLinkTargets(line.text) {
				if !isAnchorValid(markdownFile, target, anchorsByFile) {
					fmt.Printf("%s:%d: %s\n", markdownFile, line.number, target)
					brokenAnchorCount++
				}
			}
		}
	}
	if brokenAnchorCount > 0 {
		fmt.Fprintf(os.Stderr, "%d broken anchor(s)\n", brokenAnchorCount)
		os.Exit(1)
	}
	fmt.Println("all anchors ok")
}

// listMarkdownFiles returns README.md, CLAUDE.md, SECURITY.md and every Markdown file below the folders of
// the wiki and of the rules for Claude Code, sorted per folder – the same files as
// check-docs-links.sh.
func listMarkdownFiles() ([]string, error) {
	markdownFiles := []string{"README.md", "CLAUDE.md", "SECURITY.md"}
	for _, folder := range []string{".claude/rules", ".claude/agents", "docs"} {
		err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && strings.HasSuffix(path, ".md") {
				markdownFiles = append(markdownFiles, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return markdownFiles, nil
}

// readLinesOutsideCode reads a Markdown file and returns its lines outside code blocks.
func readLinesOutsideCode(markdownFile string) ([]markdownLine, error) {
	file, err := os.Open(markdownFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var lines []markdownLine
	isInCodeBlock := false
	scanner := bufio.NewScanner(file)
	for lineNumber := 1; scanner.Scan(); lineNumber++ {
		text := scanner.Text()
		if codeFencePattern.MatchString(text) {
			isInCodeBlock = !isInCodeBlock
			continue
		}
		if !isInCodeBlock {
			lines = append(lines, markdownLine{number: lineNumber, text: text})
		}
	}
	return lines, scanner.Err()
}

// collectHeadingAnchors returns the anchors of all headings of a page. A repeated heading also
// counts with the suffix -1, -2 … as GitHub numbers it; Gitea gives it the same anchor again,
// so a link without suffix reaches the first one on both.
func collectHeadingAnchors(lines []markdownLine) map[string]bool {
	anchors := map[string]bool{}
	timesSeen := map[string]int{}
	for _, line := range lines {
		match := headingPattern.FindStringSubmatch(line.text)
		if match == nil {
			continue
		}
		anchor := anchorOfHeading(match[1])
		if count := timesSeen[anchor]; count > 0 {
			anchors[anchor+"-"+strconv.Itoa(count)] = true
		} else {
			anchors[anchor] = true
		}
		timesSeen[anchor]++
	}
	return anchors
}

// anchorOfHeading forms the anchor of a heading text the way Gitea and GitHub do: links
// reduced to their text, lower case, only letters, digits, marks, underscores, hyphens and
// spaces kept, spaces turned into hyphens (several spaces into several hyphens).
func anchorOfHeading(headingText string) string {
	visibleText := inlineLinkPattern.ReplaceAllString(headingText, "$1")
	var anchor strings.Builder
	for _, character := range strings.ToLower(visibleText) {
		switch {
		case character == ' ':
			anchor.WriteRune('-')
		case character == '-' || character == '_' ||
			unicode.IsLetter(character) || unicode.IsDigit(character) || unicode.IsMark(character):
			anchor.WriteRune(character)
		}
	}
	return anchor.String()
}

// findLinkTargets returns the targets of all links in a line, inline code removed.
func findLinkTargets(lineText string) []string {
	lineText = inlineCodePattern.ReplaceAllString(lineText, "")
	var targets []string
	for _, match := range linkTargetPattern.FindAllStringSubmatch(lineText, -1) {
		target := strings.Fields(match[1]) // cut off an optional "title"
		if len(target) > 0 {
			targets = append(targets, strings.TrimSuffix(strings.TrimPrefix(target[0], "<"), ">"))
		}
	}
	return targets
}

// isAnchorValid reports whether the anchor of a link target exists on its page. Targets
// without an anchor, external links, links to other files than Markdown pages and links to
// pages that do not exist (reported by check-docs-links.sh) count as valid here.
func isAnchorValid(markdownFile, target string, anchorsByFile map[string]map[string]bool) bool {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
		return true
	}
	path, encodedAnchor, hasAnchor := strings.Cut(target, "#")
	if !hasAnchor || encodedAnchor == "" {
		return true
	}
	targetFile := markdownFile
	if path != "" {
		if !strings.HasSuffix(path, ".md") {
			return true
		}
		targetFile = filepath.Clean(filepath.Join(filepath.Dir(markdownFile), path))
	}
	anchors, isKnownPage := anchorsByFile[targetFile]
	if !isKnownPage {
		return true
	}
	anchor, err := url.PathUnescape(encodedAnchor)
	if err != nil {
		return false
	}
	return anchors[anchor]
}
