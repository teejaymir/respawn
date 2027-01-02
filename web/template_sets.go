package web

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"respawn/web/templates"
)

// ---------- Template sets: built-in and with the theme's overrides ----------
//
// A theme (a subfolder of THEME_DIR) may replace blocks of the built-in templates. Its templates see only
// data the viewer may see (handlers filter before rendering), so they cannot reveal anything. What
// they could do is put buttons and forms into a page – and whoever uses the page acts with their own
// permissions; on an admin page that could make an administrator change roles or delete accounts
// without noticing. The rules below therefore keep theme templates to presentation. They have known gaps
// (data-sort-url, data-upload-url and hx-get are not checked for their address), accepted because only
// people with access to the server install themes; see the accepted risks in docs/entwicklung/sicherheit.md:
//
//  1. The admin and management area is locked: its pages and fragments cannot be replaced, theme
//     templates cannot call them, and its pages are rendered with the built-in templates plus only the
//     theme's layout (layouts/). Its HTMX fragments always come from the built-in templates.
//  2. Theme templates contain no forms: no <form>, no form controls, no form= or formaction, no
//     hx-post/put/patch/delete, no <script> or <base>, no htmx attributes in the layout and only those for
//     loading elsewhere (templaterules.CheckMarkup) – checked in their fixed text, and no action may
//     write a tag or attribute name (checked through the contexts html/template assigns while escaping).
//     Forms come only from built-in blocks a theme may call (e.g. user_menu with the logout button).
//  3. Some layout blocks are protected and must be called by a theme's "base": the <html> tag with the
//     colour mode of the account, the head with CSS and scripts, the impersonation bar and the content
//     area every page is built for.
//
// A theme that breaks a rule is not used at all; Admin → Darstellung shows why. This file says which blocks
// are locked and protected; the checks of a theme's files are in template_rules.go.

// templateSets are the parsed templates: one set per page (each page defines its own
// block "content") and the partials for HTMX fragments.
type templateSets struct {
	pages    map[string]*template.Template
	partials *template.Template
}

// Patterns of the override files (relative to Options.TemplateOverrides, in the theme
// folder below templates/). Layouts and partials go into the sets of the public pages, a page file
// only into the set of the page of the same name; admin and management pages only get the layouts.
const (
	overrideLayoutsPattern  = "layouts/*.html"
	overridePartialsPattern = "partials/*.html"
	overridePagesPattern    = "pages/*.html"
)

// protectedBlocks are layout blocks a theme may neither replace nor leave out of its "base": the
// <html> tag with the colour mode the account chose (without it the choice in Mein Konto would be
// lost); the head with CSS, the CSP-hashed bootstrap script, htmx and app.js; the bar that shows a
// running impersonation; and the content area (container, messages) the pages – above
// all the admin pages – are built for.
var protectedBlocks = []string{"html_start", "head_assets", "impersonation_bar", "site_main"}

// parseBuiltInTemplates parses the templates embedded in the binary. Errors here are
// programming errors and stop the start.
func parseBuiltInTemplates(functions template.FuncMap) (*templateSets, error) {
	return parseTemplateSets(functions, nil, nil)
}

// parseTemplateSets parses the built-in templates and, with overrides, the theme's files after
// them: every {{define}} there replaces the block of the same name or adds a new one (html/template
// allows redefining before the first execution). pageOverrides are the page names with their own
// file in overrides (pages/<name>.html). Admin and management pages only get the theme's layouts.
func parseTemplateSets(functions template.FuncMap, overrides fs.FS, pageOverrides []string) (*templateSets, error) {
	sets := &templateSets{pages: map[string]*template.Template{}}

	// 1. Partials individually, so that handlers can render only one fragment for HTMX requests
	partials, err := template.New("partials").Funcs(functions).ParseFS(templates.Files, "partials/*.html")
	if err != nil {
		return nil, fmt.Errorf("parsing partials: %w", err)
	}
	if partials, err = parseOverrideFiles(partials, overrides, overridePartialsPattern); err != nil {
		return nil, err
	}
	sets.partials = partials

	// 2. One set per page: layouts + partials + page, then the overrides
	pageFiles, err := fs.Glob(templates.Files, "pages/*.html")
	if err != nil {
		return nil, err
	}
	for _, pageFile := range pageFiles {
		pageName := strings.TrimSuffix(path.Base(pageFile), ".html")
		pageTemplate, err := template.New(pageName).Funcs(functions).ParseFS(templates.Files,
			"layouts/*.html", "partials/*.html", pageFile)
		if err != nil {
			return nil, fmt.Errorf("parsing page %s: %w", pageName, err)
		}
		overridePatterns := []string{overrideLayoutsPattern, overridePartialsPattern}
		if isLockedPage(pageName) {
			overridePatterns = []string{overrideLayoutsPattern} // the theme's frame, never its fragments
		}
		if pageTemplate, err = parseOverrideFiles(pageTemplate, overrides, overridePatterns...); err != nil {
			return nil, err
		}
		if slices.Contains(pageOverrides, pageName) {
			if pageTemplate, err = pageTemplate.ParseFS(overrides, "pages/"+pageName+".html"); err != nil {
				return nil, fmt.Errorf("parsing theme page %s: %w", pageName, err)
			}
		}
		sets.pages[pageName] = pageTemplate
	}
	return sets, nil
}

