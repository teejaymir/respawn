package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeFiles creates files (path → content) below a new directory and returns it.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestCollectModules checks which files count as a license: the ones at the root and next to a linked package, not
// those of packages that are not linked, no folders and no Go files. The standard library and Respawn itself
// are not listed as modules.
func TestCollectModules(t *testing.T) {
	root := writeFiles(t, map[string]string{
		"LICENSE":              "root",
		"NOTICE":               "notice",
		"license.go":           "package example",
		"notice_response.go":   "package example",
		"json/LICENSE.txt":     "json",
		"json/deep/code.go":    "package deep",
		"unused/COPYING":       "unused",
		"deep/LICENSE/text.md": "folder",
	})
	module := &goModule{Path: "example.org/b", Version: "v1.2.3", Dir: root}
	second := &goModule{Path: "example.org/a", Version: "v1.0.0", Dir: writeFiles(t, map[string]string{"COPYING": "second"})}
	components, err := collectModules([]goPackage{
		{Dir: "/usr/local/go/src/fmt"},
		{Dir: "/respawn", Module: &goModule{Path: "respawn", Dir: "/respawn", Main: true}},
		{Dir: root, Module: module},
		{Dir: filepath.Join(root, "json", "deep"), Module: module},
		{Dir: filepath.Join(root, "deep"), Module: module},
		{Dir: second.Dir, Module: second},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(components) != 2 || components[0].name != "example.org/a v1.0.0" || components[1].name != "example.org/b v1.2.3" {
		t.Fatalf("components = %+v, want example.org/a and example.org/b in this order", components)
	}
	wanted := []licenseText{{"LICENSE", "root"}, {"NOTICE", "notice"}, {"json/LICENSE.txt", "json"}}
	if !slices.Equal(components[1].texts, wanted) {
		t.Errorf("texts = %+v, want %+v", components[1].texts, wanted)
	}
}

// TestCollectModulesWithoutLicense checks that a module without a license file is refused by name.
func TestCollectModulesWithoutLicense(t *testing.T) {
	root := writeFiles(t, map[string]string{"code.go": "package example"})
	_, err := collectModules([]goPackage{{Dir: root, Module: &goModule{Path: "example.org/bare", Version: "v0.1.0", Dir: root}}})
	if err == nil || err.Error() != "example.org/bare v0.1.0 has no license file" {
		t.Errorf("error = %v, want the module without a license file", err)
	}
}

// TestRenderLicenses checks that equal texts share an entry, also with other line ends, that different ones do
// not, and that the order does not depend on the order of the components.
func TestRenderLicenses(t *testing.T) {
	components := []component{
		{name: "zeta v1", texts: []licenseText{{"LICENSE", "Same text \r\nsecond line\r\n"}}},
		{name: "alpha v1", texts: []licenseText{{"LICENSE", "\nSame text\nsecond line"}, {"NOTICE", "Only alpha"}}},
	}
	output := renderLicenses(components)
	if count := strings.Count(output, "Same text"); count != 1 {
		t.Errorf("shared text appears %d times, want 1", count)
	}
	if !strings.Contains(output, "\nalpha v1 (LICENSE)\nzeta v1 (LICENSE)\n") {
		t.Errorf("shared entry does not name both components:\n%s", output)
	}
	if !strings.Contains(output, "\nalpha v1 (NOTICE)\n"+separator+"\n\nOnly alpha\n") {
		t.Errorf("the second file of alpha has no entry of its own:\n%s", output)
	}
	slices.Reverse(components)
	if renderLicenses(components) != output {
		t.Error("output depends on the order of the components")
	}
}

// TestCompareWithFile checks the three results: up to date, out of date, missing.
func TestCompareWithFile(t *testing.T) {
	root := writeFiles(t, map[string]string{"licenses.txt": "current"})
	path := filepath.Join(root, "licenses.txt")
	if err := compareWithFile(path, "current"); err != nil {
		t.Errorf("up to date: %v", err)
	}
	if err := compareWithFile(path, "newer"); err == nil || !strings.Contains(err.Error(), "is out of date (run: make licenses)") {
		t.Errorf("out of date: error = %v", err)
	}
	if err := compareWithFile(filepath.Join(root, "missing.txt"), "current"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: error = %v", err)
	}
}
