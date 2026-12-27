// HTTP: the circular mails of the management area – routes, messages, list and the page of one circular
// mail: the editor of a draft (handler_draft.go) or the read-only view with the report.

package circulars

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Setup ----------

// Routes of the Markdown editor: live preview and image upload.
const (
	editorPreviewURL = "/management/circulars/preview"
	editorUploadURL  = "/management/circulars/upload"
)

// listPath is the address of the list of circular mails.
const listPath = "/management/circulars"

// areaMenuItem highlights "Rundmails" in the side menu of the management area.
const areaMenuItem = "circulars"

// listPerPage: entries per page in the list.
const listPerPage = 25

// Messages of errors the pages answer with.
var (
	errCircularNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.not_found")}
	errNotEditable      = &web.UserError{Status: http.StatusConflict, Message: messages.Text("circulars.not_editable")}
	errMailServerOff    = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("circulars.mail_server_off")}
	errNoPublicURL      = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("circulars.public_url_missing")}
	errOwnAddress       = &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("circulars.own_address_unconfirmed")}
	errImpersonating    = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("circulars.not_while_impersonating")}
)

// Handler serves the circular mails of the management area.
type Handler struct {
	service      *Service
	editorUpload http.HandlerFunc // image upload of the editor (media.EditorUpload)
	render       *web.Renderer
	guard        auth.Guard
	log          *slog.Logger
	location     *time.Location // time zone of the planned times
}

// NewHandler creates the handler. editorUpload takes the images of the editor; location is the time zone
// the orga plans in.
func NewHandler(service *Service, editorUpload http.HandlerFunc, render *web.Renderer,
	guard auth.Guard, log *slog.Logger, location *time.Location) *Handler {
	return &Handler{service: service, editorUpload: editorUpload, render: render, guard: guard, log: log, location: location}
}

// Register registers the routes, all part of the management area (always with
// management.access): the list and a single circular mail are open to anyone who writes or
// sends; writing, previewing, deleting, recipient sources, groups and the test mail need
// circulars.manage, the image upload also media.upload; sending, planning and cancelling a
// planning need circulars.send.
func (h *Handler) Register(mux web.Router) {
	requireManagement := h.guard.RequireManagement
	canView := func(next http.HandlerFunc) http.HandlerFunc {
		return requireManagement(h.guard.RequireAny(next, PermManage, PermSend))
	}
	mux.HandleFunc("GET /management/circulars", canView(h.listCirculars))
	mux.HandleFunc("GET /management/circulars/new", requireManagement(h.showNewForm, PermManage))
	mux.HandleFunc("POST /management/circulars", requireManagement(h.createCircular, PermManage))
	mux.HandleFunc("POST "+editorPreviewURL, requireManagement(web.MarkdownPreview("body"), PermManage))
	mux.HandleFunc("POST "+editorUploadURL, requireManagement(h.editorUpload, PermManage, media.PermUpload))
	mux.HandleFunc("GET /management/circulars/{id}", canView(h.showCircular))
	mux.HandleFunc("POST /management/circulars/{id}", requireManagement(h.updateCircular, PermManage))
	mux.HandleFunc("DELETE /management/circulars/{id}", requireManagement(h.deleteCircular, PermManage))
	mux.HandleFunc("POST /management/circulars/{id}/test-mail", requireManagement(h.sendTestMail, PermManage))
	mux.HandleFunc("POST /management/circulars/{id}/sources", requireManagement(h.addSource, PermManage))
	mux.HandleFunc("DELETE /management/circulars/{id}/sources/{sourceID}", requireManagement(h.removeSource, PermManage))
	mux.HandleFunc("GET /management/circulars/{id}/send", requireManagement(h.showSendPage, PermSend))
	mux.HandleFunc("POST /management/circulars/{id}/send", requireManagement(h.sendCircular, PermSend))
	mux.HandleFunc("POST /management/circulars/{id}/unschedule", requireManagement(h.unscheduleCircular, PermSend))
	h.registerGroupRoutes(mux)
}

// ---------- List ----------

// listData feeds the list (fragment admin_circular_results).
type listData struct {
	Query     string
	Status    string
	Circulars []ListedCircular
	Total     int
	web.Pagination
	CanManage bool
}

// listCirculars (GET /management/circulars, circulars.manage or circulars.send) shows the
// circular mails with search and status filter; HTMX requests get only the result table.
func (h *Handler) listCirculars(w http.ResponseWriter, r *http.Request) {
	// 1. Read the filter from the URL; an unknown status shows everything
	page := web.PageNumber(r)
	filter := Filter{Query: r.FormValue("q"), Status: r.FormValue("status"), Limit: listPerPage, Offset: web.Offset(page, listPerPage)}
	if !isKnownStatus(filter.Status) {
		filter.Status = ""
	}

	// 2. Load
	circulars, total, err := h.service.List(r.Context(), filter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := listData{
		Query: filter.Query, Status: filter.Status, Circulars: circulars, Total: total,
		Pagination: web.NewPagination(page, total, listPerPage, func(pageNumber int) string {
			return web.ListURL(listPath, url.Values{"q": {filter.Query}, "status": {filter.Status}}, pageNumber)
		}),
		CanManage: auth.CurrentUserFrom(r.Context()).Can(PermManage),
	}

	// 3. With HTMX only the table
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_circular_results", data)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_circulars", messages.Text("circulars.management_title"), areaMenuItem, data)
}

