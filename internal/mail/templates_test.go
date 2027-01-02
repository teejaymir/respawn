// Tests for the look of the HTML mails: the blocks of web/templates/mail/layout.html (palette,
// styles, dark mode) and the mail templates, which must take their look from those blocks only.

package mail

import (
	"io/fs"
	"maps"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/markdown"
	"respawn/web"
	"respawn/web/templates"
)

var (
	templateCommentPattern = regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}`)
	cssCommentPattern      = regexp.MustCompile(`(?s)/\*.*?\*/`)
	// colorLiteralPattern finds colours written down: #rgb … #rrggbbaa and the colour functions.
	// "#{{.Data.Number}}" (a ticket number) is none.
	colorLiteralPattern = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|(?i:\b(rgba?|hsla?)\()`)
	// styleAttributePattern finds every style attribute, styleCallsPattern the only allowed form.
	styleAttributePattern = regexp.MustCompile(`(?i)\bstyle\s*=`)
	styleCallsPattern     = regexp.MustCompile(`\bstyle="(\{\{template "mail_style_[a-z_]+"\}\})+"`)
	// forbiddenLookPattern finds the other ways to give a mail its own look.
	forbiddenLookPattern = regexp.MustCompile(`(?i)<style\b|\b(bgcolor|color|face)\s*=|<font\b`)
	paletteBlockPattern  = regexp.MustCompile(`\{\{define "mail_color_([a-z_]+)"\}\}(#[0-9a-f]{6})\{\{end\}\}`)
)

// paletteTokens names the token of tokens.css behind every colour of the palette.
var paletteTokens = map[string]string{
	"background":      "--color-background",
	"surface":         "--color-surface",
	"surface_raised":  "--color-surface-raised",
	"border":          "--color-border",
	"text":            "--color-text",
	"text_muted":      "--color-text-muted",
	"link":            "--color-link",
	"accent":          "--color-accent",
	"accent_contrast": "--color-accent-contrast",
	"accent_line":     "--color-accent-line",
}

// darkPalettePrefix distinguishes the blocks of the dark mode: mail_color_dark_….
const darkPalettePrefix = "dark_"

// readTemplate returns the source of an embedded template without its comments.
func readTemplate(t *testing.T, file string) string {
	t.Helper()
	content, err := fs.ReadFile(templates.Files, file)
	if err != nil {
		t.Fatalf("reading %s: %v", file, err)
	}
	return templateCommentPattern.ReplaceAllString(string(content), "")
}

// loadPalette reads the colour blocks of the built-in layout: name without "mail_color_" → colour.
func loadPalette(t *testing.T) map[string]string {
	t.Helper()
	palette := map[string]string{}
	for _, block := range paletteBlockPattern.FindAllStringSubmatch(readTemplate(t, htmlLayoutFile), -1) {
		palette[block[1]] = block[2]
	}
	if len(palette) != 2*len(paletteTokens) {
		t.Fatalf("palette has %d colour blocks, want %d: %v", len(palette), 2*len(paletteTokens), palette)
	}
	return palette
}

// TestMailTemplatesTakeTheirLookFromTheLayout: no mail writes down a colour or a style of its own,
// and the layout writes colours only into its palette blocks – otherwise a palette could not
// restyle all mails.
func TestMailTemplatesTakeTheirLookFromTheLayout(t *testing.T) {
	htmlFiles, err := fs.Glob(templates.Files, mailTemplateDirectory+"/*.html")
	if err != nil || len(htmlFiles) < 2 {
		t.Fatalf("mail templates not found: %v %v", htmlFiles, err)
	}
	for _, file := range htmlFiles {
		source := readTemplate(t, file)
		if file == htmlLayoutFile {
			source = paletteBlockPattern.ReplaceAllString(source, "")
		} else if found := forbiddenLookPattern.FindString(source); found != "" {
			t.Errorf("%s: %q gives the mail a look of its own", file, found)
		}
		if found := colorLiteralPattern.FindAllString(source, -1); found != nil {
			t.Errorf("%s: colour literals %q outside the palette blocks", file, found)
		}
		if all, calls := len(styleAttributePattern.FindAllString(source, -1)), len(styleCallsPattern.FindAllString(source, -1)); all != calls {
			t.Errorf("%s: %d of %d style attributes are more than calls of style blocks", file, all-calls, all)
		}
	}
}

