// Package webapp makes Respawn installable as an app on a phone: the web app manifest, the icons in
// the sizes the browsers ask for, the service worker and the offline page. The app itself is the
// site – its start page is "Meine LAN" (internal/dashboard), which shows only what concerns the
// visitor.
//
// All routes are public and read-only, and none of them shows anything personal: the manifest and
// the icons come from the page title, the favicon and the colour of the built-in look
// (internal/site, internal/media, internal/theme), the service worker is a static file, and the
// offline page is the same for everybody (the service worker stores it without cookies).
//
// Installing needs HTTPS (or localhost): browsers register service workers only on secure
// connections. On plain HTTP, as in many LANs, everything here still answers, but nothing is
// installed; docs/betrieb/https.md explains the set-up.
package webapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"respawn/internal/detach"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/site"
	"respawn/internal/theme"
	"respawn/web"
)

// ---------- Addresses and sizes ----------

const (
	// manifestURL, serviceWorkerURL and offlineURL are fixed addresses: the service worker must
	// live at the root to control the whole site, and the browser looks up the offline page by the
	// address the worker stores it under (web/static/js/service-worker.js).
	manifestURL      = "/manifest.webmanifest"
	serviceWorkerURL = "/sw.js"
	offlineURL       = "/offline"
	iconURLPrefix    = "/app-icon/"

	// startURL is the page the installed app opens: the personal page "Meine LAN".
	startURL = "/dashboard"

	// maxShortNameRunes: the name below the icon on a home screen is cut off after about this many
	// characters, so the manifest gives a short form of its own.
	maxShortNameRunes = 12

	// defaultIconFile is the icon used while no favicon is set (web/static, 512 px, the circular arrow).
	defaultIconFile = "app-icon.png"
)

// iconSizes are the edge lengths (pixels) /app-icon/{size} answers for; every other size is a 404, so
// the route cannot be made to render arbitrary images. 180 is the Apple home screen icon, 192 and 512
// are the two sizes a browser wants in the manifest.
var iconSizes = []int{180, 192, 512}

// ---------- Handler ----------

// Handler serves the manifest, the icons, the service worker and the offline page.
type Handler struct {
	settings *site.Settings
	// squarePNG reads and scales the favicon (media.Library.SquarePNG)
	squarePNG func(ctx context.Context, mediaID string, edgeLength int) ([]byte, error)
	render    *web.Renderer
	log       *slog.Logger
	icons     iconCache
}

// NewHandler creates the handler. settings gives the page title and the favicon, library the
// favicon file; render draws the offline page.
func NewHandler(settings *site.Settings, library *media.Library, render *web.Renderer, log *slog.Logger) *Handler {
	return &Handler{settings: settings, squarePNG: library.SquarePNG, render: render, log: log}
}

// Register registers the four public routes.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET "+manifestURL, h.showManifest)
	mux.HandleFunc("GET "+iconURLPrefix+"{size}", h.showIcon)
	mux.Handle("GET "+serviceWorkerURL, web.StaticFileHandler("js/service-worker.js"))
	mux.HandleFunc("GET "+offlineURL, h.showOfflinePage)
}

// IsAssetPath reports whether a request path belongs to the files of the installed app that need
// neither a session nor a line in the request log (like /static/): the browser fetches them in the
// background, they are the same for everybody and the service worker asks for the worker file
// regularly.
func IsAssetPath(requestPath string) bool {
	isIcon := strings.HasPrefix(requestPath, iconURLPrefix) && len(requestPath) > len(iconURLPrefix)
	return requestPath == serviceWorkerURL || requestPath == manifestURL || isIcon
}

// ---------- Manifest ----------

// manifest is the web app manifest (https://www.w3.org/TR/appmanifest/) in the fields Respawn sets.
type manifest struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ShortName       string         `json:"short_name"`
	Language        string         `json:"lang"`
	StartURL        string         `json:"start_url"`
	Scope           string         `json:"scope"`
	Display         string         `json:"display"`
	BackgroundColor string         `json:"background_color"`
	ThemeColor      string         `json:"theme_color"`
	Icons           []manifestIcon `json:"icons"`
}

// manifestIcon is one icon of the manifest.
type manifestIcon struct {
	Source string `json:"src"`
	Sizes  string `json:"sizes"`
	Type   string `json:"type"`
}

// buildManifest puts the manifest together from the page title and the colour of the page
// background. Icons carry no "maskable" purpose: the favicon has no safety margin and a launcher
// that crops it into a circle would cut it.
func buildManifest(siteTitle, backgroundColor string) manifest {
	return manifest{
		ID:              "/",
		Name:            siteTitle,
		ShortName:       web.TruncateRunes(siteTitle, maxShortNameRunes),
		Language:        "de",
		StartURL:        startURL,
		Scope:           "/",
		Display:         "standalone",
		BackgroundColor: backgroundColor,
		ThemeColor:      backgroundColor,
		Icons: []manifestIcon{
			{Source: iconURLPrefix + "192", Sizes: "192x192", Type: "image/png"},
			{Source: iconURLPrefix + "512", Sizes: "512x512", Type: "image/png"},
		},
	}
}