// ---------- One circular mail ----------

// loadCircular loads the circular mail of the path; on errors the response is already written.
func (h *Handler) loadCircular(w http.ResponseWriter, r *http.Request) (CircularMail, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errCircularNotFound, h.service.Get)
}

// userErrors translates the errors of the service into the messages the pages answer with. A missing
// source, group, member or news post has a message of its own, so web.TranslateStoreError comes after it.
var userErrors = []struct {
	serviceError error
	userError    *web.UserError
}{
	{ErrNotEditable, errNotEditable},
	{ErrSourceNotFound, errSourceNotFound},
	{ErrSourceInvalid, errSourceInvalid},
	{ErrReferenceNotFound, errReferenceNotFound},
	{ErrTooManySources, errTooManySources},
	{ErrGroupNotFound, errGroupNotFound},
	{ErrTooManyGroups, errTooManyGroups},
	{ErrGroupFull, errGroupFull},
	{ErrMemberNotFound, errMemberNotFound},
	{ErrChangedMeanwhile, errChangedMeanwhile},
	{ErrSenderNotPermitted, errSenderNotPermitted},
	{ErrNobodyReachable, errNobodyReachable},
	{ErrTooManyRecipients, errTooManyRecipients},
	{ErrScheduleTime, errScheduleTime},
	{ErrNoSources, errNoSources},
	{ErrNotScheduled, errNotScheduled},
	{ErrNewsNotFound, errNewsNotFound},
	{ErrNewsIsDraft, errNewsIsDraft},
	{ErrNewsUnusable, errNewsUnusable},
	{ErrNewsNotScheduled, errNewsNotScheduled},
	{ErrImpersonating, errImpersonating},
	{ErrMailServerOff, errMailServerOff},
	{ErrPublicURLMissing, errNoPublicURL},
	{ErrOwnAddressUnconfirmed, errOwnAddress},
}

// fail answers an error of the service with the matching message.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	for _, translation := range userErrors {
		if errors.Is(err, translation.serviceError) {
			h.render.Fail(w, r, translation.userError)
			return
		}
	}
	h.render.Fail(w, r, web.TranslateStoreError(err, errCircularNotFound))
}

// showCircular (GET /management/circulars/{id}, circulars.manage or circulars.send) shows the
// editor of a draft to everyone who may write, otherwise the circular mail read-only – a
// planned one with its time, a sent one with its report.
func (h *Handler) showCircular(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	sources, err := h.loadSources(r, circular)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	canSend := circular.IsDraft() && currentUser.Can(PermSend)

	// 1. The editor for a draft and everyone who may write
	if circular.IsDraft() && currentUser.Can(PermManage) {
		data := h.newFormData(r, &circular, Input{Subject: circular.Subject, Body: circular.Body}, nil)
		data.Sources, data.CanSend = &sources, canSend
		data.TestMail = &testMailCard{CircularID: circular.ID, OwnEmail: currentUser.Email}
		h.render.ManagementPage(w, r, http.StatusOK, "management_circular_edit", circular.Subject, areaMenuItem, data)
		return
	}

	// 2. Read-only: a planned mail with what keeps it waiting, a sent one with what became of it
	view := viewData{CircularMail: circular, Sources: sources, CanSend: canSend}
	if circular.IsScheduled() {
		view.CanUnschedule = currentUser.Can(PermSend)
		if currentUser.Can(PermManage) {
			view.TestMail = &testMailCard{CircularID: circular.ID, OwnEmail: currentUser.Email}
		}
		if view.WaitingReason, err = h.service.LoadWaitingReason(r.Context(), circular, sources.Total); err != nil {
			h.render.Fail(w, r, err)
			return
		}
		if view.News, err = h.service.LoadSourceNews(r.Context(), currentUser, circular); err != nil {
			h.render.Fail(w, r, err)
			return
		}
	}
	if circular.IsSent() {
		report, err := h.service.LoadReport(r.Context(), circular.ID)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
		view.Report = &report
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_circular", circular.Subject, areaMenuItem, view)
}

// viewData feeds the read-only view (page management_circular).
type viewData struct {
	CircularMail
	Sources       sourcesData
	CanSend       bool          // draft and permission to send
	CanUnschedule bool          // planned mail and permission to send
	WaitingReason string        // planned mail: what keeps it from going out ("" = nothing known)
	TestMail      *testMailCard // planned mail and permission to write
	News          *SourceNews   // planned mail: the news post it was made from, if there is one
	Report        *Report       // only of a sent mail
}

// ---------- Helper functions ----------

// circularURL is the address of a circular mail (also the target in the usage record of the
// media library).
func circularURL(circularID int64) string { return fmt.Sprintf("%s/%d", listPath, circularID) }