// TestMailsCallOnlyStyleBlocksWithoutData: the blocks of the layout can be replaced by a theme,
// so the mails must never hand them data – a theme would get to see links with tokens and names.
// The only other call allowed is a helper of the mail file itself, which a theme cannot replace
// (reservedMailBlocks).
func TestMailsCallOnlyStyleBlocksWithoutData(t *testing.T) {
	reserved, err := reservedMailBlocks()
	if err != nil {
		t.Fatal(err)
	}
	names, err := mailNames()
	if err != nil {
		t.Fatal(err)
	}
	callPattern := regexp.MustCompile(`\{\{-?\s*(?:template|block)\s+"([^"]+)"\s*([^}]*?)\s*-?\}\}`)
	for _, name := range names {
		file := path.Join(mailTemplateDirectory, name+".html")
		for _, call := range callPattern.FindAllStringSubmatch(readTemplate(t, file), -1) {
			isStyleCall := strings.HasPrefix(call[1], "mail_style_") && call[2] == ""
			if !isStyleCall && !reserved[call[1]] {
				t.Errorf("%s: %q hands a block a theme can replace more than nothing", file, call[0])
			}
		}
	}
}

// TestBuiltInPaletteMatchesTokensCSS keeps the colours of the mails in step with the site, in the
// light and in the dark mode.
func TestBuiltInPaletteMatchesTokensCSS(t *testing.T) {
	content, err := web.StaticFileContent("css/tokens.css")
	if err != nil {
		t.Fatalf("reading tokens.css: %v", err)
	}
	css := cssCommentPattern.ReplaceAllString(string(content), "")

	// declarationsAfter returns the tokens of the first rule from marker on
	declarationsAfter := func(marker string) map[string]string {
		_, rule, found := strings.Cut(css, marker)
		if !found {
			t.Fatalf("tokens.css lacks %q", marker)
		}
		rule, _, _ = strings.Cut(rule, "}")
		declarations := map[string]string{}
		for declaration := range strings.SplitSeq(rule, ";") {
			if name, value, isDeclaration := strings.Cut(declaration, ":"); isDeclaration {
				declarations[strings.TrimSpace(name)] = strings.TrimSpace(value)
			}
		}
		return declarations
	}
	// The first rule holds what both modes share, such as --color-accent: var(--brand-primary)
	sharedTokens := declarationsAfter(":root {")
	modes := map[string]string{"": "color-scheme: light;", darkPalettePrefix: "color-scheme: dark;"}
	palette := loadPalette(t)
	for prefix, marker := range modes {
		tokens := maps.Clone(sharedTokens)
		maps.Copy(tokens, declarationsAfter(marker))
		for color, token := range paletteTokens {
			value := tokens[token]
			// Follow var(--…) references to the colour behind them
			for range len(tokens) {
				reference, isReference := strings.CutPrefix(value, "var(")
				if !isReference {
					break
				}
				value = tokens[strings.TrimSuffix(reference, ")")]
			}
			if palette[prefix+color] != value {
				t.Errorf("mail_color_%s%s = %q, but %s in tokens.css is %q", prefix, color, palette[prefix+color], token, value)
			}
		}
	}
}

