// HTTP: routes and the public team page.

package team

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// Handler serves the team page and the administration.
type Handler struct {
	service *Service
	library *media.Library
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler; library is needed for photo uploads and the
// photo picker.
func NewHandler(service *Service, library *media.Library, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, library: library, render: render, guard: guard}
}

// Register registers the routes. The team page is public; the administration
// requires admin.access + team.manage (uploading additionally media.upload).
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /team", h.showTeamPage)

	requireManage := func(next http.HandlerFunc, permissions ...auth.Permission) http.HandlerFunc {
		return h.guard.RequireAdmin(next, append([]auth.Permission{PermManage}, permissions...)...)
	}
	mux.HandleFunc("GET /admin/team", requireManage(h.showTeamOverview))
	// Team photo: fixed paths take precedence over /admin/team/{id}
	mux.HandleFunc("GET "+groupPhotoURL, requireManage(h.showGroupPhoto))
	mux.HandleFunc("GET "+groupPhotoURL+"/picker", requireManage(h.showGroupPhotoPicker))
	mux.HandleFunc("POST "+groupPhotoURL+"/upload", requireManage(h.uploadGroupPhoto, media.PermUpload))
	mux.HandleFunc("POST "+groupPhotoURL+"/select", requireManage(h.selectGroupPhoto))
	mux.HandleFunc("POST "+groupPhotoURL+"/caption", requireManage(h.updateGroupPhotoCaption))
	mux.HandleFunc("DELETE "+groupPhotoURL, requireManage(h.removeGroupPhoto))
	// Individual members
	// "order" is a fixed word and beats the placeholder {id} of the routes below.
	mux.HandleFunc("POST /admin/team/order", requireManage(h.saveOrder))
	mux.HandleFunc("GET /admin/team/{id}", requireManage(h.showMember))
	mux.HandleFunc("POST /admin/team/{id}", requireManage(h.updateMotto))
	mux.HandleFunc("POST /admin/team/{id}/move", requireManage(h.moveMember))
	mux.HandleFunc("GET /admin/team/{id}/picker", requireManage(h.showMemberPhotoPicker))
	mux.HandleFunc("POST /admin/team/{id}/photo/upload", requireManage(h.uploadMemberPhoto, media.PermUpload))
	mux.HandleFunc("POST /admin/team/{id}/photo/select", requireManage(h.selectMemberPhoto))
	mux.HandleFunc("DELETE /admin/team/{id}/photo", requireManage(h.removeMemberPhoto))
}

// ---------- Team page ----------

// teamPageData feeds the team page and the overview in the admin.
type teamPageData struct {
	GroupPhoto GroupPhoto
	Members    []Member
}

// loadTeamPage loads the team photo and members. isPublic loads the members
// without contact details and roles (public team page).
func (h *Handler) loadTeamPage(r *http.Request, isPublic bool) (teamPageData, error) {
	groupPhoto, err := h.service.GetGroupPhoto(r.Context())
	if err != nil {
		return teamPageData{}, err
	}
	listMembers := h.service.ListMembers
	if isPublic {
		listMembers = h.service.ListPublicMembers
	}
	members, err := listMembers(r.Context())
	if err != nil {
		return teamPageData{}, err
	}
	return teamPageData{GroupPhoto: groupPhoto, Members: members}, nil
}

// showTeamPage (GET /team) presents the team: at the top the team photo (if
// set), below each member photo (or initials), name and motto.
func (h *Handler) showTeamPage(w http.ResponseWriter, r *http.Request) {
	data, err := h.loadTeamPage(r, true)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, http.StatusOK, "team", web.PageData{Title: messages.Text("team.title"), MenuItem: "team", Data: data})
}
