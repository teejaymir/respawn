// Package web contains the static files (embedded into the binary via embed, served versioned
// from memory: static.go), the renderer for the templates from package web/templates (web.go, with
// the functions of the templates in template_functions.go, the parsed sets in template_sets.go and
// the checks of a theme in template_rules.go) and helpers that all areas need for their HTTP
// handlers: messages (flash.go), errors (errors.go), requests and paging (request.go) as well as the
// Markdown editor (editor.go).
package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
)

// PageData is the common frame for all full pages.
type PageData struct {
	Title        string // page title in the <title>
	MenuItem     string // active item in the main menu, e.g. "news"
	AreaMenuItem string // active item in the side menu of the admin or management area, e.g. "users"
	Data         any    // page-specific data
	// IsFullScreen leaves out banner, header and footer: a page that is a tool of its own and
	// wants the whole screen (the check-in desk). The protected blocks of the layout stay, so a
	// running impersonation stays visible.
	IsFullScreen bool

	// Set by Page: the logged-in user (nil without login), a waiting flash message and the
	// menus, already filtered for the user's permissions
	User     *Viewer
	Flash    *Flash
	MainMenu []MenuLink  // public sections (News, Events …)
	AreaMenu []MenuLink  // areas behind permissions (Verwaltung, Admin)
	SideMenu []MenuGroup // side menu of the current area; empty outside admin and management
	Theme    PageTheme   // theme of the page (theme folder, colour mode)
	// Sponsors are the active sponsors for the sidebar; empty on pages without a sidebar
	// (admin, management, login, error pages – see showsSidebar) and when there is no
	// active sponsor. The renderer decides, not the template.
	Sponsors []PublicSponsor
	// DiscordCard is the Discord server card above the sponsors in the sidebar; nil on pages
	// without a sidebar and while the card is off. Chosen per viewer (the button differs).
	DiscordCard *DiscordCard
}

// PublicSponsor is a sponsor as the public sidebar may show it: only name, website and
// logo. Contact details, the info text and internal notes are deliberately missing, so
// they cannot reach a public template.
type PublicSponsor struct {
	Name       string
	WebsiteURL string // empty = no link; the sponsors package only stores http(s) addresses
	LogoURL    string // empty = no logo, the template shows the name as text
}

// DiscordCard is the Discord server card as the public sidebar may show it: only what the
// server shows to everybody (name, images, approximate counts) and the button for this viewer.
// The images are served by Respawn itself (internal/discord ServerCardHandler).
type DiscordCard struct {
	Name    string
	IconURL string // "" = the server has no icon
	// Header is what stands at the top of the card: one of the DiscordCardHeader… constants ("" counts
	// as the white logo). BannerURL is only set when Header is DiscordCardHeaderBanner – the server's
	// banner is never handed to a template that does not show it.
	Header      string
	BannerURL   string
	MemberCount int
	OnlineCount int
	// Action is the button: one of the DiscordCard… constants, "" = no button. ActionURL is the
	// address of DiscordCardJoin and DiscordCardOpen (an external https address from Discord).
	Action    string
	ActionURL string
}

// What the Discord server card shows at the top (Admin → Discord → Discord-Banner). The values are
// also what the database column discord_settings.server_card_header and the form field
// server_card_header hold (migration 0027), so they never change.
const (
	DiscordCardHeaderWhiteLogo   = "logo_white"   // the white Discord logo on the card's grey
	DiscordCardHeaderBlurpleLogo = "logo_blurple" // the blurple Discord logo on the card's grey
	DiscordCardHeaderBanner      = "banner"       // the server's banner image (only if the server has one)
)

// The buttons of the Discord server card.
const (
	DiscordCardJoin      = "join"      // link to the invite (guests)
	DiscordCardConnect   = "connect"   // form: link the account with Discord (logged in, not linked)
	DiscordCardReconnect = "reconnect" // form: link again, which puts the member back on the server
	DiscordCardOpen      = "open"      // link that opens the server in Discord (linked, on the server)
)

// pagesWithoutSidebar are the public pages that stay free of the sidebar (sponsors and Discord
// server card): sign-in and account setup pages (visitors should finish them undisturbed), the
// personal page "Meine LAN" (a phone-sized view of the viewer's own matters, no room for
// advertising), the offline page of the installed app and the error page. The admin and management pages are excluded separately
// (showsSidebar).
var pagesWithoutSidebar = map[string]bool{
	"login":                 true,
	"register":              true,
	"setup":                 true,
	"account_complete":      true,
	"forgot_password":       true,
	"reset_password":        true,
	"confirm_email":         true,
	"confirm_email_pending": true,
	"dashboard":             true,
	"offline":               true,
	"error":                 true,
}

