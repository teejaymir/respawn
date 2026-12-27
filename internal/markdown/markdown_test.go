// Unit tests for the Markdown package: it is the XSS defence for news, articles
// and sponsors, so every test here checks that untrusted input stays harmless
// (or that the helpers for short texts and cover images read the right parts).

package markdown

import (
	"slices"
	"strings"
	"testing"
)

func TestRenderDropsRawHTML(t *testing.T) {
	cases := map[string]string{
		"script block":     "<script>alert(1)</script>",
		"inline script":    "Hallo <script>alert(1)</script> Welt",
		"image with event": `<img src=x onerror="alert(1)">`,
		"iframe":           `<iframe src="https://evil.example"></iframe>`,
		"style":            "<style>body{display:none}</style>",
		"svg":              `<svg onload="alert(1)"></svg>`,
	}
	for name, source := range cases {
		rendered := strings.ToLower(string(Render(source)))
		for _, forbidden := range []string{"<script", "onerror", "<iframe", "<style", "<svg", "onload"} {
			if strings.Contains(rendered, forbidden) {
				t.Errorf("%s: output contains %q: %s", name, forbidden, rendered)
			}
		}
	}
}

func TestRenderNeutralisesDangerousURLs(t *testing.T) {
	cases := map[string]string{
		"javascript link":       "[klick](javascript:alert(1))",
		"javascript upper case": "[klick](JavaScript:alert(1))",
		"vbscript link":         "[klick](vbscript:msgbox(1))",
		"javascript image":      "![x](javascript:alert(1))",
		"svg data image":        "![x](data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+)",
		"html data link":        "[x](data:text/html,<script>alert(1)</script>)",
		"javascript reference":  "[klick][ref]\n\n[ref]: javascript:alert(1)",
	}
	for name, source := range cases {
		rendered := strings.ToLower(string(Render(source)))
		// Checked as attribute values: the text of a link may show the target escaped.
		for _, forbidden := range []string{`="javascript:`, `="vbscript:`, `="data:image/svg`, `="data:text/html`, "<script"} {
			if strings.Contains(rendered, forbidden) {
				t.Errorf("%s: output contains %q: %s", name, forbidden, rendered)
			}
		}
	}
}

func TestRenderEscapesTextAndAttributes(t *testing.T) {
	rendered := string(Render(`![a" onerror="alert(1)](/media/x.png "Titel\" onload=\"y") und <b>fett</b> & "zitat"`))
	if !strings.Contains(rendered, "<img") {
		t.Fatalf("image not rendered: %s", rendered)
	}
	if strings.Contains(rendered, `onerror="`) || strings.Contains(rendered, `onload="`) {
		t.Errorf("attribute injection: %s", rendered)
	}
	if strings.Contains(rendered, "<b>") {
		t.Errorf("raw inline HTML kept: %s", rendered)
	}
}

func TestRenderKeepsNormalMarkdown(t *testing.T) {
	rendered := string(Render("# Titel\n\n**fett** und [Link](https://respawn.example/info)\nneue Zeile\n\n- a\n- b\n\n| A | B |\n|---|---|\n| 1 | 2 |"))
	for _, expected := range []string{"<h1", "<strong>fett</strong>", `<a href="https://respawn.example/info">Link</a>`, "<br", "<li>a</li>", "<table>"} {
		if !strings.Contains(rendered, expected) {
			t.Errorf("missing %q in %s", expected, rendered)
		}
	}
}

func TestPlainText(t *testing.T) {
	cases := map[string]string{
		"# Titel\n\nText mit **fett** und _kursiv_.":                     "Titel Text mit fett und kursiv.",
		"![Alt-Text gehört nicht dazu](/media/x) Rest":                   "Rest",
		"Zeile 1\nZeile 2\n\n\n   Absatz":                                "Zeile 1 Zeile 2 Absatz",
		"[Link-Text](https://example.org) und <https://respawn.example>": "Link-Text und https://respawn.example",
		"Vorher\n\n<script>alert(1)</script>\n\nDanach":                  "Vorher Danach",
	}
	for source, want := range cases {
		if got := PlainText(source); got != want {
			t.Errorf("PlainText(%q) = %q, want %q", source, got, want)
		}
	}
}

// TestExcerpt checks that teasers are cut at a character (not byte) limit and
// marked with " …" only when shortened.
func TestExcerpt(t *testing.T) {
	cases := []struct {
		source        string
		maxCharacters int
		want          string
	}{
		{"Kurzer **Text**", 20, "Kurzer Text"},
		{"Genau zehn", 10, "Genau zehn"},
		{"Ein längerer Text", 4, "Ein …"}, // trailing space before the cut is trimmed
		{"Ärger über Öl", 5, "Ärger …"},   // umlauts count as one character
	}
	for _, testCase := range cases {
		if got := Excerpt(testCase.source, testCase.maxCharacters); got != testCase.want {
			t.Errorf("Excerpt(%q, %d) = %q, want %q", testCase.source, testCase.maxCharacters, got, testCase.want)
		}
	}
}

func TestImageURLs(t *testing.T) {
	source := "![a](/media/eins) Text ![b][ref] [kein Bild](/media/link)\n\n[ref]: https://example.org/zwei.png"
	want := []string{"/media/eins", "https://example.org/zwei.png"}
	if got := ImageURLs(source); !slices.Equal(got, want) {
		t.Errorf("ImageURLs = %v, want %v", got, want)
	}
}

func TestLinkURLs(t *testing.T) {
	source := "[a](/media/eins/original) ![Bild](/media/bild) <https://respawn.example/x> [b][ref]\n\n[ref]: /info"
	want := []string{"/media/eins/original", "https://respawn.example/x", "/info"}
	if got := LinkURLs(source); !slices.Equal(got, want) {
		t.Errorf("LinkURLs = %v, want %v", got, want)
	}
}

func TestFirstImage(t *testing.T) {
	cases := map[string]string{
		"![a](//evil.example/x.png) ![b](/media/gut)":                     "/media/gut",
		"![a](javascript:alert(1)) ![b](https://example.org/b.png)":       "https://example.org/b.png",
		"![a](data:image/png;base64,AAAA) ![b](http://example.org/c.png)": "http://example.org/c.png",
		"![a](ftp://example.org/x.png)":                                   "",
		"Kein Bild":                                                       "",
	}
	for source, want := range cases {
		if got := FirstImage(source); got != want {
			t.Errorf("FirstImage(%q) = %q, want %q", source, got, want)
		}
	}
}
