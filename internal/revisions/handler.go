// HTTP: version list, comparison view and restore – included by
// news (management area) and articles (admin area) under their own address.

package revisions

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ChangedEvent is triggered after saving (web.Trigger); the
// version list in the editor reloads itself thereupon.
const ChangedEvent = "revisions-changed"

// errRevisionNotFound is the message when the version or its entry does not exist.
var errRevisionNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("revisions.not_found")}

// Config describes how an area includes the versioning.
type Config struct {
	Kind         string          // KindNews or KindArticle
	BasePath     string          // address of the editor without ID, e.g. "/management/news"
	AreaMenuItem string          // active item in the side menu of the area
	Permission   auth.Permission // required permission (in addition to the access permission of the area)
	// IsInManagementArea: the editor lives in the management area (management.access,
	// management menu) instead of the admin area (admin.access, admin menu).
	IsInManagementArea bool
	// LoadEntity returns the entry as it is now; a wrapped database.ErrNotFound
	// leads to 404, every other error is logged and answered with 500.
	LoadEntity func(ctx context.Context, entityID int64) (Entity, error)
	// Restore takes over title and text of a version into the entry and saves
	// a new version in the process. loadedAt is the state of the entry on the page with the
	// button: if somebody has saved it since then, nothing is restored and the error wraps
	// database.ErrChanged. Errors with a message for the user: *web.UserError.
	Restore func(ctx context.Context, currentUser *auth.CurrentUser, entityID int64, loadedAt time.Time, title, body string) error
	// DescribeSetting returns label and readable value of a stored setting
	// (e.g. "is_pinned", "true" → "Angepinnt", "ja"); the texts come from messages.
	DescribeSetting func(name, value string) (label, displayValue string)
}

// Entity is what the versioning needs to know about an entry (news post, article) as it is now.
type Entity struct {
	Title     string
	UpdatedAt time.Time
}

// describeChanges replaces the stored names and values of the changed settings
// by readable ones. An empty value (setting did not exist) stays empty – the
// template shows "–" for it.
func (config Config) describeChanges(changes Changes) Changes {
	if config.DescribeSetting == nil {
		return changes
	}
	describedSettings := slices.Clone(changes.Settings)
	for i, change := range describedSettings {
		label := change.Name
		if change.OldValue != "" {
			label, describedSettings[i].OldValue = config.DescribeSetting(change.Name, change.OldValue)
		}
		if change.NewValue != "" {
			label, describedSettings[i].NewValue = config.DescribeSetting(change.Name, change.NewValue)
		}
		describedSettings[i].Name = label
	}
	changes.Settings = describedSettings
	return changes
}

// FirstFieldError turns the field errors on restore into a message
// for the user (for Config.Restore): the first one in the given order
// – one is enough for a toast.
func FirstFieldError(fieldErrors map[string]string, fieldOrder ...string) error {
	for _, field := range fieldOrder {
		if message, exists := fieldErrors[field]; exists {
			return &web.UserError{Message: message}
		}
	}
	return &web.UserError{Message: messages.Text("revisions.restore_failed")}
}

// editorURL is the address of the editor of an entry.
func (config Config) editorURL(entityID int64) string {
	return fmt.Sprintf("%s/%d", config.BasePath, entityID)
}

// versionURL is the address of the comparison view of a version.
func (config Config) versionURL(entityID int64, version int) string {
	return fmt.Sprintf("%s/%d/versions/%d", config.BasePath, entityID, version)
}

// Handler provides the interface.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Mount registers the routes of an area:
//
//	GET  {BasePath}/{id}/versions               version list (fragment for the editor)
//	GET  {BasePath}/{id}/versions/{v}           comparison with the previous version
//	POST {BasePath}/{id}/versions/{v}/restore   restore title and text
//
// Every route requires the access permission of the area the editor lives in
// (Config.IsInManagementArea) and Config.Permission.
func (h *Handler) Mount(mux web.Router, config Config) {
	requireAreaAccess := h.guard.RequireAdmin
	if config.IsInManagementArea {
		requireAreaAccess = h.guard.RequireManagement
	}
	withConfig := func(handle func(http.ResponseWriter, *http.Request, Config)) http.HandlerFunc {
		return requireAreaAccess(func(w http.ResponseWriter, r *http.Request) { handle(w, r, config) },
			config.Permission)
	}
	mux.HandleFunc("GET "+config.BasePath+"/{id}/versions", withConfig(h.showList))
	mux.HandleFunc("GET "+config.BasePath+"/{id}/versions/{v}", withConfig(h.showComparison))
	mux.HandleFunc("POST "+config.BasePath+"/{id}/versions/{v}/restore", withConfig(h.restore))
}

// ---------- List ----------

// listItem is a row of the version list, with readable settings.
type listItem struct {
	ListedVersion
	URL string // comparison view
}

// listData feeds the version list (fragment revisions_list).
type listData struct {
	Items []listItem
	web.Pagination
	// ResultsID is the HTML id of the element that paging replaces (fragment pagination_in_place)
	ResultsID string
}

