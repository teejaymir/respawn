// Command check-language reports German text outside web/templates/ (part of
// make lint). The project rule: code, comments and log messages are English,
// German UI texts live only in web/templates/ (see CLAUDE.md, "Sprache").
//
// What it checks:
//   - comments in Go, JavaScript, CSS, SQL, shell, Makefile, YAML, TOML, Dockerfile
//     and Python – text in quotes ("…", „…“) is skipped, because comments may quote
//     German UI texts;
//   - string literals in Go (not in unit tests) and JavaScript (also template
//     literals), content strings in CSS and quoted strings in shell and Python
//     scripts (echo texts, error messages, ${VAR:?message}).
//
// Exceptions (may stay German): test/e2e, internal/sampledata (strings only),
// unit test strings (they compare German UI output), the wiki, README and CLAUDE.md,
// strings in SQL (seed content of the migrations) and strings in
// scripts/docs-screenshots.sh (sample content for the wiki screenshots). Menu paths
// like "Admin → Rollen & Rechte", the menu "Mein Konto" and file paths count as
// references to the German UI, not as German text.
//
// German is detected by umlauts/ß, German quotation marks, common German words
// (also lower-case verbs and nouns like "lesen", "vergeben"), German abbreviations
// ("z. B.") and typical German suffixes ("-ung", "-keit"); comments need two such
// words, strings one. Go and JavaScript strings also count as German if they are a
// capitalized phrase with a space, which there is almost always UI text (not in
// scripts, where English messages like "Build finished" are common).
// Usage: go run ./scripts/check-language
package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// germanWordPattern matches typical German words that do not occur in English text:
// function words, then verbs and nouns that show up in error messages, log keys and
// UI texts written in lower case ("pool erstellen", "kurzadresse vergeben").
var germanWordPattern = regexp.MustCompile(`(?i)\b(` +
	// Function words.
	`der|die|das|dem|den|des|und|nicht|ist|sind|wird|werden|wurde|mit|für|auf|bei|nach|wenn|weil|dass|` +
	`ein|eine|einen|einem|einer|kein|keine|nur|auch|noch|schon|zum|zur|vom|beim|über|oder|sonst|damit|` +
	`statt|sich|bitte|gibt|hier|alle|neue?[nrs]?|als|ohne|durch|zwischen|bereits|jetzt|doppelt|voll|leer|` +
	`kleiner|letzter|letzte|aktiver|ungültig|falsch|erneut|einzeilig|mittig|rechts|` +
	// Verbs and participles.
	`angeben|gespeichert|gelöscht|anlegen|löschen|speichern|ändern|zurück|weiter|lesen|schreiben|` +
	`erstellen|erstellt|vergeben|fehlt|fehlen|fehlgeschlagen|gesperrt|begonnen|definiert|abgeschlossen|` +
	`macht|erlaubt|laden|geladen|senden|gesendet|starten|gestartet|beenden|suchen|finden|gefunden|prüfen|geprüft|` +
	`bearbeiten|verwalten|entfernen|hinzufügen|abbrechen|aktualisieren|hochladen|verknüpfen|verknüpft|` +
	// Nouns.
	`fehler|hinweis|zusatz|tabellen|stufen|bild|bilder|konto|konten|testkonto|rolle|rollen|recht|rechte|schicht|dauer|einrichtung|` +
	`einstellungen|kurzadresse|nutzer|teilnehmer|turnier|sitzplan|datei|dateien|seite|passwort|` +
	`teil|systemrolle|linktext|fetter|kursiver|durchgestrichen` +
	`)\b`)

// germanAbbreviationPattern matches common German abbreviations ("z. B.", "bzw.", "ggf.").
var germanAbbreviationPattern = regexp.MustCompile(`\bz\. ?B\.|\b(bzw|usw|ggf|evtl|inkl|vgl)\.`)

// germanSuffixPattern matches words with suffixes that are typical for German nouns
// and adjectives ("Belegung", "Sicherheit", "Möglichkeit", "freundlich"). At least
// four letters before "ung" keep English words like "strung" out.
var germanSuffixPattern = regexp.MustCompile(`(?i)\b(\p{L}{4,}ung(en)?|\p{L}{3,}(heit|keit|schaft)(en)?|\p{L}{3,}lich(e|en|er|es)?)\b`)

