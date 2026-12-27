// The public routes of the server card's images (server_card.go).

package discord

import (
	"net/http"
	"strconv"

	"respawn/web"
)

// ServerCardHandler serves the downloaded icon and banner of the server card. The routes are
// public (the card is) but answer only for the image of the card that is shown right now: the
// hash in the address must be the current one, so nothing else can be fetched through them.
type ServerCardHandler struct {
	service *Service
}

// NewServerCardHandler creates the handler.
func NewServerCardHandler(service *Service) *ServerCardHandler {
	return &ServerCardHandler{service: service}
}

// Register registers GET /discord/server-icon/{hash} and GET /discord/server-banner/{hash}.
// The banner route only answers while the banner is what the card shows at the top (as
// serverCardHeader decides): in the logo modes the banner is held in memory but not shown, and
// so it is not handed out either.
func (h *ServerCardHandler) Register(mux web.Router) {
	mux.HandleFunc("GET "+serverIconRoute+"{hash}", func(w http.ResponseWriter, r *http.Request) {
		h.serveImage(w, r, func(snapshot *serverCardSnapshot) (string, []byte) { return snapshot.iconHash, snapshot.iconPNG })
	})
	mux.HandleFunc("GET "+serverBannerRoute+"{hash}", func(w http.ResponseWriter, r *http.Request) {
		h.serveImage(w, r, func(snapshot *serverCardSnapshot) (string, []byte) {
			if header, _ := h.service.serverCardHeader(snapshot); header != web.DiscordCardHeaderBanner {
				return "", nil
			}
			return snapshot.bannerHash, snapshot.bannerPNG
		})
	})
}

// serveImage answers with the PNG that imageOf picks from the shown card when the requested
// hash is its hash; otherwise 404 (no card shown, other hash, no image). The hash is part of
// the address, so the answer never changes and browsers may keep it for a year.
func (h *ServerCardHandler) serveImage(w http.ResponseWriter, r *http.Request,
	imageOf func(snapshot *serverCardSnapshot) (hash string, png []byte)) {
	snapshot := h.service.shownServerCard()
	if snapshot == nil {
		http.NotFound(w, r)
		return
	}
	hash, png := imageOf(snapshot)
	if png == nil || hash == "" || r.PathValue("hash") != hash {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(png)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(png)
}
