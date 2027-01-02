// User management: list with search, create, edit.

package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/web"
)

// usersPerPage: entries per page in the user list.
const usersPerPage = 25

// ---------- List ----------

// userListData feeds the user list and search results (fragment admin_user_results).
type userListData struct {
	Query  string
	RoleID int64
	// Source is the selected access filter (one of the auth.SourceFilter constants or empty).
	Source string
	Roles  []auth.Role
	Users  []userListRow
	Total  int
	web.Pagination
	CanCreate bool
	// UserCount is the number of all accounts, whatever the filter (Total counts the matches);
	// CanManageRoles turns the tile with the number of roles into a link to the role pages. Both only
	// feed the figures above the search, which the HTMX search never replaces.
	UserCount      int
	CanManageRoles bool
}

// userListRow is a row of the user list; CanImpersonate shows the "Übernehmen" button,
// HasInternalNote the mark "Notiz" (only the fact, never the text).
type userListRow struct {
	auth.User
	CanImpersonate  bool
	HasInternalNote bool
}

// listUsers (GET /admin/users, users.view) shows the figures of the accounts and roles, the user list
// with search and the filters role and access. The search sends HTMX requests; then only the result
// table is replaced.
func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page := web.PageNumber(r)
	roleID, _ := strconv.ParseInt(r.URL.Query().Get("role"), 10, 64)
	query := r.URL.Query().Get("q")
	source := knownSourceFilter(r.URL.Query().Get("source"))

	userPage, err := h.service.ListUsers(r.Context(), auth.UserFilter{
		Query: query, RoleID: roleID, Source: source, Limit: usersPerPage, Offset: web.Offset(page, usersPerPage),
	})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	roles, err := h.service.ListRoles(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// "Übernehmen" button only where the server would also allow the impersonation
	currentUser := auth.CurrentUserFrom(r.Context())
	rows := make([]userListRow, len(userPage.Users))
	for i, user := range userPage.Users {
		rows[i] = userListRow{User: user, CanImpersonate: canImpersonate(currentUser, user), HasInternalNote: userPage.HasInternalNote[user.ID]}
	}

	data := userListData{
		Query: query, RoleID: roleID, Source: source, Roles: roles, Users: rows, Total: userPage.Total,
		Pagination: web.NewPagination(page, userPage.Total, usersPerPage, func(page int) string {
			return userListURL(query, roleID, source, page)
		}),
		CanCreate: currentUser.Can(auth.PermUsersManage),
	}

	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_user_results", data)
		return
	}

	// The figures above the search are only needed for the whole page, not for the search results
	data.CanManageRoles = currentUser.Can(auth.PermRolesManage)
	if data.UserCount, err = h.service.CountUsers(r.Context()); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_users", messages.Text("admin.users_title"), "users", data)
}

// knownSourceFilter returns the access filter of the request if it is one of the fixed
// values, otherwise "" (no filter), so the selected value never carries arbitrary input into pages or links.
func knownSourceFilter(source string) string {
	switch source {
	case auth.SourceFilterLocal, auth.SourceFilterKeycloak, auth.SourceFilterNoPassword, auth.SourceFilterIncomplete:
		return source
	}
	return ""
}

// userListURL builds the address of a result page incl. filters (for paging and browser history).
func userListURL(query string, roleID int64, source string, page int) string {
	filter := url.Values{"q": {query}, "source": {source}}
	if roleID > 0 {
		filter.Set("role", strconv.FormatInt(roleID, 10))
	}
	return web.ListURL("/admin/users", filter, page)
}

// ---------- Form ----------

// roleOption is a role checkbox in the user form.
type roleOption struct {
	auth.Role
	IsChecked  bool
	IsDisabled bool
}