// germanCharacterPattern matches umlauts, ß and German quotation marks.
var germanCharacterPattern = regexp.MustCompile(`[äöüÄÖÜß„“]`)

// quotedPattern matches quoted parts that comments may contain (UI texts).
var quotedPattern = regexp.MustCompile(`"[^"]*"|„[^“]*“|'[^']*'|` + "`[^`]*`")

// capitalizedPhrasePattern matches a phrase like "News verwalten": an upper-case
// first letter, then letters and at least one space.
var capitalizedPhrasePattern = regexp.MustCompile(`^[A-ZÄÖÜ][a-zäöüß]+ [\p{L} ,.!?–-]+$`)

// technicalStringPattern matches strings that look like German or like phrases but
// are technical (SQL, routes, headers, MIME types) or product names that belong to no
// language (the browser and system names of internal/webpush/label.go).
var technicalStringPattern = regexp.MustCompile(`^\s*(SELECT|INSERT|UPDATE|DELETE|WITH|CREATE)\b|^(GET|POST|PUT|PATCH|DELETE) /|\b(FROM|WHERE|JOIN)\b|^(Samsung Internet|Mac OS X)$`)

// menuPathPattern matches a path through the German UI such as "Admin → Rollen & Rechte"
// or "Mein Konto → Benachrichtigungen": comments and log messages may name where
// something is found in the UI, like a quote. "Mein Konto" also counts on its own, it
// is the name of a menu.
var menuPathPattern = regexp.MustCompile(`\p{Lu}[\p{L}-]*( \p{Lu}[\p{L}-]*)*(\s*→\s*[\p{Lu}&][\p{L}&-]*( [\p{Lu}&][\p{L}-]*)*)+|\bMein Konto\b`)

// filePathPattern matches file paths and routes ("docs/bilder/*.png", "/articles/<slug>"),
// whose folder names may be German.
var filePathPattern = regexp.MustCompile(`[\w.*<>-]*/[\w./*<>{}-]*`)

// finding is one place with German text.
type finding struct {
	path string
	line int
	kind string
	text string
}

func main() {
	var findings []finding
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if isSkippedDirectory(path) {
				return filepath.SkipDir
			}
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		findings = append(findings, checkFile(path, string(content))...)
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, found := range findings {
		fmt.Printf("%s:%d: German %s: %s\n", found.path, found.line, found.kind, shorten(found.text))
	}
	if len(findings) > 0 {
		fmt.Printf("%d place(s) with German text outside web/templates/ (see CLAUDE.md, \"Sprache\")\n", len(findings))
		os.Exit(1)
	}
	fmt.Println("no German text outside web/templates/")
}

// isSkippedDirectory reports whether a directory may contain German text or is not
// project code.
func isSkippedDirectory(path string) bool {
	// Hidden directories (.git, .claude with agent worktrees, editor folders) are never project code.
	if base := filepath.Base(path); base != "." && strings.HasPrefix(base, ".") {
		return true
	}
	switch path {
	// scripts/check-language itself contains German words as patterns.
	case "docs", "test/e2e", "web/templates", "data", "tmp", "node_modules", "scripts/check-language":
		return true
	// The fake Keycloak answers in Keycloak's own English wording ("Invalid user credentials"),
	// which the capitalized-phrase heuristic would take for German.
	case "internal/keycloak/keycloaktest":
		return true
	}
	return false
}

// checkFile dispatches by file type and returns the German places of one file.
func checkFile(path, content string) []finding {
	base := filepath.Base(path)
	isUnitTest := strings.HasSuffix(path, "_test.go")
	isSampleData := strings.HasPrefix(path, "internal/sampledata/")
	switch {
	case strings.HasSuffix(path, ".go"):
		return checkGo(path, content, !isUnitTest && !isSampleData)
	case strings.HasSuffix(path, ".js") && !strings.HasSuffix(path, ".min.js"):
		return checkCStyle(path, content, true)
	case strings.HasSuffix(path, ".css"):
		return checkCStyle(path, content, false)
	case strings.HasSuffix(path, ".sql"):
		return checkSQL(path, content)
	case strings.HasSuffix(path, ".sh"), strings.HasSuffix(path, ".py"):
		if path == "scripts/docs-screenshots.sh" {
			// Its strings are German sample content for the wiki screenshots and the
			// German labels of the form fields it fills – like internal/sampledata.
			return checkHashComments(path, content)
		}
		return append(checkHashComments(path, content), checkScriptStrings(path, content)...)
	case strings.HasSuffix(path, ".toml"),
		strings.HasSuffix(path, ".yaml"), strings.HasSuffix(path, ".yml"), base == "Makefile", base == "Dockerfile",
		strings.HasPrefix(base, ".env"):
		return checkHashComments(path, content)
	}
	return nil
}

