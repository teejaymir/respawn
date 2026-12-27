// Admin routes of the bulk transfer (Admin → Keycloak). They live here and not in
// internal/keycloak because credentials imports keycloak, never the other way round.

package credentials

import (
	"errors"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
	"respawn/web"
)

// transferPageURL is the admin page the actions belong to.
const transferPageURL = "/admin/settings/keycloak"

// TransferHandler serves the three transfer actions (permission keycloak.manage, and only for
// administrators – like the Keycloak settings, they decide which accounts Keycloak gets).
type TransferHandler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
	log     *slog.Logger
}

// NewTransferHandler creates the handler.
func NewTransferHandler(service *Service, render *web.Renderer, guard auth.Guard, log *slog.Logger) *TransferHandler {
	return &TransferHandler{service: service, render: render, guard: guard, log: log}
}

// Register registers the routes. All require admin.access and keycloak.manage and an
// administrator: they link and create accounts in Keycloak for everybody, so they belong to
// whoever may also change the Keycloak settings. They change data, so they are POST only
// (protected by the CSRF check of the server).
func (h *TransferHandler) Register(mux web.Router) {
	mux.HandleFunc("POST "+transferPageURL+"/transfer", h.guard.RequireAdministrator(h.transfer, keycloak.PermManage))
	mux.HandleFunc("POST "+transferPageURL+"/import", h.guard.RequireAdministrator(h.importUsers, keycloak.PermManage))
	mux.HandleFunc("POST "+transferPageURL+"/local-passwords/clear", h.guard.RequireAdministrator(h.clearLocalPasswords, keycloak.PermManage))
}

// transferReportData feeds the fragment keycloak_transfer_report. Action is "transfer",
// "import" or "copies"; the last one fills Copies, the others Report.
type transferReportData struct {
	Action string
	Report TransferReport
	Copies CopiesReport
}

// transfer (POST /admin/settings/keycloak/transfer) moves the local accounts to Keycloak and shows
// the report (HTMX: the fragment; otherwise flash message and redirect).
func (h *TransferHandler) transfer(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.TransferToKeycloak(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respond(w, r, transferReportData{Action: "transfer", Report: report},
		messages.TextWith("keycloak.transfer_done", report))
}

// importUsers (POST /admin/settings/keycloak/import) takes over the Keycloak users and shows the report.
func (h *TransferHandler) importUsers(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.ImportFromKeycloak(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respond(w, r, transferReportData{Action: "import", Report: report},
		messages.TextWith("keycloak.import_done", report))
}

// clearLocalPasswords (POST /admin/settings/keycloak/local-passwords/clear) deletes the local
// password copies of accounts that have a password in Keycloak and shows the report.
func (h *TransferHandler) clearLocalPasswords(w http.ResponseWriter, r *http.Request) {
	report, err := h.service.ClearLocalPasswordCopies(r.Context(), auth.CurrentUserFrom(r.Context()))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respond(w, r, transferReportData{Action: "copies", Copies: report},
		messages.TextWith("keycloak.copies_cleared", report))
}

// respond answers with the report fragment (HTMX) or, without HTMX, a flash message and
// a redirect to the Keycloak page.
func (h *TransferHandler) respond(w http.ResponseWriter, r *http.Request, data transferReportData, summary string) {
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "keycloak_transfer_report", data)
		return
	}
	web.SetFlash(w, web.KindSuccess, summary)
	web.Redirect(w, r, transferPageURL)
}

// fail turns "Keycloak not usable" into a 503 message; everything else is an internal error.
func (h *TransferHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrUnavailable) {
		h.render.Fail(w, r, &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("keycloak.transfer_unavailable")})
		return
	}
	h.render.Fail(w, r, err)
}
