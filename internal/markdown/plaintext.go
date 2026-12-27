// The plain-text part of a mail: Markdown turned into readable text – headings underlined,
// lists with dashes or numbers, links as "text (address)". It walks the same syntax tree as the
// HTML rendering, so both parts of a mail show the same content. It contains no words of its
// own (the interface language stays in the templates).

package markdown

import (
	"bufio"
	stdhtml "html"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	extensionast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// thematicBreak is the line that stands for "---" in the plain text.
const thematicBreak = "----------"

// codeIndent shifts code blocks to the right.
const codeIndent = "    "

// maxPaddedColumnWidth limits the width to which the cells of a table are padded. Without it one
// long cell would fill every other row with as many spaces; such a table wraps in a mail anyway.
const maxPaddedColumnWidth = 100

// textBufferBytes is the size of the buffer for one piece of text. The default of 4 KB would
// add up to hundreds of megabytes in a text with many short pieces.
const textBufferBytes = 64

// MailText converts Markdown into plain text for the text part of a mail; relative link and
// image targets are resolved against baseURL, images from elsewhere appear like links. Raw HTML is left
// out like in the HTML part. A text beyond the limits stays as it is.
func MailText(source, baseURL string) string {
	sourceBytes := []byte(source)
	document, err := parseForMail(sourceBytes, baseURL)
	if err != nil {
		return strings.Trim(normalizeLineBreaks(source), "\n")
	}
	writer := plainTextWriter{source: sourceBytes}
	return strings.Trim(writer.blocks(document, "\n\n"), "\n")
}

// plainTextWriter renders the syntax tree of one document.
type plainTextWriter struct {
	source []byte
}

// ---------- Blocks ----------

// blocks renders the child blocks of parent, joined by separator; empty ones are left out.
func (writer plainTextWriter) blocks(parent ast.Node, separator string) string {
	var rendered []string
	for child := parent.FirstChild(); child != nil; child = child.NextSibling() {
		if block := writer.block(child); block != "" {
			rendered = append(rendered, block)
		}
	}
	return strings.Join(rendered, separator)
}

// block renders one block without surrounding blank lines.
func (writer plainTextWriter) block(node ast.Node) string {
	switch typedNode := node.(type) {
	case *ast.Heading:
		return underline(writer.inline(typedNode), typedNode.Level)
	case *ast.Paragraph, *ast.TextBlock:
		return strings.TrimRight(writer.inline(node), " \n")
	case *ast.List:
		return writer.list(typedNode)
	case *ast.Blockquote:
		return prefixLines(writer.blocks(typedNode, "\n\n"), "> ")
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		return writer.code(node)
	case *ast.ThematicBreak:
		return thematicBreak
	case *ast.HTMLBlock:
		return ""
	case *extensionast.Table:
		return writer.table(typedNode)
	}
	if node.HasChildren() && node.FirstChild().Type() == ast.TypeBlock {
		return writer.blocks(node, "\n\n")
	}
	return writer.inline(node)
}

// underline marks headings: level 1 with "=", level 2 with "-", deeper levels stay plain.
func underline(heading string, level int) string {
	if heading == "" || level > 2 {
		return heading
	}
	marker := "="
	if level == 2 {
		marker = "-"
	}
	return heading + "\n" + strings.Repeat(marker, utf8.RuneCountInString(heading))
}

// list renders a list with "- " or numbers; further lines of an item are indented below its
// first one. Tight lists have no blank lines between the items.
func (writer plainTextWriter) list(list *ast.List) string {
	separator := "\n\n"
	if list.IsTight {
		separator = "\n"
	}
	var items []string
	number := list.Start
	for item := list.FirstChild(); item != nil; item = item.NextSibling() {
		marker := "- "
		if list.IsOrdered() {
			marker = strconv.Itoa(number) + ". "
			number++
		}
		content := writer.blocks(item, separator)
		indented := strings.ReplaceAll(content, "\n", "\n"+strings.Repeat(" ", len(marker)))
		items = append(items, strings.TrimRight(marker+indented, " "))
	}
	return strings.Join(items, separator)
}

// code renders a code block indented, its text unchanged.
func (writer plainTextWriter) code(node ast.Node) string {
	var builder strings.Builder
	lines := node.Lines()
	for i := 0; i < lines.Len(); i++ {
		line := lines.At(i)
		builder.Write(line.Value(writer.source))
	}
	return prefixLines(strings.TrimRight(builder.String(), "\n"), codeIndent)
}

// prefixLines puts prefix in front of every line; empty lines get it without trailing space.
func prefixLines(text, prefix string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = strings.TrimRight(prefix, " ")
			continue
		}
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

// table renders the rows with " | " between padded columns and a line below the header.
func (writer plainTextWriter) table(table *extensionast.Table) string {
	// 1. Collect the texts of all cells; the header row comes first
	var rows [][]string
	var widths []int
	for row := table.FirstChild(); row != nil; row = row.NextSibling() {
		var cells []string
		column := 0
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			value := strings.ReplaceAll(writer.inline(cell), "\n", " ")
			cells = append(cells, value)
			if column >= len(widths) {
				widths = append(widths, 0)
			}
			widths[column] = max(widths[column], min(utf8.RuneCountInString(value), maxPaddedColumnWidth))
			column++
		}
		rows = append(rows, cells)
	}

	// 2. Pad and join
	var lines []string
	for index, cells := range rows {
		padded := make([]string, len(cells))
		for column, value := range cells {
			padded[column] = value + strings.Repeat(" ", max(0, widths[column]-utf8.RuneCountInString(value)))
		}
		lines = append(lines, strings.TrimRight(strings.Join(padded, " | "), " "))
		if index == 0 {
			dashes := make([]string, len(widths))
			for column, width := range widths {
				dashes[column] = strings.Repeat("-", max(width, 1))
			}
			lines = append(lines, strings.Join(dashes, "-|-"))
		}
	}
	return strings.Join(lines, "\n")
}

