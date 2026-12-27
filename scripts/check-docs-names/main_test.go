package main

import (
	"slices"
	"strings"
	"testing"
)

// TestFindNames covers what counts as a name in inline code and what does not.
func TestFindNames(t *testing.T) {
	cases := []struct {
		inlineCode string
		want       []string
	}{
		{"media.SyncUsagesInTx(ctx, tx, mediaID)", []string{"SyncUsagesInTx", "mediaID"}},
		{"Store", nil},          // a single word proves nothing
		{"E2E_PORT=25433", nil}, // environment variable
		{"TestBunkerWeb…", nil}, // shortened
		{"/api/fooBar/x", nil},  // address
		{"hx-disabledElt", nil}, // attribute
		{"web/fooBar.go", nil},  // file
		{"s.crossLocks", []string{"crossLocks"}},
	}
	for _, testCase := range cases {
		if got := findNames(testCase.inlineCode); !slices.Equal(got, testCase.want) {
			t.Errorf("findNames(%q) = %v, want %v", testCase.inlineCode, got, testCase.want)
		}
	}
}

// TestCompare covers an unknown name, a name in a code block and a superfluous exception.
func TestCompare(t *testing.T) {
	mentions := findMentions("page.md", "Use `loadMember` and `goneFunction`, see `PermX`.\n```\n`inBlock`\n```\n")
	codeNames := map[string]bool{}
	addGoNames(codeNames, []byte("package x\n// goneFunction is only a comment\nfunc loadMember() { register(\"staticURL\") }"))
	if !codeNames["staticURL"] {
		t.Error("a string that is a name must count")
	}
	got := strings.Join(compare(mentions, codeNames, map[string]bool{"PermX": true, "oldName": true}), "\n")
	want := "page.md:1: goneFunction does not exist in the code\n" + exceptionsPath + ": oldName is superfluous, remove it"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestJavaScriptNames checks that comments do not keep a name alive.
func TestJavaScriptNames(t *testing.T) {
	names := map[string]bool{}
	addJavaScriptNames(names, "  // goneFunction\n/* alsoGone */\nfunction showToast() {}")
	if !names["showToast"] || names["goneFunction"] || names["alsoGone"] {
		t.Errorf("unexpected names: %v", names)
	}
}

// TestParseExceptions checks that every exception needs a reason and stands there once.
func TestParseExceptions(t *testing.T) {
	if exceptions, err := parseExceptions("# comment\n\nPermX # example\n"); err != nil || !exceptions["PermX"] {
		t.Errorf("valid list refused: %v %v", exceptions, err)
	}
	for _, invalid := range []string{"PermX\n", "PermX # \n", "PermX # a\nPermX # b\n"} {
		if _, err := parseExceptions(invalid); err == nil {
			t.Errorf("parseExceptions(%q) must fail", invalid)
		}
	}
}
