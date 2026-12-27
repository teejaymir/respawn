package theme

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"respawn/web"
)

// newFolderService builds a service over the given theme folder without a database; the theme is
// taken into use as if it were stored.
func newFolderService(folder fstest.MapFS, activeTheme string) *Service {
	service := &Service{folder: folder, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	service.applyTheme(scanThemes(folder), activeTheme)
	return service
}

// TestOpenAsset checks which files /theme/assets/ delivers: only known types below assets/,
// no hidden files, no scripts or SVG, no paths with ".." – and nothing without an active theme.
func TestOpenAsset(t *testing.T) {
	folder := fstest.MapFS{
		"alpha/assets/fonts/title.woff2": {Data: []byte("font")},
		"alpha/assets/logo.PNG":          {Data: []byte("png")},
		"alpha/assets/app.js":            {Data: []byte("alert(1)")},
		"alpha/assets/icon.svg":          {Data: []byte("<svg/>")},
		"alpha/assets/.secret.css":       {Data: []byte("x")},
		"alpha/assets/.git/config.css":   {Data: []byte("x")},
		"alpha/assets/dir.css/inner.png": {Data: []byte("x")},
		"alpha/theme.css":                {Data: []byte("body{}")},
		"beta/assets/other.png":          {Data: []byte("png")},
		"assets/outside.png":             {Data: []byte("png")},
	}
	service := newFolderService(folder, "alpha")
	testCases := map[string]string{ // path → content type, empty = not found
		"fonts/title.woff2":     "font/woff2",
		"logo.PNG":              "image/png",
		"app.js":                "",
		"icon.svg":              "",
		".secret.css":           "",
		".git/config.css":       "",
		"../theme.css":          "",
		"fonts/../../theme.css": "",
		"/etc/passwd.css":       "",
		"dir.css":               "", // a directory
		"missing.png":           "",
		"other.png":             "", // belongs to another theme
		"outside.png":           "", // directly in the theme folder, no theme
	}
	for assetPath, wantContentType := range testCases {
		asset, err := service.openAsset(assetPath)
		if wantContentType == "" {
			if err == nil {
				asset.file.Close()
				t.Errorf("%s: delivered, want not found", assetPath)
			}
			continue
		}
		if err != nil || asset.contentType != wantContentType {
			t.Errorf("%s: content type %q, error %v; want %q", assetPath, asset.contentType, err, wantContentType)
			continue
		}
		asset.file.Close()
	}

	for _, activeTheme := range []string{"", "missing"} {
		service = newFolderService(folder, activeTheme)
		for _, assetPath := range []string{"logo.PNG", "outside.png"} {
			if _, err := service.openAsset(assetPath); err == nil {
				t.Errorf("active theme %q: asset %s delivered", activeTheme, assetPath)
			}
		}
	}
}

// TestIsThemeName checks the rule for theme names: letters of both cases, digits, "-" and "_",
// at most 64 characters, and never "templates" or "assets" in any spelling.
func TestIsThemeName(t *testing.T) {
	testCases := map[string]bool{
		"Signal": true, "MyEvent": true, "2026": true, "my-event_2": true, strings.Repeat("A", 64): true,
		"templates": false, "Templates": false, "assets": false, "ASSETS": false,
		"dot.name": false, "a/b": false, "..": false, ".git": false, "-x": false, "_x": false,
		"with space": false, "": false, strings.Repeat("a", 65): false,
	}
	for name, want := range testCases {
		if got := isThemeName(name); got != want {
			t.Errorf("%q: isThemeName = %v, want %v", name, got, want)
		}
	}
}

// TestScanThemes checks what counts as a theme in THEME_DIR: direct subfolders with a valid name,
// sorted without regard to case. Other subfolders are reported as skipped; parts of a theme lying
// directly in the folder are reported as leftovers of the former layout.
func TestScanThemes(t *testing.T) {
	longestName := strings.Repeat("a", 64)
	folder := fstest.MapFS{
		"signal/theme.css":               {Data: []byte("x")},
		"my-event_2/templates/x.html":    {Data: []byte("x")},
		"2026/assets/logo.png":           {Data: []byte("x")},
		longestName + "/theme.css":       {Data: []byte("x")},
		longestName + "a/theme.css":      {Data: []byte("x")},
		".git/config":                    {Data: []byte("x")},
		"Upper/theme.css":                {Data: []byte("x")},
		"with space/theme.css":           {Data: []byte("x")},
		"dot.name/theme.css":             {Data: []byte("x")},
		"-dash/theme.css":                {Data: []byte("x")},
		"_underscore/theme.css":          {Data: []byte("x")},
		"readme":                         {Data: []byte("a file, not a theme")},
		"no.theme":                       {Data: []byte("a file with an invalid name")},
		"templates/layouts/theme.html":   {Data: []byte("x")},
		"Templates/layouts/theme.html":   {Data: []byte("x")},
		"ASSETS/logo.png":                {Data: []byte("x")},
		"assets/logo.png":                {Data: []byte("x")},
		"signal/nested/deeper/theme.css": {Data: []byte("x")},
	}
	scan := scanThemes(folder)
	wantNames := []string{"2026", longestName, "my-event_2", "signal", "Upper"}
	if !slices.Equal(scan.themeNames, wantNames) || !scan.hasLegacyFiles || scan.isTruncated || scan.errorText != "" {
		t.Errorf("scan = %+v, want themes %v and legacy files", scan, wantNames)
	}
	wantSkipped := []string{"-dash", "_underscore", longestName + "a", "dot.name", "with space"}
	if !slices.Equal(scan.skippedNames, wantSkipped) || scan.hasMoreSkippedNames {
		t.Errorf("skipped = %q (more %v), want %q", scan.skippedNames, scan.hasMoreSkippedNames, wantSkipped)
	}

	// Names differing only in case are two themes, in a fixed order
	if scan := scanThemes(fstest.MapFS{"signal/theme.css": {}, "Signal/theme.css": {}}); !slices.Equal(scan.themeNames, []string{"Signal", "signal"}) {
		t.Errorf("themes differing in case: %q", scan.themeNames)
	}
	for _, leftover := range []string{"theme.css", "templates/pages/home.html", "assets/logo.png", "Templates/pages/home.html", "ASSETS/logo.png"} {
		if scan := scanThemes(fstest.MapFS{leftover: {Data: []byte("x")}}); !scan.hasLegacyFiles || len(scan.themeNames) != 0 || len(scan.skippedNames) != 0 {
			t.Errorf("%s: scan = %+v, want legacy files, no theme and nothing skipped", leftover, scan)
		}
	}
	if scan := scanThemes(fstest.MapFS{"signal/theme.css": {Data: []byte("x")}}); scan.hasLegacyFiles || len(scan.skippedNames) != 0 {
		t.Errorf("clean folder: scan = %+v", scan)
	}
	if scan := scanThemes(nil); len(scan.themeNames) != 0 || scan.errorText != "" {
		t.Errorf("without folder: scan = %+v", scan)
	}
}

// TestScanThemesSkippedLimit checks that only maxSkippedNameCount skipped names are kept, that the
// rest is only remembered, and that an overlong name is shortened for display.
func TestScanThemesSkippedLimit(t *testing.T) {
	folder := fstest.MapFS{}
	for i := range maxSkippedNameCount + 1 {
		folder[fmt.Sprintf("skipped.%02d/theme.css", i)] = &fstest.MapFile{Data: []byte("x")}
	}
	scan := scanThemes(folder)
	if len(scan.skippedNames) != maxSkippedNameCount || !scan.hasMoreSkippedNames || scan.skippedNames[0] != "skipped.00" {
		t.Errorf("skipped %q, more %v", scan.skippedNames, scan.hasMoreSkippedNames)
	}

	overlongName := strings.Repeat("ä", maxSkippedNameRunes+1)
	scan = scanThemes(fstest.MapFS{overlongName + "/theme.css": {Data: []byte("x")}})
	wantName := strings.Repeat("ä", maxSkippedNameRunes) + "…"
	if !slices.Equal(scan.skippedNames, []string{wantName}) || scan.hasMoreSkippedNames {
		t.Errorf("overlong name: skipped %q", scan.skippedNames)
	}
}

// TestScanThemesLimit checks that only maxThemeCount themes are offered and the rest is reported.
func TestScanThemesLimit(t *testing.T) {
	folder := fstest.MapFS{}
	for i := range maxThemeCount + 1 {
		folder[fmt.Sprintf("theme-%02d/theme.css", i)] = &fstest.MapFile{Data: []byte("x")}
	}
	scan := scanThemes(folder)
	if len(scan.themeNames) != maxThemeCount || !scan.isTruncated || scan.themeNames[0] != "theme-00" {
		t.Errorf("%d themes, truncated %v", len(scan.themeNames), scan.isTruncated)
	}
}

// TestActiveTheme checks that theme.css, the templates and the status follow the active theme and
// that a theme which is not there leaves the built-in look in use.
func TestActiveTheme(t *testing.T) {
	folder := fstest.MapFS{
		"alpha/theme.css":              {Data: []byte("alpha{}")},
		"alpha/templates/pages/a.html": {Data: []byte("x")},
		"beta/theme.css":               {Data: []byte("beta{}")},
	}
	service := newFolderService(folder, "alpha")
	status := service.FolderStatus()
	if status.ActiveTheme != "alpha" || status.IsActiveMissing || !status.HasStylesheet || service.activeStylesheet().CSS != "alpha{}" ||
		!slices.Equal(status.ThemeNames, []string{"alpha", "beta"}) {
		t.Errorf("alpha: status %+v", status)
	}
	if templates := service.ActiveTemplates(); templates == nil {
		t.Error("alpha: no templates")
	} else if _, err := templates.Open("pages/a.html"); err != nil {
		t.Errorf("alpha: templates do not start at templates/: %v", err)
	}

	service.applyTheme(scanThemes(folder), "beta")
	if got := service.activeStylesheet().CSS; got != "beta{}" {
		t.Errorf("beta: theme.css = %q", got)
	}

	delete(folder, "beta/theme.css")
	status = service.ReloadFolder()
	if status.ActiveTheme != "beta" || !status.IsActiveMissing || status.HasStylesheet || service.ActiveTemplates() != nil {
		t.Errorf("beta removed: status %+v", status)
	}
	folder["beta/theme.css"] = &fstest.MapFile{Data: []byte("beta-again{}")}
	if status = service.ReloadFolder(); status.IsActiveMissing || service.activeStylesheet().CSS != "beta-again{}" {
		t.Errorf("beta back: status %+v", status)
	}

	service.applyTheme(scanThemes(folder), "")
	if status = service.FolderStatus(); status.IsActiveMissing || status.HasStylesheet || service.ActiveTemplates() != nil {
		t.Errorf("built-in: status %+v", status)
	}
}

// TestChooseThemeRefusesUnknownNames checks that only names found in the folder can be chosen; a
// refused name changes nothing (the service has no database, so storing would fail loudly).
func TestChooseThemeRefusesUnknownNames(t *testing.T) {
	folder := fstest.MapFS{
		"alpha/theme.css":     {Data: []byte("alpha{}")},
		".git/theme.css":      {Data: []byte("x")},
		"templates/theme.css": {Data: []byte("x")},
		"alpha/sub/theme.css": {Data: []byte("x")},
		"Upper/theme.css":     {Data: []byte("x")},
		"Templates/theme.css": {Data: []byte("x")},
		"readme":              {Data: []byte("x")},
	}
	// The exact spelling is the name: only "Upper" opens the folder of that name
	scan := scanThemes(folder)
	if openTheme(folder, scan, "Upper") == nil || openTheme(folder, scan, "upper") != nil {
		t.Errorf("openTheme does not compare names exactly, found %q", scan.themeNames)
	}
	service := newFolderService(folder, "alpha")
	for _, themeName := range []string{"../x", "..", ".", "alpha/sub", "a/b", ".git", "templates", "Templates", "upper", "UPPER",
		"readme", "nope", "alpha/", strings.Repeat("a", 65)} {
		if err := service.ChooseTheme(context.Background(), themeName); !errors.Is(err, ErrUnknownTheme) {
			t.Errorf("%q: error %v, want ErrUnknownTheme", themeName, err)
		}
	}
	if got := service.FolderStatus().ActiveTheme; got != "alpha" {
		t.Errorf("active theme = %q after refused names", got)
	}
}

// TestServeFolderAsset checks the revalidation of assets: the ETag differs between themes, even for
// files of the same name, size and date, and the date alone never answers 304.
func TestServeFolderAsset(t *testing.T) {
	changedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	folder := fstest.MapFS{
		"alpha/assets/logo.png": {Data: []byte("alpha"), ModTime: changedAt},
		"beta/assets/logo.png":  {Data: []byte("beta!"), ModTime: changedAt},
	}
	service := newFolderService(folder, "alpha")
	handler := &Handler{service: service}
	requestLogo := func(header, value string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodGet, folderAssetsPath+"logo.png", nil)
		request.SetPathValue("path", "logo.png")
		if header != "" {
			request.Header.Set(header, value)
		}
		recorder := httptest.NewRecorder()
		handler.serveFolderAsset(recorder, request)
		return recorder
	}

	alpha := requestLogo("", "")
	alphaTag := alpha.Header().Get("ETag")
	if alpha.Code != http.StatusOK || alphaTag == "" || alpha.Header().Get("Last-Modified") != "" {
		t.Fatalf("alpha: status %d, ETag %q, Last-Modified %q", alpha.Code, alphaTag, alpha.Header().Get("Last-Modified"))
	}
	if got := requestLogo("If-None-Match", alphaTag).Code; got != http.StatusNotModified {
		t.Errorf("same theme, same tag: status %d, want 304", got)
	}

	service.applyTheme(scanThemes(folder), "beta")
	if beta := requestLogo("If-None-Match", alphaTag); beta.Code != http.StatusOK || beta.Body.String() != "beta!" {
		t.Errorf("other theme, tag of alpha: status %d, body %q", beta.Code, beta.Body.String())
	}
	if got := requestLogo("If-Modified-Since", changedAt.Add(time.Hour).Format(http.TimeFormat)).Code; got != http.StatusOK {
		t.Errorf("date only: status %d, want 200", got)
	}
}

