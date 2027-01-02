// Sessions (cookie ↔ database), session middleware and guard for routes.

package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"respawn/internal/clientip"
	"respawn/internal/textcheck"
)

// sessionCookieName is the cookie name, sessionLifetime the validity of a login, maxUserAgentLength how many
// characters of the browser's name the session keeps.
const (
	sessionCookieName  = "respawn_session"
	sessionLifetime    = 30 * 24 * time.Hour
	maxUserAgentLength = 255
)

// currentUserKey is the private key under which the user lies in the request context.
type currentUserKey struct{}

// CurrentUserFrom returns the logged-in user of the request, or nil.
func CurrentUserFrom(ctx context.Context) *CurrentUser {
	currentUser, _ := ctx.Value(currentUserKey{}).(*CurrentUser)
	return currentUser
}

// Sessions manages logins: set, check and end the cookie.
type Sessions struct {
	store            *Store
	useSecureCookies bool
	log              *slog.Logger
}

// NewSessions; useSecureCookies: send the cookie only over HTTPS (APP_COOKIE_SECURE).
func NewSessions(store *Store, useSecureCookies bool, log *slog.Logger) *Sessions {
	return &Sessions{store: store, useSecureCookies: useSecureCookies, log: log}
}

// hashSessionToken: the database only holds the SHA-256 hash of the cookie token.
// Anyone who reads the DB cannot log in as someone else with it.
func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Login starts a new session (always with a fresh token) and sets the cookie. A session
// the browser still holds is deleted first: the new cookie replaces it, so nobody could use
// it any more, but it would stay valid in the database and in the session list for 30 days.
// proof is that of the password somebody has logged in with, waived for the first session of a new account; secondFactor
// says how the second factor was proven at this login; a code is used up with the session.
// ErrNotFound if the account may not log in any more, ErrSecondFactorChanged if it takes another second factor by now, see CreateSession.
func (sessions *Sessions) Login(w http.ResponseWriter, r *http.Request, userID int64, proof PasswordProof, secondFactor SecondFactorProof) error {
	ctx := r.Context()
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		if err := sessions.store.DeleteSession(ctx, hashSessionToken(cookie.Value)); err != nil {
			sessions.log.Warn("deleting the replaced session", "err", err)
		}
	}
	// Use the opportunity to clean up expired sessions
	if err := sessions.store.DeleteExpiredSessions(ctx); err != nil {
		sessions.log.Warn("deleting expired sessions", "err", err)
	}

	// New random token (128 bit) – never reuse an old one (session fixation)
	token := rand.Text()
	expiresAt := time.Now().Add(sessionLifetime)
	// The browser sends what it likes: broken UTF-8, or half a character after a cut by bytes, would end the
	// login in a database error
	userAgent := textcheck.Truncate(textcheck.MakeStorable(r.UserAgent()), maxUserAgentLength)
	// The address is for the session list; behind a reverse proxy it is the proxy's, unless the
	// proxy is named in APP_TRUSTED_PROXIES (see clientip)
	if err := sessions.store.CreateSession(ctx, hashSessionToken(token), userID, proof, secondFactor, expiresAt, userAgent, clientip.From(r)); err != nil {
		return err
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   sessions.useSecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// Logout deletes the current session in the database and the cookie in the browser.
func (sessions *Sessions) Logout(w http.ResponseWriter, r *http.Request) {
	if currentUser := CurrentUserFrom(r.Context()); currentUser != nil {
		if err := sessions.store.DeleteSession(r.Context(), currentUser.sessionHash); err != nil {
			sessions.log.Error("deleting session", "err", err)
		}
	}
	sessions.clearCookie(w)
}

// clearCookie makes the browser discard the session cookie immediately.
func (sessions *Sessions) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   sessions.useSecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

// Middleware loads the user for the session and puts it into the request context.
// Static files need no user – the database query is skipped there.
func (sessions *Sessions) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}

		currentUser, err := sessions.store.UserForSession(r.Context(), hashSessionToken(cookie.Value))
		switch {
		case errors.Is(err, ErrNotFound):
			sessions.clearCookie(w) // expired or logged out
		case err != nil:
			sessions.log.Error("loading session", "err", err)
		default:
			r = r.WithContext(context.WithValue(r.Context(), currentUserKey{}, currentUser))
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- Guard ----------

// Guard protects handlers by login and permission checks.
type Guard struct {
	// Forbidden is called when a logged-in user lacks a permission.
	Forbidden http.HandlerFunc
	// AdministratorsOnly is called by RequireAdministrator when the user has the permissions but is
	// no administrator.
	AdministratorsOnly http.HandlerFunc
	// IsSecondFactorRequired reports whether an area is only open to sessions that have proven a second factor
	// (internal/secondfactor); nil = no area is.
	IsSecondFactorRequired func(area Area) bool
	// SecondFactorMissing is called when the user may enter the area, but the session has proven no second factor.
	SecondFactorMissing func(w http.ResponseWriter, r *http.Request, area Area)
}

// Area is a part of the site that can ask for a second factor.
type Area string

// The two areas. The values are also those of the address that leads to setting up a code.
const (
	AreaAdmin      Area = "admin"
	AreaManagement Area = "management"
)

// RequireLogin only requires a login, no specific permission.
func (guard Guard) RequireLogin(next http.HandlerFunc) http.HandlerFunc {
	return guard.Require(next)
}

// Require requires a login and all given permissions.
func (guard Guard) Require(next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		currentUser := CurrentUserFrom(r.Context())
		if currentUser == nil {
			redirectToLogin(w, r)
			return
		}
		for _, permission := range permissions {
			if !currentUser.Can(permission) {
				guard.Forbidden(w, r)
				return
			}
		}
		next(w, r)
	}
}

