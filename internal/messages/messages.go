// Package messages returns the texts of the user interface that the Go code needs:
// form errors, toasts, flash messages, page titles, labels and permission names.
// The texts are text/template definitions in web/templates/messages/*.tmpl
// (embedded via package web/templates), so all German UI text stays in
// web/templates/ and the Go code only names a key:
//
//	fieldErrors["title"] = messages.Text("news.title_required")
//	messages.TextWith("teamplan.capacity_range", map[string]any{"Min": 1, "Max": 10})
//
// Messages are plain text: text/template does not escape anything, html/template
// escapes the result where it is inserted into a page. Keys are always string
// literals, so that TestMessageKeys can check that every key exists and every
// message is used.
package messages

import (
	"strings"
	"sync"
	"text/template"

	"respawn/web/templates"
)

// filePattern selects the message files inside templates.Files.
const filePattern = "messages/*.tmpl"

var (
	parseOnce      sync.Once
	parsedMessages *template.Template
	parseError     error
)

// loadMessages parses all message files once. The files are embedded into the
// binary, so a parse error is a programming error: Check reports it at startup
// and in the tests.
func loadMessages() (*template.Template, error) {
	parseOnce.Do(func() {
		parsedMessages, parseError = template.New("messages").Option("missingkey=error").
			Funcs(template.FuncMap{
				// nbsp is a non-breaking space; written out it would be invisible in the files.
				"nbsp": func() string { return "\u00a0" },
			}).
			ParseFS(templates.Files, filePattern)
	})
	return parsedMessages, parseError
}

// Check parses all message files and returns the first error. internal/app
// calls it at startup, so a broken message file stops the start instead of
// showing placeholders.
func Check() error {
	_, err := loadMessages()
	return err
}

// Text returns the message key without data, e.g. Text("common.changes_saved").
func Text(key string) string {
	return TextWith(key, nil)
}

// TextWith returns the message key filled with data (a map or struct whose fields
// the template uses, or a single value as "."). If the key or a field is missing,
// it returns "[key]" – visible, but the page still works; TestMessageKeys catches
// missing keys before that happens.
func TextWith(key string, data any) string {
	parsed, err := loadMessages()
	if err != nil {
		return "[" + key + "]"
	}
	var builder strings.Builder
	if err := parsed.ExecuteTemplate(&builder, key, data); err != nil {
		return "[" + key + "]"
	}
	return collapseWhitespace(builder.String())
}

// collapseWhitespace joins all lines of a message into one: definitions may be
// spread over several lines for readability ({{if}} … {{else}} …), the
// result is a single line. Only ASCII whitespace counts – non-breaking spaces
// (U+00A0) in date formats stay as they are.
func collapseWhitespace(text string) string {
	words := strings.FieldsFunc(text, func(character rune) bool {
		return character == ' ' || character == '\t' || character == '\n' || character == '\r'
	})
	return strings.Join(words, " ")
}
