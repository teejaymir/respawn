package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------- Static files: loaded once, versioned, cached for a year ----------
//
// Everything below web/static is read into memory at the first use. Each file gets a version
// (a hash of its content); templates link to /static/<file>?v=<version> (StaticURL), and the
// handler tells the browser to keep such an address for a year without asking again. After an
// update the content differs, so the version and with it the address differ and the browser
// loads the new file at once. The same holds in development: air rebuilds the binary on every
// change, and the changed file gets a new address.
//
// css/main.css is not served as it is on disk: its @import lines would make the browser find the
// 24 other stylesheets only after main.css arrived and load them in several waves. bundleStylesheet
// puts them into main.css, so one request brings all CSS. An absolute url("/static/…") inside such a
// file (the web fonts of css/fonts.css) gets the version of the file it names, so fonts are cached for
// a year like everything else.

//go:embed static
var embeddedFiles embed.FS

// init teaches the standard library the type of the web fonts: it only knows a few types itself
// and reads the rest from the system, which a minimal container image does not have.
func init() {
	if err := mime.AddExtensionType(".woff2", "font/woff2"); err != nil {
		panic(err)
	}
}

// mainStylesheetPath is the stylesheet every page links; its @import lines are bundled.
const mainStylesheetPath = "css/main.css"

// staticAsset is one file of web/static, ready to be served from memory.
type staticAsset struct {
	content   []byte
	entityTag string // quoted strong ETag, for revalidating an address without a (current) version
	version   string // first 16 hex characters of the SHA-256 of the served content
}

// loadStaticAssets reads all static files once and returns them by path (relative to web/static,
// e.g. "css/main.css"). The result and a possible error are kept for the lifetime of the process.
//
// main.css comes last: bundling it needs the versions of the files its stylesheets refer to (fonts).
var loadStaticAssets = sync.OnceValues(func() (map[string]staticAsset, error) {
	staticFiles, err := fs.Sub(embeddedFiles, "static")
	if err != nil {
		return nil, err
	}
	assets := map[string]staticAsset{}
	addAsset := func(filePath string, content []byte) {
		digest := sha256.Sum256(content)
		hash := hex.EncodeToString(digest[:16])
		assets[filePath] = staticAsset{content: content, entityTag: `"` + hash + `"`, version: hash[:16]}
	}

	// 1. Every file except main.css as it is
	err = fs.WalkDir(staticFiles, ".", func(filePath string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filePath == mainStylesheetPath {
			return err
		}
		content, err := fs.ReadFile(staticFiles, filePath)
		if err != nil {
			return err
		}
		addAsset(filePath, content)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 2. main.css with its @import lines replaced by the stylesheets
	source, err := fs.ReadFile(staticFiles, mainStylesheetPath)
	if err != nil {
		return nil, err
	}
	versionOf := func(filePath string) (string, bool) {
		asset, isKnown := assets[filePath]
		return asset.version, isKnown
	}
	bundle, err := bundleStylesheet(staticFiles, mainStylesheetPath, source, versionOf)
	if err != nil {
		return nil, err
	}
	addAsset(mainStylesheetPath, bundle)
	return assets, nil
})

// importLinePattern is the only form of @import line bundleStylesheet understands:
//
//	@import url("pages/news.css") layer(pages);
var importLinePattern = regexp.MustCompile(`^@import url\("([^"]+)"\) layer\(([a-z]+)\);$`)

// forbiddenInBundledStylesheet are constructs that would change their meaning (or are only valid
// at the top of a stylesheet) once a file is placed inside main.css: a relative url() resolves
// against the address of main.css instead of the file, and @import, @charset and @namespace must
// come first in a stylesheet. None of the stylesheets uses them; the check keeps it that way.
// The one allowed url() is staticURLPattern.
var forbiddenInBundledStylesheet = []string{"url(", "@import", "@charset", "@namespace"}

// staticURLPattern is the one form of url() a bundled stylesheet may contain: an absolute address
// below /static without a query, e.g. url("/static/fonts/archivo-latin.woff2"). It means the same
// wherever the stylesheet is placed, and versionStaticURLs adds the version of the file to it.
var staticURLPattern = regexp.MustCompile(`url\("/static/([^"?#]+)"\)`)

// versionStaticURLs adds "?v=<version>" to every url("/static/<file>") of a stylesheet, the address
// StaticURL builds for templates, so the browser keeps the file for a year and loads a changed one at
// once. A file that does not exist is an error: a typo would otherwise show up as a missing font.
func versionStaticURLs(stylesheet []byte, versionOf func(filePath string) (string, bool)) ([]byte, error) {
	var unknownFile string
	versioned := staticURLPattern.ReplaceAllFunc(stylesheet, func(match []byte) []byte {
		filePath := string(staticURLPattern.FindSubmatch(match)[1])
		version, isKnown := versionOf(filePath)
		if !isKnown {
			unknownFile = filePath
			return match
		}
		return []byte(`url("/static/` + filePath + `?v=` + version + `")`)
	})
	if unknownFile != "" {
		return nil, fmt.Errorf("static file %q not found", unknownFile)
	}
	return versioned, nil
}

// bundleStylesheet returns the stylesheet with every "@import url("x.css") layer(y);" line replaced
// by "@layer y { <content of x.css> }" (paths are relative to the stylesheet). The CSS
// specification defines both the same: the imported rules are in layer y, after what the layer
// already holds, so the order of the layers and of the rules stays. All other lines stay as they are.
//
// versionOf gives the version of a static file (for the url("/static/…") of the imported files).
//
// Another form of @import, a missing file or a forbidden construct in an imported file is a
// programming error: the caller stops the start, and the unit test finds it before.
func bundleStylesheet(staticFiles fs.FS, stylesheetPath string, content []byte, versionOf func(filePath string) (string, bool)) ([]byte, error) {
	var bundle bytes.Buffer
	for _, line := range strings.Split(string(content), "\n") {
		trimmedLine := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmedLine, "@import") {
			bundle.WriteString(line + "\n")
			continue
		}
		match := importLinePattern.FindStringSubmatch(trimmedLine)
		if match == nil {
			return nil, fmt.Errorf("%s: unsupported @import %q (only: @import url(\"file.css\") layer(name);)", stylesheetPath, trimmedLine)
		}
		importedPath := path.Join(path.Dir(stylesheetPath), match[1])
		imported, err := fs.ReadFile(staticFiles, importedPath)
		if err != nil {
			return nil, fmt.Errorf("%s: importing %s: %w", stylesheetPath, match[1], err)
		}
		// The allowed url() is taken out first, so only the forbidden forms are left to find
		withoutStaticURLs := staticURLPattern.ReplaceAll(imported, nil)
		for _, forbidden := range forbiddenInBundledStylesheet {
			if bytes.Contains(withoutStaticURLs, []byte(forbidden)) {
				return nil, fmt.Errorf("%s: %q must not be used in a bundled stylesheet", importedPath, forbidden)
			}
		}
		imported, err = versionStaticURLs(imported, versionOf)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", importedPath, err)
		}
		fmt.Fprintf(&bundle, "@layer %s {\n%s\n}\n", match[2], bytes.TrimSpace(imported))
	}
	return bundle.Bytes(), nil
}

