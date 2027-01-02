// Actions on an account beside its form: internal note, log out, confirm the address, one-time code, delete, impersonate.

package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/web"
)

// ---------- Internal note ----------

// internalNoteView feeds the card of the orga's note (fragment admin_user_internal_note). It
// carries the text for viewers with users.view only – the routes guarantee that.
type internalNoteView struct {
	UserID   int64
	Nickname string
	Note     string // stored text; on errors what was entered
	Error    string
	CanEdit  bool // otherwise the card only shows the text
}

// newInternalNoteView builds the card for the rights of the viewer: editing needs the same as the
// account form (users.manage, no account with more rights) and no running impersonation.
func newInternalNoteView(currentUser *auth.CurrentUser, target auth.User, note string) *internalNoteView {
	return &internalNoteView{
		UserID:   target.ID,
		Nickname: target.Nickname,
		Note:     note,
		CanEdit:  rightsFor(currentUser, &target).canEditProfile && !currentUser.IsImpersonating(),
	}
}

// updateInternalNote (POST /admin/users/{id}/internal-note, field internal_note, permission
// users.manage and the right to edit this account) saves the note of the orga; an empty field
// removes it. 403 during an impersonation and for accounts with more rights than one's own. A too long text
// answers 200 with the card and the message with HTMX (422 with the page without); success answers with the
// card and a toast, without HTMX with a flash and a redirect to the user page.
func (h *Handler) updateInternalNote(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	note := auth.NormalizeInternalNote(r.PostFormValue("internal_note"))
	user, err := h.service.SetInternalNote(r.Context(), currentUser, userID, note)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderInternalNoteError(w, r, currentUser, note, fieldErrors["internal_note"])
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respondSaved(w, r, messages.TextWith("admin.user_internal_note_saved", user.Nickname),
		fmt.Sprintf("/admin/users/%d", user.ID), "admin_user_internal_note",
		func() (any, error) { return newInternalNoteView(currentUser, user, note), nil })
}

// renderInternalNoteError answers a refused note: with HTMX the card alone (200, since HTMX does
// not swap 4xx), otherwise the whole user page with 422, the entered text kept.
func (h *Handler) renderInternalNoteError(w http.ResponseWriter, r *http.Request, currentUser *auth.CurrentUser, note, message string) {
	user, found := web.LoadByPathID(h.render, w, r, "id", errNotFound, h.service.GetUser)
	if !found {
		return
	}
	view := newInternalNoteView(currentUser, user, note)
	view.Error = message
	h.render.InvalidForm(w, r, "admin_user_internal_note", view, func(status int) {
		// Only the page needs the roles and the Discord link
		roles, err := h.service.ListRoles(r.Context())
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
		data := h.newUserFormData(currentUser, &user, inputFromUser(user), roles, nil)
		if err := errors.Join(h.addSecondFactor(r.Context(), currentUser, &data), h.addDiscordLink(r.Context(), currentUser, &data)); err != nil {
			h.render.Fail(w, r, err)
			return
		}
		data.InternalNote = view
		h.render.AdminPage(w, r, status, "admin_user", user.Nickname, "users", data)
	})
}

// ---------- Log out, confirm & delete ----------

// logoutUser (POST /admin/users/{id}/logout) ends all sessions of the account (except one's own).
func (h *Handler) logoutUser(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	user, err := h.service.LogOutUser(r.Context(), auth.CurrentUserFrom(r.Context()), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.Toast(w, web.KindSuccess, messages.TextWith("admin.user_signed_out_everywhere", user.Nickname))
	w.WriteHeader(http.StatusOK)
}

// markEmailConfirmed (POST /admin/users/{id}/email-confirmed, permission users.manage and
// the right to edit this account) marks the address the page showed (field email) as confirmed (see
// Service.MarkEmailConfirmed); 409 if it is missing or the account has another one by now. Refused with 403 during an impersonation and for accounts with more rights
// than one's own. If a linked Keycloak account could not be enabled the flash says the login follows later.
// Success: flash and redirect to the user page (HX-Redirect with HTMX).
func (h *Handler) markEmailConfirmed(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	user, isLoginUpdatePending, err := h.service.MarkEmailConfirmed(r.Context(), auth.CurrentUserFrom(r.Context()), userID, r.PostFormValue("email"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if isLoginUpdatePending {
		web.SetFlash(w, web.KindInfo, messages.TextWith("admin.user_email_marked_confirmed_login_pending", user.Nickname))
	} else {
		web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.user_email_marked_confirmed", user.Nickname))
	}
	web.Redirect(w, r, fmt.Sprintf("/admin/users/%d", user.ID))
}

// secondFactorView feeds the card of the one-time code (fragment admin_user_second_factor).
type secondFactorView struct {
	UserID   int64
	Nickname string
	Status   *secondfactor.Status // nil = not set up
}

// addSecondFactor loads the status of the one-time code of an existing account for the page, only for somebody who may remove it: a list of
// accounts without a second factor would tell whose password is worth guessing.
func (h *Handler) addSecondFactor(ctx context.Context, currentUser *auth.CurrentUser, data *userFormData) error {
	if checkSecondFactorRemoval(currentUser, data.User) != nil {
		return nil
	}
	status, err := h.service.LoadSecondFactor(ctx, data.User.ID)
	if err != nil {
		return err
	}
	data.SecondFactor = &secondFactorView{UserID: data.User.ID, Nickname: data.User.Nickname, Status: status}
	return nil
}

// removeSecondFactor (POST /admin/users/{id}/second-factor/remove, permission users.manage and the right to edit this account) removes the
// one-time code of somebody else and ends all sessions of the account (Service.RemoveSecondFactor). 403 during an impersonation, for the own
// account and for accounts with more rights than one's own, 409 without a code. Success: flash and redirect to the user page (HX-Redirect with
// HTMX).
func (h *Handler) removeSecondFactor(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	user, err := h.service.RemoveSecondFactor(r.Context(), auth.CurrentUserFrom(r.Context()), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.user_second_factor_removed", user.Nickname))
	web.Redirect(w, r, fmt.Sprintf("/admin/users/%d", user.ID))
}

// deleteUser (DELETE /admin/users/{id}) deletes an account. The first administrator and the last active
// administrator are protected (409); authored news remain (see Service.DeleteUser).
func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	user, err := h.service.DeleteUser(r.Context(), auth.CurrentUserFrom(r.Context()), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.user_deleted", user.Nickname))
	web.Redirect(w, r, "/admin/users")
}

// ---------- Impersonation ----------

// startImpersonation (POST /admin/users/{id}/impersonate, permission users.impersonate)
// lets the own session run as the account. Allowed only for active, foreign
// accounts whose permissions one holds entirely, and not nested. Success:
// flash and redirect to the home page (with HTMX via HX-Redirect);
// unknown account 404, otherwise 409/403 as message.
func (h *Handler) startImpersonation(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	target, err := h.service.StartImpersonation(r.Context(), auth.CurrentUserFrom(r.Context()), userID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindInfo, messages.TextWith("admin.impersonation_started", target.Nickname))
	web.Redirect(w, r, "/")
}