// showList (GET {BasePath}/{id}/versions?page=N) returns a page of the version list, newest
// first, each with a summary of the changes relative to the previous version.
func (h *Handler) showList(w http.ResponseWriter, r *http.Request, config Config) {
	entityID, _, found := h.loadEntity(w, r, config)
	if !found {
		return
	}
	page := web.PageNumber(r)
	versionPage, err := h.service.ListPage(r.Context(), config.Kind, entityID, page)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "revisions_list", listData{
		Items: config.buildListItems(entityID, versionPage.Versions),
		Pagination: web.NewPagination(page, versionPage.Total, versionsPerPage, func(pageNumber int) string {
			return web.ListURL(config.editorURL(entityID)+"/versions", nil, pageNumber)
		}),
		ResultsID: "revision-results",
	})
}

// buildListItems adds readable settings and the address of the comparison to the versions of a page.
func (config Config) buildListItems(entityID int64, versions []ListedVersion) []listItem {
	var items []listItem
	for _, version := range versions {
		version.Changes = config.describeChanges(version.Changes)
		items = append(items, listItem{ListedVersion: version, URL: config.versionURL(entityID, version.Version)})
	}
	return items
}

// ---------- Comparison ----------

// comparisonData feeds the comparison pages admin_revision and management_revision.
type comparisonData struct {
	Comparison
	CurrentTitle string // current title of the entry
	OlderVersion int    // version number for paging (0 = none)
	OlderURL     string
	NewerVersion int
	NewerURL     string
	EditorURL    string
	RestoreURL   string
	FormVersion  string // state of the entry for the restore form (web.FormatFormVersion)
}

// showComparison (GET {BasePath}/{id}/versions/{v}) shows a version in
// comparison with the previous one: changed settings, title and text line by line.
func (h *Handler) showComparison(w http.ResponseWriter, r *http.Request, config Config) {
	entityID, entity, found := h.loadEntity(w, r, config)
	if !found {
		return
	}
	comparison, found := loadVersion(h, w, r, config, entityID, h.service.Compare)
	if !found {
		return
	}

	version := comparison.Revision.Version
	comparison.Changes = config.describeChanges(comparison.Changes)
	data := comparisonData{
		Comparison:   comparison,
		CurrentTitle: entity.Title,
		EditorURL:    config.editorURL(entityID),
		RestoreURL:   config.versionURL(entityID, version) + "/restore",
		FormVersion:  web.FormatFormVersion(entity.UpdatedAt),
	}
	if comparison.Previous != nil {
		data.OlderVersion = comparison.Previous.Version
		data.OlderURL = config.versionURL(entityID, data.OlderVersion)
	}
	if !comparison.IsLatest {
		data.NewerVersion = version + 1
		data.NewerURL = config.versionURL(entityID, data.NewerVersion)
	}

	// The page exists once per area: same content, different side menu
	renderAreaPage, pageName := h.render.AdminPage, "admin_revision"
	if config.IsInManagementArea {
		renderAreaPage, pageName = h.render.ManagementPage, "management_revision"
	}
	title := messages.TextWith("revisions.comparison_title", map[string]any{
		"Version": version, "Title": entity.Title,
	})
	renderAreaPage(w, r, http.StatusOK, pageName, title, config.AreaMenuItem, data)
}

// ---------- Restore ----------

// restore (POST …/versions/{v}/restore) takes over title and text of the version.
// Settings such as status or address remain as they are now. If somebody has saved the entry
// since the page was loaded, nothing is restored and 409 asks to reload.
func (h *Handler) restore(w http.ResponseWriter, r *http.Request, config Config) {
	entityID, _, found := h.loadEntity(w, r, config)
	if !found {
		return
	}
	revision, found := loadVersion(h, w, r, config, entityID, h.service.Get)
	if !found {
		return
	}
	err := config.Restore(r.Context(), auth.CurrentUserFrom(r.Context()), entityID, web.ReadFormVersion(r), revision.Title, revision.Body)
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errRevisionNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("revisions.restored", revision.Version))
	web.Redirect(w, r, config.editorURL(entityID))
}

// ---------- Helper functions ----------

// loadEntity loads the entry from the path and returns it with its ID; on errors the
// response is already written.
func (h *Handler) loadEntity(w http.ResponseWriter, r *http.Request, config Config) (entityID int64, entity Entity, found bool) {
	entity, found = web.LoadByPathID(h.render, w, r, "id", errRevisionNotFound, func(ctx context.Context, id int64) (Entity, error) {
		entityID = id
		return config.LoadEntity(ctx, id)
	})
	return entityID, entity, found
}

// loadVersion loads something about the version {v} from the path (Service.Get, Service.Compare); on
// errors the response is already written.
func loadVersion[T any](h *Handler, w http.ResponseWriter, r *http.Request, config Config, entityID int64,
	load func(ctx context.Context, kind string, entityID, version int64) (T, error)) (T, bool) {
	return web.LoadByPathID(h.render, w, r, "v", errRevisionNotFound, func(ctx context.Context, version int64) (T, error) {
		return load(ctx, config.Kind, entityID, version)
	})
}
