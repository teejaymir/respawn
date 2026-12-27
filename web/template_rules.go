// Checks a theme's template files must pass before they are used: where a block may be defined, the locked
// and protected blocks, forbidden markup and the contexts html/template finds. What is locked or protected
// and the rules in words are in template_sets.go; checks shared with the mail layout in internal/templaterules.

package web

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"

	"respawn/internal/templaterules"
)

// overrideContents is what a theme's template files replace: the blocks of its layouts and
// partials, the pages with their own file, and every block name the theme defines (for the
// check of the escaped templates).
type overrideContents struct {
	blocks        []string
	pages         []string
	definedBlocks []string
}

// inspectOverrides checks the theme's template files before they are merged: where each block may
// be defined, the protected blocks, calls of locked blocks and forbidden markup. Every file is
// parsed on its own, so that an error names the file.
func inspectOverrides(functions template.FuncMap, overrides fs.FS, catalog *templateCatalog) (overrideContents, error) {
	var contents overrideContents
	files, err := globAll(overrides, overrideLayoutsPattern, overridePartialsPattern, overridePagesPattern)
	if err != nil {
		return contents, err
	}
	for _, file := range files {
		parsed, err := template.New(path.Base(file)).Funcs(functions).ParseFS(overrides, file)
		if err != nil {
			return contents, fmt.Errorf("parsing theme template %s: %w", file, err)
		}
		kind := strings.SplitN(file, "/", 2)[0] // layouts, partials or pages
		if kind == "pages" {
			pageName := strings.TrimSuffix(path.Base(file), ".html")
			if !catalog.pages[pageName] {
				return contents, fmt.Errorf("theme page %s: there is no built-in page of that name", file)
			}
			if isLockedPage(pageName) {
				return contents, fmt.Errorf("theme page %s: pages of the admin and management area cannot be replaced", file)
			}
			contents.pages = append(contents.pages, pageName)
		}
		for _, defined := range parsed.Templates() {
			if defined.Tree == nil {
				continue
			}
			if err := checkTemplateTree(defined.Tree.Root, kind, catalog); err != nil {
				return contents, fmt.Errorf("theme template %s, block %q: %w", file, defined.Name(), err)
			}
			name := defined.Name()
			if name == path.Base(file) {
				// The text around the blocks could be called like a block, but no later check would know it
				if err := checkOutsideBlocks(defined.Tree.Root); err != nil {
					return contents, fmt.Errorf("theme template %s: %w", file, err)
				}
				continue
			}
			if err := checkBlockPlace(name, kind, catalog); err != nil {
				return contents, fmt.Errorf("theme template %s: %w", file, err)
			}
			if name == "base" {
				for _, required := range protectedBlocks {
					if !templaterules.CallsTemplate(defined.Tree.Root, required) {
						return contents, fmt.Errorf("theme template %s: \"base\" must call {{template %q .}}", file, required)
					}
				}
			}
			contents.definedBlocks = append(contents.definedBlocks, name)
			if kind != "pages" {
				contents.blocks = append(contents.blocks, name)
			}
		}
	}
	slices.Sort(contents.blocks)
	contents.blocks = slices.Compact(contents.blocks)
	return contents, nil
}

// checkBlockPlace checks whether a theme may define the block in a file of kind (layouts,
// partials or pages): a replaced block belongs where the built-in one lives, locked and protected
// blocks cannot be replaced, and "content" belongs only to a page file. New names are free.
func checkBlockPlace(name, kind string, catalog *templateCatalog) error {
	switch {
	case strings.Contains(name, "$"):
		return fmt.Errorf("the name of the block %q must not contain a \"$\"", name) // html/template marks its copies that way
	case slices.Contains(protectedBlocks, name):
		return fmt.Errorf("the block %q is protected and cannot be replaced", name)
	case catalog.lockedBlocks[name]:
		return fmt.Errorf("the block %q belongs to the admin and management area and cannot be replaced", name)
	case name == "content" && kind != "pages":
		return errors.New(`the block "content" belongs to a page file (templates/pages/<page>.html)`)
	case catalog.layoutBlocks[name] && kind != "layouts":
		return fmt.Errorf("the block %q is a layout block and belongs in templates/layouts/", name)
	case catalog.publicBlocks[name] && kind == "layouts":
		return fmt.Errorf("the block %q is a fragment and belongs in templates/partials/", name)
	}
	return nil
}

// htmlCommentPattern matches an HTML comment.
var htmlCommentPattern = regexp.MustCompile(`(?s)<!--.*?-->`)

