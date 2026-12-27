package theme

import (
	"errors"
	"io/fs"
	"net/http"
	"sync"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/site"
	"respawn/internal/templaterules"
	"respawn/web"
)

// folderURL is the base of the actions of the theme folder; their forms are on Admin → Darstellung.
const folderURL = site.AdminURL + "/theme-folder"

// MailTemplates takes the mail layout of the active theme and reports its state. internal/app
// passes in the mail service; theme does not import internal/mail.
type MailTemplates interface {
	SetTemplateOverrides(source fs.FS) templaterules.MailLayoutStatus
	TemplateOverrideStatus() templaterules.MailLayoutStatus
}

// Handler serves the files of the active theme and the actions of the card "Theme-Ordner".
type Handler struct {
	service *Service
	render  *web.Renderer
	mails   MailTemplates
	guard   auth.Guard
	// changeMutex covers an action of the card as a whole: first the service takes the theme, then
	// the renderer and the mails its templates. Without it two parallel actions could leave
	// theme.css of one theme with the templates of the other.
	changeMutex sync.Mutex
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, mails MailTemplates, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, mails: mails, guard: guard}
}

// Register registers the routes. The two actions belong to Admin → Darstellung and need
// admin.access and site.manage like the rest of that page; theme.css and the assets are public
// (every page includes them).
func (h *Handler) Register(mux web.Router) {
	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireAdmin(next, site.PermManage) }
	mux.HandleFunc("POST "+folderURL, requireManage(h.chooseTheme))
	mux.HandleFunc("POST "+folderURL+"/reload", requireManage(h.reloadFolder))

	mux.HandleFunc("GET "+folderStylesheetPath, h.serveFolderStylesheet)
	mux.HandleFunc("GET "+folderAssetsPath+"{path...}", h.serveFolderAsset)
}

// ---------- Card on Admin → Darstellung ----------

// FolderSection is the data of the card "Theme-Ordner" (fragment theme_folder): the themes found,
// the active one with its theme.css, the templates the renderer took from it and its mail layout.
type FolderSection struct {
	Folder    FolderStatus
	Templates web.TemplateOverrideStatus
	Mail      templaterules.MailLayoutStatus
}

// LoadFolderSection returns the current state of the theme folder as a FolderSection. The page
// Admin → Darstellung belongs to package site, which theme imports, so site cannot name the type;
// it only hands the value on to the template (see site.NewHandler).
func (h *Handler) LoadFolderSection() any {
	return FolderSection{Folder: h.service.FolderStatus(), Templates: h.render.TemplateOverrideStatus(),
		Mail: h.mails.TemplateOverrideStatus()}
}

// ---------- Actions ----------

// chooseTheme (POST /admin/settings/appearance/theme-folder, field active_theme, site.manage) takes
// the chosen theme into use for everyone at once: its templates, theme.css and assets. An empty
// value is the built-in look – also the way back if a theme causes trouble, without touching the
// server. A name that is not a theme in THEME_DIR is refused (422) and nothing is stored. Afterwards
// back to Admin → Darstellung.
func (h *Handler) chooseTheme(w http.ResponseWriter, r *http.Request) {
	themeName := r.PostFormValue("active_theme")
	h.changeMutex.Lock()
	defer h.changeMutex.Unlock()

	err := h.service.ChooseTheme(r.Context(), themeName)
	if errors.Is(err, ErrUnknownTheme) {
		h.render.Fail(w, r, &web.UserError{Message: messages.Text("theme.unknown_theme")})
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	templates, mailLayout := h.applyTemplates()
	switch {
	case hasLoadErrors(h.service.FolderStatus(), templates, mailLayout):
		web.SetFlash(w, web.KindError, messages.Text("theme.folder_has_errors"))
	case themeName == "":
		web.SetFlash(w, web.KindSuccess, messages.Text("theme.builtin_chosen"))
	default:
		web.SetFlash(w, web.KindSuccess, messages.TextWith("theme.theme_chosen", themeName))
	}
	web.Redirect(w, r, site.AdminURL)
}

// reloadFolder (POST /admin/settings/appearance/theme-folder/reload, site.manage) looks into the
// theme folder again and reads templates and theme.css of the active theme, e.g. after the operator
// changed files or added a theme. Errors keep the built-in templates in use; Admin → Darstellung
// shows them.
func (h *Handler) reloadFolder(w http.ResponseWriter, r *http.Request) {
	h.changeMutex.Lock()
	defer h.changeMutex.Unlock()

	folder := h.service.ReloadFolder()
	templates, mailLayout := h.applyTemplates()
	if hasLoadErrors(folder, templates, mailLayout) {
		web.SetFlash(w, web.KindError, messages.Text("theme.folder_has_errors"))
	} else {
		web.SetFlash(w, web.KindSuccess, messages.Text("theme.folder_reloaded"))
	}
	web.Redirect(w, r, site.AdminURL)
}

// applyTemplates hands templates/ of the active theme to the renderer and to the mails; both read
// it anew. The caller holds changeMutex.
func (h *Handler) applyTemplates() (web.TemplateOverrideStatus, templaterules.MailLayoutStatus) {
	source := h.service.ActiveTemplates()
	return h.render.SetTemplateOverrides(source), h.mails.SetTemplateOverrides(source)
}

// hasLoadErrors reports whether something of the folder or the active theme could not be loaded.
func hasLoadErrors(folder FolderStatus, templates web.TemplateOverrideStatus, mailLayout templaterules.MailLayoutStatus) bool {
	return folder.ScanError != "" || folder.IsActiveMissing || folder.StylesheetError != "" ||
		templates.LoadError != "" || mailLayout.LoadError != ""
}
