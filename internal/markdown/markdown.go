// Package markdown safely renders Markdown (GitHub flavor) to HTML and reads
// plain text and images from Markdown texts (for short texts and cover images).
// A text that is too long or too complex (limits.go) is never parsed, only shown as plain text.
package markdown

import (
	"bytes"
	"html/template"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
)

// converter is the shared Markdown converter. Without html.WithUnsafe
// goldmark discards raw HTML and removes dangerous link targets (javascript:,
// vbscript: …) – the output is therefore safe.
var converter = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithRendererOptions(html.WithHardWraps()), // line break = <br>, as one expects
)

// Render converts Markdown to HTML. A text beyond the limits appears as plain text.
func Render(source string) template.HTML {
	sourceBytes := []byte(source)
	document, err := parse(sourceBytes)
	if err != nil {
		return renderPlainText(source)
	}
	return renderDocument(sourceBytes, document)
}

// renderDocument converts the syntax tree of source to HTML.
func renderDocument(source []byte, document ast.Node) template.HTML {
	var buffer bytes.Buffer
	if err := converter.Renderer().Render(&buffer, source, document); err != nil {
		return renderPlainText(string(source))
	}
	return template.HTML(buffer.String())
}

// renderPlainText shows a text that cannot be rendered: everything escaped, line breaks kept,
// no links and no images.
func renderPlainText(source string) template.HTML {
	escaped := template.HTMLEscapeString(normalizeLineBreaks(source))
	return template.HTML("<p>" + strings.ReplaceAll(escaped, "\n", "<br>\n") + "</p>\n")
}

// normalizeLineBreaks turns the line breaks of browser forms ("\r\n") into "\n".
func normalizeLineBreaks(source string) string {
	return strings.ReplaceAll(source, "\r\n", "\n")
}

// PlainText returns the plain text without Markdown syntax (e.g. for short texts). A text
// beyond the limits keeps its syntax.
func PlainText(source string) string {
	sourceBytes := []byte(source)
	document, err := parse(sourceBytes)
	if err != nil {
		return strings.Join(strings.Fields(source), " ")
	}

	var builder strings.Builder
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if node.Type() == ast.TypeBlock {
				builder.WriteByte(' ')
			}
			return ast.WalkContinue, nil
		}
		switch typedNode := node.(type) {
		case *ast.Image:
			return ast.WalkSkipChildren, nil // alt text does not belong in the short text
		case *ast.Text:
			builder.Write(typedNode.Segment.Value(sourceBytes))
			if typedNode.SoftLineBreak() || typedNode.HardLineBreak() {
				builder.WriteByte(' ')
			}
		case *ast.String:
			builder.Write(typedNode.Value)
		case *ast.AutoLink:
			builder.Write(typedNode.Label(sourceBytes))
		}
		return ast.WalkContinue, nil
	})
	return strings.Join(strings.Fields(builder.String()), " ")
}

// Excerpt returns the plain text (see PlainText) shortened to at most
// maxCharacters characters for teasers in overviews; a shortened text ends
// with " …". Counts characters, not bytes, so umlauts are never cut in half.
func Excerpt(source string, maxCharacters int) string {
	characters := []rune(PlainText(source))
	if len(characters) <= maxCharacters {
		return string(characters)
	}
	return strings.TrimSpace(string(characters[:maxCharacters])) + " …"
}

// ImageURLs returns the targets of all images in order of appearance; none for a text beyond
// the limits, which is shown without images.
func ImageURLs(source string) []string {
	sourceBytes := []byte(source)
	document, err := parse(sourceBytes)
	if err != nil {
		return nil
	}

	var urls []string
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if image, isImage := node.(*ast.Image); isImage && entering {
			urls = append(urls, string(image.Destination))
		}
		return ast.WalkContinue, nil
	})
	return urls
}

// LinkURLs returns the targets of all links (inline, reference and autolinks)
// in order of appearance – e.g. download links to an original image; none for a text beyond
// the limits.
func LinkURLs(source string) []string {
	sourceBytes := []byte(source)
	document, err := parse(sourceBytes)
	if err != nil {
		return nil
	}

	var urls []string
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch link := node.(type) {
		case *ast.Link:
			urls = append(urls, string(link.Destination))
		case *ast.AutoLink:
			urls = append(urls, string(link.URL(sourceBytes)))
		}
		return ast.WalkContinue, nil
	})
	return urls
}

// FirstImage returns the URL of the first image (e.g. as cover image) or "".
// Only local paths and http(s) are accepted.
func FirstImage(source string) string {
	for _, destination := range ImageURLs(source) {
		if strings.HasPrefix(destination, "/") && !strings.HasPrefix(destination, "//") ||
			strings.HasPrefix(destination, "https://") || strings.HasPrefix(destination, "http://") {
			return destination
		}
	}
	return ""
}
