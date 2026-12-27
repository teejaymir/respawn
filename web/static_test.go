// Tests for the handler of the static files: caching, versioned addresses and the bundled stylesheet.

package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"respawn/web/templates"
)

// serveStatic sends a GET request for requestedPath (below /static, with the prefix removed like
// the server does) to the static handler.
func serveStatic(staticFiles http.Handler, requestedPath string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, requestedPath, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	staticFiles.ServeHTTP(response, request)
	return response
}

// TestStaticCaching checks ETag and Cache-Control of an address without version, the 304 on a
// matching If-None-Match and a new download for an old ETag.
func TestStaticCaching(t *testing.T) {
	staticFiles := Static()

	// 1. First request: full file with validator, revalidated on every use
	response := serveStatic(staticFiles, "/js/app.js", nil)
	entityTag := response.Header().Get("ETag")
	if response.Code != http.StatusOK || entityTag == "" || response.Body.Len() == 0 {
		t.Fatalf("first request: status %d, ETag %q, %d bytes", response.Code, entityTag, response.Body.Len())
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cacheControl)
	}

	// 2. Revalidation with the current ETag: 304 without body, the Cache-Control stays
	response = serveStatic(staticFiles, "/js/app.js", map[string]string{"If-None-Match": entityTag})
	if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
		t.Errorf("revalidation: status %d, %d bytes, want 304 without body", response.Code, response.Body.Len())
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-cache" {
		t.Errorf("304: Cache-Control = %q, want no-cache", cacheControl)
	}

	// 3. ETag of an older version: the new file
	response = serveStatic(staticFiles, "/js/app.js", map[string]string{"If-None-Match": `"0000"`})
	if response.Code != http.StatusOK || response.Body.Len() == 0 {
		t.Errorf("old ETag: status %d, want 200 with the file", response.Code)
	}

	// 4. Different files have different ETags
	response = serveStatic(staticFiles, "/css/main.css", nil)
	if otherTag := response.Header().Get("ETag"); otherTag == "" || otherTag == entityTag {
		t.Errorf("main.css ETag %q, app.js %q: want different values", otherTag, entityTag)
	}

	// 5. The Content-Type comes from the file extension
	for requestedPath, expectedType := range map[string]string{
		"/css/main.css": "text/css", "/js/app.js": "text/javascript", "/img/seating-icons.svg": "image/svg+xml", "/favicon.png": "image/png",
	} {
		if contentType := serveStatic(staticFiles, requestedPath, nil).Header().Get("Content-Type"); !strings.HasPrefix(contentType, expectedType) {
			t.Errorf("%s: Content-Type = %q, want %s", requestedPath, contentType, expectedType)
		}
	}
}

// TestStaticVersionedAddress checks that the address StaticURL builds is cached for a year and
// that an address with an old or without version is not.
func TestStaticVersionedAddress(t *testing.T) {
	staticFiles := Static()
	versionedURL, err := StaticURL("js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^/static/js/app\.js\?v=[0-9a-f]{16}$`).MatchString(versionedURL) {
		t.Fatalf("StaticURL = %q, want /static/js/app.js?v=<16 hex characters>", versionedURL)
	}
	version := versionedURL[strings.Index(versionedURL, "?v=")+len("?v="):]

	// 1. Current version: kept for a year without asking
	response := serveStatic(staticFiles, "/js/app.js?v="+version, nil)
	if cacheControl := response.Header().Get("Cache-Control"); response.Code != http.StatusOK || cacheControl != "public, max-age=31536000, immutable" {
		t.Errorf("current version: status %d, Cache-Control %q, want 200 and immutable", response.Code, cacheControl)
	}

	// 2. A browser that asks anyway (reload) still gets a 304 and keeps the long Cache-Control
	response = serveStatic(staticFiles, "/js/app.js?v="+version, map[string]string{"If-None-Match": response.Header().Get("ETag")})
	if response.Code != http.StatusNotModified || response.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Errorf("revalidating the versioned address: status %d, Cache-Control %q", response.Code, response.Header().Get("Cache-Control"))
	}

	// 3. Old, empty or no version: revalidated on every use
	for _, requestedPath := range []string{"/js/app.js?v=0000000000000000", "/js/app.js?v=", "/js/app.js"} {
		if cacheControl := serveStatic(staticFiles, requestedPath, nil).Header().Get("Cache-Control"); cacheControl != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, want no-cache", requestedPath, cacheControl)
		}
	}
}

