// Messages to the user: flash (after a redirect on the next page)
// and toast (after an HTMX request, shown by app.js).

package web

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"unicode/utf16"
)

// Message kinds for flash and toast; they correspond to the CSS classes .toast--<kind>.
const (
	KindSuccess = "success"
	KindError   = "error"
	KindInfo    = "info"
)

const flashCookieName = "respawn_flash"

// useSecureCookies is set by NewRenderer from Options.UseSecureCookies: the flash
// cookie gets the Secure flag like the session cookie (APP_COOKIE_SECURE).
var useSecureCookies atomic.Bool

// Flash is a one-time message that appears on the next page after a redirect.
type Flash struct {
	Kind    string
	Message string
}

// SetFlash remembers a message for the next fully rendered page
// (e.g. after a redirect).
func SetFlash(w http.ResponseWriter, kind, message string) {
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    base64.RawURLEncoding.EncodeToString([]byte(kind + "\n" + message)),
		Path:     "/",
		MaxAge:   60,
		HttpOnly: true,
		Secure:   useSecureCookies.Load(),
		SameSite: http.SameSiteLaxMode,
	})
}

// popFlash reads the remembered message and deletes the cookie immediately so that it
// is shown only once. Unknown kinds become "info", so that no arbitrary CSS
// classes get into the HTML.
func popFlash(w http.ResponseWriter, r *http.Request) *Flash {
	cookie, err := r.Cookie(flashCookieName)
	if err != nil {
		return nil
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookieName, Path: "/", MaxAge: -1, Secure: useSecureCookies.Load()})

	decoded, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return nil
	}
	kind, message, hasMessage := strings.Cut(string(decoded), "\n")
	if !hasMessage || message == "" {
		return nil
	}
	switch kind {
	case KindSuccess, KindError, KindInfo:
	default:
		kind = KindInfo
	}
	return &Flash{Kind: kind, Message: message}
}

// Toast lets app.js show a message after an HTMX response.
func Toast(w http.ResponseWriter, kind, message string) {
	Trigger(w, "toast", map[string]string{"kind": kind, "message": message})
}

// Trigger lets HTMX trigger an event in the browser after the response
// (header HX-Trigger), to which other elements can react – e.g.
// hx-trigger="gallery-changed from:body". Several calls (also Toast) are
// merged instead of overwriting each other. Must happen before WriteHeader.
func Trigger(w http.ResponseWriter, event string, detail any) {
	events := map[string]any{}
	if existing := w.Header().Get("HX-Trigger"); existing != "" {
		_ = json.Unmarshal([]byte(existing), &events)
	}
	events[event] = detail
	encoded, err := json.Marshal(events)
	if err != nil {
		return
	}
	w.Header().Set("HX-Trigger", asciiJSON(encoded))
}

// asciiJSON masks non-ASCII characters, since HTTP headers would otherwise be
// interpreted as Latin-1 and umlauts would break.
func asciiJSON(encoded []byte) string {
	var builder strings.Builder
	for _, character := range string(encoded) {
		switch {
		case character < 0x80:
			builder.WriteRune(character)
		case character > 0xFFFF:
			high, low := utf16.EncodeRune(character)
			fmt.Fprintf(&builder, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&builder, `\u%04x`, character)
		}
	}
	return builder.String()
}
