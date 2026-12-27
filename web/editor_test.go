package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"respawn/internal/messages"
)

// TestMarkdownPreviewReadsItsField checks that the preview renders the field it was built for
// and ignores other fields, and that an empty field gives the placeholder.
func TestMarkdownPreviewReadsItsField(t *testing.T) {
	sendPreview := func(fieldName string, form url.Values) string {
		request := httptest.NewRequest(http.MethodPost, "/preview", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		recorder := httptest.NewRecorder()
		MarkdownPreview(fieldName)(recorder, request)
		return recorder.Body.String()
	}

	rendered := sendPreview("rules", url.Values{"rules": {"**bold**"}, "body": {"ignored"}})
	if !strings.Contains(rendered, "<strong>bold</strong>") || strings.Contains(rendered, "ignored") {
		t.Errorf("preview of field rules = %q", rendered)
	}
	if empty := sendPreview("info", url.Values{"body": {"text"}}); !strings.Contains(empty, "markdown-editor__empty") {
		t.Errorf("preview of an empty field = %q, want the placeholder", empty)
	}
}

// TestMarkdownPreviewOfTooComplexText checks that the preview explains a text beyond the Markdown
// limits instead of rendering it, for the live preview and for the one on load.
func TestMarkdownPreviewOfTooComplexText(t *testing.T) {
	source := "<script>alert(1)</script>\n\n" + strings.Repeat("a|", 149) + "a\n" + strings.Repeat("-|", 149) + "-\n" + strings.Repeat("b|\n", 140)
	request := httptest.NewRequest(http.MethodPost, "/preview", strings.NewReader(url.Values{"body": {source}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	MarkdownPreview("body")(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Errorf("status %d, want 200 so that htmx shows the message", recorder.Code)
	}
	previews := map[string]string{
		"live preview":    recorder.Body.String(),
		"preview on load": string(NewMarkdownEditor("news-body", "body", source, "/preview", "", false).Preview),
	}
	for name, preview := range previews {
		if !strings.Contains(preview, messages.Text("common.text_too_complex")) {
			t.Errorf("%s: message missing: %.200s", name, preview)
		}
		if strings.Contains(preview, "<td") || strings.Contains(preview, "<script") || strings.Contains(preview, "alert(1)") {
			t.Errorf("%s: shows the text: %.200s", name, preview)
		}
	}
}
