// Team planning in the management area: the orga signs team members up for shifts and off again.

package teamplan

import (
	"errors"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// loadMemberNickname loads the nickname of the account that is to be signed up or off, for the
// messages; 404 if the account does not exist. On errors the response is already written.
func (h *Handler) loadMemberNickname(w http.ResponseWriter, r *http.Request, userID int64) (string, bool) {
	nickname, err := h.service.GetMemberNickname(r.Context(), userID)
	if errors.Is(err, auth.ErrNotFound) {
		err = web.ErrAccountNotFound
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return "", false
	}
	return nickname, true
}

// assignMember (POST /management/events/{id}/team/shifts/{shiftID}/assignments,
// field user_id) signs a team member up for a shift – also after its
// start. The other rules apply here too (409): team member, seat free,
// present in all touched blocks, no overlap.
func (h *Handler) assignMember(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	shiftID, shiftTypeTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	userID, err := strconv.ParseInt(r.PostFormValue("user_id"), 10, 64)
	if err != nil {
		h.render.Fail(w, r, web.ErrAccountNotFound)
		return
	}
	nickname, found := h.loadMemberNickname(w, r, userID)
	if !found {
		return
	}
	if err := h.service.AssignMember(r.Context(), event.ID, shiftID, userID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, nickname, h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, shiftTypeTab, messages.TextWith("teamplan.member_assigned", nickname))
}

// unassignMember (DELETE /management/events/{id}/team/shifts/{shiftID}/assignments/{userID})
// signs a member off a shift – in the admin also after the start.
func (h *Handler) unassignMember(w http.ResponseWriter, r *http.Request) {
	event, plan, found := h.loadAdminTeamPlan(w, r)
	if !found {
		return
	}
	shiftID, shiftTypeTab, found := h.loadShiftID(w, r, event)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, web.ErrAccountNotFound)
		return
	}
	nickname, found := h.loadMemberNickname(w, r, userID)
	if !found {
		return
	}
	if err := h.service.UnassignMember(r.Context(), event.ID, shiftID, userID); err != nil {
		h.render.Fail(w, r, translateTeamplanError(err, nickname, h.formatShortPeriod))
		return
	}
	h.respondWithShifts(w, r, event, plan, shiftTypeTab, messages.TextWith("teamplan.member_unassigned", nickname))
}
