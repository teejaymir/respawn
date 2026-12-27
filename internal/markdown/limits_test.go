// Unit tests for the limits of a Markdown text: just below and just above every limit, the
// counting rules that have to match goldmark, and realistic texts that must stay far below. The
// inputs are small; none of them is expensive even without the limits.

package markdown

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// tableOf builds a table whose rows are shorter than its header; goldmark fills them up.
func tableOf(columns, shortRows int) string {
	return strings.Repeat("a|", columns-1) + "a\n" + strings.Repeat("-|", columns-1) + "-\n" + strings.Repeat("b|\n", shortRows)
}

// TestRenderLimitsFilledTableCells checks that a short text cannot become a table of any size.
func TestRenderLimitsFilledTableCells(t *testing.T) {
	source := tableOf(150, 140)
	cells := strings.Count(string(Render(source)), "<td")
	if cells > maxTableCells {
		t.Errorf("a text of %d bytes became %d table cells, want at most %d", len(source), cells, maxTableCells)
	}
}

// TestRenderLimitsRepeatedReferences checks that a long link definition cannot be multiplied by
// using it again and again.
func TestRenderLimitsRepeatedReferences(t *testing.T) {
	source := "[a]: /" + strings.Repeat("b", 2_000) + "\n\n" + strings.Repeat("[a]\n", 300)
	if rendered := len(Render(source)); rendered > maxLinkTargetBytes {
		t.Errorf("a text of %d bytes became %d bytes of HTML", len(source), rendered)
	}
	if found := len(strings.Join(ImageURLs(source), "")) + len(strings.Join(LinkURLs(source), "")); found > maxLinkTargetBytes {
		t.Errorf("a text of %d bytes gave %d bytes of link targets", len(source), found)
	}
}

// TestMailTextLimitsColumnPadding checks that one wide cell does not widen every row of a mail.
func TestMailTextLimitsColumnPadding(t *testing.T) {
	const rows = 300
	source := "a|b\n-|-\n" + strings.Repeat("c", 2_000) + "|d\n" + strings.Repeat("e|f\n", rows)
	if rendered := len(MailText(source, "")); rendered > 3*len(source)+rows*maxPaddedColumnWidth {
		t.Errorf("a text of %d bytes became %d bytes of plain text", len(source), rendered)
	}
}

// TestCheckLimitsAtEveryLimit checks for every limit that a text right at it is accepted and a
// slightly larger one is not.
func TestCheckLimitsAtEveryLimit(t *testing.T) {
	repeated := func(unit string) func(int) string {
		return func(count int) string { return strings.Repeat(unit, count) }
	}
	cases := []struct {
		name         string
		build        func(count int) string
		largestCount int
	}{
		{"characters", repeated("ä"), maxCharacters},
		{"table cells", func(rows int) string { return tableOf(100, rows-2) }, maxTableCells / 100},
		{"cells of several tables", repeated(tableOf(100, 18) + "\n"), maxTableCells / (100 * 20)},
		{"quote markers", repeated(">"), maxMarkersPerLine},
		{"bullet markers", repeated("- "), maxMarkersPerLine},
		{"number markers", repeated("12) "), maxMarkersPerLine},
		{"open blocks in blank lines", func(lines int) string { return strings.Repeat(">", 100) + strings.Repeat("\n", lines) }, maxOpenBlockLines / 100},
		{"open blocks by indentation", func(lines int) string { return strings.Repeat("\t", 50) + "a" + strings.Repeat("\n", lines) }, maxOpenBlockLines / 100},
		{"escaped pipes", repeated(`\|`), maxEscapedPipes},
		{"lines of a paragraph", repeated("a\n"), 9_128}, // 3 × 9,128² steps
		{"title over many lines", func(lines int) string { return "[a](/b \"" + strings.Repeat("c\n", lines) + "\")" }, 9_127},
		{"closing brackets", repeated("]"), 15_811},                                          // 15,811² steps
		{"emphasis", repeated("a*"), 11_180},                                                 // 2 × 11,180² steps
		{"link targets", repeated("[](a"), 3_535},                                            // 5 × 4 × 3,535² steps
		{"addresses", repeated("www."), 12_499},                                              // 20,000 steps each
		{"backticks", func(length int) string { return strings.Repeat("`", length) }, 1_118}, // 200 × 1,118² steps
		{"backticks behind a backslash", repeated("\\``"), 644},                              // 200 × (2 + 644) × 3 × 644 steps
		{"one long definition", func(uses int) string {
			return "[a]: /" + strings.Repeat("b", 999) + "\n\n" + strings.Repeat("[a]\n", uses)
		}, maxLinkTargetBytes / 1_000},
	}
	for _, testCase := range cases {
		if err := CheckLimits(testCase.build(testCase.largestCount)); err != nil {
			t.Errorf("%s: %d refused, want it accepted: %v", testCase.name, testCase.largestCount, err)
		}
		if err := CheckLimits(testCase.build(testCase.largestCount + 1)); !errors.Is(err, ErrTooComplex) {
			t.Errorf("%s: %d gave %v, want ErrTooComplex", testCase.name, testCase.largestCount+1, err)
		}
	}
	if err := CheckLimits(""); err != nil {
		t.Errorf("empty text refused: %v", err)
	}
}

