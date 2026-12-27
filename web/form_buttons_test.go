package web

// Test for the rule "a form has one submit button" (.claude/rules/web-ui.md).

import (
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"text/template/parse"

	"respawn/web/templates"
)

// formsWithSeveralButtons are the forms whose buttons need the same fields, by their class. Enter in a field presses
// the first submit button, so it is a hidden one that does what Enter should do (or, disabled, nothing).
var formsWithSeveralButtons = map[string]string{
	"payment-others__form": `each "Entfernen" needs the whole list of nicknames; the hidden button adds`,
	"seat-pick__form":      "every seat of the map is a button and needs the reason; the hidden button is disabled",
}

// The markup the test looks at.
var (
	formElementPattern = regexp.MustCompile(`(?s)<form\b[^>]*>|</form>|<(?:button|input|select|textarea)\b[^>]*>`)
	attributePattern   = regexp.MustCompile(`(?s)\s([a-z-]+)="([^"]*)"`)
)

// TestFormsHaveOneSubmitButton checks that Enter in a field cannot press a button that does something else: a form
// has one submit button, another action has a form of its own (its button refers to it with form="…"). Exactly this
// once sent a password to the wrong route. Included fragments count as part of the form, and a button in a range
// counts twice. Forms without a field are left out (no Enter), and buttons that do the same count once.
func TestFormsHaveOneSubmitButton(t *testing.T) {
	usedExceptions := map[string]bool{}
	checkedForms := 0
	for name, markup := range flattenTemplates(t) {
		forms := collectForms(markup)
		checkedForms += len(forms)
		for _, form := range forms {
			if !form.hasField || len(form.buttons) < 2 || form.attributes["method"] == "dialog" {
				continue
			}
			class := form.attributes["class"]
			if _, isException := formsWithSeveralButtons[class]; !isException {
				t.Errorf("%s: %d submit buttons in %s – give the other action a form of its own", name, len(form.buttons), form.tag)
				continue
			}
			usedExceptions[class] = true
			if !strings.Contains(form.buttons[0], `aria-hidden="true"`) {
				t.Errorf("%s: Enter presses %s, the first button of %s has to be the hidden one", name, form.buttons[0], form.tag)
			}
		}
	}
	if checkedForms == 0 {
		t.Error("no form found")
	}
	for class := range formsWithSeveralButtons {
		if !usedExceptions[class] {
			t.Errorf("the exception %q is not needed any more", class)
		}
	}
}

// TestCollectForms checks the reading itself: nesting by position, form="…", buttons that send nothing or the same.
func TestCollectForms(t *testing.T) {
	forms := collectForms(`<button form="other" formaction="/a">A</button>
		<form class="first"><input type="hidden" name="id"><button>B</button><button type="button">C</button><button>B again</button>
		<button type="submit" form="other" name="action" value="d">D</button></form>
		<form id="other"><input name="title"><input type="submit"></form><button>outside</button>`)
	if len(forms) != 2 || len(forms[0].buttons) != 1 || len(forms[1].buttons) != 3 {
		t.Fatalf("collectForms() = %+v, want one button in the first form and three in the second", forms)
	}
	if forms[0].hasField || !forms[1].hasField {
		t.Error("a hidden field is no field to press Enter in, a text field is")
	}
}

// ---------- Reading the forms ----------

// formMarkup is a form of a page with its submit buttons in the order of the document.
type formMarkup struct {
	tag        string
	attributes map[string]string
	hasField   bool     // something to fill in, so that Enter can submit
	buttons    []string // plain ones, which only send the form, count once
	hasPlain   bool
}

// addButton adds a submit button. A plain one sends the form as it is; a second one does the same.
func (form *formMarkup) addButton(tag string, attributes map[string]string) {
	isPlain := attributes["name"] == "" && attributes["formaction"] == "" && attributes["hx-post"] == "" && attributes["aria-hidden"] == ""
	if isPlain && form.hasPlain {
		return
	}
	form.hasPlain = form.hasPlain || isPlain
	form.buttons = append(form.buttons, tag)
}

