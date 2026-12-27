// HTTP: the own recipient groups under /management/circular-groups. They have their own path
// because a path below /management/circulars/{id} would clash with the routes of one mail.

package circulars

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// groupListPath is the address of the group list.
const groupListPath = "/management/circular-groups"

// Messages of errors of the groups.
var (
	errGroupNotFound  = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.group_not_found")}
	errTooManyGroups  = &web.UserError{Message: messages.TextWith("circulars.too_many_groups", maxGroups)}
	errGroupFull      = &web.UserError{Message: messages.TextWith("circulars.group_full", maxGroupMembers)}
	errMemberNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.member_not_found")}
)

// registerGroupRoutes registers the group pages; all need circulars.manage.
func (h *Handler) registerGroupRoutes(mux web.Router) {
	manage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermManage) }
	mux.HandleFunc("GET /management/circular-groups", manage(h.listGroups))
	mux.HandleFunc("POST /management/circular-groups", manage(h.createGroup))
	mux.HandleFunc("GET /management/circular-groups/{id}", manage(h.showGroup))
	mux.HandleFunc("POST /management/circular-groups/{id}", manage(h.renameGroup))
	mux.HandleFunc("DELETE /management/circular-groups/{id}", manage(h.deleteGroup))
	mux.HandleFunc("GET /management/circular-groups/{id}/candidates", manage(h.searchCandidates))
	mux.HandleFunc("POST /management/circular-groups/{id}/members", manage(h.addMember))
	mux.HandleFunc("DELETE /management/circular-groups/{id}/members/{userID}", manage(h.removeMember))
}

// ---------- Data ----------

// groupForm holds the values and errors of the name field (new group and renaming).
type groupForm struct {
	Name   string
	Errors map[string]string
	// FormVersion is the state of the group the form was loaded with (web.FormatFormVersion); "" for a new one
	FormVersion string
}

// groupListData feeds the group list (fragment admin_circular_group_list).
type groupListData struct {
	Groups []Group
	Form   groupForm
}

// groupPageData feeds the page of one group.
type groupPageData struct {
	Group   Group
	Form    groupForm
	Members []GroupMember
}

// candidatesData feeds the hits of the member search (fragment admin_circular_group_candidates).
type candidatesData struct {
	GroupID    int64
	Query      string
	Candidates []MemberCandidate
	HasMore    bool
}

// groupURL is the address of a group.
func groupURL(groupID int64) string { return fmt.Sprintf("%s/%d", groupListPath, groupID) }

// readGroupForm reads the name field.
func readGroupForm(r *http.Request) GroupInput {
	input := GroupInput{Name: r.PostFormValue("name")}
	input.Normalize()
	return input
}

// nameErrors returns the messages for the name field after saving a name failed; nil when err is something
// else.
func nameErrors(err error) map[string]string {
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		return fieldErrors
	case errors.Is(err, ErrGroupNameTaken):
		return map[string]string{"name": messages.Text("circulars.group_name_taken")}
	}
	return nil
}

// loadGroup loads the group of the path; on errors the response is already written.
func (h *Handler) loadGroup(w http.ResponseWriter, r *http.Request) (Group, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errGroupNotFound, h.service.GetGroup)
}

// ---------- List ----------

// listGroups (GET /management/circular-groups, circulars.manage) shows the groups and the form
// for a new one.
func (h *Handler) listGroups(w http.ResponseWriter, r *http.Request) {
	h.renderGroupList(w, r, http.StatusOK, groupForm{})
}

// renderGroupList shows the list with the given form state; with HTMX only the section.
func (h *Handler) renderGroupList(w http.ResponseWriter, r *http.Request, status int, form groupForm) {
	groups, err := h.service.ListGroups(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := groupListData{Groups: groups, Form: form}
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "admin_circular_group_list", data)
		return
	}
	h.render.ManagementPage(w, r, status, "management_circular_groups", messages.Text("circulars.groups_title"), areaMenuItem, data)
}

// createGroup (POST /management/circular-groups, circulars.manage) creates a group and opens it.
// An invalid or taken name shows the form again (HTMX 200, otherwise 422); too many groups 422.
func (h *Handler) createGroup(w http.ResponseWriter, r *http.Request) {
	input := readGroupForm(r)
	groupID, err := h.service.CreateGroup(r.Context(), input)
	if fieldErrors := nameErrors(err); fieldErrors != nil {
		h.renderGroupList(w, r, http.StatusUnprocessableEntity, groupForm{Name: input.Name, Errors: fieldErrors})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.TextWith("circulars.group_created", input.Name))
	web.Redirect(w, r, groupURL(groupID))
}

