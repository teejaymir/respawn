// HTTP: "Als Rundmail senden" in the news editor – the card below the editor and the draft it
// makes from a published or scheduled news post.

package circulars

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// Messages of errors of making a circular mail from a news post.
var (
	errNewsNotFound     = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.news_not_found")}
	errNewsIsDraft      = &web.UserError{Message: messages.Text("circulars.news_is_draft")}
	errNewsUnusable     = &web.UserError{Message: messages.Text("circulars.news_unusable")}
	errNewsNotScheduled = &web.UserError{Message: messages.Text("circulars.news_not_scheduled")}
)

// RegisterNewsRoutes registers the routes of the card in the news editor: GET returns the card
// (the editor reloads it after saving), POST makes the draft. Both need circulars.manage and
// newsPermission, the permission of the news editor – whoever has it may read a news post before
// it is published.
func (h *Handler) RegisterNewsRoutes(mux web.Router, newsPermission auth.Permission) {
	requireManagement := h.guard.RequireManagement
	mux.HandleFunc("GET /management/news/{id}/circular", requireManagement(h.showNewsCard, PermManage, newsPermission))
	mux.HandleFunc("POST /management/news/{id}/circular", requireManagement(h.createFromNews, PermManage, newsPermission))
}

// showNewsCard (GET /management/news/{id}/circular) returns the card "Rundmail" of the news
// editor as it fits the saved state of the news post (empty for a draft). 404 for an unknown
// news post.
func (h *Handler) showNewsCard(w http.ResponseWriter, r *http.Request) {
	post, found := web.LoadByPathID(h.render, w, r, "id", errNewsNotFound, h.service.GetNews)
	if !found {
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_news_circular_card", post)
}

// createFromNews (POST /management/news/{id}/circular) makes a draft from the saved news post
// and opens it. 404 for an unknown news post, 422 for a draft.
func (h *Handler) createFromNews(w http.ResponseWriter, r *http.Request) {
	newsID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errNewsNotFound)
		return
	}
	circular, err := h.service.CreateFromNews(r.Context(), auth.CurrentUserFrom(r.Context()), newsID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("circulars.created_from_news"))
	web.Redirect(w, r, circularURL(circular.ID))
}