// ---------- Inline content ----------

// inline renders the inline content of node; line breaks in the source are kept.
func (writer plainTextWriter) inline(node ast.Node) string {
	var builder strings.Builder
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		writer.writeInline(&builder, child)
	}
	return builder.String()
}

// writeInline renders one inline node.
func (writer plainTextWriter) writeInline(builder *strings.Builder, node ast.Node) {
	switch typedNode := node.(type) {
	case *ast.Text:
		value := typedNode.Segment.Value(writer.source)
		if typedNode.IsRaw() {
			builder.Write(value)
		} else {
			builder.WriteString(decodeText(value))
		}
		if typedNode.SoftLineBreak() || typedNode.HardLineBreak() {
			builder.WriteByte('\n')
		}
	case *ast.String:
		builder.Write(typedNode.Value)
	case *ast.Link:
		builder.WriteString(describeTarget(writer.inline(typedNode), typedNode.Destination))
	case *ast.Image:
		builder.WriteString(describeTarget(writer.inline(typedNode), typedNode.Destination))
	case *ast.AutoLink:
		builder.Write(typedNode.Label(writer.source))
	case *ast.RawHTML:
		// left out like in the HTML part
	case *extensionast.TaskCheckBox:
		if typedNode.IsChecked {
			builder.WriteString("[x] ")
		} else {
			builder.WriteString("[ ] ")
		}
	default:
		for child := node.FirstChild(); child != nil; child = child.NextSibling() {
			writer.writeInline(builder, child)
		}
	}
}

// flatText returns only the text inside node on one line: no addresses, no formatting, no raw HTML.
func (writer plainTextWriter) flatText(node ast.Node) string {
	var builder strings.Builder
	_ = ast.Walk(node, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch typedNode := child.(type) {
		case *ast.Text, *ast.String, *ast.AutoLink:
			writer.writeInline(&builder, typedNode)
		}
		return ast.WalkContinue, nil
	})
	return strings.ReplaceAll(builder.String(), "\n", " ")
}

// decodeText resolves backslash escapes and entities exactly like the HTML renderer: it writes
// the text as HTML and takes the escaping off again.
func decodeText(value []byte) string {
	var builder strings.Builder
	buffered := bufio.NewWriterSize(&builder, textBufferBytes)
	html.DefaultWriter.Write(buffered, value)
	if err := buffered.Flush(); err != nil {
		return string(value)
	}
	return stdhtml.UnescapeString(builder.String())
}

// describeTarget writes a link or image as "label (address)", only the address when there is
// no label or it is the address, and only the label when the address is dangerous.
func describeTarget(label string, destination []byte) string {
	if html.IsDangerousURL(destination) {
		return label
	}
	address := string(util.URLEscape(destination, true))
	switch {
	case address == "":
		return label
	case label == "" || label == address:
		return address
	}
	return label + " (" + address + ")"
}