// showsSidebar reports whether a page gets the sidebar: every public page except
// the admin and management area (also their error pages, which carry no MenuItem – hence the
// path check) and the pages in pagesWithoutSidebar.
func showsSidebar(r *http.Request, pageName string, data PageData) bool {
	if pagesWithoutSidebar[pageName] || isLockedPage(pageName) {
		return false
	}
	if data.MenuItem == "admin" || data.MenuItem == "management" {
		return false
	}
	return !isInArea(r.URL.Path, "/admin") && !isInArea(r.URL.Path, "/management")
}

// isInArea reports whether a path is the area itself ("/admin") or below it ("/admin/users") –
// but not a public path that merely starts with the same letters ("/administration").
func isInArea(path, area string) bool {
	return path == area || strings.HasPrefix(path, area+"/")
}

// PageTheme is the theme of a page as the layout needs it (fragment head_assets).
type PageTheme struct {
	// FolderStylesheetURL is theme.css of the theme folder (THEME_DIR); empty = none.
	FolderStylesheetURL string
	// BrowserColors are the page backgrounds for <meta name="theme-color">, which colours the address
	// bar of a phone browser and the title bar of the installed app: one while a mode is forced, one
	// per mode while the page follows the system. Always set by the theme service.
	BrowserColors []BrowserColor
	// HasColorModes: the page has a light and a dark mode (the built-in look, or a theme.css with
	// rules for both), so the account can choose one (Mein Konto -> Farbschema).
	HasColorModes bool
	// ColorMode is "light" or "dark" when the page has to force that mode (the block html_start
	// writes it as data-color-mode on <html>): the account chose one, or a theme.css without both
	// modes keeps the page dark. Empty = the page follows the operating system.
	ColorMode string
}

// BrowserColor is one <meta name="theme-color"> of a page.
type BrowserColor struct {
	// Media is the media query under which the colour applies; empty = always.
	Media string
	// Color is the page background as #rrggbb.
	Color string
}

// ErrorData feeds the error page (templates/pages/error.html).
type ErrorData struct {
	Status  int
	Message string
}

// Options are settings that templates can query via functions.
// The functions run on every page build and must therefore be fast
// (values from memory, no database query).
type Options struct {
	Location           *time.Location
	IsRegistrationOpen bool
	// UseSecureCookies sets the Secure flag on the flash cookie (like the session cookie).
	UseSecureCookies bool
	// Banner returns the image above the page (empty URL = placeholder).
	Banner func() Banner
	// SiteTitle returns the page title (browser tab, footer, banner placeholder).
	SiteTitle func() string
	// FaviconURL returns the address of the favicon; FaviconPNGURL the same as a
	// raster image for devices without SVG (for the default favicon).
	FaviconURL    func() string
	FaviconPNGURL func() string
	// ArticleLinks returns the linked articles for the main menu and footer.
	ArticleLinks func() ArticleLinks
	// SourceLink returns the link to the source code in the footer (Admin → AGPL); nil = no link.
	SourceLink func() Link
	// Sponsors returns the active sponsors for the sidebar of the public pages (from memory,
	// see sponsors.Service.PublicSponsors); nil = no sidebar.
	Sponsors func() []PublicSponsor
	// DiscordCard returns the Discord server card for the sidebar of the public pages, fitted to
	// the viewer (nil = a guest; from memory, see discord.Service.ServerCard); nil = no card.
	DiscordCard func(viewer *Viewer) *DiscordCard
	// Formats returns the display formats for dates and numbers (Admin → Darstellung);
	// without it the German defaults apply.
	Formats func() Formats
	// Menus are the menus of the site (internal/server/menus.go); Page filters them for the
	// logged-in user.
	Menus Menus
	// Theme returns the theme of a page for the viewer (internal/theme: theme.css of the theme
	// folder and the colour mode); nil = built-in look.
	Theme func(viewer *Viewer) PageTheme
	// TemplateOverrides holds template files that are parsed after the built-in ones
	// (layouts/*.html and partials/*.html, see parseTemplateOverrides): every {{define}}
	// there replaces the block of the same name. nil = only the built-in templates. These are
	// those the renderer starts with (SetTemplateOverrides replaces them): the active theme's, or
	// in the integration tests files that render every page with a dump of its data.
	TemplateOverrides fs.FS
	// IsDataDumpEnabled switches on the template function dump ({{dump .}}: everything a
	// template can reach, see dumpTemplateData) – development system and tests only;
	// otherwise dump returns nothing.
	IsDataDumpEnabled bool
}

// Banner is the image above the page, as the layout needs it.
type Banner struct {
	URL     string
	AltText string
}

// Link is a link in the main menu or footer.
type Link struct {
	Title string
	URL   string
}

