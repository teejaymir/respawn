// Package account contains login, registration, initial setup and the
// "Mein Konto" page.
package account

import (
	"respawn/internal/auth"
	"respawn/web"
)

// Handler bundles everything around the own account: log in, register, initial setup, "Mein Konto".
type Handler struct {
	service  *Service
	sessions *auth.Sessions
	render   *web.Renderer
	guard    auth.Guard
	// useSecureCookies (APP_COOKIE_SECURE) gives the cookie of the known devices the Secure flag.
	useSecureCookies bool
}

// NewHandler creates the handler on the service.
func NewHandler(service *Service, sessions *auth.Sessions, render *web.Renderer, guard auth.Guard, useSecureCookies bool) *Handler {
	return &Handler{service: service, sessions: sessions, render: render, guard: guard, useSecureCookies: useSecureCookies}
}

// Register registers the routes. Login, logout, setup and registration are reachable without
// sign-in, "Mein Konto" only with it.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /login", h.showLoginForm)
	mux.HandleFunc("POST /login", h.login)
	mux.HandleFunc("POST /logout", h.logout)
	mux.HandleFunc("GET /setup", h.showSetupForm)
	mux.HandleFunc("POST /setup", h.setup)
	if h.service.isRegistrationOpen {
		mux.HandleFunc("GET /register", h.showRegisterForm)
		mux.HandleFunc("POST /register", h.register)
	}
	mux.HandleFunc("GET /account", h.guard.RequireLogin(h.showAccount))
	mux.HandleFunc("GET /account/complete", h.guard.RequireLogin(h.showCompleteProfile))
	mux.HandleFunc("POST /account/complete", h.guard.RequireLogin(h.completeProfile))
	mux.HandleFunc("POST /account/profile", h.guard.RequireLogin(h.updateProfile))
	mux.HandleFunc("POST /account/email", h.guard.RequireLogin(h.changeEmail))
	mux.HandleFunc("POST /account/email-change/resend", h.guard.RequireLogin(h.resendNotedEmail))
	mux.HandleFunc("POST /account/email-change/discard", h.guard.RequireLogin(h.discardNotedEmail))
	mux.HandleFunc("POST /account/password", h.guard.RequireLogin(h.changePassword))
	mux.HandleFunc("GET /account/second-factor", h.guard.RequireLogin(h.showSecondFactor))
	mux.HandleFunc("POST /account/second-factor", h.guard.RequireLogin(h.setUpSecondFactor))
	mux.HandleFunc("POST /account/second-factor/recovery-codes", h.guard.RequireLogin(h.replaceRecoveryCodes))
	mux.HandleFunc("POST /account/second-factor/remove", h.guard.RequireLogin(h.removeSecondFactor))
	mux.HandleFunc("POST /account/notifications", h.guard.RequireLogin(h.saveNotifications))
	mux.HandleFunc("POST /account/color-mode", h.guard.RequireLogin(h.saveColorMode))
	mux.HandleFunc("POST /account/push/subscriptions", h.guard.RequireLogin(h.addPushDevice))
	mux.HandleFunc("POST /account/push/subscriptions/{id}/delete", h.guard.RequireLogin(h.removePushDevice))
	mux.HandleFunc("POST /impersonation/end", h.guard.RequireLogin(h.endImpersonation))
}
