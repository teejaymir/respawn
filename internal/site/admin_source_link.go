// Admin area "AGPL": name and address of the link to the source code in the footer.

package site

import (
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// sourceLinkAdminURL is the page of the area.
const sourceLinkAdminURL = "/admin/settings/agpl"

// registerSourceLinkRoutes registers the page and saving. Changing the link is for administrators only: it
// stands on every page, a wrong one could lead everybody to a copy of the login page.
func (h *Handler) registerSourceLinkRoutes(mux web.Router) {
	mux.HandleFunc("GET "+sourceLinkAdminURL, h.guard.RequireAdmin(h.showSourceLink, PermManage))
	mux.HandleFunc("POST "+sourceLinkAdminURL, h.guard.RequireAdministrator(h.updateSourceLink, PermManage))
}

// sourceLinkPageData feeds the page "AGPL" and its form.
type sourceLinkPageData struct {
	Values  SourceLink // the form
	Default SourceLink // applies to every field left empty
	// OtherAddressLabel applies instead of Default.Label if the address is not the default one.
	OtherAddressLabel string
	Errors            web.FieldErrors
	// CanChangeSettings: only administrators may save; everybody else sees the form disabled.
	CanChangeSettings bool
}

// newSourceLinkPageData builds the page data for the values in the form.
func newSourceLinkPageData(r *http.Request, values SourceLink, fieldErrors web.FieldErrors) sourceLinkPageData {
	return sourceLinkPageData{Values: values, Default: defaultSourceLink, Errors: fieldErrors,
		OtherAddressLabel: messages.Text("site.source_label_other_address"),
		CanChangeSettings: auth.CurrentUserFrom(r.Context()).IsSuperuser()}
}

// showSourceLink (GET /admin/settings/agpl) shows the link in the footer with the form to change it. A default name
// leaves its field empty: otherwise whoever changes only the address would save the name of the old one with it.
func (h *Handler) showSourceLink(w http.ResponseWriter, r *http.Request) {
	values := h.settings.SourceLink()
	if values.Label == defaultSourceLabel(values.URL) {
		values.Label = ""
	}
	h.renderSourceLinkPage(w, r, http.StatusOK, newSourceLinkPageData(r, values, nil))
}

// renderSourceLinkPage renders the whole page.
func (h *Handler) renderSourceLinkPage(w http.ResponseWriter, r *http.Request, status int, data sourceLinkPageData) {
	h.render.AdminPage(w, r, status, "admin_agpl", messages.Text("site.source_admin_title"), "agpl", data)
}

// updateSourceLink (POST /admin/settings/agpl, fields label and url, administrators only, otherwise 403) saves
// the link, logs who did it and reloads the page so that the footer shows it. Invalid input: the form with
// field errors (HTMX: only the form with status 200; without HTMX the whole page with 422), nothing is saved.
func (h *Handler) updateSourceLink(w http.ResponseWriter, r *http.Request) {
	entered := SourceLink{Label: r.PostFormValue("label"), URL: r.PostFormValue("url")}
	saved, err := h.settings.SetSourceLink(r.Context(), entered)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		data := newSourceLinkPageData(r, entered, fieldErrors)
		h.render.InvalidForm(w, r, "agpl_source_link_form", data, func(status int) { h.renderSourceLinkPage(w, r, status, data) })
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.log.Info("source link saved", append(auth.CurrentUserFrom(r.Context()).LogAttributes(), "label", saved.Label, "url", saved.URL)...)
	web.SetFlash(w, web.KindSuccess, messages.Text("site.source_link_saved"))
	web.Redirect(w, r, sourceLinkAdminURL)
}