// ---------- Go ----------

// checkGo checks comments and – if checkStrings – string literals of a Go file.
// Consecutive line comments count as one comment, so that a quote may continue
// on the next line.
func checkGo(path, content string, checkStrings bool) []finding {
	fileSet := token.NewFileSet()
	file := fileSet.AddFile(path, -1, len(content))
	var goScanner scanner.Scanner
	goScanner.Init(file, []byte(content), nil, scanner.ScanComments)
	var findings []finding
	var comments commentBlocks
	for {
		position, tok, literal := goScanner.Scan()
		if tok == token.EOF {
			break
		}
		line := fileSet.Position(position).Line
		switch {
		case tok == token.COMMENT:
			comments.add(line, literal)
		case tok == token.STRING && checkStrings:
			if value, err := strconv.Unquote(literal); err == nil && isGermanString(value) {
				findings = append(findings, finding{path, line, "string", value})
			}
		}
	}
	return append(findings, comments.findGerman(path)...)
}

// commentBlocks collects comments and joins line comments on consecutive lines.
type commentBlocks struct {
	blocks   []finding
	lastLine int
}

// add appends a comment; a line comment directly below the previous one continues it.
func (comments *commentBlocks) add(line int, text string) {
	isLineComment := strings.HasPrefix(text, "//") || strings.HasPrefix(text, "#")
	if isLineComment && len(comments.blocks) > 0 && line == comments.lastLine+1 {
		previous := &comments.blocks[len(comments.blocks)-1]
		previous.text += " " + strings.TrimLeft(text, "/# ")
	} else {
		comments.blocks = append(comments.blocks, finding{line: line, kind: "comment", text: text})
	}
	comments.lastLine = line + strings.Count(text, "\n")
}

// findGerman returns the German comment blocks.
func (comments *commentBlocks) findGerman(path string) []finding {
	var findings []finding
	for _, block := range comments.blocks {
		if isGermanComment(block.text) {
			block.path = path
			findings = append(findings, block)
		}
	}
	return findings
}

// ---------- JavaScript and CSS ----------

// checkCStyle checks /* */ comments, // comments (JavaScript) and strings. In CSS
// only strings after "content:" count; JavaScript strings all count.
func checkCStyle(path, content string, isJavaScript bool) []finding {
	var findings []finding
	var comments commentBlocks
	line := 1
	for i := 0; i < len(content); {
		switch {
		case content[i] == '\n':
			line++
			i++
		case strings.HasPrefix(content[i:], "/*"):
			end := strings.Index(content[i+2:], "*/")
			if end < 0 {
				end = len(content) - i - 2
			}
			comment := content[i : i+2+end]
			comments.add(line, comment)
			line += strings.Count(comment, "\n")
			i += 2 + end + 2
		case isJavaScript && strings.HasPrefix(content[i:], "//"):
			end := strings.IndexByte(content[i:], '\n')
			if end < 0 {
				end = len(content) - i
			}
			comments.add(line, content[i:i+end])
			i += end
		case content[i] == '"' || content[i] == '\'' || (isJavaScript && content[i] == '`'):
			quote := content[i]
			end := i + 1
			for end < len(content) && content[end] != quote {
				if content[end] == '\\' {
					end++
				}
				end++
			}
			value := content[i+1 : min(end, len(content))]
			isChecked := isJavaScript || strings.HasSuffix(strings.TrimSpace(content[max(0, i-20):i]), "content:")
			if isChecked && isGermanString(value) {
				findings = append(findings, finding{path, line, "string", value})
			}
			line += strings.Count(value, "\n")
			i = end + 1
		default:
			i++
		}
	}
	return append(findings, comments.findGerman(path)...)
}