// collectForms finds the forms of a page and assigns fields and submit buttons: by form="…", otherwise to the form
// around them. A button without a type submits as well.
func collectForms(markup string) []*formMarkup {
	// 1. All forms first, because a button may refer to one further down
	var forms []*formMarkup
	formsByID := map[string]*formMarkup{}
	tags := formElementPattern.FindAllString(markup, -1)
	for _, tag := range tags {
		if !strings.HasPrefix(tag, "<form") {
			continue
		}
		form := &formMarkup{tag: tag, attributes: readAttributes(tag)}
		forms = append(forms, form)
		if id := form.attributes["id"]; id != "" {
			formsByID[id] = form
		}
	}

	// 2. The fields and buttons
	var surroundingForm *formMarkup
	openedForms := 0
	for _, tag := range tags {
		if strings.HasPrefix(tag, "<form") {
			surroundingForm = forms[openedForms]
			openedForms++
			continue
		}
		if tag == "</form>" {
			surroundingForm = nil
			continue
		}
		attributes := readAttributes(tag)
		target := surroundingForm
		if id, hasTarget := attributes["form"]; hasTarget {
			target = formsByID[id]
		}
		if target == nil {
			continue
		}
		isButton := strings.HasPrefix(tag, "<button")
		switch {
		case isButton && (attributes["type"] == "" || attributes["type"] == "submit"), !isButton && attributes["type"] == "submit":
			target.addButton(tag, attributes)
		case !isButton && attributes["type"] != "hidden":
			target.hasField = true
		}
	}
	return forms
}

// readAttributes reads the attributes of a tag that have a value.
func readAttributes(tag string) map[string]string {
	attributes := map[string]string{}
	for _, match := range attributePattern.FindAllStringSubmatch(tag, -1) {
		attributes[match[1]] = match[2]
	}
	return attributes
}

// ---------- Putting the templates together ----------

// flattenTemplates returns the markup of every page and every fragment with the included fragments in their place.
func flattenTemplates(t *testing.T) map[string]string {
	t.Helper()
	fragments := map[string]*parse.Tree{}
	for _, pattern := range []string{"partials/*.html", "layouts/*.html"} {
		for _, file := range globTemplates(t, pattern) {
			for name, tree := range parseTemplateFile(t, file) {
				fragments[name] = tree
			}
		}
	}
	markups := map[string]string{}
	for name, tree := range fragments {
		markups[name] = flattenTree(tree, fragments)
	}
	// Every page defines its own "content"
	for _, file := range globTemplates(t, "pages/*.html") {
		for name, tree := range parseTemplateFile(t, file) {
			markups[path.Base(file)+" "+name] = flattenTree(tree, fragments)
		}
	}
	return markups
}

// globTemplates lists the template files of a pattern.
func globTemplates(t *testing.T, pattern string) []string {
	t.Helper()
	files, err := fs.Glob(templates.Files, pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("no templates for %s: %v", pattern, err)
	}
	return files
}

// parseTemplateFile returns the blocks a template file defines, without needing the helper functions.
func parseTemplateFile(t *testing.T, file string) map[string]*parse.Tree {
	t.Helper()
	content, err := fs.ReadFile(templates.Files, file)
	if err != nil {
		t.Fatal(err)
	}
	trees := map[string]*parse.Tree{}
	tree := parse.New(file)
	tree.Mode = parse.SkipFuncCheck
	if _, err := tree.Parse(string(content), "", "", trees); err != nil {
		t.Fatal(err)
	}
	return trees
}

// flattenTree returns the markup of a block. Conditions contribute both branches, a range its body twice.
func flattenTree(tree *parse.Tree, fragments map[string]*parse.Tree) string {
	var markup strings.Builder
	flattenNode(&markup, tree.Root, "", fragments, nil)
	return markup.String()
}

// flattenNode writes the markup of a node. Actions stand as their source text plus the pass of the surrounding
// ranges, so that id="row-{{.ID}}" differs between two rows. openFragments ends fragments that include themselves.
func flattenNode(markup *strings.Builder, node parse.Node, pass string, fragments map[string]*parse.Tree, openFragments []string) {
	flattenList := func(list *parse.ListNode, listPass string) {
		if list == nil {
			return
		}
		for _, child := range list.Nodes {
			flattenNode(markup, child, listPass, fragments, openFragments)
		}
	}
	switch node := node.(type) {
	case *parse.ListNode:
		flattenList(node, pass)
	case *parse.TextNode:
		markup.Write(node.Text)
	case *parse.ActionNode:
		if len(node.Pipe.Decl) == 0 {
			// Quotes of the action would end the attribute it stands in
			markup.WriteString(strings.ReplaceAll(node.String(), `"`, "'") + pass)
		}
	case *parse.IfNode:
		flattenList(node.List, pass)
		flattenList(node.ElseList, pass)
	case *parse.WithNode:
		flattenList(node.List, pass)
		flattenList(node.ElseList, pass)
	case *parse.RangeNode:
		for i := range 2 {
			flattenList(node.List, pass+"#"+strconv.Itoa(i))
		}
		flattenList(node.ElseList, pass)
	case *parse.TemplateNode:
		fragment, isKnown := fragments[node.Name]
		for _, open := range openFragments {
			if open == node.Name {
				return
			}
		}
		if isKnown {
			flattenNode(markup, fragment.Root, pass, fragments, append(openFragments[:len(openFragments):len(openFragments)], node.Name))
		}
	}
}
