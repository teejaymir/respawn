// Mail layout of a theme: a theme may restyle all HTML mails with one file,
// templates/mail/layout.html, which redefines blocks of web/templates/mail/layout.html (colours,
// styles, head, frame) and may add helper blocks.
//
// Mails have no Content Security Policy and carry confirmation and reset links, so the rules are
// stricter than for page templates. The theme must not make a mail client load anything (a remote
// image would be a tracking pixel and could carry such a link to a foreign server):
//
//   - at load, the fixed text of every block is checked for forms, scripts and external resources;
//   - for every mail, the finished HTML is checked again, because actions, branches and block calls
//     can put together what no single block writes down;
//   - the theme never gets the data of a mail: its frame only sees FrameData, and instead of the
//     content a random placeholder, which is swapped for the content afterwards. Printed anywhere
//     else than in the text of the page (e.g. in the address of a link) it reveals nothing.
//
// A theme layout that breaks a rule is not used at all, and one that fails while rendering a mail
// is left out for that mail: mails always go out, if necessary in the built-in look. Admin →
// Darstellung shows why.

package mail

import (
	"crypto/rand"
	"errors"
	"fmt"
	"html"
	htmltemplate "html/template"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template/parse"
	"time"

	"respawn/internal/templaterules"
	"respawn/web/templates"
)

// ---------- Rules ----------

// Names inside the theme's templates folder and in the layout.
const (
	themeLayoutFile     = mailTemplateDirectory + "/layout.html"
	htmlLayoutBlock     = "mail_layout"
	footerNoticeBlock   = "mail_footer_notice" // protected: a theme can neither replace nor leave it out
	colorBlockPrefix    = "mail_color_"
	maxThemeLayoutBytes = 256 << 10
)

