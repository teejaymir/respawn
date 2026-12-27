// Package home provides the home page: at the top the events that are running or
// still to come (internal/events), below the news feed (internal/news).
//
// The package has no data of its own – it only assembles the building blocks of the
// other areas. "Ältere News laden" loads more via /news.
package home

import (
	"context"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/events"
	"respawn/internal/news"
	"respawn/web"
)

// Handler serves the home page.
type Handler struct {
	loadEventCards LoadEventCards
	newsService    *news.Service
	render         *web.Renderer
}

// LoadEventCards returns the running and upcoming events currentUser (nil = not logged in) may see as cards.
type LoadEventCards func(ctx context.Context, currentUser *auth.CurrentUser) ([]events.Card, error)

// NewHandler creates the handler.
func NewHandler(loadEventCards LoadEventCards, newsService *news.Service, render *web.Renderer) *Handler {
	return &Handler{loadEventCards: loadEventCards, newsService: newsService, render: render}
}

// Register registers the home page. "{$}" matches only "/" itself, not all
// paths below it.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /{$}", h.showHomePage)
}

// homePageData feeds the home page.
type homePageData struct {
	EventCards []events.Card // running and upcoming events; empty = section is omitted
	FeedPage   news.FeedPage // first page of the news feed
}

// showHomePage (GET /, public) shows running and upcoming events and the
// latest news.
func (h *Handler) showHomePage(w http.ResponseWriter, r *http.Request) {
	eventCards, err := h.loadEventCards(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	feedPage, err := h.newsService.LoadFeedPage(r.Context(), 1)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "home", web.PageData{MenuItem: "home",
		Data: homePageData{EventCards: eventCards, FeedPage: feedPage}})
}