// userFormData feeds the user form (fragment admin_user_form).
type userFormData struct {
	IsNew          bool
	User           auth.User // existing user (empty when IsNew)
	Values         auth.UserInput
	Roles          []roleOption
	Errors         map[string]string
	CanEditProfile bool
	CanEditRoles   bool
	CanDelete      bool
	IsSelf         bool
	CanImpersonate bool
	// IsImpersonating: the viewer is impersonating somebody, so the form cannot be saved.
	IsImpersonating bool
	// Source, IsLinked, HasLocalPassword and IsProfileComplete describe the stored state of an
	// existing account for the "Zugang" section (all false/empty for a new user).
	Source            string
	IsLinked          bool
	HasLocalPassword  bool
	IsProfileComplete bool
	// IsKeycloakSyncShown: the account is linked, not the first administrator and the sync is
	// on, so the form explains what Keycloak receives. KeycloakGroupNames are the role names
	// from Respawn (not read from Keycloak).
	IsKeycloakSyncShown bool
	// IsDisabledOnDeletion: deleting the account disables the linked Keycloak account first
	// (also without account synchronisation).
	IsDisabledOnDeletion bool
	KeycloakGroupNames   []string
	// DiscordLink is the account's Discord link (nil = none or not loaded); CanUnlinkDiscord:
	// the viewer has discord.manage and gets the button to remove it.
	DiscordLink      *discord.Link
	CanUnlinkDiscord bool
	// CanMarkEmailConfirmed: the address is not confirmed and the viewer may edit the account,
	// so the page offers „Als bestätigt markieren“.
	CanMarkEmailConfirmed bool
	// IsOutOfBand: the status of the address goes along with the answer to the saved form and replaces the one on the page.
	IsOutOfBand bool
	// InternalNote is the card of the orga's note (nil = new user, or not loaded for the form
	// fragment, which does not show it).
	InternalNote *internalNoteView
	// SecondFactor is the card of the one-time code (nil like InternalNote, and for whoever may not remove the code).
	SecondFactor *secondFactorView
	// FormVersion is the state of the account the form was loaded with (web.FormatFormVersion); "" when IsNew.
	FormVersion string
}

// roleOptions builds the role checkboxes; roles with permissions one does not hold are locked.
// Superuser roles are locked as well when the account is the first administrator.
func roleOptions(currentUser *auth.CurrentUser, roles []auth.Role, selectedRoleIDs []int64, isEditable, isFirstAdmin bool) []roleOption {
	options := make([]roleOption, len(roles))
	for index, role := range roles {
		options[index] = roleOption{
			Role:       role,
			IsChecked:  slices.Contains(selectedRoleIDs, role.ID),
			IsDisabled: !isEditable || !currentUser.CanAssign(role) || (isFirstAdmin && role.IsSuperuser),
		}
	}
	return options
}

// newUserFormData assembles all data for the user form (target nil = new user).
func (h *Handler) newUserFormData(currentUser *auth.CurrentUser, target *auth.User, values auth.UserInput, roles []auth.Role, fieldErrors map[string]string) userFormData {
	rights := rightsFor(currentUser, target)
	data := userFormData{
		IsNew:          target == nil,
		Values:         values,
		Roles:          roleOptions(currentUser, roles, values.RoleIDs, rights.canEditRoles, target != nil && target.IsFirstAdmin),
		Errors:         fieldErrors,
		CanEditProfile: rights.canEditProfile,
		CanEditRoles:   rights.canEditRoles,
		CanDelete:      rights.canDelete,
		IsSelf:         rights.isSelf,

		IsImpersonating: currentUser.IsImpersonating(),
	}
	if target != nil {
		data.User = *target
		data.FormVersion = web.FormatFormVersion(target.UpdatedAt)
		data.Source = target.Source()
		data.IsLinked = target.KeycloakSubject != ""
		data.HasLocalPassword = target.HasLocalPassword
		data.IsProfileComplete = target.Profile.IsComplete()
		data.CanImpersonate = canImpersonate(currentUser, *target)
		data.CanMarkEmailConfirmed = !target.IsEmailConfirmed() && rights.canEditProfile && !currentUser.IsImpersonating()
		data.IsKeycloakSyncShown = data.IsLinked && !target.IsFirstAdmin && h.keycloakSync.IsAccountSyncEnabled()
		data.IsDisabledOnDeletion = data.IsLinked && !target.IsFirstAdmin && h.keycloakSync.IsConnectionUsable()
		if data.IsKeycloakSyncShown {
			for _, role := range target.Roles {
				data.KeycloakGroupNames = append(data.KeycloakGroupNames, role.Name)
			}
		}
	}
	return data
}

