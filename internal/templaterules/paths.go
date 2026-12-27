// The rules for the fixed text along every way through a template.
//
// FixedText joins the branches of a template one after another. That finds a word split by an action, but
// not one split by branches: hx-p{{if .X}}{{else}}z{{end}}ost reads "hx-pzost" there, while the page gets
// "hx-post" whenever .X is set. This file follows the branches one by one instead.
package templaterules

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

// HTMXRule says which htmx attributes a theme template may write.
type HTMXRule int

const (
	// AllowNoHTMX is for the layout, which surrounds the admin area too. There every attribute is a way
	// into its forms: some are handed down to everything inside the element (hx-vals on <body> replaced the
	// roles of an account), and hx-target reaches any element of the page.
	AllowNoHTMX HTMXRule = iota
	// AllowLoading is for public pages and fragments: loading something and showing it.
	AllowLoading
)

// loadingAttributes are the names (after "hx-") that AllowLoading permits.
var loadingAttributes = map[string]bool{
	"get": true, "target": true, "swap": true, "swap-oob": true, "trigger": true, "select": true, "select-oob": true,
	"push-url": true, "replace-url": true, "indicator": true, "disabled-elt": true,
}

var (
	// htmxAttributePattern matches a finished htmx attribute, with a value or without (hx-disable), and
	// captures its name after "hx-"; the form with "data-" in front ends the same way.
	htmxAttributePattern = regexp.MustCompile(`(?i)hx-([a-z0-9:._-]*)[^a-z0-9:._-]`)
	// htmxBeginningPattern matches the beginning of any htmx attribute.
	htmxBeginningPattern = regexp.MustCompile(`(?i)hx-`)
	// openWordPattern matches a text that is more than the beginning of a forbidden word: the text behind
	// may bring the "=" or, for htmx, more of the name.
	openWordPattern = regexp.MustCompile(`(?i)^(?:hx-[a-z0-9:._-]*|-(?:post|put|patch|delete) ?|(?:form|ping) ?|</?[a-z]*)$`)
	// whitespacePattern matches what CheckMarkup reads as one space.
	whitespacePattern = regexp.MustCompile(`\s+`)
	// declarationPattern matches "<!" and "<?" with the text behind. Only comments and the doctype are
	// allowed: a browser ends anything else at the first ">", html/template does not, and an action in what it
	// takes for a value would write an attribute.
	declarationPattern = regexp.MustCompile(`(?i)<[!?](?:--|doctype html>)?`)
)

// forbiddenBeginnings are the words a text can be the beginning of, in lower case.
var forbiddenBeginnings = []string{"hx-", "-post", "-put", "-patch", "-delete", "formaction", "http-equiv", "ping"}

const (
	// maxOpenBytes limits an open word. Every forbidden word is far shorter, spaces count once.
	maxOpenBytes = 64
	// maxOpenWords limits the words the branches can form at one place. Ordinary templates have a handful.
	maxOpenWords = 500
	// maxSteps limits the whole check of a block, in words written. Nested loops would otherwise keep
	// the start of the app waiting for minutes.
	maxSteps = 200_000
)

// findOpenWord returns the end of text that the text behind could complete to something forbidden, with
// the character before it ("platform" is not "form"). Everything else is forgotten: ordinary words
// that a loop repeats would otherwise add up without end.
func findOpenWord(text string) string {
	for start := max(0, len(text)-maxOpenBytes); start < len(text); start++ {
		ending := strings.ToLower(text[start:])
		isBeginning := slices.ContainsFunc(forbiddenBeginnings, func(word string) bool { return strings.HasPrefix(word, ending) })
		if isBeginning || openWordPattern.MatchString(ending) {
			return text[max(0, start-1):]
		}
	}
	return text[max(0, len(text)-1):]
}

// CheckMarkup refuses forms, actions that change data and htmx attributes a theme must not write, on
// every way through the branches of a template.
func CheckMarkup(root parse.Node, htmxRule HTMXRule) error {
	walk := pathWalk{htmxRule: htmxRule, checkedTexts: map[*parse.TextNode]string{}}
	walk.follow(root, openWords{"": true})
	return walk.problem
}

// openWords are the ends of the text written so far, one for every way that leads to a place.
type openWords map[string]bool

// join returns the ways of both sets.
func (words openWords) join(others openWords) openWords {
	joined := make(openWords, len(words)+len(others))
	for word := range words {
		joined[word] = true
	}
	for word := range others {
		joined[word] = true
	}
	return joined
}