// TestMailPaletteContrast checks the contrast (WCAG 2) of the text colours in both modes.
func TestMailPaletteContrast(t *testing.T) {
	// luminance of a colour written as #rrggbb
	luminance := func(color string) float64 {
		number, err := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 32)
		if err != nil {
			t.Fatalf("colour %q: %v", color, err)
		}
		channel := func(shift int) float64 {
			value := float64((number>>shift)&0xff) / 255
			if value <= 0.04045 {
				return value / 12.92
			}
			return math.Pow((value+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(16) + 0.7152*channel(8) + 0.0722*channel(0)
	}
	palette := loadPalette(t)
	// foreground, background of the pairs that carry text
	pairs := [][2]string{
		{"text", "background"}, {"text", "surface"}, {"text", "surface_raised"},
		{"text_muted", "surface"}, {"link", "surface"}, {"link", "surface_raised"},
		{"accent_contrast", "accent"},
	}
	const minimumContrast = 4.5
	for _, prefix := range []string{"", darkPalettePrefix} {
		for _, pair := range pairs {
			lighter, darker := luminance(palette[prefix+pair[0]]), luminance(palette[prefix+pair[1]])
			if lighter < darker {
				lighter, darker = darker, lighter
			}
			if ratio := (lighter + 0.05) / (darker + 0.05); ratio < minimumContrast {
				t.Errorf("%s%s on %s%s has a contrast of %.2f, want at least %.1f", prefix, pair[0], prefix, pair[1], ratio, minimumContrast)
			}
		}
	}
}

// sampleMailData holds every field any mail template reads, so that one value renders all of them.
func sampleMailData() map[string]any {
	return map[string]any{
		"Address": "Hallenweg 1", "Amount": "25,00 €", "Author": "Orga01", "Category": "Technik",
		"ClosesAt":   "13.11.2026, 18:00 Uhr",
		"ConfirmURL": "https://lan.example.org/account/confirm-email?token=sample",
		"Email":      "gast@example.org", "Event": "Winter-LAN", "Excerpt": "Mein Rechner startet nicht.",
		"IsHighscore": false, "IsTest": true, "Link": "https://lan.example.org/events/1", "Location": "Halle",
		"LoginURL": "https://lan.example.org/login",
		"Match": map[string]any{"Team": "Rot", "Opponent": "Blau", "Label": "Runde 1",
			"StartsAt": "Fr 13.11., 18:00", "Note": "Bitte pünktlich."},
		"NewsURL": "https://lan.example.org/news/1", "Number": 7, "Period": "13.–15.11.2026",
		"Reason":   map[string]any{"Kind": "event", "Name": "Winter-LAN"},
		"ResetURL": "https://lan.example.org/account/reset-password?token=sample",
		"Seat":     "A-01", "Status": "angemeldet", "Subject": "Es geht los", "SubmissionsEndAt": "Sa 14.11., 12:00",
		"Team": "Rot", "Tournament": "Pokal", "ValidHours": 48, "ValidMinutes": 60,
		"BodyHTML": markdown.RenderMail("[Zum Event](/events/1)\n\n> Zitat", "https://lan.example.org"),
		"BodyText": "Zum Event",
		// the payment mails (notifications.EventPaymentEmailData)
		"IsOnlyPayer": false, "IsPaidByOther": true, "People": []string{"anna", "bob"}, "Payer": "anna", "Participant": "bob",
		"PaidAmount": "", "IsEventFree": false,
		// the notice about a one-time code (secondfactor.changeNotice)
		"IsSetUp": false, "IsByOrga": true,
	}
}

// TestEveryMailRendersInTheLayout renders all mails with and without public address, in the other
// branches of the templates too, and checks the frame, the dark mode and that html/template
// rejected nothing in the styles.
func TestEveryMailRendersInTheLayout(t *testing.T) {
	textFiles, err := fs.Glob(templates.Files, mailTemplateDirectory+"/*.txt")
	if err != nil {
		t.Fatal(err)
	}
	otherBranches := sampleMailData()
	maps.Copy(otherBranches, map[string]any{"Seat": "", "IsHighscore": true, "IsTest": false,
		"NewsURL": "", "Location": "", "Author": "",
		"IsOnlyPayer": true, "IsPaidByOther": false, "Payer": "", "Participant": "", "PaidAmount": "30,00 €", "IsEventFree": true,
		"IsSetUp": true, "IsByOrga": false})
	// A tournament may start without a known first match; next_match always has one
	withoutMatch := maps.Clone(otherBranches)
	maps.Copy(withoutMatch, map[string]any{"IsHighscore": false, "Match": nil})
	palette := loadPalette(t)
	wantedParts := []string{
		`<meta name="color-scheme" content="light dark">`,
		`<meta name="supported-color-schemes" content="light dark">`,
		"@media (prefers-color-scheme: dark)",
		".mail-button { background-color: " + palette["dark_accent"] + " !important;",
		`class="mail-card"`,
		"border-top:4px solid " + palette["accent"] + ";",
		"Mein Konto → Benachrichtigungen",
	}

	var names []string
	for _, textFile := range textFiles {
		if name := strings.TrimSuffix(path.Base(textFile), ".txt"); name != "layout" {
			names = append(names, name)
		}
	}
	if !slices.Contains(names, "circular_mail") || !slices.Contains(names, "password_reset") {
		t.Fatalf("mail templates not found: %v", names)
	}
	for _, name := range names {
		variants := map[string]LayoutData{
			"with address": {SiteTitle: "Respawn", SiteURL: "https://lan.example.org",
				NotificationsURL: "https://lan.example.org/account#notifications", Data: sampleMailData()},
			"other branches": {SiteTitle: "Respawn", Data: otherBranches},
		}
		if name == "tournament_started" {
			variants["without match"] = LayoutData{SiteTitle: "Respawn", Data: withoutMatch}
		}
		if name == "second_factor_changed" {
			variants["removed by the owner"] = LayoutData{SiteTitle: "Respawn", Data: map[string]any{"IsSetUp": false, "IsByOrga": false}}
		}
		for variant, layoutData := range variants {
			_, _, html, err := renderMail(name, layoutData)
			if err != nil {
				t.Errorf("%s (%s): %v", name, variant, err)
				continue
			}
			for _, wanted := range wantedParts {
				if !strings.Contains(html, wanted) {
					t.Errorf("%s (%s): HTML lacks %q", name, variant, wanted)
				}
			}
			for _, unwanted := range []string{"ZgotmplZ", `style=""`, "{{"} {
				if strings.Contains(html, unwanted) {
					t.Errorf("%s (%s): HTML contains %q", name, variant, unwanted)
				}
			}
		}
	}
}

// TestCircularMailColorsItsMarkdown: the Markdown of a circular mail carries no inline styles; its
// links and quotes get their colours through the .mail-content rules, in both modes.
func TestCircularMailColorsItsMarkdown(t *testing.T) {
	_, _, html, err := renderMail("circular_mail", LayoutData{SiteTitle: "Respawn", Data: sampleMailData()})
	if err != nil {
		t.Fatal(err)
	}
	palette := loadPalette(t)
	for _, wanted := range []string{
		`<div class="mail-content" style="word-break:break-word;">`,
		`<a href="https://lan.example.org/events/1">Zum Event</a>`,
		"<blockquote>",
		".mail-content a { color: " + palette["link"] + "; }",
		".mail-link, .mail-content a { color: " + palette["dark_link"] + " !important; }",
		".mail-content blockquote {",
	} {
		if !strings.Contains(html, wanted) {
			t.Errorf("circular mail lacks %q:\n%s", wanted, html)
		}
	}
}

// TestMailFrameGetsNoMailData: the frame sees only the narrow FrameData, so a layout reading .Data
// fails instead of printing links or names of the mail.
func TestMailFrameGetsNoMailData(t *testing.T) {
	parsed, err := parseHTMLTemplate("test", "mail/test.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsed.New("mail_layout").Parse(`{{.Data}}{{.Content}}`); err != nil {
		t.Fatal(err)
	}
	if html, err := renderHTML(parsed, LayoutData{SiteTitle: "Respawn", Data: "secret"}); err == nil {
		t.Errorf("the frame could read .Data: %q", html)
	}
}
