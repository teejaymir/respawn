// HTTP: the shared team photo under Admin → Team, and the selection from the media library that the photo of a
// member uses, too.

package team

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// pickerPerPage: this many images are shown per page in the photo picker.
const pickerPerPage = 24

// groupPhotoURL is the page of the team photo (also the target in the usage record).
const groupPhotoURL = "/admin/team/photo"

// groupPhotoPageData feeds the page admin_team_photo.
type groupPhotoPageData struct {
	GroupPhoto  GroupPhoto
	PhotoPicker media.SinglePicker
	CanUpload   bool
}

// showGroupPhoto (GET /admin/team/photo) shows the team photo with its
// caption, upload and selection from the media library.
func (h *Handler) showGroupPhoto(w http.ResponseWriter, r *http.Request) {
	groupPhoto, err := h.service.GetGroupPhoto(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	photoPicker, err := h.loadPhotoPicker(r, groupPhotoURL, groupPhoto.MediaID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_team_photo", messages.Text("team.group_photo_title"), "team", groupPhotoPageData{
		GroupPhoto: groupPhoto, PhotoPicker: photoPicker, CanUpload: auth.CurrentUserFrom(r.Context()).Can(media.PermUpload),
	})
}

// showGroupPhotoPicker (GET /admin/team/photo/picker) returns only the results of the selection.
func (h *Handler) showGroupPhotoPicker(w http.ResponseWriter, r *http.Request) {
	groupPhoto, err := h.service.GetGroupPhoto(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	photoPicker, err := h.loadPhotoPicker(r, groupPhotoURL, groupPhoto.MediaID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "media_single_picker", photoPicker)
}

// uploadGroupPhoto (POST /admin/team/photo/upload) uploads an image and makes it the team photo.
func (h *Handler) uploadGroupPhoto(w http.ResponseWriter, r *http.Request) {
	uploaded, err := media.UploadFirst(h.library, w, r, auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyGroupPhoto(w, r, uploaded.ID, messages.Text("team.group_photo_uploaded"))
}

// selectGroupPhoto (POST /admin/team/photo/select) takes over the chosen image
// of the media library (field "media_id").
func (h *Handler) selectGroupPhoto(w http.ResponseWriter, r *http.Request) {
	item, err := h.library.GetSelected(r.Context(), media.ReadSelectedID(r))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyGroupPhoto(w, r, item.ID, messages.Text("team.group_photo_changed"))
}

// removeGroupPhoto (DELETE /admin/team/photo) removes the team photo from the
// team page; the image stays in the media library, the caption remains saved.
func (h *Handler) removeGroupPhoto(w http.ResponseWriter, r *http.Request) {
	h.applyGroupPhoto(w, r, "", messages.Text("team.group_photo_removed"))
}

// updateGroupPhotoCaption (POST /admin/team/photo/caption) saves the
// caption. With HTMX only a message, without HTMX a redirect with flash.
func (h *Handler) updateGroupPhotoCaption(w http.ResponseWriter, r *http.Request) {
	if err := h.service.SetGroupPhotoCaption(r.Context(), r.PostFormValue("caption")); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, messages.Text("team.caption_saved"))
		w.WriteHeader(http.StatusOK)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("team.caption_saved"))
	http.Redirect(w, r, groupPhotoURL, http.StatusSeeOther)
}

// applyGroupPhoto saves the team photo (empty = none) and reloads the page.
func (h *Handler) applyGroupPhoto(w http.ResponseWriter, r *http.Request, mediaID, successMessage string) {
	if err := h.service.SetGroupPhoto(r.Context(), mediaID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, groupPhotoURL)
}

// ---------- Photo selection from the media library ----------

// loadPhotoPicker loads a page of the media library (search and page from the URL).
// pageURL is the page the selection belongs to (member or team photo);
// the results are returned by <pageURL>/picker.
func (h *Handler) loadPhotoPicker(r *http.Request, pageURL, currentMediaID string) (media.SinglePicker, error) {
	pickerPage, err := h.library.LoadPickerPage(r.Context(), media.ReadPickerRequest(r), pickerPerPage, pageURL+"/picker", "photo-picker-results")
	if err != nil {
		return media.SinglePicker{}, err
	}
	return media.SinglePicker{
		PickerPage: pickerPage, Purpose: media.PickerPurposePhoto,
		SelectURL: photoSelectURL(pageURL), CurrentMediaID: currentMediaID,
	}, nil
}

// photoSelectURL returns for the page the address for "Verwenden":
// /admin/team/{id} → …/photo/select, /admin/team/photo → …/select.
func photoSelectURL(pageURL string) string {
	if pageURL == groupPhotoURL {
		return groupPhotoURL + "/select"
	}
	return pageURL + "/photo/select"
}