// pathWalk follows a template and keeps the first problem.
type pathWalk struct {
	htmxRule HTMXRule
	problem  error
	steps    int
	// checkedTexts holds the texts that passed on their own, with spaces joined: loops visit them again
	checkedTexts map[*parse.TextNode]string
	loopExits    openWords // the ways that left the innermost range by {{break}} or {{continue}}
}

// follow returns the open words behind node for the open words in front of it. Actions write no text of
// their own here: what they may write where is decided by CheckEscapedBlocks.
func (walk *pathWalk) follow(node parse.Node, words openWords) openWords {
	if walk.problem != nil {
		return words
	}
	walk.steps += len(words)
	if len(words) > maxOpenWords || walk.steps > maxSteps {
		walk.problem = errors.New("too many branches within one word or too many nested loops")
		return words
	}
	switch typed := node.(type) {
	case *parse.ListNode:
		if typed != nil {
			for _, child := range typed.Nodes {
				words = walk.follow(child, words)
			}
		}
	case *parse.TextNode:
		return walk.write(typed, words)
	case *parse.IfNode:
		return walk.follow(typed.List, words).join(walk.follow(typed.ElseList, words))
	case *parse.WithNode:
		return walk.follow(typed.List, words).join(walk.follow(typed.ElseList, words))
	case *parse.RangeNode:
		return walk.followRange(typed, words)
	case *parse.BreakNode, *parse.ContinueNode:
		walk.loopExits = walk.loopExits.join(words)
	}
	return words
}

// followRange follows the body of a range until another round adds nothing new. Their length
// and their number are limited, so this ends.
func (walk *pathWalk) followRange(node *parse.RangeNode, words openWords) openWords {
	outerExits := walk.loopExits
	reached := words
	for walk.problem == nil {
		walk.loopExits = nil
		next := reached.join(walk.follow(node.List, reached)).join(walk.loopExits)
		if len(next) == len(reached) {
			break
		}
		reached = next
	}
	walk.loopExits = outerExits
	return reached.join(walk.follow(node.ElseList, words))
}

// checkOnce checks a text for itself on the first visit and returns it with every run of spaces as one.
func (walk *pathWalk) checkOnce(node *parse.TextNode) string {
	if text, isChecked := walk.checkedTexts[node]; isChecked {
		return text
	}
	for _, declaration := range declarationPattern.FindAllString(string(node.Text), -1) {
		if len(declaration) == len("<!") {
			walk.problem = fmt.Errorf("theme templates must not contain %q except for comments and <!doctype html>", declaration)
			return ""
		}
	}
	text := whitespacePattern.ReplaceAllString(string(node.Text), " ")
	// The letter in front: whether "form =" starts a word depends on what stands before it, see write
	walk.problem = walk.checkText("x" + text)
	walk.checkedTexts[node] = text
	return text
}

// write appends a text to every open word, checks the result and returns the new open words.
func (walk *pathWalk) write(node *parse.TextNode, words openWords) openWords {
	// 1. The text for itself
	text := walk.checkOnce(node)
	if walk.problem != nil || text == "" {
		return words
	}

	// 2. Its beginning behind every open word, in a fixed order so that the same problem is reported every time
	beginning := text[:min(len(text), maxOpenBytes)]
	written := openWords{}
	for _, word := range slices.Sorted(maps.Keys(words)) {
		joined := joinText(word, beginning)
		if walk.problem = walk.checkText(joined); walk.problem != nil {
			return words
		}
		if len(text) <= maxOpenBytes {
			written[findOpenWord(joined)] = true
		}
	}
	if len(text) > maxOpenBytes {
		written[findOpenWord(text)] = true
	}
	return written
}

// joinText puts text behind word; the spaces where they meet count as one.
func joinText(word, text string) string {
	if strings.HasSuffix(word, " ") {
		text = strings.TrimPrefix(text, " ")
	}
	return word + text
}

// checkText refuses forbidden markup and htmx attributes the rule does not allow.
func (walk *pathWalk) checkText(text string) error {
	if err := CheckFormMarkup(text); err != nil {
		return err
	}
	if walk.htmxRule == AllowNoHTMX && htmxBeginningPattern.MatchString(text) {
		return errors.New("the layout of a theme must not contain htmx attributes (hx-…), because it surrounds the admin area too")
	}
	for _, match := range htmxAttributePattern.FindAllStringSubmatch(text, -1) {
		if name := strings.ToLower(match[1]); !loadingAttributes[name] {
			return fmt.Errorf("theme templates must not contain the attribute %q", "hx-"+name)
		}
	}
	return nil
}
