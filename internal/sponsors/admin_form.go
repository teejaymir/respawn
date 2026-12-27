// HTTP: the form for all details of a sponsor.

package sponsors

import (
	"errors"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// sponsorFormData feeds the form (fragment admin_sponsor_form).
type sponsorFormData struct {
	IsNew   bool
	Sponsor Sponsor      // saved sponsor (empty when IsNew)
	Values  SponsorInput // details as entered
	Levels  []Level      // choice of level
	Editor  web.MarkdownEditor
	Errors  map[string]string
	// FormVersion is the state of the sponsor the form was loaded with (web.FormatFormVersion); "" when IsNew
	FormVersion string
}

// IsLevelSelected reports whether the level is selected in the form.
func (form sponsorFormData) IsLevelSelected(levelID int64) bool {
	return form.Values.LevelID != nil && *form.Values.LevelID == levelID
}

// sponsorEditPageData feeds the page management_sponsor_edit (only the form).
type sponsorEditPageData struct {
	Form sponsorFormData
}

// newSponsorForm builds the form data including levels and the Markdown editor for the info text.
func (h *Handler) newSponsorForm(r *http.Request, isNew bool, sponsor Sponsor, values SponsorInput) (sponsorFormData, error) {
	levels, err := h.service.ListLevels(r.Context())
	if err != nil {
		return sponsorFormData{}, err
	}
	form := sponsorFormData{IsNew: isNew, Sponsor: sponsor, Values: values, Levels: levels, Errors: map[string]string{}}
	form.Editor = web.NewMarkdownEditor("sponsor-info", "info", values.Info, editorPreviewURL, editorUploadURL,
		auth.CurrentUserFrom(r.Context()).Can(media.PermUpload))
	return form, nil
}

// readSponsorForm reads the form (without spaces at the edges). An
// unreadable level counts as "none".
func readSponsorForm(r *http.Request) SponsorInput {
	input := SponsorInput{
		Name:          r.PostFormValue("name"),
		IsActive:      r.PostFormValue("is_active") != "",
		WebsiteURL:    r.PostFormValue("website_url"),
		Info:          r.PostFormValue("info"),
		Street:        r.PostFormValue("street"),
		PostalCode:    r.PostFormValue("postal_code"),
		City:          r.PostFormValue("city"),
		ContactPerson: r.PostFormValue("contact_person"),
		Email:         r.PostFormValue("email"),
		Phone:         r.PostFormValue("phone"),
		InternalNotes: r.PostFormValue("internal_notes"),
	}
	if levelID, err := strconv.ParseInt(r.PostFormValue("level_id"), 10, 64); err == nil && levelID > 0 {
		input.LevelID = &levelID
	}
	input.Normalize()
	return input
}

// inputFromSponsor takes the saved details into the form.
func inputFromSponsor(sponsor Sponsor) SponsorInput {
	return SponsorInput{
		Name: sponsor.Name, LevelID: sponsor.LevelID, IsActive: sponsor.IsActive, WebsiteURL: sponsor.WebsiteURL,
		Info: sponsor.Info, Street: sponsor.Street, PostalCode: sponsor.PostalCode, City: sponsor.City,
		ContactPerson: sponsor.ContactPerson, Email: sponsor.Email, Phone: sponsor.Phone,
		InternalNotes: sponsor.InternalNotes,
	}
}

// renderFormWithErrors shows the form with errors: with HTMX only the fragment, otherwise the page with 422.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, form sponsorFormData) {
	title := messages.Text("sponsors.new_title")
	if !form.IsNew {
		title = form.Sponsor.Name
	}
	h.render.InvalidForm(w, r, "admin_sponsor_form", form, func(status int) {
		h.render.ManagementPage(w, r, status, "management_sponsor_edit", title, "sponsors", sponsorEditPageData{Form: form})
	})
}

// showNewSponsorForm (GET /management/sponsors/new) shows the empty form; new
// sponsors are active.
func (h *Handler) showNewSponsorForm(w http.ResponseWriter, r *http.Request) {
	form, err := h.newSponsorForm(r, true, Sponsor{}, SponsorInput{IsActive: true})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_sponsor_edit", messages.Text("sponsors.new_title"), "sponsors", sponsorEditPageData{Form: form})
}

// createSponsor (POST /management/sponsors) creates a sponsor and opens its
// page (flash; with HTMX via HX-Redirect). Errors show the form again.
func (h *Handler) createSponsor(w http.ResponseWriter, r *http.Request) {
	input := readSponsorForm(r)
	sponsorID, err := h.service.Create(r.Context(), input)
	h.finishSaving(w, r, err, sponsorFormData{IsNew: true, Values: input}, managementSponsorURL(sponsorID), messages.TextWith("sponsors.created", input.Name))
}

// showEditSponsorForm (GET /management/sponsors/{id}/edit) shows the form with
// the saved details.
func (h *Handler) showEditSponsorForm(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	form, err := h.newSponsorForm(r, false, sponsor, inputFromSponsor(sponsor))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	form.FormVersion = web.FormatFormVersion(sponsor.UpdatedAt)
	h.render.ManagementPage(w, r, http.StatusOK, "management_sponsor_edit", sponsor.Name, "sponsors", sponsorEditPageData{Form: form})
}

// updateSponsor (POST /management/sponsors/{id}) saves the details and leads back
// to the page of the sponsor (flash; with HTMX via HX-Redirect). Errors
// show the form again; if somebody has saved the sponsor since the form was loaded, the answer is 409.
func (h *Handler) updateSponsor(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	input := readSponsorForm(r)
	loadedAt := web.ReadFormVersion(r)
	err := h.service.Update(r.Context(), sponsor.ID, loadedAt, input)
	// After a field error the form keeps the state it was sent with: the fresh one would hide that
	// somebody else has saved in the meantime
	form := sponsorFormData{Sponsor: sponsor, Values: input, FormVersion: web.FormatFormVersion(loadedAt)}
	h.finishSaving(w, r, err, form, managementSponsorURL(sponsor.ID), messages.Text("common.changes_saved"))
}

// finishSaving answers a sent form: with the page of the sponsor under sponsorURL and a flash message, with
// the form again for field errors, otherwise with the error.
func (h *Handler) finishSaving(w http.ResponseWriter, r *http.Request, err error, sent sponsorFormData, sponsorURL, successMessage string) {
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		form, err := h.newSponsorForm(r, sent.IsNew, sent.Sponsor, sent.Values)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
		form.Errors, form.FormVersion = fieldErrors, sent.FormVersion
		h.renderFormWithErrors(w, r, form)
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errSponsorNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, sponsorURL)
}
