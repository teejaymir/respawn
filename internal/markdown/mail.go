// Markdown for e-mails: the same safe rendering as on the website, but with every relative link
// and image turned into an absolute address – a mail has no base address of its own – and with
// foreign images turned into links: loading one would tell its server who opens the mail and when.
// The plain text part of a mail is built from the same syntax tree in plaintext.go.

package markdown

import (
	"html/template"
	"net/url"
	"slices"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

// mailImageStyle keeps large images inside the narrow column of a mail; mail clients ignore
// style sheets, so the style must be on the element.
const mailImageStyle = "max-width:100%;height:auto;"

// ---------- Images ----------

// foreignImage is an image that must not stay one in a mail.
type foreignImage struct {
	node    *ast.Image
	address string    // as the mail would contain it (writtenAddress), relative ones resolved
	link    *ast.Link // the link around the image; nil = none
}

// resolveTargets makes the targets of all links and images in document absolute (see
// resolveTarget), limits the width of the own images and replaces all others.
func resolveTargets(document ast.Node, source []byte, baseURL string) {
	// 1. Resolve and collect. Replacing a node during the walk would make goldmark skip everything
	// behind it, because the removed node no longer knows its next sibling.
	ownBaseURL := writtenAddress([]byte(baseURL))
	var foreignImages []foreignImage
	var openLinks []*ast.Link
	_ = ast.Walk(document, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		switch typedNode := node.(type) {
		case *ast.Link:
			if !entering {
				openLinks = openLinks[:len(openLinks)-1]
				break
			}
			openLinks = append(openLinks, typedNode)
			typedNode.Destination = []byte(resolveTarget(baseURL, string(typedNode.Destination)))
		case *ast.Image:
			if !entering {
				break
			}
			address := resolveTarget(ownBaseURL, writtenAddress(typedNode.Destination))
			if isOwnAddress(ownBaseURL, address) {
				typedNode.Destination = destinationOf(address)
				typedNode.SetAttributeString("style", []byte(mailImageStyle))
				break
			}
			image := foreignImage{node: typedNode, address: address}
			if len(openLinks) > 0 {
				image.link = openLinks[len(openLinks)-1]
			}
			foreignImages = append(foreignImages, image)
			return ast.WalkSkipChildren, nil // only their text stays
		}
		return ast.WalkContinue, nil
	})

	// 2. Replace
	for _, image := range foreignImages {
		replaceForeignImage(image, source)
	}

	// 3. A link that has lost its only content shows its address, otherwise nobody could click it
	var checkedLink *ast.Link // images of the same link follow each other, one look at it is enough
	for _, image := range foreignImages {
		if image.link == nil || image.link == checkedLink {
			continue
		}
		checkedLink = image.link
		if html.IsDangerousURL(checkedLink.Destination) || hasVisibleContent(checkedLink, source) {
			continue
		}
		checkedLink.RemoveChildren(checkedLink)
		checkedLink.AppendChild(checkedLink, newPlainText(writtenAddress(checkedLink.Destination)))
	}
}

