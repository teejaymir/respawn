// Package templaterules holds the checks theme templates have to pass, shared by the page
// renderer (web/template_rules.go) and the mail layout of a theme (internal/mail). It works on
// parsed templates only and knows nothing about pages or mails; what is allowed on top (locked
// blocks, external resources in mails) is decided by those packages.
//
// It also carries the state of a theme's mail layout (MailLayoutStatus), so that internal/theme
// can show it under Admin → Darstellung without importing internal/mail.
package templaterules

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strings"
	"text/template/parse"
	"time"
)

// ---------- Fixed text ----------

// forbiddenMarkup finds form markup in the fixed text of a theme template: forms and form controls,
// attributes that attach a control to a form or send it elsewhere, htmx attributes that change state,
// and elements that load scripts or redirect relative addresses. <meta http-equiv> could add a
// Content-Security-Policy that blocks app.js with its check of the answers, but not htmx. Links (GET) stay
// allowed – GET changes nothing. A link with ping= does send a
// POST, though. In <noscript>, <xmp> and the like browsers read the content differently from html/template, which
// would take an attribute for part of a value. "-post=" also catches an attribute whose "hx" comes from an action.
var forbiddenMarkup = regexp.MustCompile(`(?i)</?(form|input|select|textarea|button|script|base|iframe|object|embed|xmp|noembed|noframes|noscript|plaintext|math)\b` +
	`|formaction|http-equiv|(^|[\s"'/])(form|ping)\s*=|(hx)?-(post|put|patch|delete)\s*=|hx-(post|put|patch|delete)\b`)

// unfinishedTagName finds a text that ends inside a tag name ("<", "<inp", "</"): whatever follows –
// an action or a template call – would complete the name, invisible to any check of the fixed text.
// "< " is no tag for the browser and stays allowed (e.g. "price < {{.Price}}").
var unfinishedTagName = regexp.MustCompile(`</?[A-Za-z0-9-]*$`)

// FixedText joins the text a template tree writes down itself, in the order of the tree and with
// the branches of if, range and with, so that a word split by actions or comments
// ("<inp{{""}}ut") is seen as a whole. A text that ends inside a tag name is an error.
func FixedText(root parse.Node) (string, error) {
	var fixedText strings.Builder
	var problem error
	WalkTree(root, func(node parse.Node) {
		textNode, isText := node.(*parse.TextNode)
		if !isText || problem != nil {
			return
		}
		fixedText.Write(textNode.Text)
		if unfinishedTagName.Match(textNode.Text) {
			problem = errors.New("a tag name must not end before an action or template call (\"<{{…\")")
		}
	})
	return fixedText.String(), problem
}

// FindFormMarkup returns the first form, control, script or state changing attribute in text;
// empty if there is none.
func FindFormMarkup(text string) string {
	return strings.TrimSpace(forbiddenMarkup.FindString(text))
}

// CheckFormMarkup refuses forms and actions that change data in the fixed text of a theme
// template.
func CheckFormMarkup(fixedText string) error {
	if found := FindFormMarkup(fixedText); found != "" {
		return fmt.Errorf("theme templates must not contain forms or actions that change data (found %q)", found)
	}
	return nil
}

// ---------- Parse trees ----------

// WalkTree calls visit for every node below node, the branches of if, range and with
// included.
func WalkTree(node parse.Node, visit func(parse.Node)) {
	if node == nil {
		return
	}
	switch typed := node.(type) {
	case *parse.ListNode:
		if typed == nil {
			return
		}
		for _, child := range typed.Nodes {
			WalkTree(child, visit)
		}
		return
	case *parse.IfNode:
		visit(node)
		WalkTree(typed.List, visit)
		WalkTree(typed.ElseList, visit)
		return
	case *parse.RangeNode:
		visit(node)
		WalkTree(typed.List, visit)
		WalkTree(typed.ElseList, visit)
		return
	case *parse.WithNode:
		visit(node)
		WalkTree(typed.List, visit)
		WalkTree(typed.ElseList, visit)
		return
	}
	visit(node)
}

// CallsTemplate reports whether the parse tree below node contains {{template "name" …}}.
func CallsTemplate(node parse.Node, name string) bool {
	isCalled := false
	WalkTree(node, func(visited parse.Node) {
		if call, isCall := visited.(*parse.TemplateNode); isCall && call.Name == name {
			isCalled = true
		}
	})
	return isCalled
}

// ---------- Escaped templates ----------

// Escaper names html/template puts into actions and template calls: an action in an attribute name,
// and the contexts in which a called template would write attributes or their names.
const attributeNameEscaper = "_html_template_htmlnamefilter"

var tagContexts = []string{"$htmltemplate_stateTag", "$htmltemplate_stateAttrName", "$htmltemplate_stateAfterName", "$htmltemplate_stateBeforeValue"}

