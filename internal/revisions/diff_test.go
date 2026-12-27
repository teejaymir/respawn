package revisions

import (
	"fmt"
	"strings"
	"testing"
)

// renderLines writes a comparison compactly: " " same, "+" new, "-" removed.
func renderLines(lines []Line) string {
	var builder strings.Builder
	for _, line := range lines {
		switch line.Kind {
		case Unchanged:
			builder.WriteString(" " + line.Text + "\n")
		case Added:
			builder.WriteString("+" + line.Text + "\n")
		case Removed:
			builder.WriteString("-" + line.Text + "\n")
		}
	}
	return builder.String()
}

func TestDiffLines(t *testing.T) {
	tests := []struct{ name, oldText, newText, want string }{
		{"gleich", "a\nb", "a\nb", " a\n b\n"},
		{"Zeile angehängt", "a\nb", "a\nb\nc", " a\n b\n+c\n"},
		{"Zeile entfernt", "a\nb\nc", "a\nc", " a\n-b\n c\n"},
		{"Zeile geändert", "a\nb\nc", "a\nB\nc", " a\n-b\n+B\n c\n"},
		{"aus leer", "", "neu", "+neu\n"},
		{"zu leer", "alt", "", "-alt\n"},
		{"Windows-Zeilenenden", "a\r\nb", "a\nb", " a\n b\n"},
	}
	for _, test := range tests {
		if got := renderLines(diffLines(test.oldText, test.newText)); got != test.want {
			t.Errorf("%s:\n%s\nwant:\n%s", test.name, got, test.want)
		}
	}
}

func TestCollapseUnchanged(t *testing.T) {
	var oldLines, newLines []string
	for lineNumber := range 20 {
		oldLines = append(oldLines, fmt.Sprint("z", lineNumber))
	}
	newLines = append(newLines, oldLines...)
	newLines[10] = "GEÄNDERT"
	blocks := collapseUnchanged(diffLines(strings.Join(oldLines, "\n"), strings.Join(newLines, "\n")))
	// expected: [collapsed 7] [z7 z8 z9 -z10 +"GEÄNDERT" z11 z12 z13] [collapsed 6]
	if len(blocks) != 3 || blocks[0].HiddenCount != 7 || blocks[2].HiddenCount != 6 || len(blocks[1].Lines) != 8 {
		t.Fatalf("blocks: %+v", blocks)
	}
	if blocks[1].Lines[0].Text != "z7" || blocks[1].Lines[7].Text != "z13" {
		t.Errorf("context wrong: %q … %q", blocks[1].Lines[0].Text, blocks[1].Lines[7].Text)
	}
}

func TestCompareSnapshots(t *testing.T) {
	previous := Snapshot{Title: "A", Body: "x\ny", Settings: map[string]string{"Status": "Entwurf", "Adresse": "/a"}}
	current := Snapshot{Title: "B", Body: "x\nz\nw", Settings: map[string]string{"Status": "Veröffentlicht", "Adresse": "/a"}}
	changes := compareSnapshots(&previous, current)
	if !changes.TitleChanged || changes.AddedLines != 2 || changes.RemovedLines != 1 {
		t.Errorf("changes: %+v", changes)
	}
	if len(changes.Settings) != 1 || changes.Settings[0] != (SettingChange{"Status", "Entwurf", "Veröffentlicht"}) {
		t.Errorf("settings: %+v", changes.Settings)
	}
	if !compareSnapshots(nil, current).IsFirstVersion {
		t.Error("without predecessor IsFirstVersion should be set")
	}
	if compareSnapshots(&current, current).HasChanges() {
		t.Error("identical versions should have no changes")
	}
	removed := compareSnapshots(&previous, Snapshot{Title: "A", Body: "x\ny", Settings: map[string]string{"Status": "Entwurf"}})
	if len(removed.Settings) != 1 || removed.Settings[0] != (SettingChange{"Adresse", "/a", ""}) {
		t.Errorf("removed setting: %+v", removed.Settings)
	}
}
