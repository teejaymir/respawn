// Markdown editor of news, articles, sponsors and tournament templates: data for the
// partial "markdown_editor" and the live preview.

package web

import (
	"html/template"
	"io"
	"net/http"
	"strings"

	"respawn/internal/markdown"
	"respawn/internal/messages"
)

// MaxUploadMegabytes is the largest image file (original) the media library accepts, in
// megabytes – the one place for this limit. internal/media checks uploads against
// MaxUploadBytes, the templates show the number through the helper maxUploadMegabytes and the
// editor's JavaScript reads the byte count from data-max-upload-bytes. It lives in web and not
// in internal/media because media imports web (a constant there would be out of reach of the
// renderer).
const MaxUploadMegabytes = 50

// MaxUploadBytes is MaxUploadMegabytes in bytes.
const MaxUploadBytes = MaxUploadMegabytes << 20

// MarkdownEditor feeds the partial "markdown_editor" (toolbar, input field,
// live preview, image upload). Areas such as news and articles create it with
// NewMarkdownEditor and give it their own preview and upload addresses, so that the
// permission check stays with the respective area.
type MarkdownEditor struct {
	ID         string        // id of the input field (for <label for>)
	FieldName  string        // name of the form field
	Value      string        // current Markdown text
	Preview    template.HTML // rendered preview on load
	PreviewURL string        // POST target for the live preview (field = FieldName)
	UploadURL  string        // image upload; empty = without image button (no media.upload permission)
	IsRequired bool          // required field in the browser
	Note       string        // additional note below the editor
}

// NewMarkdownEditor builds the editor data and renders the preview of the current
// text. uploadURL is the area's route for media.EditorUpload; canUpload = permission
// media.upload (image button, drag & drop, paste).
func NewMarkdownEditor(id, fieldName, value, previewURL, uploadURL string, canUpload bool) MarkdownEditor {
	editor := MarkdownEditor{
		ID: id, FieldName: fieldName, Value: value, PreviewURL: previewURL,
		Preview: renderPreview(value),
	}
	if canUpload {
		editor.UploadURL = uploadURL
	}
	return editor
}

// renderPreview renders source as the visitors will see it. A text beyond the Markdown limits gives
// the same message as saving it does (Validate of the areas).
func renderPreview(source string) template.HTML {
	if markdown.CheckLimits(source) != nil {
		return template.HTML(`<p class="field__error">` + template.HTMLEscapeString(messages.Text("common.text_too_complex")) + `</p>`)
	}
	return markdown.Render(source)
}

// PreviewID is the id of the preview area (target of the live preview).
func (editor MarkdownEditor) PreviewID() string { return editor.ID + "-preview" }

// MarkdownPreview returns the handler for the live preview of the editor: it renders the
// Markdown text from the form field fieldName (the editor's FieldName, e.g. "body", "rules",
// "info"). The areas mount it under their own address and with their own permissions.
// Raw HTML is discarded (see markdown). A text that is too complex gives a message, with status
// 200 because htmx would not show it otherwise.
func MarkdownPreview(fieldName string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		text := strings.TrimSpace(r.PostFormValue(fieldName))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if text == "" {
			// Same text as in partials/editor.html, which shows it before the first input
			_, _ = io.WriteString(w, `<p class="markdown-editor__empty">`+template.HTMLEscapeString(messages.Text("common.preview_empty"))+`</p>`)
			return
		}
		_, _ = io.WriteString(w, string(renderPreview(text)))
	}
}