// EscapeBlock lets html/template escape the block name of the set, which happens on the first
// execution, and returns the error of the escaper. The data is nil, so execution errors after
// escaping are expected and ignored.
func EscapeBlock(templateSet *template.Template, name string) error {
	err := templateSet.ExecuteTemplate(io.Discard, name, nil)
	var escapeError *template.Error
	if errors.As(err, &escapeError) {
		return fmt.Errorf("escaping block %q: %w", name, err)
	}
	return nil
}

// maxLoopDepth limits ranges within ranges. html/template goes through the body of a loop twice, so the
// time doubles with every level; the built-in templates need three.
const maxLoopDepth = 8

// CheckLoopDepth refuses a block with too many nested loops. Call it before anything that follows or
// escapes the block, because these would keep the start of the app waiting.
func CheckLoopDepth(root parse.Node) error {
	if measureLoopDepth(root) > maxLoopDepth {
		return fmt.Errorf("more than %d loops ({{range}}) within each other", maxLoopDepth)
	}
	return nil
}

// measureLoopDepth returns how many ranges below node lie within each other at most.
func measureLoopDepth(node parse.Node) int {
	switch typed := node.(type) {
	case *parse.ListNode:
		depth := 0
		if typed != nil {
			for _, child := range typed.Nodes {
				depth = max(depth, measureLoopDepth(child))
			}
		}
		return depth
	case *parse.IfNode:
		return max(measureLoopDepth(typed.List), measureLoopDepth(typed.ElseList))
	case *parse.WithNode:
		return max(measureLoopDepth(typed.List), measureLoopDepth(typed.ElseList))
	case *parse.RangeNode:
		return max(1+measureLoopDepth(typed.List), measureLoopDepth(typed.ElseList))
	}
	return 0
}

// CheckClosedTags refuses a block that ends inside a tag, an attribute value or an element such as <style>.
// The text behind a call would continue there, and no other check reads the two together. html/template
// refuses such a block only if it starts escaping there and not when a call from another block comes
// first, so the block is escaped alone; the blocks it calls are empty and checked for themselves.
func CheckClosedTags(root *parse.ListNode) error {
	// A name no block of a theme can have ("$" is refused): a call of the same name would count as recursion
	const blockName = "$block"
	alone := template.New(blockName)
	var problem error
	WalkTree(root, func(node parse.Node) {
		if call, isCall := node.(*parse.TemplateNode); isCall && problem == nil && alone.Lookup(call.Name) == nil {
			_, problem = alone.New(call.Name).Parse("")
		}
	})
	if problem != nil {
		return problem
	}
	entry, err := alone.AddParseTree(blockName, &parse.Tree{Name: blockName, Root: root.CopyList()})
	if err != nil {
		return err
	}
	return EscapeBlock(entry, blockName)
}

// CheckEscapedBlocks checks the contexts html/template found while escaping, for every block of
// the theme the set lists (the copies html/template makes for calls outside the text of a page
// are not listed): an action that writes an attribute name (hx-{{"post"}}=…) or a block called inside a tag, where it would write
// attributes, is rejected. Call it after EscapeBlock.
func CheckEscapedBlocks(templateSet *template.Template, themeBlocks map[string]bool) error {
	for _, escaped := range templateSet.Templates() {
		baseName, _, _ := strings.Cut(escaped.Name(), "$")
		if !themeBlocks[baseName] || escaped.Tree == nil {
			continue
		}
		if err := checkEscapedTree(escaped.Tree.Root); err != nil {
			return fmt.Errorf("theme block %q: %w", baseName, err)
		}
	}
	return nil
}

// checkEscapedTree checks one escaped template for actions in attribute names and template calls
// inside tags.
func checkEscapedTree(root parse.Node) error {
	var problem error
	WalkTree(root, func(node parse.Node) {
		switch typed := node.(type) {
		case *parse.ActionNode:
			for _, command := range typed.Pipe.Cmds {
				for _, argument := range command.Args {
					if identifier, isIdentifier := argument.(*parse.IdentifierNode); isIdentifier && identifier.Ident == attributeNameEscaper {
						problem = errors.New("an action must not write an attribute name")
					}
				}
			}
		case *parse.TemplateNode:
			for _, tagContext := range tagContexts {
				if strings.Contains(typed.Name, tagContext) {
					problem = errors.New("a block must not be called inside a tag, only in text or a quoted attribute value")
				}
			}
		}
	})
	return problem
}

// What would end the places blocks are called in outside the text of a page (contextEnd).
var (
	doubleQuotePattern      = regexp.MustCompile(`"`)
	singleQuotePattern      = regexp.MustCompile(`'`)
	unquotedValueEndPattern = regexp.MustCompile(`[\s>]`)
	elementEndPattern       = regexp.MustCompile(`<|-->`)
)