// addPageCards loads what the page of an existing account shows beside the form: the internal
// note of the orga, the one-time code and the Discord link. The form fragment alone does not need them.
func (h *Handler) addPageCards(ctx context.Context, currentUser *auth.CurrentUser, data *userFormData) error {
	note, err := h.service.GetInternalNote(ctx, data.User.ID)
	if err != nil {
		return err
	}
	data.InternalNote = newInternalNoteView(currentUser, data.User, note)
	if err := h.addSecondFactor(ctx, currentUser, data); err != nil {
		return err
	}
	return h.addDiscordLink(ctx, currentUser, data)
}

// addDiscordLink loads the Discord link of an existing account for the page.
func (h *Handler) addDiscordLink(ctx context.Context, currentUser *auth.CurrentUser, data *userFormData) error {
	link, err := h.service.GetDiscordLink(ctx, data.User.ID)
	if err != nil || link == nil {
		return err
	}
	data.DiscordLink = link
	data.CanUnlinkDiscord = currentUser.Can(discord.PermManage)
	return nil
}

// inputFromUser copies the stored values of an account into the form.
func inputFromUser(user auth.User) auth.UserInput {
	return auth.UserInput{
		Profile:   user.Profile,
		LANCardID: user.LANCardID,
		IsActive:  user.IsActive,
		RoleIDs:   user.RoleIDs(),
	}
}

// readUserForm reads account and profile fields incl. LAN card and the ticked roles from the form.
func readUserForm(r *http.Request) UserForm {
	form := UserForm{
		Profile:   auth.ReadProfileForm(r),
		LANCardID: r.PostFormValue("lan_card_id"),
		Password:  r.PostFormValue("password"),
		IsActive:  r.PostFormValue("is_active") == "on",
		RoleIDs:   map[int64]bool{},
	}
	for _, value := range r.PostForm["roles"] {
		if id, err := strconv.ParseInt(value, 10, 64); err == nil {
			form.RoleIDs[id] = true
		}
	}
	return form
}

// ---------- Create ----------

// showNewUserForm (GET /admin/users/new) shows the empty form; the default roles are preselected.
func (h *Handler) showNewUserForm(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	roles, err := h.service.ListRoles(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	values := auth.UserInput{IsActive: true, RoleIDs: defaultRoleIDs(roles)}
	h.render.AdminPage(w, r, http.StatusOK, "admin_user", messages.Text("admin.user_new_title"), "users", h.newUserFormData(currentUser, nil, values, roles, nil))
}

// createUser (POST /admin/users) creates an account and redirects to its edit page. Anyone who may not
// assign roles always creates users with the default roles. During an impersonation it answers 403
// (see Service.CreateUser).
func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	// 1. Save; the form shows invalid input again
	currentUser := auth.CurrentUserFrom(r.Context())
	form := readUserForm(r)
	userID, err := h.service.CreateUser(r.Context(), currentUser, form)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderNewUserErrors(w, r, currentUser, form, fieldErrors)
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 2. On to the edit page of the new account
	web.SetFlash(w, web.KindSuccess, messages.TextWith("admin.user_created", strings.TrimSpace(form.Profile.Nickname)))
	web.Redirect(w, r, fmt.Sprintf("/admin/users/%d", userID))
}

