// HTTP: administration under Admin → Team – overview, order, motto and photo of the members.

package team

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// errMemberNotFound is the message when someone does not (any more) belong to the team.
var errMemberNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("team.member_not_found")}

// memberURL is the edit page of a member (also the target in the usage record).
func memberURL(userID int64) string { return fmt.Sprintf("/admin/team/%d", userID) }

// loadMember loads the member from the path; on errors (also: no longer
// belongs to the team) the response is already written.
func (h *Handler) loadMember(w http.ResponseWriter, r *http.Request) (Member, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errMemberNotFound, h.service.GetMember)
}

// loadMemberOrFormer is loadMember for the two routes a former member with a photo still has: the page and
// removing the photo. formerMember is nil for a current member.
func (h *Handler) loadMemberOrFormer(w http.ResponseWriter, r *http.Request) (member Member, formerMember *FormerMember, found bool) {
	member, found = web.LoadByPathID(h.render, w, r, "id", errMemberNotFound, func(ctx context.Context, userID int64) (Member, error) {
		member, err := h.service.GetMember(ctx, userID)
		if !errors.Is(err, ErrNotFound) {
			return member, err
		}
		former, err := h.service.GetFormerMember(ctx, userID)
		formerMember = &former
		return Member{}, err
	})
	return member, formerMember, found
}

// ---------- Overview ----------

// showTeamOverview (GET /admin/team) shows the team photo and all team members
// with details and contact data.
func (h *Handler) showTeamOverview(w http.ResponseWriter, r *http.Request) {
	data, err := h.loadTeamPage(r, false)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_team", messages.Text("team.title"), "team", data)
}

// moveMember (POST /admin/team/{id}/move?direction=up|down) moves a
// member one place and returns the list anew (fragment team_admin_list).
// Without HTMX it goes back to the overview.
func (h *Handler) moveMember(w http.ResponseWriter, r *http.Request) {
	userID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errMemberNotFound)
		return
	}
	direction := 1
	if r.URL.Query().Get("direction") == "up" {
		direction = -1
	}
	if err := h.service.Move(r.Context(), userID, direction); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errMemberNotFound))
		return
	}
	if !web.IsHTMX(r) {
		http.Redirect(w, r, "/admin/team", http.StatusSeeOther)
		return
	}
	h.renderMemberList(w, r)
}

// ---------- Order ----------

// maxReorderCount caps the number of IDs a reorder request may name – far more
// members than any team has, but it keeps a forged request from sending millions.
const maxReorderCount = 500

// saveOrder (POST /admin/team/order, team.manage) saves the order set via
// drag & drop (field "order" = user IDs in the new sequence). Always answers
// with the newly rendered list (fragment team_admin_list), even without HTMX:
// the generic sorting in app.js uses a plain fetch without HX-Request and
// treats a redirect as a failure. IDs of non-members are ignored by the service.
func (h *Handler) saveOrder(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if err := h.service.Reorder(r.Context(), web.UniqueIDs(r.PostForm["order"], maxReorderCount)); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderMemberList(w, r)
}

// renderMemberList answers with the team list in its current order
// (fragment team_admin_list); shared by moveMember and saveOrder.
func (h *Handler) renderMemberList(w http.ResponseWriter, r *http.Request) {
	members, err := h.service.ListMembers(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "team_admin_list", members)
}

// ---------- Single member ----------

// memberPageData feeds the page admin_team_member.
type memberPageData struct {
	Member      Member
	PhotoPicker media.SinglePicker
	CanUpload   bool
}

// showMember (GET /admin/team/{id}) shows preview, motto and photo of a member. For a former member with a
// photo there is a page that only offers to remove it.
func (h *Handler) showMember(w http.ResponseWriter, r *http.Request) {
	member, formerMember, found := h.loadMemberOrFormer(w, r)
	if !found {
		return
	}
	if formerMember != nil {
		h.render.AdminPage(w, r, http.StatusOK, "admin_team_former_member", formerMember.Nickname, "team", *formerMember)
		return
	}
	photoPicker, err := h.loadPhotoPicker(r, memberURL(member.UserID), member.PhotoMediaID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_team_member", member.Nickname, "team", memberPageData{
		Member: member, PhotoPicker: photoPicker, CanUpload: auth.CurrentUserFrom(r.Context()).Can(media.PermUpload),
	})
}

// updateMotto (POST /admin/team/{id}) saves the motto. With HTMX only a
// message (toast; errors likewise as a toast), without HTMX a redirect with flash.
func (h *Handler) updateMotto(w http.ResponseWriter, r *http.Request) {
	member, found := h.loadMember(w, r)
	if !found {
		return
	}
	if err := h.service.SetMotto(r.Context(), member.UserID, r.PostFormValue("motto")); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errMemberNotFound))
		return
	}
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, messages.Text("team.motto_saved"))
		w.WriteHeader(http.StatusOK)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("team.motto_saved"))
	http.Redirect(w, r, memberURL(member.UserID), http.StatusSeeOther)
}

// uploadMemberPhoto (POST /admin/team/{id}/photo/upload) uploads an image into the
// media library and sets it as the photo. With several files only the first counts.
func (h *Handler) uploadMemberPhoto(w http.ResponseWriter, r *http.Request) {
	member, found := h.loadMember(w, r)
	if !found {
		return
	}
	uploaded, err := media.UploadFirst(h.library, w, r, auth.CurrentUserFrom(r.Context()).ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyMemberPhoto(w, r, member, uploaded.ID, messages.Text("team.photo_uploaded"))
}

// selectMemberPhoto (POST /admin/team/{id}/photo/select) takes over the chosen
// image of the media library (field "media_id").
func (h *Handler) selectMemberPhoto(w http.ResponseWriter, r *http.Request) {
	member, found := h.loadMember(w, r)
	if !found {
		return
	}
	item, err := h.library.GetSelected(r.Context(), media.ReadSelectedID(r))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.applyMemberPhoto(w, r, member, item.ID, messages.Text("team.photo_changed"))
}

// removeMemberPhoto (DELETE /admin/team/{id}/photo) removes the photo; the
// team page shows the initials again. The image stays in the media library. A former member has no page
// without a photo, so it goes back to the overview.
func (h *Handler) removeMemberPhoto(w http.ResponseWriter, r *http.Request) {
	member, formerMember, found := h.loadMemberOrFormer(w, r)
	if !found {
		return
	}
	userID, returnURL := member.UserID, memberURL(member.UserID)
	if formerMember != nil {
		userID, returnURL = formerMember.UserID, "/admin/team"
	}
	if err := h.service.RemovePhoto(r.Context(), userID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("team.photo_removed"))
	web.Redirect(w, r, returnURL)
}

// applyMemberPhoto saves the photo and reloads the page.
func (h *Handler) applyMemberPhoto(w http.ResponseWriter, r *http.Request, member Member, mediaID, successMessage string) {
	if err := h.service.SetPhoto(r.Context(), member.UserID, mediaID); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errMemberNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, memberURL(member.UserID))
}

// showMemberPhotoPicker (GET /admin/team/{id}/picker) returns only the
// results of the photo picker (search, paging).
func (h *Handler) showMemberPhotoPicker(w http.ResponseWriter, r *http.Request) {
	member, found := h.loadMember(w, r)
	if !found {
		return
	}
	photoPicker, err := h.loadPhotoPicker(r, memberURL(member.UserID), member.PhotoMediaID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "media_single_picker", photoPicker)
}
