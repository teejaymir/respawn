// Profile completion: accounts created from a Keycloak login start without address and
// birth date. Until these are filled in, RequireCompleteProfile keeps the user on the
// completion page.

package account

import (
	"net/http"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// completeProfilePath is the page where users with an incomplete profile fill in the rest.
const completeProfilePath = "/account/complete"

// ---------- Middleware ----------

// RequireCompleteProfile sends logged-in users with an incomplete profile to the
// completion page, whatever they open – events and tournaments need the birth date, the
// orga needs the address. HTMX requests get HX-Redirect and 401 (like redirectToLogin),
// so the whole page changes. Exempt are the completion page itself, logout, ending an
// impersonation, the page behind a confirmation link and the technical routes (static files, favicon, health check, CSP
// reports, media), which have to work without a complete profile. It sits inside the session
// middleware (the user comes from the request context).
func RequireCompleteProfile(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		currentUser := auth.CurrentUserFrom(r.Context())
		if currentUser == nil || currentUser.Profile.IsComplete() || isExemptFromProfileCompletion(r) {
			next.ServeHTTP(w, r)
			return
		}
		if web.IsHTMX(r) {
			w.Header().Set("HX-Redirect", completeProfilePath)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, completeProfilePath, http.StatusSeeOther)
	})
}

// isExemptFromProfileCompletion reports whether a request may pass although the profile is incomplete.
func isExemptFromProfileCompletion(r *http.Request) bool {
	switch {
	case r.URL.Path == completeProfilePath && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		return true
	case r.Method == http.MethodPost && (r.URL.Path == "/logout" || r.URL.Path == "/impersonation/end"):
		return true
	case r.URL.Path == "/account/confirm-email" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		// The link in a confirmation mail must work for every account
		return true
	}
	for _, prefix := range []string{"/static/", "/media/"} {
		if strings.HasPrefix(r.URL.Path, prefix) {
			return true
		}
	}
	return r.URL.Path == "/healthz" || r.URL.Path == "/csp-report" || r.URL.Path == "/favicon.ico"
}

// ---------- Handlers ----------

// showCompleteProfile (GET /account/complete, login required) shows the form with the
// missing details. A user with a complete profile is sent to "Mein Konto".
func (h *Handler) showCompleteProfile(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.Profile.IsComplete() {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	h.renderCompleteProfile(w, r, http.StatusOK, profileForm{Values: currentUser.Profile, Errors: map[string]string{}})
}

// completeProfile (POST /account/complete, login required) saves the details. The stored
// e-mail address stays (it is the login). Errors show the form again with status 422
// (this is a plain form, not an HTMX fragment); success sets a flash and goes to the home page.
func (h *Handler) completeProfile(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if currentUser.Profile.IsComplete() {
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}

	// 1. Read, check and save the input
	form, err := h.saveProfile(r, currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if len(form.Errors) > 0 {
		h.renderCompleteProfile(w, r, http.StatusUnprocessableEntity, form)
		return
	}

	// 2. Done
	web.SetFlash(w, web.KindSuccess, messages.Text("account.profile_completed"))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// renderCompleteProfile shows the completion page with the given status.
func (h *Handler) renderCompleteProfile(w http.ResponseWriter, r *http.Request, status int, form profileForm) {
	h.render.Page(w, r, status, "account_complete", web.PageData{Title: messages.Text("account.complete_title"), Data: form})
}