// TestMeasuredCellsCoverTheRenderedTable checks that the measurement never counts fewer cells
// than goldmark creates, wherever the table stands and however its lines are separated.
func TestMeasuredCellsCoverTheRenderedTable(t *testing.T) {
	const header, row = "a|b|c", "d|"
	cases := map[string]struct {
		source  string
		isTable bool
	}{
		"plain":                      {header + "\n-|-|-\n" + row + "\n" + row, true},
		"outer pipes and alignment":  {"|a|b|c|\n| :-- | :-: | --: |\n" + row, true},
		"single column":              {"a\n:-\nb\nc", true},
		"browser line breaks":        {header + "\r\n-|-|-\r\n" + row + "\r\n" + row, true},
		"text in front":              {"text\ntext\n" + header + "\n-|-|-\n" + row, true},
		"quote":                      {"> " + header + "\n> -|-|-\n> " + row, true},
		"bullet list":                {"- " + header + "\n  -|-|-\n  " + row, true},
		"numbered list in a quote":   {"> 12) " + header + "\n>     -|-|-\n>     " + row, true},
		"non-breaking space line":    {header + "\n-|-|-\n\u00a0\n" + row, true},
		"form feed line":             {header + "\n-|-|-\n\f\n" + row, true},
		"delimiter row, no header":   {"-|-|-\n" + row, false},
		"short header":               {"a|b\n-|-|-\n" + row, true},
		"header with more columns":   {"a|b|c|d\n-|-|-\n" + row, false},
		"table inside a code block":  {"```\n" + header + "\n-|-|-\n" + row + "\n```", false},
		"lone carriage returns only": {header + "\r-|-|-\r" + row, false},
	}
	for name, testCase := range cases {
		rendered := string(Render(testCase.source))
		cells := strings.Count(rendered, "<td") + strings.Count(rendered, "<th>") + strings.Count(rendered, "<th ")
		if (cells > 0) != testCase.isTable {
			t.Errorf("%s: rendered with %d cells, want a table: %t", name, cells, testCase.isTable)
		}
		if measured := measure([]byte(testCase.source)); measured.tableCells < cells {
			t.Errorf("%s: measured %d cells, goldmark created %d", name, measured.tableCells, cells)
		}
	}
}

