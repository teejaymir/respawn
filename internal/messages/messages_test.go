package messages

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// repositoryRoot is the module root, seen from this package directory.
const repositoryRoot = "../.."

// TestMessageKeys checks the connection between Go code and message files:
// every call of Text/TextWith uses a string literal as key, every key exists in
// web/templates/messages, and every defined message is used somewhere.
func TestMessageKeys(t *testing.T) {
	parsed, err := loadMessages()
	if err != nil {
		t.Fatalf("parsing message files: %v", err)
	}
	definedKeys := map[string]bool{}
	for _, definedTemplate := range parsed.Templates() {
		if name := definedTemplate.Name(); name != "messages" && !strings.HasSuffix(name, ".tmpl") {
			definedKeys[name] = true
		}
	}

	usedKeys := map[string]bool{}
	err = filepath.WalkDir(repositoryRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Skip this package: its tests call Text with keys that do not exist on purpose. And .claude, which holds the worktrees of agents.
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == ".claude" || path == filepath.Join(repositoryRoot, "internal", "messages")) {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		for _, call := range findMessageCalls(t, path) {
			if len(call.Args) == 0 {
				continue
			}
			keyLiteral, isLiteral := call.Args[0].(*ast.BasicLit)
			if !isLiteral || keyLiteral.Kind != token.STRING {
				t.Errorf("%s: message key is not a string literal", path)
				continue
			}
			key, _ := strconv.Unquote(keyLiteral.Value)
			usedKeys[key] = true
			if !definedKeys[key] {
				t.Errorf("%s: message %q is not defined in web/templates/messages", path, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for key := range definedKeys {
			if !yield(key) {
				return
			}
		}
	}) {
		if !usedKeys[key] {
			t.Errorf("message %q is defined but never used", key)
		}
	}
}

// findMessageCalls returns all calls of messages.Text and messages.TextWith in a Go file.
func findMessageCalls(t *testing.T, path string) []*ast.CallExpr {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var calls []*ast.CallExpr
	ast.Inspect(file, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		if function, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
			if receiver, isIdent := function.X.(*ast.Ident); isIdent && receiver.Name == "messages" &&
				(function.Sel.Name == "Text" || function.Sel.Name == "TextWith") {
				calls = append(calls, call)
			}
		}
		return true
	})
	return calls
}

// TestCollapseWhitespace checks that line breaks of multi-line definitions
// disappear, but non-breaking spaces stay.
func TestCollapseWhitespace(t *testing.T) {
	got := collapseWhitespace("\n  Runde 2\n\t· Spiel 1 \n")
	if want := "Runde 2 · Spiel 1"; got != want {
		t.Errorf("collapseWhitespace = %q, want %q", got, want)
	}
	if got := collapseWhitespace("Sa., 14.11."); got != "Sa., 14.11." {
		t.Errorf("non-breaking space changed: %q", got)
	}
}

// TestMissingKey checks the visible placeholder for unknown keys.
func TestMissingKey(t *testing.T) {
	if got := Text("does.not_exist"); got != "[does.not_exist]" {
		t.Errorf("Text of unknown key = %q", got)
	}
}
