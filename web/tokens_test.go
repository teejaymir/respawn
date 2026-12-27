// Tests for the design tokens: the built-in look has a light and a dark mode (static/css/tokens.css).

package web

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The rules of tokens.css in the order they must stand in (see the file's header).
const (
	sharedTokensSelector = ":root"
	lightTokensSelector  = ":root"
	chosenDarkSelector   = `:root:where([data-color-mode="dark"])`
	systemDarkSelector   = `:root:where(:not([data-color-mode="light"]))`
)

var (
	tokenCommentPattern  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	tokenRulePattern     = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	tokenVariablePattern = regexp.MustCompile(`^var\((--[a-z0-9-]+)\)$`)
	// tokenColorMixPattern is the one form of color-mix() tokens.css uses: two colours (a token or
	// #rrggbb) in sRGB, the share of the first in whole percent.
	tokenColorMixPattern = regexp.MustCompile(`^color-mix\(in srgb, (var\(--[a-z0-9-]+\)|#[0-9a-f]{6}) (\d+)%, (var\(--[a-z0-9-]+\)|#[0-9a-f]{6})\)$`)
)

// tokenModes are the declarations of tokens.css, split by the rule they stand in.
type tokenModes struct {
	shared, light, chosenDark, systemDark map[string]string
}

// parseDeclarations splits the inside of a CSS rule into its properties and their values.
func parseDeclarations(block string) map[string]string {
	declarations := map[string]string{}
	for declaration := range strings.SplitSeq(block, ";") {
		name, value, found := strings.Cut(declaration, ":")
		if found {
			declarations[strings.TrimSpace(name)] = strings.Join(strings.Fields(value), " ")
		}
	}
	return declarations
}

// loadTokenModes reads tokens.css and checks that it consists of exactly the four rules.
func loadTokenModes(t *testing.T) tokenModes {
	t.Helper()
	content, err := StaticFileContent("css/tokens.css")
	if err != nil {
		t.Fatalf("reading tokens.css: %v", err)
	}
	css := tokenCommentPattern.ReplaceAllString(string(content), "")
	if !strings.Contains(css, "@media (prefers-color-scheme: dark)") {
		t.Fatal("tokens.css does not follow the system: no prefers-color-scheme rule")
	}

	var selectors []string
	var rules []map[string]string
	for _, rule := range tokenRulePattern.FindAllStringSubmatch(css, -1) {
		selectors = append(selectors, strings.TrimSpace(rule[1]))
		rules = append(rules, parseDeclarations(rule[2]))
	}
	wantSelectors := []string{sharedTokensSelector, lightTokensSelector, chosenDarkSelector, systemDarkSelector}
	if !slices.Equal(selectors, wantSelectors) {
		t.Fatalf("rules of tokens.css = %q, want %q", selectors, wantSelectors)
	}
	return tokenModes{shared: rules[0], light: rules[1], chosenDark: rules[2], systemDark: rules[3]}
}

// TestColorModesDefineTheSameTokens: both ways into the dark mode give the same look, and no token of
// one mode is missing in the other – a colour added only for the dark mode would be missing by day.
func TestColorModesDefineTheSameTokens(t *testing.T) {
	modes := loadTokenModes(t)
	if !maps.Equal(modes.chosenDark, modes.systemDark) {
		t.Errorf("the two dark rules differ:\nchosen: %v\nsystem: %v", modes.chosenDark, modes.systemDark)
	}
	lightNames := slices.Sorted(maps.Keys(modes.light))
	darkNames := slices.Sorted(maps.Keys(modes.chosenDark))
	if !slices.Equal(lightNames, darkNames) {
		t.Errorf("light and dark rule define different tokens:\nlight: %v\ndark:  %v", lightNames, darkNames)
	}
	for name := range modes.shared {
		if _, isInMode := modes.light[name]; isInMode {
			t.Errorf("%s is defined for both modes and again per mode", name)
		}
	}
}

// TestSharedTokensHoldOnlyModeIndependentColors: the rule for both modes writes down a colour only for
// the brand, the banner (dark in both modes) and the Discord card (Discord's own look). Every other
// colour there has to point at tokens, so that it follows the mode.
func TestSharedTokensHoldOnlyModeIndependentColors(t *testing.T) {
	modeIndependent := []string{"--brand-primary", "--brand-secondary", "--color-brand-text"}
	for name, value := range loadTokenModes(t).shared {
		hasLiteralColor := strings.Contains(value, "#") || strings.Contains(value, "rgb(") || strings.Contains(value, "hsl(")
		if hasLiteralColor && !slices.Contains(modeIndependent, name) && !strings.HasPrefix(name, "--color-discord-") {
			t.Errorf("%s: %q is a fixed colour for both modes – move it into the rules per mode", name, value)
		}
	}
}

// TestColorModeContrast checks the contrast (WCAG 2) of text, lines and seat numbers in both modes.
func TestColorModeContrast(t *testing.T) {
	modes := loadTokenModes(t)
	surfaces := []string{"--color-background", "--color-surface", "--color-surface-raised", "--color-row-highlight", "--color-row-stripe"}
	textTokens := []string{"--color-text", "--color-text-muted", "--color-heading", "--color-link", "--color-accent-2",
		"--color-success", "--color-warning", "--color-danger", "--color-rank-1", "--color-rank-2", "--color-rank-3"}
	// The thumb of a scrollbar is a control that has to be found (#176): like a line, 3:1 on every surface
	lineTokens := []string{"--color-focus", "--color-accent-line", "--color-scrollbar-thumb"}
	// foreground, background of the other pairs that carry text
	textPairs := [][2]string{
		{"--color-accent-contrast", "--color-accent"},
		{"--color-accent-contrast", "--color-accent-hover"},
		{"--color-seating-label", "--color-seating-floor"},
		{"--color-seating-number", "--color-seating-seat"},
		{"--color-seating-number", "--color-seat-own"},
		{"--color-seat-number-light", "--color-seat-taken"},
		{"--color-brand-text", "--color-banner-background"},
		{"--color-brand-text-rest", "--color-banner-background"},
	}
	const minimumTextContrast, minimumLineContrast = 4.5, 3.0
	// A highlighted row has to stand out from the table it lies in (the surface), without being
	// stronger than the text on it allows: at 1.1:1 the tint is just visible, at night too.
	const minimumRowHighlightStep = 1.1
	// The stripe of every second row has to be seen on the surface, and the highlight on the stripe
	const minimumRowStripeStep, minimumHighlightOverStripeStep = 1.05, 1.05

	for modeName, modeTokens := range map[string]map[string]string{"light": modes.light, "dark": modes.chosenDark} {
		tokens := maps.Clone(modes.shared)
		maps.Copy(tokens, modeTokens)
		check := func(foreground, background string, minimum float64) {
			ratio := contrastRatio(t, resolveToken(t, tokens, foreground), resolveToken(t, tokens, background))
			if ratio < minimum {
				t.Errorf("%s: %s on %s has a contrast of %.2f, want at least %.1f", modeName, foreground, background, ratio, minimum)
			}
		}
		for _, surface := range surfaces {
			for _, textToken := range textTokens {
				check(textToken, surface, minimumTextContrast)
			}
			for _, lineToken := range lineTokens {
				check(lineToken, surface, minimumLineContrast)
			}
		}
		for _, pair := range textPairs {
			check(pair[0], pair[1], minimumTextContrast)
		}
		check("--color-row-highlight", "--color-surface", minimumRowHighlightStep)
		// The stripe of every second row (#188) is a faint step from the surface; the highlight of a
		// clickable row has to stay clear of it – it is stronger than the stripe, and on a striped row the
		// highlight still differs from the row it replaces
		stripeStep := contrastRatio(t, resolveToken(t, tokens, "--color-row-stripe"), resolveToken(t, tokens, "--color-surface"))
		highlightStep := contrastRatio(t, resolveToken(t, tokens, "--color-row-highlight"), resolveToken(t, tokens, "--color-surface"))
		if stripeStep < minimumRowStripeStep || stripeStep >= highlightStep {
			t.Errorf("%s: --color-row-stripe differs from --color-surface by %.3f:1, want at least %.2f:1 and less than the highlight (%.3f:1)",
				modeName, stripeStep, minimumRowStripeStep, highlightStep)
		}
		check("--color-row-highlight", "--color-row-stripe", minimumHighlightOverStripeStep)
		// ... and against the groove it slides in
		check("--color-scrollbar-thumb", "--color-scrollbar-track", minimumLineContrast)
	}
}

// TestPrimaryButtonContrastOnHover checks that the text on the violet button stays readable under the mouse in both
// modes. ".btn:hover" gives every button the colour of headings, which is dark in the light mode, and it wins over the
// text colour of ".btn--primary" – so ".btn--primary:hover" has to set its own.
func TestPrimaryButtonContrastOnHover(t *testing.T) {
	content, err := StaticFileContent("css/components.css")
	if err != nil {
		t.Fatalf("reading components.css: %v", err)
	}
	css := tokenCommentPattern.ReplaceAllString(string(content), "")
	rules := map[string]map[string]string{}
	for _, rule := range tokenRulePattern.FindAllStringSubmatch(css, -1) {
		rules[strings.TrimSpace(rule[1])] = parseDeclarations(rule[2])
	}
	background := rules[".btn--primary:hover"]["background"]
	textColor, isSet := rules[".btn--primary:hover"]["color"]
	if !isSet {
		textColor = rules[".btn:hover"]["color"]
	}
	if background == "" || textColor == "" {
		t.Fatalf("hover colours of the primary button not found: background %q, text %q", background, textColor)
	}

	const minimumTextContrast = 4.5
	modes := loadTokenModes(t)
	for modeName, modeTokens := range map[string]map[string]string{"light": modes.light, "dark": modes.chosenDark} {
		tokens := maps.Clone(modes.shared)
		maps.Copy(tokens, modeTokens)
		ratio := contrastRatio(t, resolveColorOperand(t, tokens, textColor), resolveColorOperand(t, tokens, background))
		if ratio < minimumTextContrast {
			t.Errorf("%s: %s on %s has a contrast of %.2f, want at least %.1f", modeName, textColor, background, ratio, minimumTextContrast)
		}
	}
}

// TestMixColors checks the colour mixing the contrast test uses for color-mix() tokens, with values
// worked out by hand: the share of the first colour is given in percent, channels are rounded.
func TestMixColors(t *testing.T) {
	tests := []struct {
		name         string
		first        string
		firstPercent float64
		second, want string
	}{
		{"half and half rounds up", "#ffffff", 50, "#000000", "#808080"},
		{"light row highlight", "#5b21c9", 10, "#ffffff", "#efe9fa"},
		{"dark row highlight", "#b08cff", 14, "#17151c", "#2c263c"},
		{"all of the first", "#123456", 100, "#ffffff", "#123456"},
		{"none of the first", "#123456", 0, "#ffffff", "#ffffff"},
	}
	for _, test := range tests {
		if got := mixColors(t, test.first, test.firstPercent, test.second); got != test.want {
			t.Errorf("%s: mixColors(%s, %.0f%%, %s) = %s, want %s", test.name, test.first, test.firstPercent, test.second, got, test.want)
		}
	}
}

// TestResolveColorMixToken checks that a color-mix() token is resolved through the tokens it names,
// as the browser does.
func TestResolveColorMixToken(t *testing.T) {
	tokens := map[string]string{
		"--color-accent-line":   "var(--color-accent-2)",
		"--color-accent-2":      "#5b21c9",
		"--color-surface":       "#ffffff",
		"--color-row-highlight": "color-mix(in srgb, var(--color-accent-line) 10%, var(--color-surface))",
		"--color-literal-mix":   "color-mix(in srgb, #000000 25%, #ffffff)",
	}
	if got := resolveToken(t, tokens, "--color-row-highlight"); got != "#efe9fa" {
		t.Errorf("--color-row-highlight resolves to %s, want #efe9fa", got)
	}
	if got := resolveToken(t, tokens, "--color-literal-mix"); got != "#bfbfbf" {
		t.Errorf("--color-literal-mix resolves to %s, want #bfbfbf", got)
	}
}

// resolveToken follows var(--…) references until a value is written down; a color-mix() of two
// colours is mixed (its colours are resolved the same way).
func resolveToken(t *testing.T, tokens map[string]string, name string) string {
	t.Helper()
	for range len(tokens) {
		value, isDefined := tokens[name]
		if !isDefined {
			t.Fatalf("token %s is not defined", name)
		}
		if mix := tokenColorMixPattern.FindStringSubmatch(value); mix != nil {
			firstPercent, err := strconv.ParseFloat(mix[2], 64)
			if err != nil || firstPercent > 100 {
				t.Fatalf("token %s: share %q of color-mix() is not a percentage", name, mix[2])
			}
			return mixColors(t, resolveColorOperand(t, tokens, mix[1]), firstPercent, resolveColorOperand(t, tokens, mix[3]))
		}
		reference := tokenVariablePattern.FindStringSubmatch(value)
		if reference == nil {
			return value
		}
		name = reference[1]
	}
	t.Fatalf("token %s refers to itself", name)
	return ""
}

// resolveColorOperand turns one colour of a color-mix() – a token or #rrggbb – into #rrggbb.
func resolveColorOperand(t *testing.T, tokens map[string]string, operand string) string {
	t.Helper()
	if reference := tokenVariablePattern.FindStringSubmatch(operand); reference != nil {
		return resolveToken(t, tokens, reference[1])
	}
	return operand
}

// mixColors mixes two colours written as #rrggbb in sRGB like color-mix(in srgb, …): firstPercent
// of the first, the rest of the second, each channel rounded. The result is written as #rrggbb.
func mixColors(t *testing.T, first string, firstPercent float64, second string) string {
	t.Helper()
	firstChannels, secondChannels := colorChannels(t, first), colorChannels(t, second)
	share := firstPercent / 100
	var mixed [3]int
	for i := range mixed {
		mixed[i] = int(math.Round(firstChannels[i]*share + secondChannels[i]*(1-share)))
	}
	return fmt.Sprintf("#%02x%02x%02x", mixed[0], mixed[1], mixed[2])
}

// colorChannels returns the red, green and blue channel (0 to 255) of a colour written as #rrggbb.
func colorChannels(t *testing.T, color string) [3]float64 {
	t.Helper()
	number, err := strconv.ParseUint(strings.TrimPrefix(color, "#"), 16, 32)
	if err != nil || len(color) != len("#rrggbb") {
		t.Fatalf("colour %q is not written as #rrggbb", color)
	}
	return [3]float64{float64((number >> 16) & 0xff), float64((number >> 8) & 0xff), float64(number & 0xff)}
}

// contrastRatio is the WCAG 2 contrast of two colours written as #rrggbb.
func contrastRatio(t *testing.T, first, second string) float64 {
	t.Helper()
	lighter, darker := relativeLuminance(t, first), relativeLuminance(t, second)
	if lighter < darker {
		lighter, darker = darker, lighter
	}
	return (lighter + 0.05) / (darker + 0.05)
}

// relativeLuminance is the WCAG 2 luminance of a colour written as #rrggbb.
func relativeLuminance(t *testing.T, color string) float64 {
	t.Helper()
	channels := colorChannels(t, color)
	linear := func(channel float64) float64 {
		value := channel / 255
		if value <= 0.04045 {
			return value / 12.92
		}
		return math.Pow((value+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(channels[0]) + 0.7152*linear(channels[1]) + 0.0722*linear(channels[2])
}