// ---------- One group ----------

// showGroup (GET /management/circular-groups/{id}, circulars.manage) shows a group with its
// members and the member search.
func (h *Handler) showGroup(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	h.renderGroup(w, r, http.StatusOK, group, groupForm{Name: group.Name, FormVersion: web.FormatFormVersion(group.UpdatedAt)})
}

// renderGroup shows the page of a group with the given state of the name form.
func (h *Handler) renderGroup(w http.ResponseWriter, r *http.Request, status int, group Group, form groupForm) {
	members, err := h.service.ListMembers(r.Context(), group.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, status, "management_circular_group", group.Name, areaMenuItem,
		groupPageData{Group: group, Form: form, Members: members})
}

// renameGroup (POST /management/circular-groups/{id}, circulars.manage) renames a group. With
// HTMX the name form is replaced and a message shown, otherwise a redirect follows. If somebody has renamed the
// group since the form was loaded, nothing is saved and 409 asks to reload.
func (h *Handler) renameGroup(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	input := readGroupForm(r)
	loadedAt := web.ReadFormVersion(r)
	updatedAt, err := h.service.RenameGroup(r.Context(), group.ID, loadedAt, input)
	// With errors the form keeps the state it was submitted with
	form := groupForm{Name: input.Name, Errors: nameErrors(err), FormVersion: web.FormatFormVersion(loadedAt)}
	if form.Errors != nil {
		h.render.InvalidForm(w, r, "admin_circular_group_name_form", groupPageData{Group: group, Form: form},
			func(status int) { h.renderGroup(w, r, status, group, form) })
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	group.Name, form.FormVersion = input.Name, web.FormatFormVersion(updatedAt)
	message := messages.Text("common.changes_saved")
	if web.IsPartial(r) {
		web.Toast(w, web.KindSuccess, message)
		h.render.Partial(w, http.StatusOK, "admin_circular_group_name_form", groupPageData{Group: group, Form: form})
		return
	}
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, groupURL(group.ID))
}

// deleteGroup (DELETE /management/circular-groups/{id}, circulars.manage) deletes a group. From
// its page (?from=group) it goes back to the list; in the list only the row disappears.
func (h *Handler) deleteGroup(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	if err := h.service.DeleteGroup(r.Context(), group.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	message := messages.TextWith("circulars.group_deleted", group.Name)
	if r.URL.Query().Get("from") == "group" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, groupListPath)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// ---------- Members ----------

// searchCandidates (GET /management/circular-groups/{id}/candidates?q=, circulars.manage)
// returns the accounts that can be added (fragment): found by nickname, name or email, shown with
// nickname, name and email (MemberCandidate – never the whole account).
func (h *Handler) searchCandidates(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	candidates, hasMore, err := h.service.SearchMemberCandidates(r.Context(), group.ID, query)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_circular_group_candidates",
		candidatesData{GroupID: group.ID, Query: query, Candidates: candidates, HasMore: hasMore})
}

// addMember (POST /management/circular-groups/{id}/members, circulars.manage) adds the account
// user_id. With HTMX the member section is replaced, otherwise a redirect follows. An unknown
// or locked account is 404, a full group 422.
func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	userID, isNumber := parseID(r.PostFormValue("user_id"))
	if !isNumber {
		h.render.Fail(w, r, errMemberNotFound)
		return
	}
	if err := h.service.AddMember(r.Context(), group.ID, userID); err != nil {
		h.fail(w, r, err)
		return
	}
	h.answerMembers(w, r, group.ID)
}

// removeMember (DELETE /management/circular-groups/{id}/members/{userID}, circulars.manage)
// takes an account out of the group; responses like addMember.
func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	group, found := h.loadGroup(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errMemberNotFound)
		return
	}
	if err := h.service.RemoveMember(r.Context(), group.ID, userID); err != nil {
		h.fail(w, r, err)
		return
	}
	h.answerMembers(w, r, group.ID)
}

// answerMembers answers a change of the members with the current member section.
func (h *Handler) answerMembers(w http.ResponseWriter, r *http.Request, groupID int64) {
	if !web.IsPartial(r) {
		web.Redirect(w, r, groupURL(groupID))
		return
	}
	group, err := h.service.GetGroup(r.Context(), groupID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	members, err := h.service.ListMembers(r.Context(), groupID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_circular_group_members", groupPageData{Group: group, Members: members})
}
