// HTTP: public news pages and routes; the administration in the management area is in admin.go.

package news

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// errPostNotFound is the message when a news post does not (any more) exist or is
// not visible to the caller.
var errPostNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("news.not_found")}

// Routes of the Markdown editor: live preview and image upload.
const (
	editorPreviewURL = "/management/news/preview"
	editorUploadURL  = "/management/news/upload"
)

// Handler serves the public news pages and the administration.
type Handler struct {
	service         *Service
	revisionHandler *revisions.Handler // version list, comparison and restore (revisions.go)
	editorUpload    http.HandlerFunc   // image upload of the editor (media.EditorUpload)
	render          *web.Renderer
	guard           auth.Guard
	log             *slog.Logger
	location        *time.Location // time zone for scheduled publications
}

// NewHandler creates the handler. revisionHandler shows and restores the versions, editorUpload takes the
// images of the editor, location is used to enter scheduled publications in local time.
func NewHandler(service *Service, revisionHandler *revisions.Handler, editorUpload http.HandlerFunc,
	render *web.Renderer, guard auth.Guard, log *slog.Logger, location *time.Location) *Handler {
	return &Handler{service: service, revisionHandler: revisionHandler, editorUpload: editorUpload,
		render: render, guard: guard, log: log, location: location}
}

// Register registers the routes. Reading is public (only published news).
// The administration is part of the management area (always with management.access):
// the list is open to anyone with any news permission; creating, editing and deleting
// require the respective permission. Preview and image upload of the editor need
// news.create or news.edit, the upload also media.upload.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /news", h.showOverview)
	mux.HandleFunc("GET /news/{id}", h.showPost)

	requireManagement := h.guard.RequireManagement
	mux.HandleFunc("GET /management/news", requireManagement(h.guard.RequireAny(h.listPosts, PermCreate, PermEdit, PermDelete)))
	mux.HandleFunc("GET /management/news/new", requireManagement(h.showNewForm, PermCreate))
	mux.HandleFunc("POST /management/news", requireManagement(h.createPost, PermCreate))
	mux.HandleFunc("POST "+editorPreviewURL, requireManagement(h.guard.RequireAny(web.MarkdownPreview("body"), PermCreate, PermEdit)))
	mux.HandleFunc("POST "+editorUploadURL, requireManagement(h.guard.RequireAny(h.editorUpload, PermCreate, PermEdit), media.PermUpload))
	mux.HandleFunc("GET /management/news/{id}", requireManagement(h.showEditForm, PermEdit))
	mux.HandleFunc("POST /management/news/{id}", requireManagement(h.updatePost, PermEdit))
	mux.HandleFunc("DELETE /management/news/{id}", requireManagement(h.deletePost, PermDelete))
	h.mountRevisions(mux) // /management/news/{id}/versions… (revisions.go)
}

// ---------- Public ----------

// showOverview (GET /news) shows the published news. With ?page=N and HTMX
// it returns only the next entries for the button "Ältere News laden" –
// also for the feed on the home page (internal/home).
func (h *Handler) showOverview(w http.ResponseWriter, r *http.Request) {
	page := web.PageNumber(r)
	feedPage, err := h.service.LoadFeedPage(r.Context(), page)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// "Ältere News laden" via HTMX: return only the further entries
	if web.IsPartial(r) && page > 1 {
		h.render.Partial(w, http.StatusOK, "news_feed_page", feedPage)
		return
	}
	h.render.Page(w, r, http.StatusOK, "news_index", web.PageData{Title: messages.Text("news.page_title"), MenuItem: "news", Data: feedPage})
}

// showPost (GET /news/{id}) shows a news post. Drafts and scheduled posts are seen only by
// the editorial team (as a preview) – everyone else gets 404 instead of 403, so that
// not even their existence is revealed.
func (h *Handler) showPost(w http.ResponseWriter, r *http.Request) {
	post, found := web.LoadByPathID(h.render, w, r, "id", errPostNotFound, func(ctx context.Context, postID int64) (Post, error) {
		return h.service.GetVisible(ctx, auth.CurrentUserFrom(ctx), postID)
	})
	if !found {
		return
	}
	h.render.Page(w, r, http.StatusOK, "news_show", web.PageData{Title: post.Title, MenuItem: "news", Data: post})
}