// hasVisibleContent reports whether link shows anything to click on: an image or more than spaces.
func hasVisibleContent(link *ast.Link, source []byte) bool {
	hasImage := false
	_ = ast.Walk(link, func(node ast.Node, _ bool) (ast.WalkStatus, error) {
		if _, hasImage = node.(*ast.Image); hasImage {
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return hasImage || strings.TrimSpace(plainTextWriter{source: source}.flatText(link)) != ""
}

// replaceForeignImage puts a link to the image in its place, labelled with the alternative text or, without
// one, the address. Inside a link (links cannot be nested) and for addresses that are not on the web only
// the alternative text stays. It is taken over as plain text, so that an image inside it disappears too.
func replaceForeignImage(image foreignImage, source []byte) {
	parent := image.node.Parent()
	label := strings.TrimSpace(plainTextWriter{source: source}.flatText(image.node))
	if image.link != nil || !isWebAddress(image.address) {
		if label != "" {
			parent.InsertBefore(parent, image.node, newPlainText(label))
		}
		parent.RemoveChild(parent, image.node)
		return
	}
	if label == "" {
		label = image.address
	}
	link := ast.NewLink()
	link.Destination, link.Title = destinationOf(image.address), image.node.Title
	link.AppendChild(link, newPlainText(label))
	parent.ReplaceChild(parent, image.node, link)
}

// newPlainText creates a node that shows text as it is: escaped, but without reading backslashes and
// entities in it a second time.
func newPlainText(text string) *ast.String {
	node := ast.NewString([]byte(text))
	node.SetRaw(true)
	return node
}

// ---------- Addresses ----------

// writtenAddress returns the address the renderer writes for a target of the source: backslashes and
// entities resolved, special characters encoded. Whatever checks an address has to look at this form,
// "&#47;/host" would otherwise pass as a relative one.
func writtenAddress(destination []byte) string {
	return string(util.URLEscape(destination, true))
}

// destinationOf is the reverse of writtenAddress: a target for which the renderer writes exactly address.
// Without it "&amp;#47;" would be resolved once for the check and once more for the mail.
func destinationOf(address string) []byte {
	return []byte(strings.ReplaceAll(address, "&", "&amp;"))
}

// isOwnAddress reports whether address (writtenAddress) lies below baseURL. The slash behind baseURL ends the
// host name, so neither "https://example.org.evil.tld" nor "https://example.org@evil.tld" passes. A path
// with ".." may leave the own site again and does not count, however it is encoded.
func isOwnAddress(baseURL, address string) bool {
	path, isBelowBase := strings.CutPrefix(address, baseURL+"/")
	if baseURL == "" || !isBelowBase {
		return false
	}
	path, _, _ = strings.Cut(path, "#")
	path, _, _ = strings.Cut(path, "?")
	decodedPath, err := url.PathUnescape(path)
	if err != nil {
		return false
	}
	segments := strings.FieldsFunc(decodedPath, func(character rune) bool { return character == '/' || character == '\\' })
	return !slices.Contains(segments, "..")
}

// isWebAddress reports whether address names another web server: http, https or no scheme ("//host").
func isWebAddress(address string) bool {
	scheme, _, hasHost := strings.Cut(address, "//")
	return hasHost && (scheme == "" || strings.EqualFold(scheme, "http:") || strings.EqualFold(scheme, "https:"))
}

// resolveTarget turns a relative target ("/events/1", "media/x", "#top") into an address below
// baseURL (the public address without trailing slash, which may contain a path). Targets with
// a scheme (https:, mailto:, javascript: – removed later by the renderer), protocol-relative
// ones (//host) and empty ones stay as they are, and so does everything without a base.
func resolveTarget(baseURL, target string) string {
	if baseURL == "" || target == "" || strings.HasPrefix(target, "//") {
		return target
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "" {
		return target
	}
	return baseURL + "/" + strings.TrimPrefix(target, "/")
}

// parseForMail parses source with targets resolved against baseURL. The targets change after
// the limits are checked, because every link then gets a copy of its own.
func parseForMail(source []byte, baseURL string) (ast.Node, error) {
	document, err := parse(source)
	if err != nil {
		return nil, err
	}
	resolveTargets(document, source, baseURL)
	return document, nil
}

// RenderMail converts Markdown to HTML for the HTML part of a mail: like Render (GitHub flavor,
// line breaks kept, raw HTML dropped, dangerous targets removed, plain text beyond the limits),
// but with relative link and image targets resolved against baseURL and images from elsewhere as links.
func RenderMail(source, baseURL string) template.HTML {
	sourceBytes := []byte(source)
	document, err := parseForMail(sourceBytes, baseURL)
	if err != nil {
		return renderPlainText(source)
	}
	return renderDocument(sourceBytes, document)
}
