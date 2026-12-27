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
}

// NewHandler creates the handler on the service.
func NewHandler(service *Service, sessions *auth.Sessions, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, sessions: sessions, render: render, guard: guard}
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
	mux.HandleFunc("POST /account/password", h.guard.RequireLogin(h.changePassword))
	mux.HandleFunc("POST /account/notifications", h.guard.RequireLogin(h.saveNotifications))
	mux.HandleFunc("POST /account/color-mode", h.guard.RequireLogin(h.saveColorMode))
	mux.HandleFunc("POST /account/push/subscriptions", h.guard.RequireLogin(h.addPushDevice))
	mux.HandleFunc("POST /account/push/subscriptions/{id}/delete", h.guard.RequireLogin(h.removePushDevice))
	mux.HandleFunc("POST /impersonation/end", h.guard.RequireLogin(h.endImpersonation))
}