// TestReadFolderStylesheet checks theme.css: missing is no error, too large is left out with a
// message, otherwise the content with a version.
func TestReadFolderStylesheet(t *testing.T) {
	if sheet, message := readFolderStylesheet(fstest.MapFS{}); !sheet.isEmpty() || message != "" {
		t.Errorf("missing theme.css: sheet %+v, message %q", sheet, message)
	}
	tooLarge := fstest.MapFS{"theme.css": {Data: []byte(strings.Repeat("a", maxFolderStylesheetBytes+1))}}
	if sheet, message := readFolderStylesheet(tooLarge); !sheet.isEmpty() || message == "" {
		t.Errorf("too large theme.css: sheet length %d, message %q", len(sheet.CSS), message)
	}
	sheet, message := readFolderStylesheet(fstest.MapFS{"theme.css": {Data: []byte(":root{--brand-primary:#010203}")}})
	if message != "" || sheet.CSS != ":root{--brand-primary:#010203}" || len(sheet.Version) != 16 {
		t.Errorf("theme.css: sheet %+v, message %q", sheet, message)
	}
}

// TestHasColorModeSelectors checks when theme.css counts as written for the colour mode of an
// account: selectors for both forced modes, outside comments.
func TestHasColorModeSelectors(t *testing.T) {
	testCases := []struct {
		name     string
		css      string
		hasModes bool
	}{
		{"recommended rule", `:root { color-scheme: light } :root[data-color-mode="dark"] { color-scheme: dark }
			@media (prefers-color-scheme: dark) { :root:not([data-color-mode="light"]) { color-scheme: dark } }`, true},
		{"single quotes, no quotes and spaces", `:root[data-color-mode='dark'] {} :root[ data-color-mode = light ] {}`, true},
		{"only dark", `:root[data-color-mode="dark"] {}`, false},
		{"only light", `:root:not([data-color-mode="light"]) {}`, false},
		{"follows the system only", `@media (prefers-color-scheme: dark) { :root { color-scheme: dark } }`, false},
		{"only in a comment", "/* :root[data-color-mode=\"light\"]\n   :root[data-color-mode=\"dark\"] */ :root {}", false},
		{"unknown values", `[data-color-mode="auto"] {} [data-color-mode="darker"] {}`, false},
		{"empty", ``, false},
	}
	for _, testCase := range testCases {
		if got := hasColorModeSelectors(testCase.css); got != testCase.hasModes {
			t.Errorf("%s: hasColorModeSelectors = %v, want %v", testCase.name, got, testCase.hasModes)
		}
	}
}

