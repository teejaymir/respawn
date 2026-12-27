package theme

import (
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail"
)

// The example in the repository (see docs/betrieb/theme.md): a theme folder with the one theme
// "signal".
const (
	exampleThemeFolder    = "../../deploy/themes"
	exampleThemeDirectory = exampleThemeFolder + "/signal"
)

// TestExampleThemeSignal checks the example theme "Signal" the way an operator would use it: the
// folder is accepted, every font it references is served, it brings both colour modes and follows
// the choice of the account, every rule sits in a layer of Respawn and no colour is written down
// outside the token section.
// Nothing here checks the look – it guards the rules the theme is built on.
func TestExampleThemeSignal(t *testing.T) {
	folder := os.DirFS(exampleThemeDirectory)

	// 0. the folder works as THEME_DIR: it offers exactly this theme
	if scan := scanThemes(os.DirFS(exampleThemeFolder)); !slices.Equal(scan.themeNames, []string{"signal"}) || scan.hasLegacyFiles {
		t.Errorf("themes in %s: %+v, want signal", exampleThemeFolder, scan)
	}

	// 1. theme.css is read and accepted
	sheet, message := readFolderStylesheet(folder)
	if message != "" || sheet.isEmpty() {
		t.Fatalf("theme.css of the example theme: sheet length %d, message %q", len(sheet.CSS), message)
	}
	css := cssCommentPattern.ReplaceAllString(sheet.CSS, "")

	// 2. every font in url("assets/…") is delivered by /theme/assets/
	service := &Service{activeTheme: "signal", activeFolder: folder}
	fontAddresses := regexp.MustCompile(`url\("assets/([^"]+)"\)`).FindAllStringSubmatch(css, -1)
	if len(fontAddresses) != 4 {
		t.Errorf("theme.css references %d files below assets/, want 4 (two fonts, two character ranges each)", len(fontAddresses))
	}
	for _, address := range fontAddresses {
		asset, err := service.openAsset(address[1])
		if err != nil {
			t.Errorf("font %q is not served: %v", address[1], err)
			continue
		}
		asset.file.Close()
	}

	// 3. light is the default, dark follows the system – and the choice of the account wins: the
	// dark tokens stand twice, for data-color-mode="dark" and for the system unless "light" is chosen
	if !strings.Contains(css, "color-scheme: light") || !strings.Contains(css, "@media (prefers-color-scheme: dark)") ||
		!strings.Contains(css, "color-scheme: dark") {
		t.Error("theme.css brings no light default plus dark mode through prefers-color-scheme")
	}
	if !hasColorModeSelectors(sheet.CSS) {
		t.Error("theme.css is not recognised as supporting the colour mode of an account")
	}
	chosenDark := declarationsOf(css, `:root[data-color-mode="dark"]`)
	systemDark := declarationsOf(css, `:root:not([data-color-mode="light"])`)
	if !strings.Contains(chosenDark, "color-scheme: dark") {
		t.Errorf("the block of the chosen dark mode is missing or sets no dark color-scheme: %q", chosenDark)
	}
	if chosenDark != systemDark {
		t.Errorf("the two dark token blocks differ:\nchosen: %s\nsystem: %s", chosenDark, systemDark)
	}

	// 4. outside @font-face every rule sits in an @layer: an unlayered rule would beat the
	// variants of the built-in CSS (".btn--primary" under ".btn")
	for _, prelude := range topLevelPreludes(css) {
		if !strings.HasPrefix(prelude, "@font-face") && !strings.HasPrefix(prelude, "@layer ") {
			t.Errorf("rule %q is neither @font-face nor inside an @layer", prelude)
		}
	}

	// 5. no colour literal after the token section (which ends where the base elements begin)
	endOfTokens := strings.Index(sheet.CSS, "/* ---------- 3. Base elements")
	if endOfTokens < 0 {
		t.Fatal("marker of section 3 (base elements) not found in theme.css")
	}
	rules := cssCommentPattern.ReplaceAllString(sheet.CSS[endOfTokens:], "")
	colorLiteral := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(|\b(?:white|black)\b[^-]`)
	if found := colorLiteral.FindString(rules); found != "" {
		t.Errorf("colour literal %q outside the token section – use a token", found)
	}
}

// TestExampleThemeSignalMails checks the mail layout of "Signal": it loads without error, only
// redefines the colour blocks, its colours are the tokens of theme.css in both modes and the text
// on them stays readable.
func TestExampleThemeSignalMails(t *testing.T) {
	folder := os.DirFS(exampleThemeDirectory + "/templates")

	// 0. the mail layout is accepted and used for a mail (a zero service composes with the
	// built-in site title and without public address)
	service := &mail.Service{}
	status := service.SetTemplateOverrides(folder)
	if !status.IsLoaded || status.LoadError != "" {
		t.Fatalf("mail layout of the example theme: %+v", status)
	}
	message, err := service.Compose("gast@example.org", "password_reset", map[string]any{
		"ResetURL": "https://lan.example.org/account/reset-password?token=sample", "ValidMinutes": 60,
		"Email": "gast@example.org",
	})
	if err != nil {
		t.Fatalf("composing a mail: %v", err)
	}
	if fallbacks := service.TemplateOverrideStatus().FallbackCount; fallbacks != 0 {
		t.Fatalf("composing fell back to the built-in layout: %s", service.TemplateOverrideStatus().LastFallback)
	}
	if !strings.Contains(message.HTML, "background-color:#ff4d00;color:#121417;") {
		t.Error("the button of the mail is not orange with anthracite text")
	}

	// 1. every block of the theme is one of the colours below, light and dark
	layout, err := os.ReadFile(exampleThemeDirectory + "/templates/mail/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	palette := map[string]string{}
	colorBlock := regexp.MustCompile(`\{\{define "mail_color_([a-z_]+)"\}\}(#[0-9a-f]{6})\{\{end\}\}`)
	for _, block := range colorBlock.FindAllStringSubmatch(string(layout), -1) {
		palette[block[1]] = block[2]
	}
	colorNames := []string{"background", "surface", "surface_raised", "border", "text", "text_muted",
		"link", "accent", "accent_contrast", "accent_line"}
	if len(palette) != 2*len(colorNames) || len(status.OverriddenBlocks) != len(palette) {
		t.Errorf("the mail layout defines %d blocks and %d colours, want %d colour blocks only",
			len(status.OverriddenBlocks), len(palette), 2*len(colorNames))
	}

	// 2. the colours are the tokens of theme.css; the dark mode starts from the light tokens
	sheet, stylesheetError := readFolderStylesheet(os.DirFS(exampleThemeDirectory))
	if stylesheetError != "" {
		t.Fatalf("theme.css: %s", stylesheetError)
	}
	css := cssCommentPattern.ReplaceAllString(sheet.CSS, "")
	_, lightRule, _ := strings.Cut(css, "color-scheme: light;")
	lightRule, _, _ = strings.Cut(lightRule, "}")
	lightTokens := tokensOf(lightRule)
	darkTokens := maps.Clone(lightTokens)
	maps.Copy(darkTokens, tokensOf(declarationsOf(css, `:root[data-color-mode="dark"]`)))
	for prefix, tokens := range map[string]map[string]string{"": lightTokens, "dark_": darkTokens} {
		for _, name := range colorNames {
			token := "--color-" + strings.ReplaceAll(name, "_", "-")
			value := tokens[token]
			// Follow var(--…) references to the colour behind them
			for range len(tokens) {
				reference, isReference := strings.CutPrefix(value, "var(")
				if !isReference {
					break
				}
				value = tokens[strings.TrimSuffix(reference, ")")]
			}
			if palette[prefix+name] == "" || palette[prefix+name] != value {
				t.Errorf("mail_color_%s%s = %q, but %s in theme.css is %q", prefix, name, palette[prefix+name], token, value)
			}
		}

		// 3. contrast (WCAG 2) of the pairs that carry text
		for _, pair := range [][2]string{
			{"text", "background"}, {"text", "surface"}, {"text", "surface_raised"},
			{"text_muted", "surface"}, {"link", "surface"}, {"link", "surface_raised"},
			{"accent_contrast", "accent"},
		} {
			lighter, darker := luminanceOf(t, palette[prefix+pair[0]]), luminanceOf(t, palette[prefix+pair[1]])
			if lighter < darker {
				lighter, darker = darker, lighter
			}
			ratio := (lighter + 0.05) / (darker + 0.05)
			t.Logf("%s%s on %s%s: %.2f", prefix, pair[0], prefix, pair[1], ratio)
			if ratio < 4.5 {
				t.Errorf("%s%s on %s%s has a contrast of %.2f, want at least 4.5", prefix, pair[0], prefix, pair[1], ratio)
			}
		}
	}
}

// tokensOf splits the declarations of a CSS rule into custom property → value.
func tokensOf(declarations string) map[string]string {
	tokens := map[string]string{}
	for declaration := range strings.SplitSeq(declarations, ";") {
		if name, value, isDeclaration := strings.Cut(declaration, ":"); isDeclaration {
			tokens[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	return tokens
}

// luminanceOf is the WCAG 2 luminance of a colour written as #rrggbb.
func luminanceOf(t *testing.T, color string) float64 {
	t.Helper()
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

// topLevelPreludes returns the heads of all blocks that stand at the top level of a stylesheet
// (the text in front of the first "{" of each), whitespace collapsed. Comments must be removed.
func topLevelPreludes(css string) []string {
	var preludes []string
	var head strings.Builder
	depth := 0
	for _, character := range css {
		switch {
		case character == '{':
			if depth == 0 {
				preludes = append(preludes, strings.Join(strings.Fields(head.String()), " "))
				head.Reset()
			}
			depth++
		case character == '}':
			depth--
		case depth == 0:
			head.WriteRune(character)
		}
	}
	return preludes
}

// declarationsOf returns the declarations of the first rule with exactly this selector, whitespace
// collapsed; empty if there is none. Comments must be removed and the rule must not nest others.
func declarationsOf(css, selector string) string {
	_, afterSelector, isFound := strings.Cut(css, selector+" {")
	if !isFound {
		return ""
	}
	body, _, _ := strings.Cut(afterSelector, "}")
	return strings.Join(strings.Fields(body), " ")
}