// requireArea is Require for the routes of an area. The second factor comes after the permissions: whoever may not enter anyway does not
// learn that one is asked for. It belongs to the session, so during an impersonation that of the real user counts.
func (guard Guard) requireArea(area Area, next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return guard.Require(func(w http.ResponseWriter, r *http.Request) {
		if guard.IsSecondFactorRequired != nil && guard.IsSecondFactorRequired(area) && !CurrentUserFrom(r.Context()).HasSecondFactor() {
			guard.SecondFactorMissing(w, r, area)
			return
		}
		next(w, r)
	}, permissions...)
}

// RequireAdmin requires access to the admin area (admin.access), all
// given permissions and, if the area asks for one, a second factor – the usual check for routes under /admin.
func (guard Guard) RequireAdmin(next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return guard.requireArea(AreaAdmin, next, append([]Permission{PermAdminAccess}, permissions...)...)
}

// RequireAdministrator is RequireAdmin for what only administrators may do, whatever other
// permissions somebody has: settings that would let their owner become an administrator, such as
// the mail server (it carries the links that reset passwords). During an impersonation the
// impersonated account counts.
func (guard Guard) RequireAdministrator(next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return guard.RequireAdmin(func(w http.ResponseWriter, r *http.Request) {
		if !CurrentUserFrom(r.Context()).IsSuperuser() {
			guard.AdministratorsOnly(w, r)
			return
		}
		next(w, r)
	}, permissions...)
}

// RequireManagement requires access to the management area (management.access),
// all given permissions and, if the area asks for one, a second factor – the usual check for routes under /management.
// It does not require admin.access: event helpers may manage events without
// seeing the admin area.
func (guard Guard) RequireManagement(next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return guard.requireArea(AreaManagement, next, append([]Permission{PermManagementAccess}, permissions...)...)
}

// RequireAny requires a login and at least one of the given permissions.
func (guard Guard) RequireAny(next http.HandlerFunc, permissions ...Permission) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		currentUser := CurrentUserFrom(r.Context())
		if currentUser == nil {
			redirectToLogin(w, r)
			return
		}
		if !currentUser.CanAny(permissions...) {
			guard.Forbidden(w, r)
			return
		}
		next(w, r)
	}
}

// redirectToLogin sends users who are not logged in to the login and remembers the
// desired page (only for GET – after login no form should be submitted again).
// For HTMX requests via HX-Redirect, so the whole page changes.
func redirectToLogin(w http.ResponseWriter, r *http.Request) {
	returnTo := "/"
	if r.Method == http.MethodGet {
		returnTo = r.URL.RequestURI()
	}
	loginURL := "/login?return_to=" + url.QueryEscape(returnTo)
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", loginURL)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, loginURL, http.StatusSeeOther)
}