// ArticleLinks are the linked articles: Footer next to the copyright,
// InfoMenu in the dropdown of the menu item "Infos". HasPublishedArticles reports whether
// there are published articles at all – only then "Infos" appears in the menu
// (the overview would otherwise be empty).
type ArticleLinks struct {
	Footer               []Link
	InfoMenu             []Link
	HasPublishedArticles bool
}

// Renderer holds all pre-parsed templates. Each page has its own
// template set, because each page defines its own block "content".
type Renderer struct {
	builtIn   *templateSets  // the templates embedded in the binary
	overrides *overrideState // the theme's templates (Options.TemplateOverrides) and their state
	functions template.FuncMap
	menus     Menus
	theme     func(viewer *Viewer) PageTheme
	sponsors  func() []PublicSponsor // active sponsors for the sidebar (Options.Sponsors); nil = none
	// discordCard returns the Discord server card for the sidebar (Options.DiscordCard); nil = none
	discordCard func(viewer *Viewer) *DiscordCard
	log         *slog.Logger
}

// NewRenderer parses all templates. Each file in templates/pages gets its own
// set of layouts + partials + page; partials are additionally individually
// renderable (for HTMX responses). Errors in templates thus show up already at startup.
func NewRenderer(log *slog.Logger, options Options) (*Renderer, error) {
	useSecureCookies.Store(options.UseSecureCookies)
	if options.Formats != nil {
		formatsSource.Store(&options.Formats)
	}
	templateFunctions := newTemplateFunctions(options)

	// Built-in templates: errors here are programming errors and stop the start
	builtIn, err := parseBuiltInTemplates(templateFunctions)
	if err != nil {
		return nil, err
	}
	catalog, err := newTemplateCatalog(templateFunctions)
	if err != nil {
		return nil, err
	}
	renderer := &Renderer{builtIn: builtIn, functions: templateFunctions, menus: options.Menus, theme: options.Theme, sponsors: options.Sponsors, discordCard: options.DiscordCard, log: log,
		overrides: &overrideState{builtIn: builtIn, catalog: catalog}}

	// Theme templates: errors only keep them out (Admin → Darstellung shows why)
	renderer.SetTemplateOverrides(options.TemplateOverrides)
	return renderer, nil
}

// SetTemplateOverrides takes the templates of another theme into use (nil = only the built-in
// ones): at startup, when a theme is chosen and on "Neu laden" (Admin → Darstellung). The files
// are parsed anew with every call and under the same rules; errors keep the built-in templates.
func (renderer *Renderer) SetTemplateOverrides(source fs.FS) TemplateOverrideStatus {
	status := renderer.overrides.load(renderer.functions, source)
	if status.LoadError != "" {
		renderer.log.Error("theme templates not loaded, using the built-in ones", "err", status.LoadError)
	}
	return status
}

// TemplateOverrideStatus returns the state of the theme's templates for Admin → Darstellung.
func (renderer *Renderer) TemplateOverrideStatus() TemplateOverrideStatus {
	renderer.overrides.mutex.RLock()
	defer renderer.overrides.mutex.RUnlock()
	status := renderer.overrides.status
	status.OverriddenBlocks = slices.Clone(status.OverriddenBlocks)
	status.OverriddenPages = slices.Clone(status.OverriddenPages)
	return status
}

// AdminPage renders a page in the admin area: main menu on "admin" and in the
// side menu the item areaMenuItem (e.g. "news") highlighted. Replaces the
// identically named renderAdminPage copies of the individual packages.
func (renderer *Renderer) AdminPage(w http.ResponseWriter, r *http.Request, status int, pageName, title, areaMenuItem string, data any) {
	renderer.Page(w, r, status, pageName, PageData{Title: title, MenuItem: "admin", AreaMenuItem: areaMenuItem, Data: data})
}

// ManagementPage renders a page in the management area: main menu on
// "management" and in the side menu the item areaMenuItem (e.g. "events")
// highlighted.
func (renderer *Renderer) ManagementPage(w http.ResponseWriter, r *http.Request, status int, pageName, title, areaMenuItem string, data any) {
	renderer.Page(w, r, status, pageName, PageData{Title: title, MenuItem: "management", AreaMenuItem: areaMenuItem, Data: data})
}

// FullScreenManagementPage renders a page of the management area without banner, header and
// footer (PageData.IsFullScreen). The page brings its own way out.
func (renderer *Renderer) FullScreenManagementPage(w http.ResponseWriter, r *http.Request, status int, pageName, title, areaMenuItem string, data any) {
	renderer.Page(w, r, status, pageName, PageData{Title: title, MenuItem: "management", AreaMenuItem: areaMenuItem, IsFullScreen: true, Data: data})
}