// showManifest (GET /manifest.webmanifest, public) answers the manifest. It is not cached without
// asking ("no-cache"), so a new page title reaches the next installation at once.
func (h *Handler) showManifest(w http.ResponseWriter, r *http.Request) {
	body, err := json.Marshal(buildManifest(h.settings.SiteTitle(), theme.BuiltInDarkBackgroundColor))
	if err != nil {
		h.log.Error("encoding web app manifest", "err", err)
		http.Error(w, messages.Text("common.internal_error"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(body)
}

// ---------- Icons ----------

// renderedIcon is an icon in one size, ready to be sent.
type renderedIcon struct {
	png       []byte
	entityTag string
}

// iconCache keeps the rendered icons of the active favicon in memory (scaling a 512 px image takes
// a moment, and phones ask for several sizes at once). It holds one favicon at a time: a different
// favicon empties it.
type iconCache struct {
	mutex   sync.Mutex
	mediaID string // favicon the icons were made from; "" = the default icon
	icons   map[int]renderedIcon
}

// get returns the cached icon of a favicon in a size.
func (cache *iconCache) get(mediaID string, edgeLength int) (renderedIcon, bool) {
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	if cache.mediaID != mediaID {
		return renderedIcon{}, false
	}
	icon, isCached := cache.icons[edgeLength]
	return icon, isCached
}

// put stores an icon; one of another favicon replaces everything stored before.
func (cache *iconCache) put(mediaID string, edgeLength int, icon renderedIcon) {
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	if cache.mediaID != mediaID || cache.icons == nil {
		cache.mediaID, cache.icons = mediaID, map[int]renderedIcon{}
	}
	cache.icons[edgeLength] = icon
}

// showIcon (GET /app-icon/{size}, public) answers the icon of the app as PNG: the chosen favicon
// (Admin → Darstellung) or, without one, the circular arrow, scaled to the size. Only the sizes in
// iconSizes exist. Revalidated with an ETag on every use, so a new favicon shows up at once.
func (h *Handler) showIcon(w http.ResponseWriter, r *http.Request) {
	// 1. Only the known sizes
	edgeLength, err := strconv.Atoi(r.PathValue("size"))
	if err != nil || !slices.Contains(iconSizes, edgeLength) {
		http.NotFound(w, r)
		return
	}

	// 2. Cached or render now
	icon, err := h.loadIcon(r.Context(), h.settings.Favicon().MediaID, edgeLength)
	if err != nil {
		h.log.Error("rendering app icon", "size", edgeLength, "err", err)
		http.Error(w, messages.Text("common.internal_error"), http.StatusInternalServerError)
		return
	}

	// 3. Send (ServeContent answers If-None-Match with 304)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", icon.entityTag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(icon.png))
}

// loadIcon returns the icon from the cache or renders it. Only a lasting result is kept (renderIcon).
func (h *Handler) loadIcon(ctx context.Context, mediaID string, edgeLength int) (renderedIcon, error) {
	if icon, isCached := h.icons.get(mediaID, edgeLength); isCached {
		return icon, nil
	}
	icon, isLasting, err := h.renderIcon(ctx, mediaID, edgeLength)
	if err == nil && isLasting {
		h.icons.put(mediaID, edgeLength, icon)
	}
	return icon, err
}

// renderTimeout ends the reading and scaling of a favicon that hangs.
const renderTimeout = 30 * time.Second

// renderIcon scales the favicon with the ID (the default icon for "") to a square PNG. A favicon
// that cannot be read is logged and replaced by the default icon, so the app still has an
// icon after a lost file. isLasting is false if that may be over with the next request (the database did not
// answer): then the default icon must not stay in the cache. For the same reason the end of ctx, a phone
// that gave up waiting, does not stop the rendering.
func (h *Handler) renderIcon(ctx context.Context, mediaID string, edgeLength int) (icon renderedIcon, isLasting bool, err error) {
	isLasting = true
	if mediaID != "" {
		renderContext, cancel := detach.FromRequest(ctx, renderTimeout)
		defer cancel()
		pngData, err := h.squarePNG(renderContext, mediaID, edgeLength)
		if err == nil {
			return newRenderedIcon(pngData), true, nil
		}
		isLasting = errors.Is(err, media.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
		h.log.Warn("favicon not readable, using the default icon", "id", mediaID, "err", err)
	}
	defaultIcon, err := web.StaticFileContent(defaultIconFile)
	if err != nil {
		return renderedIcon{}, false, err
	}
	pngData, err := media.ScaleToSquarePNG(defaultIcon, edgeLength)
	if err != nil {
		return renderedIcon{}, false, err
	}
	return newRenderedIcon(pngData), isLasting, nil
}

// newRenderedIcon adds the ETag (a hash of the picture) to PNG data.
func newRenderedIcon(pngData []byte) renderedIcon {
	digest := sha256.Sum256(pngData)
	return renderedIcon{png: pngData, entityTag: `"` + hex.EncodeToString(digest[:16]) + `"`}
}

// ---------- Offline page ----------

// showOfflinePage (GET /offline, public) shows the page the service worker displays when the server
// cannot be reached. It reads no data, so it is the same for everybody; the worker fetches it
// without cookies and keeps it.
func (h *Handler) showOfflinePage(w http.ResponseWriter, r *http.Request) {
	h.render.Page(w, r, http.StatusOK, "offline", web.PageData{Title: messages.Text("webapp.offline_page_title")})
}