// TestStaticURLUnknownFile checks that a typo in a template shows up as an error, not as a
// missing file in the browser.
func TestStaticURLUnknownFile(t *testing.T) {
	for _, filePath := range []string{"js/missing.js", "", "css", "/js/app.js"} {
		if staticURL, err := StaticURL(filePath); err == nil {
			t.Errorf("StaticURL(%q) = %q, want an error", filePath, staticURL)
		}
	}
}

// TestTemplatesUseKnownStaticFiles checks every {{staticURL "…"}} in the templates against the
// files below web/static: the pages would fail to render otherwise.
func TestTemplatesUseKnownStaticFiles(t *testing.T) {
	staticCall := regexp.MustCompile(`staticURL "([^"]+)"`)
	callCount := 0
	err := fs.WalkDir(templates.Files, ".", func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(filePath, ".html") {
			return err
		}
		content, err := fs.ReadFile(templates.Files, filePath)
		if err != nil {
			return err
		}
		for _, match := range staticCall.FindAllStringSubmatch(string(content), -1) {
			callCount++
			if _, err := StaticURL(match[1]); err != nil {
				t.Errorf("%s: %v", filePath, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if callCount == 0 {
		t.Error("no staticURL call found in the templates – is the pattern outdated?")
	}
}

// TestStaticDirectories checks that directories, unknown files and the empty path answer 404
// instead of a listing.
func TestStaticDirectories(t *testing.T) {
	staticFiles := Static()
	for _, requestedPath := range []string{"/", "/js/", "/js", "/css", "/css/pages", "/missing.js", "/../web.go", "/css/../js"} {
		if response := serveStatic(staticFiles, requestedPath, nil); response.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", requestedPath, response.Code)
		}
	}
}

// ---------- The bundled stylesheet ----------

// TestMainStylesheetIsBundled checks the served main.css against the files on disk: no @import
// is left, the list of the layers comes first, and every imported file is inside its layer, in the
// order of the @import lines.
func TestMainStylesheetIsBundled(t *testing.T) {
	staticFiles, err := fs.Sub(embeddedFiles, "static")
	if err != nil {
		t.Fatal(err)
	}
	source, err := fs.ReadFile(staticFiles, mainStylesheetPath)
	if err != nil {
		t.Fatal(err)
	}
	bundle := serveStatic(Static(), "/"+mainStylesheetPath, nil).Body.String()

	// 1. Nothing is left to load after main.css
	if strings.Contains(bundle, "@import") {
		t.Error("the served main.css still contains an @import")
	}

	// 2. The order of the layers is declared before the first rule of a layer
	layerList := regexp.MustCompile(`(?m)^@layer [a-z]+(, [a-z]+)+;$`).FindString(bundle)
	if layerList == "" {
		t.Fatal("no @layer list in the served main.css")
	}
	if !strings.Contains(string(source), layerList) {
		t.Errorf("the @layer list %q is not the one of main.css", layerList)
	}

	// 3. Every import is inside its layer, after the previous one
	importLines := regexp.MustCompile(`(?m)^@import url\("([^"]+)"\) layer\(([a-z]+)\);$`).FindAllStringSubmatch(string(source), -1)
	if len(importLines) < 20 {
		t.Fatalf("only %d @import lines found in main.css – is the pattern outdated?", len(importLines))
	}
	position := strings.Index(bundle, layerList) + len(layerList)
	for _, importLine := range importLines {
		imported, err := fs.ReadFile(staticFiles, "css/"+importLine[1])
		if err != nil {
			t.Fatal(err)
		}
		versionedImport, err := versionStaticURLs(imported, versionOfStaticFile)
		if err != nil {
			t.Fatal(err)
		}
		expected := "@layer " + importLine[2] + " {\n" + strings.TrimSpace(string(versionedImport)) + "\n}\n"
		offset := strings.Index(bundle[position:], expected)
		if offset < 0 {
			t.Errorf("%s is not (in this order) in its layer %s of the served main.css", importLine[1], importLine[2])
			continue
		}
		position += offset + len(expected)
	}
}

// versionOfStaticFile gives the version of a file of web/static, like the bundler gets it.
func versionOfStaticFile(filePath string) (string, bool) {
	assets, err := loadStaticAssets()
	if err != nil {
		return "", false
	}
	asset, isKnown := assets[filePath]
	return asset.version, isKnown
}

// versionOfNoFile is a version lookup for tests that must not use a url("/static/…").
func versionOfNoFile(string) (string, bool) { return "", false }

// TestBundleStylesheet checks the replacement of @import lines on a small example.
func TestBundleStylesheet(t *testing.T) {
	staticFiles := fstest.MapFS{
		"css/base.css":       {Data: []byte("body { margin: 0; }\n")},
		"css/pages/news.css": {Data: []byte("\n.news { color: red; }\n\n")},
	}
	source := "/* header */\n@layer base, pages;\n\n@import url(\"base.css\") layer(base);\n  @import url(\"pages/news.css\") layer(pages);\n.last { top: 0; }"
	bundle, err := bundleStylesheet(staticFiles, "css/main.css", []byte(source), versionOfNoFile)
	if err != nil {
		t.Fatal(err)
	}
	expected := "/* header */\n@layer base, pages;\n\n" +
		"@layer base {\nbody { margin: 0; }\n}\n" +
		"@layer pages {\n.news { color: red; }\n}\n" +
		".last { top: 0; }\n"
	if string(bundle) != expected {
		t.Errorf("bundle:\n%q\nwant:\n%q", bundle, expected)
	}
}

// TestBundleStylesheetVersionsStaticURLs checks that an absolute url("/static/…") of an imported
// file gets the version of the file it names, while the rest of the file stays as it is.
func TestBundleStylesheetVersionsStaticURLs(t *testing.T) {
	staticFiles := fstest.MapFS{
		"css/fonts.css": {Data: []byte(`@font-face { src: url("/static/fonts/a.woff2") format("woff2"); }` + "\n")},
	}
	versionOf := func(filePath string) (string, bool) { return "abc123", filePath == "fonts/a.woff2" }
	bundle, err := bundleStylesheet(staticFiles, "css/main.css", []byte(`@import url("fonts.css") layer(base);`), versionOf)
	if err != nil {
		t.Fatal(err)
	}
	expected := "@layer base {\n" + `@font-face { src: url("/static/fonts/a.woff2?v=abc123") format("woff2"); }` + "\n}\n"
	if string(bundle) != expected {
		t.Errorf("bundle:\n%q\nwant:\n%q", bundle, expected)
	}

	// A file that does not exist is an error, not a font that silently fails to load
	missing := func(string) (string, bool) { return "", false }
	if _, err := bundleStylesheet(staticFiles, "css/main.css", []byte(`@import url("fonts.css") layer(base);`), missing); err == nil {
		t.Error("no error for a url(\"/static/…\") of a missing file")
	}
}

// TestFontsAreServedVersioned checks the real fonts.css: every font file it names exists, the served
// main.css addresses it with the version and the font is served as a font and cached for a year.
func TestFontsAreServedVersioned(t *testing.T) {
	bundle := serveStatic(Static(), "/"+mainStylesheetPath, nil).Body.String()
	fontURLs := regexp.MustCompile(`url\("(/static/fonts/[^"?]+)\?v=([0-9a-f]{16})"\)`).FindAllStringSubmatch(bundle, -1)
	if len(fontURLs) == 0 {
		t.Fatal("main.css names no versioned font file")
	}
	for _, fontURL := range fontURLs {
		response := serveStatic(Static(), strings.TrimPrefix(fontURL[1], "/static")+"?v="+fontURL[2], nil)
		if response.Code != http.StatusOK {
			t.Errorf("%s: status %d, want 200", fontURL[1], response.Code)
			continue
		}
		if contentType := response.Header().Get("Content-Type"); contentType != "font/woff2" {
			t.Errorf("%s: Content-Type = %q, want font/woff2", fontURL[1], contentType)
		}
		if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "public, max-age=31536000, immutable" {
			t.Errorf("%s: Cache-Control = %q, want one year", fontURL[1], cacheControl)
		}
	}
}

// TestBundleStylesheetRejectsWhatItCannotBundle checks that every form it does not understand is
// an error and not silently skipped (the browser would then load less than the author thinks).
func TestBundleStylesheetRejectsWhatItCannotBundle(t *testing.T) {
	staticFiles := fstest.MapFS{
		"css/fine.css":    {Data: []byte("a { color: red; }")},
		"css/image.css":   {Data: []byte(".logo { background: url(logo.png); }")},
		"css/nested.css":  {Data: []byte("@import url(\"fine.css\");")},
		"css/charset.css": {Data: []byte("@charset \"utf-8\";")},
	}
	testCases := map[string]string{
		"import without layer":       `@import url("fine.css");`,
		"import without url()":       `@import "fine.css" layer(base);`,
		"import with a media query":  `@import url("fine.css") layer(base) screen;`,
		"missing file":               `@import url("missing.css") layer(base);`,
		"relative url() in the file": `@import url("image.css") layer(base);`,
		"@import in the file":        `@import url("nested.css") layer(base);`,
		"@charset in the file":       `@import url("charset.css") layer(base);`,
	}
	for name, source := range testCases {
		if _, err := bundleStylesheet(staticFiles, "css/main.css", []byte(source), versionOfNoFile); err == nil {
			t.Errorf("%s: no error for %q", name, source)
		}
	}
}

// TestStaticFileHandler checks the service worker mount: the file is served from any address with
// "no-cache" and an ETag (also when a version is asked for) and answers a matching If-None-Match with 304.
func TestStaticFileHandler(t *testing.T) {
	handler := StaticFileHandler("js/service-worker.js")

	// 1. Whole file, revalidated on every use
	response := serveStatic(handler, "/sw.js", nil)
	entityTag := response.Header().Get("ETag")
	if response.Code != http.StatusOK || entityTag == "" || !strings.Contains(response.Body.String(), "addEventListener") {
		t.Fatalf("first request: status %d, ETag %q, %d bytes", response.Code, entityTag, response.Body.Len())
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cacheControl)
	}
	if contentType := response.Header().Get("Content-Type"); !strings.Contains(contentType, "javascript") {
		t.Errorf("Content-Type = %q, want JavaScript", contentType)
	}

	// 2. Never "immutable", even for the address with the version of the file
	asset := mustLoadAsset(t, "js/service-worker.js")
	response = serveStatic(handler, "/sw.js?v="+asset.version, nil)
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-cache" {
		t.Errorf("with version: Cache-Control = %q, want no-cache", cacheControl)
	}

	// 3. Matching ETag: 304 without body
	response = serveStatic(handler, "/sw.js", map[string]string{"If-None-Match": entityTag})
	if response.Code != http.StatusNotModified || response.Body.Len() != 0 {
		t.Errorf("revalidation: status %d, %d bytes, want 304 without body", response.Code, response.Body.Len())
	}
}

// TestStaticFileHandlerUnknownFile checks that a typo in the file name stops the start-up.
func TestStaticFileHandlerUnknownFile(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("an unknown file did not panic")
		}
	}()
	StaticFileHandler("js/does-not-exist.js")
}

// TestStaticFileContent checks the bytes Go code can read: the default icon of the app is a PNG.
func TestStaticFileContent(t *testing.T) {
	content, err := StaticFileContent("app-icon.png")
	if err != nil || !strings.HasPrefix(string(content), "\x89PNG") {
		t.Errorf("app-icon.png: %d bytes, err %v, want a PNG", len(content), err)
	}
	if _, err := StaticFileContent("nothing.png"); err == nil {
		t.Error("an unknown file was found")
	}
}

// mustLoadAsset returns a static file with its version or stops the test.
func mustLoadAsset(t *testing.T, filePath string) staticAsset {
	t.Helper()
	assets, err := loadStaticAssets()
	if err != nil {
		t.Fatal(err)
	}
	asset, isKnown := assets[filePath]
	if !isKnown {
		t.Fatalf("static file %q not found", filePath)
	}
	return asset
}