var (
	// externalResourcePattern finds what makes a mail client load something or leave the page by
	// itself: elements and attributes with an address that is fetched, CSS functions and rules that
	// fetch, <meta http-equiv> (refresh) and ping= (reports clicks). Backslashes are refused
	// altogether, because CSS escapes would hide every one of the words ("u\72l(").
	externalResourcePattern = regexp.MustCompile(`(?i)<(img|image|picture|source|video|audio|track|svg|link|frame|frameset|bgsound)\b` +
		`|http-equiv|(src|srcset|background|poster|ping|:href)\s*=|(url|src|image|image-set|cross-fade)\(|(url|image-set)\s+\(` +
		`|@import|@font-face|\\`)
	// themeColorPattern is the only thing a colour block of a theme may contain.
	themeColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// countForbidden counts forms, scripts and external resources in markup. HTML entities are
// decoded first, because a mail client decodes them in attribute values ("&#117;rl(").
func countForbidden(markup string) int {
	decoded := html.UnescapeString(markup)
	count := len(externalResourcePattern.FindAllStringIndex(decoded, -1))
	if templaterules.FindFormMarkup(decoded) != "" {
		count++
	}
	return count
}

// checkForbidden refuses forms, scripts and external resources in markup and names the first one.
func checkForbidden(markup string) error {
	for _, candidate := range []string{markup, html.UnescapeString(markup)} {
		if err := templaterules.CheckFormMarkup(candidate); err != nil {
			return err
		}
		if found := externalResourcePattern.FindString(candidate); found != "" {
			return fmt.Errorf("a mail layout must not contain external resources or backslashes (found %q)", found)
		}
	}
	return nil
}

// ---------- Loading ----------

// themeLayout is a loaded mail layout of a theme: for every mail the set of its built-in content
// with the theme's blocks. It is never changed after loading.
type themeLayout struct {
	sets map[string]*htmltemplate.Template
}

// themeLayoutState holds the mail layout of the active theme and what Admin → Darstellung shows
// about it. The zero value means no theme.
type themeLayoutState struct {
	loadMutex sync.Mutex // one load at a time, so that a slow one cannot overwrite a newer one
	mutex     sync.RWMutex
	layout    *themeLayout // nil = built-in layout (no theme, no mail layout or invalid)
	status    templaterules.MailLayoutStatus
}

// SetTemplateOverrides takes the mail layout of another theme into use (source = templates/ of
// the theme, nil = built-in layout): at startup, when a theme is chosen and on "Neu laden"
// (Admin → Darstellung). Every error keeps the built-in layout in use and is returned in the
// status.
func (s *Service) SetTemplateOverrides(source fs.FS) templaterules.MailLayoutStatus {
	state := &s.themeLayout
	state.loadMutex.Lock()
	defer state.loadMutex.Unlock()

	layout, blocks, isConfigured, err := loadThemeLayout(source)

	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.layout = nil
	state.status = templaterules.MailLayoutStatus{IsConfigured: isConfigured}
	if err != nil {
		state.status.LoadError = err.Error()
		s.log.Error("theme mail layout not loaded, using the built-in one", "err", err)
	} else if layout != nil {
		state.layout = layout
		state.status.IsLoaded, state.status.OverriddenBlocks = true, blocks
	}
	return state.status
}

// TemplateOverrideStatus returns the state of the theme's mail layout for Admin → Darstellung.
func (s *Service) TemplateOverrideStatus() templaterules.MailLayoutStatus {
	s.themeLayout.mutex.RLock()
	defer s.themeLayout.mutex.RUnlock()
	status := s.themeLayout.status
	status.OverriddenBlocks = slices.Clone(status.OverriddenBlocks)
	return status
}

// loadThemeLayout reads, checks and parses the mail layout in source. isConfigured reports
// whether the theme has anything under mail/ at all; without a layout and without an error the
// layout is nil.
func loadThemeLayout(source fs.FS) (layout *themeLayout, blocks []string, isConfigured bool, err error) {
	// 1. The one file a theme may have
	content, isConfigured, err := readThemeLayout(source)
	if err != nil || content == "" {
		return nil, nil, isConfigured, err
	}

	// 2. Check the file on its own: where blocks may be defined and what they may write
	blocks, err = inspectThemeLayout(content)
	if err != nil || len(blocks) == 0 {
		return nil, nil, true, err
	}

	// 3. One set per mail: the built-in blocks, then the theme's, which replace them
	names, err := mailNames()
	if err != nil {
		return nil, nil, true, err
	}
	themeBlocks := map[string]bool{}
	for _, block := range blocks {
		themeBlocks[block] = true
	}
	layout = &themeLayout{sets: map[string]*htmltemplate.Template{}}
	for _, name := range names {
		set, err := parseThemedHTMLTemplate(name, content, themeBlocks)
		if err != nil {
			return nil, nil, true, err
		}
		layout.sets[name] = set
	}

	// 4. Render the frame once with and without public address, so that a layout which cannot work
	// shows up now and not with the first mail
	probes := []LayoutData{
		{SiteTitle: "Respawn", SiteURL: "https://lan.example.org",
			NotificationsURL: "https://lan.example.org" + notificationSettingsPath},
		{SiteTitle: "Respawn"},
	}
	for _, probe := range probes {
		for _, set := range layout.sets {
			if _, err := renderThemedFrame(set, probe, ""); err != nil {
				return nil, nil, true, fmt.Errorf("rendering the mail layout: %w", err)
			}
			break // the frame is the same in every set
		}
	}
	return layout, blocks, true, nil
}

// readThemeLayout returns the source of mail/layout.html in source; empty without one. Any other
// file or folder under mail/ is an error, so that nobody believes a file like
// mail/password_reset.html has an effect.
func readThemeLayout(source fs.FS) (content string, isConfigured bool, err error) {
	if source == nil {
		return "", false, nil
	}
	entries, err := fs.ReadDir(source, mailTemplateDirectory)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", true, fmt.Errorf("reading the theme folder templates/mail: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() != path.Base(themeLayoutFile) || entry.IsDir() {
			return "", true, fmt.Errorf("theme mail file templates/%s: a theme may only have templates/%s",
				path.Join(mailTemplateDirectory, entry.Name()), themeLayoutFile)
		}
	}
	if len(entries) == 0 {
		return "", false, nil
	}
	file, err := source.Open(themeLayoutFile)
	if err != nil {
		return "", true, fmt.Errorf("opening the theme mail layout: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxThemeLayoutBytes+1))
	if err != nil {
		return "", true, fmt.Errorf("reading the theme mail layout: %w", err)
	}
	if len(data) > maxThemeLayoutBytes {
		return "", true, fmt.Errorf("theme mail layout templates/%s is larger than %d bytes", themeLayoutFile, maxThemeLayoutBytes)
	}
	return string(data), true, nil
}

// inspectThemeLayout parses the theme's file on its own, checks every block and returns the names
// of the blocks it defines.
func inspectThemeLayout(content string) ([]string, error) {
	parsed, err := htmltemplate.New(themeLayoutFile).Parse(content)
	if err != nil {
		return nil, fmt.Errorf("parsing theme mail layout: %w", err)
	}
	reserved, err := reservedMailBlocks()
	if err != nil {
		return nil, err
	}
	var blocks []string
	for _, defined := range parsed.Templates() {
		if defined.Tree == nil {
			continue
		}
		name := defined.Name()
		if err := checkThemeMailTree(defined.Tree.Root, reserved); err != nil {
			return nil, fmt.Errorf("theme mail layout, block %q: %w", name, err)
		}
		if name == themeLayoutFile {
			continue // the text outside every {{define}}, never rendered
		}
		if err := checkThemeMailBlock(name, defined.Tree.Root, reserved); err != nil {
			return nil, fmt.Errorf("theme mail layout: %w", err)
		}
		blocks = append(blocks, name)
	}
	slices.Sort(blocks)
	return blocks, nil
}

// reservedMailBlocks are the blocks that belong to the mails themselves: a theme can neither
// define nor call them. Besides subject, content and the text layout these are the helper blocks
// of the mail files (e.g. circular_reason), which get data of their mail.
func reservedMailBlocks() (map[string]bool, error) {
	reserved := map[string]bool{"content": true, "subject": true, "mail_layout_text": true}
	names, err := mailNames()
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		file := path.Join(mailTemplateDirectory, name+".html")
		parsed, err := htmltemplate.New(name).ParseFS(templates.Files, file)
		if err != nil {
			return nil, fmt.Errorf("mail: parsing %s: %w", file, err)
		}
		for _, defined := range parsed.Templates() {
			if defined.Tree != nil && defined.Name() != path.Base(file) {
				reserved[defined.Name()] = true
			}
		}
	}
	return reserved, nil
}

// checkThemeMailTree checks what one template of the theme writes down and calls: no forms,
// scripts or external resources in its fixed text (also across actions and comments), no text
// that ends inside a tag name and no call of a block of the mails.
func checkThemeMailTree(root parse.Node, reserved map[string]bool) error {
	fixedText, err := templaterules.FixedText(root)
	if err != nil {
		return err
	}
	templaterules.WalkTree(root, func(node parse.Node) {
		if call, isCall := node.(*parse.TemplateNode); isCall && err == nil && reserved[call.Name] {
			err = fmt.Errorf("the block %q belongs to the mails and cannot be called", call.Name)
		}
	})
	if err != nil {
		return err
	}
	return checkForbidden(fixedText)
}

// checkThemeMailBlock checks the rules of single blocks: which ones may be defined, that a colour
// block is nothing but a colour and that an own frame prints the content and the footer notice.
func checkThemeMailBlock(name string, root *parse.ListNode, reserved map[string]bool) error {
	switch {
	case name == footerNoticeBlock:
		return fmt.Errorf("the block %q is protected and cannot be replaced", name)
	case reserved[name]:
		return fmt.Errorf("the block %q belongs to the mails and cannot be replaced", name)
	case strings.HasPrefix(name, colorBlockPrefix):
		var color strings.Builder
		for _, node := range root.Nodes {
			textNode, isText := node.(*parse.TextNode)
			if !isText {
				return fmt.Errorf("the colour block %q must contain exactly one colour like #1a2b3c", name)
			}
			color.Write(textNode.Text)
		}
		if !themeColorPattern.MatchString(strings.TrimSpace(color.String())) {
			return fmt.Errorf("the colour block %q must contain exactly one colour like #1a2b3c", name)
		}
	case name == htmlLayoutBlock:
		if !printsContent(root) {
			return fmt.Errorf("%q must print {{.Content}}", name)
		}
		if !templaterules.CallsTemplate(root, footerNoticeBlock) {
			return fmt.Errorf("%q must call {{template %q .}}", name, footerNoticeBlock)
		}
	}
	return nil
}

// printsContent reports whether the tree has an action that is just {{.Content}} (or
// {{$.Content}}).
func printsContent(root parse.Node) bool {
	isPrinted := false
	templaterules.WalkTree(root, func(node parse.Node) {
		action, isAction := node.(*parse.ActionNode)
		if !isAction || len(action.Pipe.Decl) > 0 || len(action.Pipe.Cmds) != 1 || len(action.Pipe.Cmds[0].Args) != 1 {
			return
		}
		switch argument := action.Pipe.Cmds[0].Args[0].(type) {
		case *parse.FieldNode:
			isPrinted = isPrinted || slices.Equal(argument.Ident, []string{"Content"})
		case *parse.VariableNode:
			isPrinted = isPrinted || slices.Equal(argument.Ident, []string{"$", "Content"})
		}
	})
	return isPrinted
}

// parseThemedHTMLTemplate builds the set of the mail name with the theme's blocks and lets
// html/template escape it, which finds blocks used where they do not fit.
func parseThemedHTMLTemplate(name, content string, themeBlocks map[string]bool) (*htmltemplate.Template, error) {
	set, err := parseHTMLTemplate(name, path.Join(mailTemplateDirectory, name+".html"))
	if err != nil {
		return nil, err
	}
	// Under a name of its own, so that the file does not collide with the built-in layout.html
	if _, err := set.New("theme/" + themeLayoutFile).Parse(content); err != nil {
		return nil, fmt.Errorf("parsing theme mail layout: %w", err)
	}
	for _, block := range []string{"content", htmlLayoutBlock, footerNoticeBlock} {
		if err := templaterules.EscapeBlock(set, block); err != nil {
			return nil, fmt.Errorf("mail %s: %w", name, err)
		}
	}
	if err := templaterules.CheckEscapedBlocks(set, themeBlocks); err != nil {
		return nil, fmt.Errorf("mail %s: %w", name, err)
	}
	// Every call counts: the mail layout is the theme's, and built-in text is not trusted more here
	if err := templaterules.CheckCallContexts(set, nil); err != nil {
		return nil, fmt.Errorf("mail %s: %w", name, err)
	}
	return set, nil
}

// ---------- Rendering ----------

// applyThemeLayout renders the HTML part of the mail name with the mail layout of the theme.
// Without one, and if it fails, the result is builtInHTML: a theme never stops a mail.
func (s *Service) applyThemeLayout(name string, layoutData LayoutData, builtInHTML string) string {
	s.themeLayout.mutex.RLock()
	layout := s.themeLayout.layout
	s.themeLayout.mutex.RUnlock()
	if layout == nil {
		return builtInHTML
	}
	themedHTML, err := renderThemedHTML(name, layout, layoutData)
	if err != nil {
		s.themeLayout.recordFallback(name, err)
		// The theme never gets the data of the mail, so its errors cannot carry links or names
		s.log.Warn("theme mail layout failed, using the built-in one", "mail", name, "err", err)
		return builtInHTML
	}
	return themedHTML
}

// recordFallback notes a mail rendered with the built-in layout after an error of the theme's.
func (state *themeLayoutState) recordFallback(name string, err error) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	state.status.FallbackCount++
	state.status.LastFallback = "mail " + name + ": " + err.Error()
	state.status.LastFallbackAt = time.Now()
}

