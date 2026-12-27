// HTTP: the logo of a sponsor – chosen from the media library, uploaded or removed.

package sponsors

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// pickerPerPage: this many images per page in the logo picker.
const pickerPerPage = 24

// loadLogoPicker loads a page of the media library (search and page from the URL).
func (h *Handler) loadLogoPicker(r *http.Request, sponsor Sponsor) (media.SinglePicker, error) {
	pageURL := managementSponsorURL(sponsor.ID)
	pickerPage, err := h.library.LoadPickerPage(r.Context(), media.ReadPickerRequest(r), pickerPerPage, pageURL+"/picker", "logo-picker-results")
	if err != nil {
		return media.SinglePicker{}, err
	}
	return media.SinglePicker{
		PickerPage: pickerPage, Purpose: media.PickerPurposeLogo,
		SelectURL: pageURL + "/logo/select", CurrentMediaID: sponsor.LogoMediaID,
	}, nil
}

// showLogoPicker (GET /management/sponsors/{id}/picker) returns only the results of
// the logo picker (search, paging).
func (h *Handler) showLogoPicker(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	logoPicker, err := h.loadLogoPicker(r, sponsor)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "media_single_picker", logoPicker)
}

// uploadLogo (POST /management/sponsors/{id}/logo/upload) uploads an image into the
// media library and sets it as logo. For several files only the first counts.
func (h *Handler) uploadLogo(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	uploaded, err := media.UploadFirst(h.library, w, r, auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyLogo(w, r, sponsor, uploaded.ID, messages.Text("sponsors.logo_uploaded"))
}

// selectLogo (POST /management/sponsors/{id}/logo/select) takes over the selected
// image from the media library (field "media_id").
func (h *Handler) selectLogo(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	item, err := h.library.GetSelected(r.Context(), media.ReadSelectedID(r))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyLogo(w, r, sponsor, item.ID, messages.Text("sponsors.logo_changed"))
}

// removeLogo (DELETE /management/sponsors/{id}/logo) removes the logo; the image
// remains in the media library.
func (h *Handler) removeLogo(w http.ResponseWriter, r *http.Request) {
	sponsor, found := h.loadSponsor(w, r)
	if !found {
		return
	}
	h.applyLogo(w, r, sponsor, "", messages.Text("sponsors.logo_removed"))
}

// applyLogo saves the logo (empty = none) and reloads the page of the sponsor (flash).
func (h *Handler) applyLogo(w http.ResponseWriter, r *http.Request, sponsor Sponsor, mediaID, successMessage string) {
	if err := h.service.SetLogo(r.Context(), sponsor.ID, mediaID); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errSponsorNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, managementSponsorURL(sponsor.ID))
}