// checkOutsideBlocks refuses everything but comments and space outside the blocks of a theme file.
func checkOutsideBlocks(root *parse.ListNode) error {
	// Some editors begin a file with a byte order mark
	text := strings.TrimPrefix(root.String(), "\uFEFF")
	if strings.TrimSpace(htmlCommentPattern.ReplaceAllString(text, "")) != "" {
		return errors.New("only comments may stand outside {{define}} … {{end}}")
	}
	return nil
}

// checkTemplateTree checks the fixed text and the template calls of a theme template of a kind (layouts,
// partials or pages): no forbidden markup (also across actions: "<inp{{""}}ut" is checked as "<input", and on
// every way through the branches), no htmx attributes in the layout and only a few elsewhere, no text that
// ends inside a tag name, no tag left open at the end of a block, and no call of a locked block.
func checkTemplateTree(root *parse.ListNode, kind string, catalog *templateCatalog) error {
	if err := templaterules.CheckLoopDepth(root); err != nil {
		return err
	}
	fixedText, err := templaterules.FixedText(root)
	if err != nil {
		return err
	}
	templaterules.WalkTree(root, func(node parse.Node) {
		if call, isCall := node.(*parse.TemplateNode); isCall && err == nil && catalog.lockedBlocks[call.Name] {
			err = fmt.Errorf("the block %q belongs to the admin and management area and cannot be called", call.Name)
		}
	})
	if err != nil {
		return err
	}
	if err := templaterules.CheckFormMarkup(fixedText); err != nil {
		return err
	}
	if err := templaterules.CheckClosedTags(root); err != nil {
		return err
	}
	htmxRule := templaterules.AllowLoading
	if kind == "layouts" {
		htmxRule = templaterules.AllowNoHTMX
	}
	return templaterules.CheckMarkup(root, htmxRule)
}

// checkEscapedContexts lets html/template escape everything of the sets a theme block can be
// part of and checks the contexts it found: no action writes an attribute name, no block is called
// inside a tag (templaterules.CheckEscapedBlocks), and no block called inside an attribute value,
// <style>, <title> or a comment can leave that place (templaterules.CheckCallContexts).
//
// Escaping gives every template a call is made from the context of the call; a template called
// outside the text of a page gets an escaped copy that no list shows. So it is not enough to escape
// the blocks the theme defines: the built-in call sites (title="{{template "seat_map_title" .}}")
// must be escaped as well. The roots are the ones the renderer starts from: "base" of every page set
// (it reaches layout, content and fragments) and every fragment of the fragment set.
func checkEscapedContexts(sets *templateSets, contents overrideContents, catalog *templateCatalog) error {
	// 1. Escape what the theme defines (also helper blocks nothing calls) and everything the
	// renderer renders
	roots := renderRoots(sets, catalog)
	if publicPage := sets.pages["error"]; publicPage != nil {
		for _, block := range contents.definedBlocks {
			roots = append(roots, templateRoot{publicPage, block})
		}
	}
	for _, pageName := range contents.pages {
		roots = append(roots, templateRoot{sets.pages[pageName], "content"})
	}
	if err := escapeRoots(roots); err != nil {
		return err
	}

	// 2. The rules for the theme's blocks, in every set they are part of
	themeBlocks := map[string]bool{}
	for _, block := range contents.definedBlocks {
		themeBlocks[block] = true
	}
	for _, checkedSet := range sets.all() {
		if err := templaterules.CheckEscapedBlocks(checkedSet, themeBlocks); err != nil {
			return err
		}
		if err := templaterules.CheckCallContexts(checkedSet, themeBlocks); err != nil {
			return err
		}
	}
	return nil
}

// templateRoot is a template the renderer starts rendering from, in the set it renders it with.
type templateRoot struct {
	set  *template.Template
	name string
}

// renderRoots lists what the renderer renders: "base" of every page set (it reaches the layout, the
// page's "content" and the fragments they call) and every fragment of the fragment set. Locked
// fragments are left out, because they are rendered from the built-in templates only, and so are
// the copies html/template makes (names with a "$"): they are no entry points.
func renderRoots(sets *templateSets, catalog *templateCatalog) []templateRoot {
	var roots []templateRoot
	for _, fragment := range sets.partials.Templates() {
		if !strings.Contains(fragment.Name(), "$") && !catalog.lockedBlocks[fragment.Name()] {
			roots = append(roots, templateRoot{sets.partials, fragment.Name()})
		}
	}
	for _, pageSet := range sets.pages {
		roots = append(roots, templateRoot{pageSet, "base"})
	}
	return roots
}

// escapeRoots lets html/template escape the roots, which also escapes everything they call in
// the context of the call. Roots the set does not define are skipped.
func escapeRoots(roots []templateRoot) error {
	for _, root := range roots {
		if root.set == nil || root.set.Lookup(root.name) == nil {
			continue
		}
		if err := templaterules.EscapeBlock(root.set, root.name); err != nil {
			return err
		}
	}
	return nil
}