// renderThemedHTML renders the mail name with the theme's blocks and checks that they added
// nothing forbidden. A panic of the template engine counts as an error like any other.
func renderThemedHTML(name string, layout *themeLayout, layoutData LayoutData) (themedHTML string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic while rendering: %v", recovered)
		}
	}()
	themedSet, exists := layout.sets[name]
	if !exists {
		return "", fmt.Errorf("no theme set for the mail %q", name)
	}
	builtIn, err := loadMailTemplate(name)
	if err != nil {
		return "", err
	}

	// 1. The content, styled by the theme. It may hold addresses and images of its own (the
	// Markdown of circular mails), so it is compared with the built-in rendering of the same data:
	// the theme must not add any.
	themedContent, err := renderContent(themedSet, layoutData)
	if err != nil {
		return "", err
	}
	builtInContent, err := renderContent(builtIn.html, layoutData)
	if err != nil {
		return "", err
	}
	if countForbidden(themedContent) > countForbidden(builtInContent) {
		return "", errors.New("the style blocks put forms or external resources into the content")
	}

	// 2. The frame around it
	return renderThemedFrame(themedSet, layoutData, themedContent)
}

// renderThemedFrame renders the theme's frame with a placeholder instead of the content, checks
// the result and puts the content in. The placeholder only survives as it is where html/template
// would have put the content unchanged, in the text of the page.
func renderThemedFrame(themedSet *htmltemplate.Template, layoutData LayoutData, content string) (string, error) {
	placeholder := `<respawn-mail-content id="` + rand.Text() + `"></respawn-mail-content>`
	page, err := renderFrame(themedSet, layoutData, htmltemplate.HTML(placeholder))
	if err != nil {
		return "", err
	}

	// 1. Content and footer notice really are on the page (not in a comment, an attribute or a
	// branch that was not taken)
	if !strings.Contains(page, placeholder) {
		return "", errors.New("the mail layout does not print .Content in the text of the page")
	}
	var notice strings.Builder
	if err := themedSet.ExecuteTemplate(&notice, footerNoticeBlock, newFrameData(layoutData, "")); err != nil {
		return "", err
	}
	if !strings.Contains(page, notice.String()) {
		return "", fmt.Errorf("the mail layout does not show %q in the text of the page", footerNoticeBlock)
	}

	// 2. Nothing forbidden, however it was put together. Title and addresses come from the
	// settings; if one of them happens to contain a forbidden word, it is not the theme's.
	checked := html.UnescapeString(page)
	for _, setting := range []string{layoutData.NotificationsURL, layoutData.SiteURL, layoutData.SiteTitle} {
		if setting != "" && countForbidden(setting) > 0 {
			checked = strings.ReplaceAll(checked, html.UnescapeString(setting), "")
		}
	}
	if err := checkForbidden(checked); err != nil {
		return "", err
	}
	return strings.ReplaceAll(page, placeholder, content), nil
}