// CheckCallContexts refuses blocks that can leave the place they are called in: a block called
// inside an attribute value ending the value itself and adding attributes, or one called inside
// <style>, <title> or a comment closing that element. html/template names the context of such a
// call in the name it gives the called block ("mail_style_link$htmltemplate_stateCSS_delimDoubleQuote…");
// the copy it escapes for that context is not listed by Templates() and cannot be inspected, so
// the called block and everything it calls are checked as written.
//
// With themeBlocks == nil every call is checked (the mail layout: all of it is the theme's).
// Otherwise only calls are checked where the caller, the called block or something the called
// block reaches is a theme block – text the application ships calling text the application ships,
// with no theme block in between, is trusted. What a checked call reaches is always checked. The
// set must have been escaped (EscapeBlock) before, or the calls carry no context yet.
func CheckCallContexts(templateSet *template.Template, themeBlocks map[string]bool) error {
	visited := map[string]bool{}
	reachesThemeBlock := newThemeBlockReach(templateSet, themeBlocks)
	var checkBlock func(name, escapingContext string) error
	checkBlock = func(name, escapingContext string) error {
		block := templateSet.Lookup(name)
		if visited[name+"$"+escapingContext] || block == nil || block.Tree == nil {
			return nil
		}
		visited[name+"$"+escapingContext] = true
		fixedText, err := FixedText(block.Tree.Root)
		if err != nil {
			return fmt.Errorf("block %q: %w", name, err)
		}
		if found := contextEnd(escapingContext).FindString(fixedText); found != "" {
			return fmt.Errorf("the block %q is used inside an attribute value or <style> and must not contain %q", name, found)
		}
		WalkTree(block.Tree.Root, func(node parse.Node) {
			if call, isCall := node.(*parse.TemplateNode); isCall && err == nil {
				calledName, _, _ := strings.Cut(call.Name, "$")
				err = checkBlock(calledName, escapingContext)
			}
		})
		return err
	}
	for _, caller := range templateSet.Templates() {
		if caller.Tree == nil {
			continue
		}
		callerName, _, _ := strings.Cut(caller.Name(), "$")
		var problem error
		WalkTree(caller.Tree.Root, func(node parse.Node) {
			if call, isCall := node.(*parse.TemplateNode); isCall && problem == nil {
				calledName, escapingContext, isOutsideText := strings.Cut(call.Name, "$")
				if isOutsideText && (themeBlocks == nil || themeBlocks[callerName] || reachesThemeBlock(calledName)) {
					problem = checkBlock(calledName, escapingContext)
				}
			}
		})
		if problem != nil {
			return problem
		}
	}
	return nil
}

// newThemeBlockReach returns a function that reports whether a block is a theme block or calls
// one, directly or through other blocks. It walks the calls backwards from the theme blocks once,
// so blocks that call each other need no special care.
func newThemeBlockReach(templateSet *template.Template, themeBlocks map[string]bool) func(name string) bool {
	// 1. Who calls whom, by base name
	callersOf := map[string][]string{}
	for _, caller := range templateSet.Templates() {
		if caller.Tree == nil {
			continue
		}
		callerName, _, _ := strings.Cut(caller.Name(), "$")
		WalkTree(caller.Tree.Root, func(node parse.Node) {
			if call, isCall := node.(*parse.TemplateNode); isCall {
				calledName, _, _ := strings.Cut(call.Name, "$")
				callersOf[calledName] = append(callersOf[calledName], callerName)
			}
		})
	}

	// 2. Everything that calls a theme block, directly or not
	reaching := map[string]bool{}
	var pending []string
	for name := range themeBlocks {
		reaching[name] = true
		pending = append(pending, name)
	}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for _, callerName := range callersOf[name] {
			if !reaching[callerName] {
				reaching[callerName] = true
				pending = append(pending, callerName)
			}
		}
	}
	return func(name string) bool { return reaching[name] }
}

// contextEnd finds what would end the place described by escapingContext: the quote of an
// attribute value, white space or ">" of an unquoted one, and otherwise (<style>, <title>,
// comments) the start of a tag or the end of a comment.
func contextEnd(escapingContext string) *regexp.Regexp {
	switch {
	case strings.Contains(escapingContext, "_delimDoubleQuote"):
		return doubleQuotePattern
	case strings.Contains(escapingContext, "_delimSingleQuote"):
		return singleQuotePattern
	case strings.Contains(escapingContext, "_delimSpaceOrTagEnd"):
		return unquotedValueEndPattern
	}
	return elementEndPattern
}

// ---------- State of a theme's mail layout ----------

// MailLayoutStatus describes the mail layout of the active theme (templates/mail/layout.html,
// internal/mail) for Admin → Darstellung.
type MailLayoutStatus struct {
	IsConfigured     bool     // the active theme has a templates/mail folder
	IsLoaded         bool     // parsed and in use
	LoadError        string   // why it is not in use; empty = fine
	OverriddenBlocks []string // blocks the theme's mail layout defines
	FallbackCount    int64    // mails rendered with the built-in layout after an error, since loading
	LastFallback     string   // the last such error
	LastFallbackAt   time.Time
}
