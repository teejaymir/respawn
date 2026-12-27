// Mail templates: every mail is a pair of files in web/templates/mail/ – <name>.txt (text
// template, defines "subject" and "content") and <name>.html (HTML template, defines
// "content"). They are rendered inside the shared layout (layout.txt defines
// "mail_layout_text", layout.html "mail_layout"), which adds the site title and the footer
// with the link to Mein Konto → Benachrichtigungen. The German words live only there.
//
// layout.html also holds the look of the HTML mails in blocks: the palette (mail_color_*, light
// and dark), the inline styles built from it (mail_style_*) and the dark mode (mail_head_style).
// The HTML part is therefore rendered in two steps (see renderHTML). The active theme may redefine
// these blocks (theme_layout.go).

package mail

import (
	"fmt"
	htmltemplate "html/template"
	"io/fs"
	"path"
	"strings"
	"sync"
	texttemplate "text/template"

	"respawn/web/templates"
)

// Paths of the mail templates inside templates.Files.
const (
	mailTemplateDirectory = "mail"
	htmlLayoutFile        = "mail/layout.html"
	textLayoutFile        = "mail/layout.txt"
)

// notificationSettingsPath is the place under Mein Konto where members switch notifications
// on and off; the footer of every mail links there.
const notificationSettingsPath = "/account#notifications"

// LayoutData is what the templates of a mail ("subject", "content") and the text layout get:
// the site title, the public address of the site (may be empty when unknown – then the footer
// names the place without a link) and the data of the mail itself as .Data.
type LayoutData struct {
	SiteTitle string
	// SiteURL is the public address without trailing slash, e.g. https://lan.example.org.
	SiteURL string
	// NotificationsURL is SiteURL + /account#notifications, empty without SiteURL.
	NotificationsURL string
	Data             any
}

// FrameData is what the frame of the HTML mails ("mail_layout" and "mail_footer_notice") gets:
// the fields of LayoutData without .Data, plus the finished content. The frame can therefore
// not reveal anything of the mail, such as the token in a confirmation link.
type FrameData struct {
	SiteTitle        string
	SiteURL          string // see LayoutData.SiteURL
	NotificationsURL string // see LayoutData.NotificationsURL
	// Content is the rendered "content" of the mail – output of html/template, never input.
	Content htmltemplate.HTML
}

// parsedMailTemplate is one mail: its HTML and its text template, each with the layout.
type parsedMailTemplate struct {
	html *htmltemplate.Template
	text *texttemplate.Template
}

// mailTemplates parses each mail once and keeps it; the files are embedded, so a parse
// error is a programming error that CheckTemplates reports at startup.
var mailTemplates = struct {
	mutex  sync.Mutex
	parsed map[string]*parsedMailTemplate
}{parsed: map[string]*parsedMailTemplate{}}

// loadMailTemplate returns the parsed templates of the mail name ("test" for
// mail/test.txt and mail/test.html).
func loadMailTemplate(name string) (*parsedMailTemplate, error) {
	mailTemplates.mutex.Lock()
	defer mailTemplates.mutex.Unlock()
	if parsed, exists := mailTemplates.parsed[name]; exists {
		return parsed, nil
	}
	if name == "" || name == "layout" || strings.ContainsAny(name, "/\\.") {
		return nil, fmt.Errorf("mail: invalid template name %q", name)
	}
	htmlFile := path.Join(mailTemplateDirectory, name+".html")
	textFile := path.Join(mailTemplateDirectory, name+".txt")
	htmlTemplate, err := parseHTMLTemplate(name, htmlFile)
	if err != nil {
		return nil, err
	}
	textTemplate, err := texttemplate.New(name).Option("missingkey=error").ParseFS(templates.Files, textLayoutFile, textFile)
	if err != nil {
		return nil, fmt.Errorf("mail: parsing %s: %w", textFile, err)
	}
	for _, required := range []string{"subject", "content"} {
		if textTemplate.Lookup(required) == nil {
			return nil, fmt.Errorf("mail: %s does not define %q", textFile, required)
		}
	}
	parsed := &parsedMailTemplate{html: htmlTemplate, text: textTemplate}
	mailTemplates.parsed[name] = parsed
	return parsed, nil
}