// parseOverrideFiles parses the override files matching patterns into the set. Patterns
// without files are skipped, because ParseFS fails on them.
func parseOverrideFiles(templateSet *template.Template, overrides fs.FS, patterns ...string) (*template.Template, error) {
	if overrides == nil {
		return templateSet, nil
	}
	for _, pattern := range patterns {
		files, err := fs.Glob(overrides, pattern)
		if err != nil {
			return nil, fmt.Errorf("listing theme templates %s: %w", pattern, err)
		}
		if len(files) == 0 {
			continue
		}
		if templateSet, err = templateSet.ParseFS(overrides, pattern); err != nil {
			return nil, fmt.Errorf("parsing theme templates %s: %w", pattern, err)
		}
	}
	return templateSet, nil
}

// ---------- Where the built-in blocks live ----------

// templateCatalog says where each built-in block is defined; the rules for theme files follow from it.
type templateCatalog struct {
	layoutBlocks map[string]bool // web/templates/layouts
	publicBlocks map[string]bool // public fragment and page files (except "content")
	lockedBlocks map[string]bool // fragment and page files of the admin and management area
	pages        map[string]bool // all page names
}

// isLockedPage reports whether a page belongs to the admin or management area.
func isLockedPage(pageName string) bool {
	return strings.HasPrefix(pageName, "admin_") || strings.HasPrefix(pageName, "management_")
}

// isLockedFragmentFile reports whether a fragment file belongs to the admin or management area:
// admin.html, management.html and every *_admin.html.
func isLockedFragmentFile(fileName string) bool {
	return fileName == "admin.html" || fileName == "management.html" || strings.HasSuffix(fileName, "_admin.html")
}

// newTemplateCatalog reads which blocks each built-in file defines.
func newTemplateCatalog(functions template.FuncMap) (*templateCatalog, error) {
	catalog := &templateCatalog{layoutBlocks: map[string]bool{}, publicBlocks: map[string]bool{},
		lockedBlocks: map[string]bool{}, pages: map[string]bool{}}
	files, err := globAll(templates.Files, "layouts/*.html", "partials/*.html", "pages/*.html")
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		blocks, err := blocksOfFile(functions, templates.Files, file)
		if err != nil {
			return nil, err
		}
		fileName := path.Base(file)
		target := catalog.publicBlocks
		switch {
		case strings.HasPrefix(file, "layouts/"):
			target = catalog.layoutBlocks
		case strings.HasPrefix(file, "partials/") && isLockedFragmentFile(fileName):
			target = catalog.lockedBlocks
		case strings.HasPrefix(file, "pages/"):
			pageName := strings.TrimSuffix(fileName, ".html")
			catalog.pages[pageName] = true
			if isLockedPage(pageName) {
				target = catalog.lockedBlocks
			}
		}
		for _, block := range blocks {
			if block != "content" {
				target[block] = true
			}
		}
	}
	return catalog, nil
}

// blocksOfFile parses one file on its own and returns the blocks it defines.
func blocksOfFile(functions template.FuncMap, fileSystem fs.FS, file string) ([]string, error) {
	parsed, err := template.New(path.Base(file)).Funcs(functions).ParseFS(fileSystem, file)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", file, err)
	}
	var blocks []string
	for _, defined := range parsed.Templates() {
		if name := defined.Name(); name != path.Base(file) && defined.Tree != nil {
			blocks = append(blocks, name)
		}
	}
	slices.Sort(blocks)
	return blocks, nil
}

