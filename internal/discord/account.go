// Linking under Mein Konto: "Mit Discord verknüpfen" (OAuth2 with the scopes identify and
// guilds.join), the way back from Discord, unlinking and unlinking another member's account in
// the user management. Which messages a member wants is a notification preference
// (internal/notifications, block "Benachrichtigungen" of internal/account), not part of the link.
//
// The flow: POST /account/discord/connect stores a random state in a short-lived cookie and
// sends the browser to Discord; Discord sends it back to GET /account/discord/callback with
// a code and the same state. Only when the state matches the cookie (and the cookie belongs
// to the logged-in account) is the code exchanged for the member's access token, which is
// used right away – who is it, put them on the server – and then forgotten. The cookie and the
// answers are here, the steps (StartLinking, LinkAccount) in service_linking.go, the rules of the state in links.go.

package discord

import (
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// accountURL is the page every linking route returns to (a fixed path – never taken from
// the request).
const accountURL = "/account"

// State cookie of the OAuth2 flow: valid for 10 minutes, only sent to the linking routes.
const (
	stateCookieName   = "respawn_discord_state"
	stateCookiePath   = "/account/discord"
	stateCookieMaxAge = 600 // seconds
)

// errLinkState answers a way back that does not belong to a flow this account started in this browser.
var errLinkState = &web.UserError{Status: http.StatusBadRequest, Message: messages.Text("discord.link_state_invalid")}

// LinkHandler serves the linking routes under Mein Konto and unlinking in the user
// management.
type LinkHandler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
	// useSecureCookies (APP_COOKIE_SECURE) gives the state cookie the Secure flag.
	useSecureCookies bool
}

// NewLinkHandler creates the handler.
func NewLinkHandler(service *Service, render *web.Renderer, guard auth.Guard, useSecureCookies bool) *LinkHandler {
	return &LinkHandler{service: service, render: render, guard: guard, useSecureCookies: useSecureCookies}
}

// Register registers the routes: the own link for every logged-in account, unlinking
// another account with admin.access and discord.manage.
func (h *LinkHandler) Register(mux web.Router) {
	mux.HandleFunc("POST /account/discord/connect", h.guard.RequireLogin(h.connect))
	mux.HandleFunc("GET /account/discord/callback", h.guard.RequireLogin(h.callback))
	mux.HandleFunc("POST /account/discord/unlink", h.guard.RequireLogin(h.unlinkOwn))
	mux.HandleFunc("POST /admin/users/{id}/discord/unlink", h.guard.RequireAdmin(h.unlinkMember, PermManage))
}

// ---------- State cookie ----------

// setStateCookie stores the state for the way back (HttpOnly, SameSite=Lax so that it
// comes along on Discord's top-level redirect back to Respawn, only for /account/discord).
func (h *LinkHandler) setStateCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: stateCookieName, Value: value, Path: stateCookiePath, MaxAge: maxAge,
		HttpOnly: true, Secure: h.useSecureCookies, SameSite: http.SameSiteLaxMode,
	})
}

// ---------- Linking ----------

// connect (POST /account/discord/connect, logged in) starts linking: it stores a fresh state
// in the cookie and redirects to Discord's authorize page (303; with HTMX via HX-Redirect,
// which the browser follows as a full navigation). Connection off: 404; impersonation: 403
// (Service.StartLinking).
func (h *LinkHandler) connect(w http.ResponseWriter, r *http.Request) {
	stateCookieValue, authorizeURL, err := h.service.StartLinking(auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.setStateCookie(w, stateCookieValue, stateCookieMaxAge)
	web.Redirect(w, r, authorizeURL)
}

// callback (GET /account/discord/callback?code=…&state=…, logged in) is the way back from
// Discord. It changes data although it is a GET – the documented exception from "GET
// changes nothing": OAuth2 prescribes a GET redirect back. The state cookie takes over the
// CSRF protection: it is random, bound to the account, valid once (deleted right away) and
// for 10 minutes.
//
// Impersonation: 403. Missing or foreign cookie, wrong state, missing code: 400 and nothing
// stored. Cancelled on Discord (parameter error): flash and back to /account. Discord account
// already linked with another account: 409. Discord unreachable: 503. Otherwise the link is
// saved, the member is put on the server (a failure keeps the link and shows a warning), and
// the browser goes back to /account with a flash (Service.LinkAccount).
func (h *LinkHandler) callback(w http.ResponseWriter, r *http.Request) {
	// 1. During an impersonation nothing happens at all, the state cookie stays as it is. A connection that
	//    is off is only reported in step 4: cancelling goes back to the page in any case
	currentUser := auth.CurrentUserFrom(r.Context())
	refusal := h.service.CheckLinking(currentUser)
	if errors.Is(refusal, errLinkingLocked) {
		h.render.Fail(w, r, refusal)
		return
	}

	// 2. Read the state cookie and delete it at once: a state works only one time
	var cookieValue string
	if cookie, err := r.Cookie(stateCookieName); err == nil {
		cookieValue = cookie.Value
		h.setStateCookie(w, "", -1)
	}
	query := r.URL.Query()

	// 3. Cancelled on Discord ("Abbrechen" gives error=access_denied): nothing to store, so
	//    no state check is needed for this harmless redirect to a fixed path
	if query.Get("error") != "" {
		web.SetFlash(w, web.KindInfo, messages.Text("discord.link_cancelled"))
		http.Redirect(w, r, accountURL, http.StatusSeeOther)
		return
	}

	// 4. Only a complete connection and a matching state go on
	if refusal != nil {
		h.render.Fail(w, r, refusal)
		return
	}
	code := query.Get("code")
	if !isValidState(cookieValue, currentUser.ID, query.Get("state")) || code == "" {
		h.render.Fail(w, r, errLinkState)
		return
	}

	// 5. Link and back to the account page
	isGuildMember, err := h.service.LinkAccount(r.Context(), currentUser, code)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if isGuildMember {
		web.SetFlash(w, web.KindSuccess, messages.Text("discord.linked"))
	} else {
		web.SetFlash(w, web.KindError, messages.Text("discord.linked_without_guild"))
	}
	http.Redirect(w, r, accountURL, http.StatusSeeOther)
}

// ---------- Unlinking ----------

// unlinkOwn (POST /account/discord/unlink, logged in) removes the own link. Impersonation:
// 403; no link: 404. Success: flash and redirect to /account (with HTMX via HX-Redirect).
func (h *LinkHandler) unlinkOwn(w http.ResponseWriter, r *http.Request) {
	if err := h.service.UnlinkOwn(r.Context(), auth.CurrentUserFrom(r.Context())); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("discord.unlinked"))
	web.Redirect(w, r, accountURL)
}

// unlinkMember (POST /admin/users/{id}/discord/unlink, admin.access + discord.manage) removes
// the link of any account. Unknown account or no link: 404. Success: flash and redirect to
// the account in the user management (with HTMX via HX-Redirect).
func (h *LinkHandler) unlinkMember(w http.ResponseWriter, r *http.Request) {
	userID, isValidID := web.PathID(r, "id")
	if !isValidID {
		h.render.Fail(w, r, errLinkUserNotFound)
		return
	}
	if err := h.service.UnlinkMember(r.Context(), auth.CurrentUserFrom(r.Context()), userID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("discord.member_unlinked"))
	web.Redirect(w, r, fmt.Sprintf("/admin/users/%d", userID))
}