// TestPageThemeColorMode checks which mode a page forces, whether the account can choose one and
// which colours the browser's surfaces get: the built-in look has both modes, a theme.css only with
// rules for both – without them it keeps the page dark.
func TestPageThemeColorMode(t *testing.T) {
	const (
		bothColors  = "(prefers-color-scheme: light) #f6f5f9, (prefers-color-scheme: dark) #101010"
		lightColor  = " #f6f5f9"
		darkColor   = " #101010"
		stylesheets = ":root {}"
	)
	testCases := []struct {
		name          string
		css           string // theme.css of the active theme; empty = none
		hasColorModes bool
		viewer        *web.Viewer
		wantHasModes  bool
		wantColorMode string
		wantColors    string
	}{
		{"built-in, dark chosen", "", false, &web.Viewer{ColorMode: "dark"}, true, "dark", darkColor},
		{"built-in, light chosen", "", false, &web.Viewer{ColorMode: "light"}, true, "light", lightColor},
		{"built-in, system chosen", "", false, &web.Viewer{ColorMode: "system"}, true, "", bothColors},
		{"built-in, unknown value", "", false, &web.Viewer{ColorMode: `dark" onload="x`}, true, "", bothColors},
		{"built-in, not logged in", "", false, nil, true, "", bothColors},
		{"theme with modes", stylesheets, true, &web.Viewer{ColorMode: "light"}, true, "light", lightColor},
		{"theme with modes, system", stylesheets, true, nil, true, "", bothColors},
		{"theme without modes", stylesheets, false, &web.Viewer{ColorMode: "light"}, false, "dark", darkColor},
		{"theme without modes, not logged in", stylesheets, false, nil, false, "dark", darkColor},
	}
	for _, testCase := range testCases {
		service := &Service{folderHasColorModes: testCase.hasColorModes}
		if testCase.css != "" {
			service.folderSheet = stylesheet{CSS: testCase.css, Version: "1"}
		}
		pageTheme := service.PageTheme(testCase.viewer)
		var colors []string
		for _, browserColor := range pageTheme.BrowserColors {
			colors = append(colors, browserColor.Media+" "+browserColor.Color)
		}
		if got := strings.Join(colors, ", "); pageTheme.HasColorModes != testCase.wantHasModes ||
			pageTheme.ColorMode != testCase.wantColorMode || got != testCase.wantColors {
			t.Errorf("%s: HasColorModes = %v, ColorMode = %q, colours = %q; want %v, %q, %q", testCase.name,
				pageTheme.HasColorModes, pageTheme.ColorMode, got, testCase.wantHasModes, testCase.wantColorMode, testCase.wantColors)
		}
		if (pageTheme.FolderStylesheetURL != "") != (testCase.css != "") {
			t.Errorf("%s: FolderStylesheetURL = %q", testCase.name, pageTheme.FolderStylesheetURL)
		}
	}
}
