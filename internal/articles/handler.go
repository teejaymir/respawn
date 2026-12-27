// HTTP: public article pages and routes; the administration in the admin area is in admin.go.

package articles

import (
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// errArticleNotFound is the message when an article does not (any more) exist.
var errArticleNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("articles.not_found")}

// Handler serves the public article pages and the administration.
type Handler struct {
	service         *Service
	revisionHandler *revisions.Handler // version list, comparison and restore (revisions.go)
	render          *web.Renderer
	guard           auth.Guard
}

// NewHandler creates the handler; revisionHandler shows and restores the versions.
func NewHandler(service *Service, revisionHandler *revisions.Handler, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, revisionHandler: revisionHandler, render: render, guard: guard}
}

// Register registers the routes. Reading is public (only published
// articles); administration requires admin.access plus articles.edit or articles.delete.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /info", h.showOverview)
	mux.HandleFunc("GET /articles/{slug}", h.showArticle)

	requireAdmin := h.guard.RequireAdmin
	mux.HandleFunc("GET /admin/articles", requireAdmin(h.listArticles, PermEdit))
	mux.HandleFunc("GET /admin/articles/new", requireAdmin(h.showNewForm, PermEdit))
	mux.HandleFunc("POST /admin/articles", requireAdmin(h.createArticle, PermEdit))
	mux.HandleFunc("POST /admin/articles/preview", requireAdmin(web.MarkdownPreview("body"), PermEdit))
	mux.HandleFunc("POST /admin/articles/order", requireAdmin(h.saveOrder, PermEdit))
	mux.HandleFunc("GET /admin/articles/{id}", requireAdmin(h.showEditForm, PermEdit))
	mux.HandleFunc("POST /admin/articles/{id}", requireAdmin(h.updateArticle, PermEdit))
	mux.HandleFunc("DELETE /admin/articles/{id}", requireAdmin(h.deleteArticle, PermDelete))
	mux.HandleFunc("POST /admin/articles/{id}/move", requireAdmin(h.moveArticle, PermEdit))
	h.mountRevisions(mux) // /admin/articles/{id}/versions… (revisions.go)
}

// ---------- Public ----------

// showOverview (GET /info) lists all published articles – regardless of
// whether they are linked in the menu or footer. Target of the main menu item "Infos".
func (h *Handler) showOverview(w http.ResponseWriter, r *http.Request) {
	publishedArticles, err := h.service.ListPublished(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "article_index", web.PageData{Title: messages.Text("articles.info_title"), MenuItem: "info", Data: publishedArticles})
}

// articlePageData feeds the public article page.
type articlePageData struct {
	Article Article
	CanEdit bool
}

// showArticle (GET /articles/{slug}) shows a published article. Those who may
// edit articles also see drafts (with a note) – everyone else
// gets 404.
func (h *Handler) showArticle(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	article, err := h.service.GetVisible(r.Context(), currentUser, r.PathValue("slug"))
	if errors.Is(err, ErrNotFound) {
		h.render.Error(w, r, http.StatusNotFound, messages.Text("common.page_not_found"))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	// Published articles belong to "Infos" (menu item highlighted)
	menuItem := ""
	if article.IsPublished {
		menuItem = "info"
	}
	h.render.Page(w, r, http.StatusOK, "article_show", web.PageData{
		Title: article.Title, MenuItem: menuItem, Data: articlePageData{Article: article, CanEdit: currentUser.Can(PermEdit)},
	})
}