// TestMeasureNesting checks what counts as depth: markers, and indentation that keeps the blocks
// of earlier lines open.
func TestMeasureNesting(t *testing.T) {
	cases := []struct {
		name, source     string
		markers, deepest int
	}{
		{"text", "text", 0, 0},
		{"quotes without spaces", ">>> text", 3, 3},
		{"mixed markers", "> - 1. text", 3, 4},
		{"tabs count as four columns", "\t\ttext", 0, 4},
		{"indentation after a quote", ">     text", 1, 3},
		{"the deepest line counts", "- a\n  - b\n    - c\n", 1, 3},
		{"emphasis is no marker", "**bold** text", 0, 0},
		{"a negative number is no marker", "-5 degrees", 0, 0},
		{"a date is one marker at most", "24. 12. 2026", 2, 3},
		{"a thematic break is no marker", "-----", 0, 0},
	}
	for _, testCase := range cases {
		measured := measure([]byte(testCase.source))
		if measured.mostMarkers != testCase.markers || measured.deepestLevel != testCase.deepest {
			t.Errorf("%s: %d markers, depth %d, want %d and %d", testCase.name,
				measured.mostMarkers, measured.deepestLevel, testCase.markers, testCase.deepest)
		}
	}
}

// TestBlankLinesStartANewParagraph checks that only lines goldmark treats as blank reset the
// counts of a paragraph: otherwise the same text could be split on paper only.
func TestBlankLinesStartANewParagraph(t *testing.T) {
	stepsWith := func(separator string) int {
		measured := measure([]byte("a* b*" + separator + "a* b*"))
		return measured.searchSteps
	}
	together := stepsWith(" ")
	for _, blank := range []string{"\n\n", "\r\n\r\n", "\n \t\n"} {
		if steps := stepsWith(blank); steps >= together {
			t.Errorf("separator %q: %d steps, want fewer than %d", blank, steps, together)
		}
	}
	for _, notBlank := range []string{"\n", "\r\r", "\n\u00a0\n", "\n\v\n", "\n>\n"} {
		if steps := stepsWith(notBlank); steps < together {
			t.Errorf("separator %q: %d steps, want at least %d", notBlank, steps, together)
		}
	}
}

// TestTooComplexTextStaysPlainText checks every function with a text beyond the limits: escaped
// text with line breaks, no links and no images, and short excerpts.
func TestTooComplexTextStaysPlainText(t *testing.T) {
	source := "<script>alert(1)</script>\r\n![a](/media/x.png) [b](https://example.org)\n\n" + strings.Repeat(">", maxMarkersPerLine+1)
	if err := CheckLimits(source); !errors.Is(err, ErrTooComplex) {
		t.Fatalf("CheckLimits = %v, want ErrTooComplex", err)
	}
	for name, rendered := range map[string]string{"Render": string(Render(source)), "RenderMail": string(RenderMail(source, "https://lan.example.org"))} {
		if !strings.HasPrefix(rendered, "<p>&lt;script&gt;alert(1)&lt;/script&gt;<br>\n![a](/media/x.png)") {
			t.Errorf("%s: unexpected start: %.120s", name, rendered)
		}
		for _, forbidden := range []string{"<script", "<img", "<a ", "<blockquote", "\r"} {
			if strings.Contains(rendered, forbidden) {
				t.Errorf("%s: output contains %q", name, forbidden)
			}
		}
	}
	if text := MailText(source, "https://lan.example.org"); !strings.HasPrefix(text, "<script>alert(1)</script>\n![a](/media/x.png)") {
		t.Errorf("MailText: unexpected start: %.120s", text)
	}
	if images, links, first := ImageURLs(source), LinkURLs(source), FirstImage(source); images != nil || links != nil || first != "" {
		t.Errorf("found images %v, links %v, first image %q, want none", images, links, first)
	}
	if excerpt := Excerpt(source, 20); len(excerpt) > 30 {
		t.Errorf("Excerpt has %d bytes: %s", len(excerpt), excerpt)
	}
}

// ---------- Realistic texts ----------