// StaticURL returns the address of a static file with its version, e.g.
// "/static/css/main.css?v=0123456789abcdef"; filePath is relative to web/static ("css/main.css").
// Templates call it as {{staticURL "css/main.css"}}. An unknown file is an error, so a typo shows
// up when the page renders instead of as a missing file in the browser.
func StaticURL(filePath string) (string, error) {
	assets, err := loadStaticAssets()
	if err != nil {
		return "", err
	}
	asset, isKnown := assets[filePath]
	if !isKnown {
		return "", fmt.Errorf("static file %q not found", filePath)
	}
	return "/static/" + filePath + "?v=" + asset.version, nil
}

// Static returns a handler for everything below web/static (mount it with the prefix removed).
//
// Caching depends on the address:
//   - with ?v= of the current version (what StaticURL builds): "public, max-age=31536000, immutable"
//     – the browser neither asks again nor reloads, the content at this address never changes.
//   - without ?v= or with an old one (fixed addresses in JavaScript, a page that was cached before
//     an update): "no-cache" plus an ETag – the browser keeps the file, asks on every use and gets a
//     short 304 as long as the content is unchanged.
//
// The files come from memory, directories and unknown paths answer 404 (no listing that would
// reveal the file structure).
func Static() http.Handler {
	assets, err := loadStaticAssets()
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPath := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		asset, isKnown := assets[requestedPath]
		if !isKnown {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") == asset.version {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		// ServeContent answers If-None-Match with 304 (the ETag header is set), Range requests
		// and HEAD, and takes the Content-Type from the file extension
		w.Header().Set("ETag", asset.entityTag)
		http.ServeContent(w, r, requestedPath, time.Time{}, bytes.NewReader(asset.content))
	})
}

// StaticFileHandler returns a handler that serves one file of web/static at an address of its own
// choosing, always as "no-cache" plus an ETag (the browser keeps the file but asks on every use).
//
// It exists for the service worker: a service worker controls only the addresses below its own, and
// one under /static/ would control nothing but /static/, so the file is mounted at /sw.js. The
// browser also checks the worker's address for a changed file on its own schedule; "no-cache" makes
// it ask the server instead of trusting an old copy. filePath is relative to web/static
// ("js/service-worker.js"); an unknown file is a programming error and panics at start-up, like Static.
func StaticFileHandler(filePath string) http.Handler {
	assets, err := loadStaticAssets()
	if err != nil {
		panic(err)
	}
	asset, isKnown := assets[filePath]
	if !isKnown {
		panic(fmt.Sprintf("static file %q not found", filePath))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("ETag", asset.entityTag)
		http.ServeContent(w, r, filePath, time.Time{}, bytes.NewReader(asset.content))
	})
}

// StaticFileContent returns the bytes of one file of web/static as they are served (for Go code that
// needs a static file itself, e.g. the default icon of the installed app, which is scaled to the
// sizes the browsers ask for). filePath is relative to web/static ("app-icon.png").
func StaticFileContent(filePath string) ([]byte, error) {
	assets, err := loadStaticAssets()
	if err != nil {
		return nil, err
	}
	asset, isKnown := assets[filePath]
	if !isKnown {
		return nil, fmt.Errorf("static file %q not found", filePath)
	}
	return asset.content, nil
}