// ---------- Helpers ----------

// all returns every set: the fragments and each page.
func (sets *templateSets) all() []*template.Template {
	allSets := []*template.Template{sets.partials}
	for _, pageSet := range sets.pages {
		allSets = append(allSets, pageSet)
	}
	return allSets
}

// globAll returns the files of all patterns.
func globAll(fileSystem fs.FS, patterns ...string) ([]string, error) {
	var files []string
	for _, pattern := range patterns {
		matches, err := fs.Glob(fileSystem, pattern)
		if err != nil {
			return nil, err
		}
		files = append(files, matches...)
	}
	return files, nil
}

// ---------- State of the overrides ----------

// TemplateOverrideStatus describes the active theme's templates for Admin → Darstellung.
type TemplateOverrideStatus struct {
	IsConfigured     bool     // there is a source (templates of the active theme) at all
	IsLoaded         bool     // parsed and in use
	LoadError        string   // why they are not in use; empty = fine
	OverriddenBlocks []string // blocks from layouts/ and partials/
	OverriddenPages  []string // pages with their own file
	FallbackCount    int64    // answers rendered with the built-in templates after an error, since loading
	LastFallback     string   // the last such error
	LastFallbackAt   time.Time
}

// overrideState holds the parsed theme sets and what Admin → Darstellung shows about them.
type overrideState struct {
	loadMutex sync.Mutex // one load at a time, so that a slow one cannot overwrite a newer one
	mutex     sync.RWMutex
	sets      *templateSets // nil = not loaded (no theme, no templates or invalid)
	status    TemplateOverrideStatus
	builtIn   *templateSets
	catalog   *templateCatalog
}

// activeSets returns the theme sets if they are loaded, otherwise nil.
func (state *overrideState) activeSets() *templateSets {
	state.mutex.RLock()
	defer state.mutex.RUnlock()
	return state.sets
}

// load parses the templates of source (nil = no theme) and puts them in place of the former ones;
// the fallbacks counted for those are dropped. Every error leaves the built-in templates in
// use and is kept for Admin → Darstellung – a broken theme must never take the site down.
func (state *overrideState) load(functions template.FuncMap, source fs.FS) TemplateOverrideStatus {
	state.loadMutex.Lock()
	defer state.loadMutex.Unlock()

	var (
		sets     *templateSets
		contents overrideContents
		err      error
	)
	if source != nil {
		contents, err = inspectOverrides(functions, source, state.catalog)
		if err == nil && len(contents.definedBlocks) > 0 {
			sets, err = parseTemplateSets(functions, source, contents.pages)
		}
		if err == nil && sets != nil {
			err = checkEscapedContexts(sets, contents, state.catalog)
		}
	}

	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.status = TemplateOverrideStatus{IsConfigured: source != nil}
	state.sets = nil
	if err != nil {
		state.status.LoadError = err.Error()
	} else {
		state.sets, state.status.OverriddenBlocks, state.status.OverriddenPages = sets, contents.blocks, contents.pages
	}
	state.status.IsLoaded = state.sets != nil
	return state.status
}

// isLockedFragment reports whether a fragment belongs to the admin and management area; those are
// always rendered from the built-in templates.
func (state *overrideState) isLockedFragment(name string) bool {
	return state.catalog != nil && state.catalog.lockedBlocks[name]
}

// recordFallback notes an answer rendered with the built-in templates after an error of
// the theme's templates.
func (state *overrideState) recordFallback(name string, err error) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.status.FallbackCount++
	state.status.LastFallback = name + ": " + err.Error()
	state.status.LastFallbackAt = time.Now()
}

// executeToBuffer renders a template into a buffer, so that on errors no half page goes out.
func executeToBuffer(templateSet *template.Template, name string, data any) (*bytes.Buffer, error) {
	if templateSet == nil {
		return nil, errors.New("template set not found")
	}
	var buffer bytes.Buffer
	if err := templateSet.ExecuteTemplate(&buffer, name, data); err != nil {
		return nil, err
	}
	return &buffer, nil
}