// renderNewUserErrors shows the form of a new account again with what was entered, except the password.
func (h *Handler) renderNewUserErrors(w http.ResponseWriter, r *http.Request, currentUser *auth.CurrentUser, form UserForm, fieldErrors web.FieldErrors) {
	roles, err := h.service.ListRoles(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	input := newUserInput(currentUser, roles, form)
	input.Password = ""
	h.renderForm(w, r, http.StatusUnprocessableEntity, "admin_user", "admin_user_form", messages.Text("admin.user_new_title"), "users",
		h.newUserFormData(currentUser, nil, input, roles, fieldErrors))
}

// ---------- Edit ----------

// loadUserWithRoles loads the account from the path and all roles for the edit form; on
// errors the response is already written.
func (h *Handler) loadUserWithRoles(w http.ResponseWriter, r *http.Request) (auth.User, []auth.Role, bool) {
	user, found := web.LoadByPathID(h.render, w, r, "id", errNotFound, h.service.GetUser)
	if !found {
		return auth.User{}, nil, false
	}
	roles, err := h.service.ListRoles(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return auth.User{}, nil, false
	}
	return user, roles, true
}

// showUser (GET /admin/users/{id}) shows an account – editable or read-only, depending on the rights. 404 if there is none,
// also if it was deleted while the page loaded.
func (h *Handler) showUser(w http.ResponseWriter, r *http.Request) {
	user, roles, found := h.loadUserWithRoles(w, r)
	if !found {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	data := h.newUserFormData(currentUser, &user, inputFromUser(user), roles, nil)
	if err := h.addPageCards(r.Context(), currentUser, &data); err != nil {
		h.fail(w, r, err)
		return
	}
	h.render.AdminPage(w, r, http.StatusOK, "admin_user", user.Nickname, "users", data)
}

// updateUser (POST /admin/users/{id}) saves changes. Only what the user may change is applied – the rest
// stays, even if the form was tampered with. During an impersonation it answers 403 (the form can set
// passwords and addresses, which an impersonation never does). On one's own account password and e-mail
// address are not taken from this form: they change under "Mein Konto", which asks for the current password.
// With HTMX the answer also replaces the status of the address: its button confirms the address shown there.
// If somebody has saved the account since the form was loaded, nothing is saved and 409 asks to reload (with
// HTMX as a toast, the form stays).
func (h *Handler) updateUser(w http.ResponseWriter, r *http.Request) {
	userID, isValid := h.pathID(w, r)
	if !isValid {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	form := readUserForm(r)
	savedUser, err := h.service.UpdateUser(r.Context(), currentUser, userID, form, web.ReadFormVersion(r))
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderUserErrors(w, r, currentUser, form, fieldErrors)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.respondSaved(w, r, messages.Text("common.changes_saved"), fmt.Sprintf("/admin/users/%d", userID), "admin_user_saved",
		func() (any, error) {
			roles, err := h.service.ListRoles(r.Context())
			data := h.newUserFormData(currentUser, &savedUser, inputFromUser(savedUser), roles, nil)
			data.IsOutOfBand = true
			return data, err
		})
}

// renderUserErrors shows the form of an existing account again with what was entered, except the password;
// without HTMX the whole page.
func (h *Handler) renderUserErrors(w http.ResponseWriter, r *http.Request, currentUser *auth.CurrentUser, form UserForm, fieldErrors web.FieldErrors) {
	user, roles, found := h.loadUserWithRoles(w, r)
	if !found {
		return
	}
	input := applyUserForm(currentUser, user, roles, form)
	input.Password = ""
	data := h.newUserFormData(currentUser, &user, input, roles, fieldErrors)
	// With the current state the next attempt would overwrite what somebody saved meanwhile
	data.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	if !web.IsHTMX(r) {
		if err := h.addPageCards(r.Context(), currentUser, &data); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	h.renderForm(w, r, http.StatusUnprocessableEntity, "admin_user", "admin_user_form", user.Nickname, "users", data)
}