// ---------- SQL and # comments ----------

// checkSQL checks the -- comments of a migration; the strings are seed content.
func checkSQL(path, content string) []finding {
	var comments commentBlocks
	for number, line := range strings.Split(content, "\n") {
		if index := strings.Index(line, "--"); index >= 0 && !isInsideSQLString(line[:index]) {
			comments.add(number+1, "#"+line[index+2:])
		}
	}
	return comments.findGerman(path)
}

// isInsideSQLString reports whether text ends inside a '…' string (odd number of quotes).
func isInsideSQLString(text string) bool {
	return strings.Count(text, "'")%2 == 1
}

// checkHashComments checks # comments that start a line or follow a space.
func checkHashComments(path, content string) []finding {
	var comments commentBlocks
	for number, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		index := -1
		if strings.HasPrefix(trimmed, "#") {
			index = strings.Index(line, "#")
		} else if spaceIndex := strings.Index(line, " #"); spaceIndex >= 0 && !strings.ContainsAny(line[:spaceIndex], `"'`) {
			index = spaceIndex + 1
		}
		if index >= 0 {
			comments.add(number+1, line[index:])
		}
	}
	return comments.findGerman(path)
}

// scriptStringPattern matches a quoted string on one line of a shell or Python script.
var scriptStringPattern = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'[^']*'`)

// checkScriptStrings checks the quoted strings of shell and Python scripts (echo texts,
// error messages, ${VAR:?message}); the part of a line after a # comment is left to
// checkHashComments.
func checkScriptStrings(path, content string) []finding {
	var findings []finding
	for number, line := range strings.Split(content, "\n") {
		code := line
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if spaceIndex := strings.Index(line, " #"); spaceIndex >= 0 && !strings.ContainsAny(line[:spaceIndex], `"'`) {
			code = line[:spaceIndex]
		}
		for _, quoted := range scriptStringPattern.FindAllString(code, -1) {
			if value := quoted[1 : len(quoted)-1]; isGermanScriptString(value) {
				findings = append(findings, finding{path, number + 1, "string", value})
			}
		}
	}
	return findings
}

// ---------- Detection ----------

// isGermanComment reports whether a comment is German; quoted parts are ignored.
func isGermanComment(comment string) bool {
	unquoted := removeReferences(quotedPattern.ReplaceAllString(comment, ""))
	germanWordCount := len(germanWordPattern.FindAllString(unquoted, -1)) + len(germanSuffixPattern.FindAllString(unquoted, -1))
	return germanCharacterPattern.MatchString(unquoted) || germanAbbreviationPattern.MatchString(unquoted) || germanWordCount >= 2
}

// isGermanString reports whether a string literal looks like German UI text.
// Strings shorter than three characters are no text (e.g. "ä" in a replacer table).
func isGermanString(value string) bool {
	if utf8.RuneCountInString(strings.TrimSpace(value)) < 3 || technicalStringPattern.MatchString(value) {
		return false
	}
	if germanCharacterPattern.MatchString(value) || capitalizedPhrasePattern.MatchString(strings.TrimSpace(value)) {
		return true
	}
	text := removeReferences(value)
	return germanWordPattern.MatchString(text) || germanSuffixPattern.MatchString(text) ||
		germanAbbreviationPattern.MatchString(text)
}

// isGermanScriptString reports whether a string in a script is German. Unlike in Go,
// a capitalized phrase does not count: English messages like "Build finished" are
// common in scripts.
func isGermanScriptString(value string) bool {
	if germanCharacterPattern.MatchString(value) {
		return true
	}
	text := removeReferences(value)
	return germanWordPattern.MatchString(text) || germanSuffixPattern.MatchString(text) ||
		germanAbbreviationPattern.MatchString(text)
}

// removeReferences drops menu paths and file paths from a text before the word checks:
// they name German UI places or folders, not German prose.
func removeReferences(text string) string {
	return filePathPattern.ReplaceAllString(menuPathPattern.ReplaceAllString(text, ""), "")
}

// shorten cuts long texts for the output.
func shorten(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > 120 {
		return text[:120] + "…"
	}
	return text
}