// Page renders a full page including the layout.
func (renderer *Renderer) Page(w http.ResponseWriter, r *http.Request, status int, name string, data PageData) {
	if _, found := renderer.builtIn.pages[name]; !found {
		renderer.failTemplate(w, fmt.Errorf("unknown page %q", name))
		return
	}
	// Provide the logged-in user, a possibly waiting flash message and the menus for the
	// layout. The menus are filtered here, before rendering: links the user may not open
	// never reach the template.
	data.User = NewViewer(auth.CurrentUserFrom(r.Context()))
	data.Flash = popFlash(w, r)
	data.MainMenu = visibleMenuLinks(renderer.menus.Main, data.User, data.MenuItem)
	data.AreaMenu = visibleMenuLinks(renderer.menus.Areas, data.User, data.MenuItem)
	data.SideMenu = visibleMenuGroups(renderer.menus.Side[data.MenuItem], data.User, data.AreaMenuItem)
	if renderer.theme != nil {
		data.Theme = renderer.theme(data.User)
	}
	if showsSidebar(r, name, data) {
		if renderer.sponsors != nil {
			data.Sponsors = renderer.sponsors()
		}
		if renderer.discordCard != nil {
			data.DiscordCard = renderer.discordCard(data.User)
		}
	}
	renderer.write(w, status, "page "+name, "base", data, true, func(sets *templateSets) *template.Template { return sets.pages[name] })
}

// Partial renders only one named fragment from templates/partials.
//
// Fragments of the admin and management area always come from the built-in templates, together
// with every block they use – a theme cannot reach them (web/template_sets.go).
func (renderer *Renderer) Partial(w http.ResponseWriter, status int, name string, data any) {
	isThemeAllowed := !renderer.overrides.isLockedFragment(name)
	renderer.write(w, status, "fragment "+name, name, data, isThemeAllowed, func(sets *templateSets) *template.Template { return sets.partials })
}

// Error responds with an error page, or with HTMX with plain text,
// which app.js shows as a toast.
func (renderer *Renderer) Error(w http.ResponseWriter, r *http.Request, status int, message string) {
	if IsHTMX(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, message)
		return
	}
	renderer.Page(w, r, status, "error", PageData{
		Title: messages.TextWith("common.error_page_title", status),
		Data:  ErrorData{Status: status, Message: message},
	})
}

// write renders a template and sends it to the browser with status and Content-Type.
//
// With the theme's templates it renders those first; if they fail (e.g. a field renamed by an
// update that a theme template still uses), the answer comes from the built-in templates and
// the error is logged and counted for Admin → Darstellung. description names the page or fragment
// for that; isThemeAllowed is false for the locked fragments of the admin and management area;
// pickSet selects the template set of the page or the partials.
func (renderer *Renderer) write(w http.ResponseWriter, status int, description, name string, data any,
	isThemeAllowed bool, pickSet func(*templateSets) *template.Template) {
	if themed := renderer.overrides.activeSets(); themed != nil && isThemeAllowed {
		buffer, err := executeToBuffer(pickSet(themed), name, data)
		if err == nil {
			renderer.send(w, status, buffer)
			return
		}
		renderer.log.Warn("theme template failed, using the built-in one", "template", description, "err", err)
		renderer.overrides.recordFallback(description, err)
	}
	buffer, err := executeToBuffer(pickSet(renderer.builtIn), name, data)
	if err != nil {
		renderer.failTemplate(w, err)
		return
	}
	renderer.send(w, status, buffer)
}

// send writes a rendered page or fragment with status and Content-Type.
func (renderer *Renderer) send(w http.ResponseWriter, status int, buffer *bytes.Buffer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buffer.WriteTo(w)
}

// failTemplate logs a template error and responds with a plain 500.
func (renderer *Renderer) failTemplate(w http.ResponseWriter, err error) {
	renderer.log.Error("rendering template", "err", err)
	http.Error(w, messages.Text("common.internal_error"), http.StatusInternalServerError)
}

// IsHTMX reports whether the request comes from HTMX.
func IsHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

// IsPartial reports whether only a fragment is to be rendered. When
// restoring from the browser history HTMX needs the whole page.
func IsPartial(r *http.Request) bool {
	return IsHTMX(r) && r.Header.Get("HX-History-Restore-Request") != "true"
}

// SelectPartial is for GET routes that answer with either the whole page or, for HTMX, only a
// fragment of it (result lists with search and paging). It sets "Vary: HX-Request", so that the
// browser cache keeps both answers of the same address apart (otherwise "back" could show a bare
// fragment), and reports whether to render only the fragment (IsPartial). Call it before
// rendering either answer.
func SelectPartial(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Vary", "HX-Request")
	return IsPartial(r)
}

// Redirect redirects – with HTMX via HX-Redirect (full navigation).
func Redirect(w http.ResponseWriter, r *http.Request, url string) {
	if IsHTMX(r) {
		w.Header().Set("HX-Redirect", url)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, url, http.StatusSeeOther)
}