// shareOfLimits returns how much of the limit closest to being reached a text uses (1 = all).
func shareOfLimits(source string) (float64, string) {
	measured := measure([]byte(source))
	shares := map[string]float64{
		"table cells":   float64(measured.tableCells) / maxTableCells,
		"markers":       float64(measured.mostMarkers) / maxMarkersPerLine,
		"open blocks":   float64(measured.deepestLevel*measured.lines) / maxOpenBlockLines,
		"escaped pipes": float64(measured.escapedPipes) / maxEscapedPipes,
		"search steps":  float64(measured.searchSteps+indentationWeight*measured.deepestLevel*measured.indentColumns) / maxSearchSteps,
	}
	largest, limit := 0.0, ""
	for name, share := range shares {
		if share > largest {
			largest, limit = share, name
		}
	}
	return largest, limit
}

// TestRealisticTextsStayFarBelowTheLimits checks that long texts as the orga writes them use
// only a part of every limit.
func TestRealisticTextsStayFarBelowTheLimits(t *testing.T) {
	const image = "/media/0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
	section := "## Anreise und Aufbau\n\n" + strings.Repeat("Die Halle ist ab **16 Uhr** offen, _bitte_ pünktlich sein. ", 12) + "\n\n" +
		"![Plan](" + image + "/thumbnail \"Hallenplan\")\n\n- Rechner\n  - Netzteil\n    - Ersatzkabel\n- [Packliste](/articles/packliste) und www.example.org\n\n" +
		"> Wer früher kommt, hilft beim Aufbau.\n\n```\n" + strings.Repeat(strings.Repeat(" ", 60)+"option = `wert` | a_b_c\n", 10) + "```\n\n"

	var table strings.Builder
	table.WriteString(strings.Repeat("| Spalte ", 10) + "|\n" + strings.Repeat("|:---:", 10) + "|\n")
	for range 200 {
		table.WriteString(strings.Repeat("| **12,50 €** ", 8) + "| [Team](/teams/12) | _ab 18_ |\n")
	}
	var linkList, references strings.Builder
	for i := range 800 {
		fmt.Fprintf(&linkList, "%d. [Spielregeln Nummer %d](https://www.example.org/regeln/%d) – **neu**\n", i+1, i, i)
	}
	for i := range 300 {
		fmt.Fprintf(&references, "Siehe [Regel %d][r%d].\n\n", i, i)
	}
	for i := range 300 {
		fmt.Fprintf(&references, "[r%d]: https://www.example.org/turniere/regeln/%d \"Regel %d\"\n", i, i, i)
	}

	cases := map[string]string{
		"long article":                  strings.Repeat(section, 45),
		"table of 10 columns, 200 rows": table.String(),
		"list of 800 links":             linkList.String(),
		"300 link definitions":          references.String(),
		"gallery of 500 images":         strings.Repeat("![Foto von der letzten Party]("+image+")\n", 500),
		"code of 500 indented lines":    "```\n" + strings.Repeat(strings.Repeat("\t", 8)+"call(value[index], other[index])\n", 500) + "```\n",
		"text without any blank line":   strings.Repeat("Ein *langer* Absatz mit [Link](/info), `Code` und ~~Altem~~.\n", 500),
	}
	for _, migration := range []string{"0004_news.sql", "0006_articles.sql"} {
		statements, err := os.ReadFile("../database/migrations/" + migration)
		if err != nil {
			t.Fatal(err)
		}
		// The whole file instead of the texts in it: more than goldmark ever gets to see
		cases["starting content "+migration] = strings.ReplaceAll(string(statements), `\n`, "\n")
	}
	for name, source := range cases {
		if err := CheckLimits(source); err != nil {
			t.Errorf("%s (%d bytes) refused: %v", name, len(source), err)
		}
		share, limit := shareOfLimits(source)
		t.Logf("%s: %d bytes, %.1f %% of the limit for %s", name, len(source), 100*share, limit)
		if share > 0.5 {
			t.Errorf("%s: uses %.0f %% of the limit for %s, want at most half", name, 100*share, limit)
		}
	}
}