// parseHTMLTemplate builds the HTML template set of one mail: the blocks of the layout (palette,
// styles, frame) and the "content" of htmlFile. It is the only place that puts such a set
// together; the sets of a theme add their blocks to it (parseThemedHTMLTemplate).
func parseHTMLTemplate(name, htmlFile string) (*htmltemplate.Template, error) {
	htmlTemplate, err := htmltemplate.New(name).Option("missingkey=error").ParseFS(templates.Files, htmlLayoutFile, htmlFile)
	if err != nil {
		return nil, fmt.Errorf("mail: parsing %s: %w", htmlFile, err)
	}
	if htmlTemplate.Lookup("content") == nil {
		return nil, fmt.Errorf("mail: %s does not define \"content\"", htmlFile)
	}
	return htmlTemplate, nil
}

// CheckTemplates parses every mail in web/templates/mail/ and returns the first error.
// internal/app calls it at startup, so a broken mail template stops the start instead of
// failing when the first mail goes out.
func CheckTemplates() error {
	names, err := mailNames()
	if err != nil {
		return err
	}
	for _, name := range names {
		if _, err := loadMailTemplate(name); err != nil {
			return err
		}
	}
	return nil
}

// mailNames lists the mails in web/templates/mail/ ("test", "password_reset", …).
func mailNames() ([]string, error) {
	textFiles, err := fs.Glob(templates.Files, mailTemplateDirectory+"/*.txt")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, textFile := range textFiles {
		if name := strings.TrimSuffix(path.Base(textFile), ".txt"); name != "layout" {
			names = append(names, name)
		}
	}
	return names, nil
}

// renderMail renders subject, text and HTML of the mail name for layoutData. The subject is
// joined into one line (line breaks in the data would otherwise break the header; the
// builder refuses them anyway).
func renderMail(name string, layoutData LayoutData) (subject, text, html string, err error) {
	parsed, err := loadMailTemplate(name)
	if err != nil {
		return "", "", "", err
	}
	var subjectBuilder, textBuilder strings.Builder
	if err := parsed.text.ExecuteTemplate(&subjectBuilder, "subject", layoutData); err != nil {
		return "", "", "", err
	}
	if err := parsed.text.ExecuteTemplate(&textBuilder, "mail_layout_text", layoutData); err != nil {
		return "", "", "", err
	}
	html, err = renderHTML(parsed.html, layoutData)
	if err != nil {
		return "", "", "", err
	}
	return strings.Join(strings.Fields(subjectBuilder.String()), " "), strings.TrimSpace(textBuilder.String()) + "\n",
		html, nil
}

// renderHTML renders the HTML part with the set of one mail in two steps: first its "content"
// with the data of the mail, then "mail_layout" around it with the narrow FrameData.
func renderHTML(htmlTemplate *htmltemplate.Template, layoutData LayoutData) (string, error) {
	content, err := renderContent(htmlTemplate, layoutData)
	if err != nil {
		return "", err
	}
	// The content is markup html/template has just escaped, so it goes in as it is
	return renderFrame(htmlTemplate, layoutData, htmltemplate.HTML(content))
}

// renderContent renders the "content" of a mail, styled by the style blocks of the same set.
func renderContent(htmlTemplate *htmltemplate.Template, layoutData LayoutData) (string, error) {
	var contentBuilder strings.Builder
	if err := htmlTemplate.ExecuteTemplate(&contentBuilder, "content", layoutData); err != nil {
		return "", err
	}
	return contentBuilder.String(), nil
}

// renderFrame renders "mail_layout" around the finished content.
func renderFrame(htmlTemplate *htmltemplate.Template, layoutData LayoutData, content htmltemplate.HTML) (string, error) {
	var pageBuilder strings.Builder
	if err := htmlTemplate.ExecuteTemplate(&pageBuilder, htmlLayoutBlock, newFrameData(layoutData, content)); err != nil {
		return "", err
	}
	return pageBuilder.String(), nil
}

// newFrameData narrows the data of a mail down to what its frame may see.
func newFrameData(layoutData LayoutData, content htmltemplate.HTML) FrameData {
	return FrameData{
		SiteTitle:        layoutData.SiteTitle,
		SiteURL:          layoutData.SiteURL,
		NotificationsURL: layoutData.NotificationsURL,
		Content:          content,
	}
}
