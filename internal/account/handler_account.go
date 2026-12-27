// "Mein Konto": the page and its forms for profile, e-mail address and password, and the end of an impersonation.

package account

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// ---------- Mein Konto ----------

// profileForm feeds the "Profil" form on the account page. Values is named like
// in the other forms, so that all of them can use the profile_fields fragment.
type profileForm struct {
	Values auth.Profile
	Errors map[string]string
}

// emailForm feeds the "E-Mail ändern" form: the previous address and the
// new one including repetition (shown again on errors).
type emailForm struct {
	CurrentEmail string
	Email        string
	EmailConfirm string
	Errors       map[string]string
	// EmailConfirmedAt is when the current address was confirmed (nil = not confirmed);
	// CanSendConfirmation shows the button "Bestätigung senden" (mail server on).
	EmailConfirmedAt    *time.Time
	CanSendConfirmation bool
}

// passwordForm feeds the "Passwort ändern" form (fields are never pre-filled).
type passwordForm struct {
	Errors map[string]string
}

// accountData feeds the "Mein Konto" page.
type accountData struct {
	Owner    accountOwner
	Profile  profileForm
	Email    emailForm
	Password passwordForm
	// ColorMode is the stored colour mode (auth.ColorMode...) for the card "Farbschema".
	ColorMode string
	// Discord is the Discord section (link, server, messages); nil when the connection is
	// off. Filled by renderAccount, whatever form the page is shown for.
	Discord *discord.AccountSection
	// Notifications is the block "Benachrichtigungen" (topic × channel); nil while no
	// channel is active (Discord and mail server off). Filled by renderAccount as well.
	Notifications *notificationsSection
}

// accountOwner is what the account page shows about the own account besides the forms:
// the address it is logged in with, the roles and whether the profile is complete. Not the
// whole auth.User – templates get only what the viewer may see, and the LAN card stays in
// the admin area.
type accountOwner struct {
	Email             string
	Roles             []roleBadge
	IsProfileComplete bool
}

// roleBadge is a role as the badge on the account page shows it (fragment role_badge).
type roleBadge struct {
	Name  string
	Color string
}

// newAccountOwner builds the account summary from the logged-in user.
func newAccountOwner(user auth.User) accountOwner {
	owner := accountOwner{Email: user.Email, IsProfileComplete: user.Profile.IsComplete()}
	for _, role := range user.Roles {
		owner.Roles = append(owner.Roles, roleBadge{Name: role.Name, Color: role.Color})
	}
	return owner
}

// newAccountData fills all forms of the account page with the stored
// values; on errors the handler then replaces the affected form.
func (h *Handler) newAccountData(currentUser *auth.CurrentUser) accountData {
	return accountData{
		Owner:     newAccountOwner(currentUser.User),
		Profile:   profileForm{Values: currentUser.Profile},
		Email:     h.newEmailForm(currentUser.User),
		ColorMode: currentUser.ColorMode,
	}
}

// newEmailForm returns the empty "E-Mail ändern" form for the stored state of user,
// including the confirmation status of the address.
func (h *Handler) newEmailForm(user auth.User) emailForm {
	return emailForm{CurrentEmail: user.Email, EmailConfirmedAt: user.EmailConfirmedAt,
		CanSendConfirmation: h.service.CanSendConfirmation()}
}

// showAccount (GET /account) shows profile, email, roles and the password form
// of the logged-in user.
func (h *Handler) showAccount(w http.ResponseWriter, r *http.Request) {
	h.renderAccount(w, r, http.StatusOK, h.newAccountData(auth.CurrentUserFrom(r.Context())))
}

// renderAccount shows the account page (on errors without HTMX with status 422) together
// with the Discord section and the notification preferences of the logged-in account.
func (h *Handler) renderAccount(w http.ResponseWriter, r *http.Request, status int, data accountData) {
	currentUser := auth.CurrentUserFrom(r.Context())
	discordSection, notificationsSection, err := h.service.loadSections(r.Context(), currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Discord, data.Notifications = discordSection, notificationsSection
	h.render.Page(w, r, status, "account", web.PageData{Title: messages.Text("account.page_title"), MenuItem: "account", Data: data})
}

// updateProfile (POST /account/profile) saves the personal details
// (nickname, name, address, date of birth, clan). The email address is changed
// only via changeEmail – here the stored one remains. With HTMX only the
// form is replaced, without HTMX a redirect follows.
func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	form, err := h.saveProfile(r, currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.respondAccountForm(w, r, currentUser, accountFormResponse{
		fieldErrors: form.Errors, errorStatus: http.StatusUnprocessableEntity, partialName: "account_profile_form", submittedForm: form,
		showSubmittedForm: func(data *accountData) { data.Profile = form },
		successMessage:    messages.Text("account.profile_saved"), savedForm: form,
	})
}

// saveProfile reads the personal details from the form of r and saves them for the logged-in account
// (updateProfile and completeProfile). Field errors come back in the form, every other error as err.
func (h *Handler) saveProfile(r *http.Request, currentUser *auth.CurrentUser) (profileForm, error) {
	form := profileForm{Values: auth.ReadProfileForm(r)}
	form.Values.Email = currentUser.Email
	err := h.service.SaveProfile(r.Context(), currentUser, form.Values)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		form.Errors = fieldErrors
		return form, nil
	}
	return form, err
}

// accountFormResponse describes the answer to one of the forms on "Mein Konto" (profile,
// e-mail, password) for respondAccountForm.
type accountFormResponse struct {
	// fieldErrors decides between the error and the success answer.
	fieldErrors map[string]string
	// errorStatus is the status of the whole page with field errors (without HTMX).
	errorStatus int
	// partialName is the fragment of the form, swapped by HTMX.
	partialName string
	// submittedForm is the form with its errors; showSubmittedForm puts it into the whole
	// page (without HTMX).
	submittedForm     any
	showSubmittedForm func(*accountData)
	// successMessage is the toast or flash after saving, savedForm the fragment shown then.
	successMessage string
	savedForm      any
}

// respondAccountForm answers a form on "Mein Konto" the same way for all of them: field
// errors go back as the HTMX fragment with status 200 (HTMX swaps no 4xx) or, without HTMX,
// as the whole page with errorStatus; success shows a toast and the fragment with HTMX, otherwise a
// flash and a redirect to /account.
func (h *Handler) respondAccountForm(w http.ResponseWriter, r *http.Request, currentUser *auth.CurrentUser, response accountFormResponse) {
	if len(response.fieldErrors) > 0 {
		if web.IsHTMX(r) {
			h.render.Partial(w, http.StatusOK, response.partialName, response.submittedForm)
			return
		}
		data := h.newAccountData(currentUser)
		response.showSubmittedForm(&data)
		h.renderAccount(w, r, response.errorStatus, data)
		return
	}
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, response.successMessage)
		h.render.Partial(w, http.StatusOK, response.partialName, response.savedForm)
		return
	}
	web.SetFlash(w, web.KindSuccess, response.successMessage)
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}

// changeEmail (POST /account/email, locked during an impersonation: 403) changes the own email address, with which
// one logs in (Service.ChangeEmail). With HTMX only the form is replaced (then with the new address as the
// current one), without HTMX a redirect follows.
func (h *Handler) changeEmail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	form := h.newEmailForm(currentUser.User)
	form.Email = strings.TrimSpace(r.PostFormValue("email"))
	form.EmailConfirm = strings.TrimSpace(r.PostFormValue("email_confirm"))

	err := h.service.ChangeEmail(r.Context(), currentUser, emailChange{Email: form.Email, EmailConfirm: form.EmailConfirm,
		CurrentPassword: r.PostFormValue("current_password")})
	fieldErrors, errorStatus, err := splitChangeError(err)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	form.Errors = fieldErrors

	// A new address is not confirmed any more (auth.Store.ChangeOwnEmail)
	h.respondAccountForm(w, r, currentUser, accountFormResponse{
		fieldErrors: form.Errors, errorStatus: errorStatus, partialName: "account_email_form", submittedForm: form,
		showSubmittedForm: func(data *accountData) { data.Email = form },
		successMessage:    messages.Text("account.email_changed"),
		savedForm:         emailForm{CurrentEmail: form.Email, CanSendConfirmation: form.CanSendConfirmation},
	})
}

// changePassword (POST /account/password) changes the own password (Service.ChangePassword). Locked during an
// impersonation (403).
func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	err := h.service.ChangePassword(r.Context(), currentUser, passwordChange{CurrentPassword: r.PostFormValue("current_password"),
		NewPassword: r.PostFormValue("password"), PasswordConfirm: r.PostFormValue("password_confirm")})
	fieldErrors, errorStatus, err := splitChangeError(err)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	form := passwordForm{Errors: fieldErrors}
	h.respondAccountForm(w, r, currentUser, accountFormResponse{
		fieldErrors: form.Errors, errorStatus: errorStatus, partialName: "account_password_form", submittedForm: form,
		showSubmittedForm: func(data *accountData) { data.Password = form },
		successMessage:    messages.Text("account.password_changed"), savedForm: passwordForm{},
	})
}

// splitChangeError takes the result of ChangeEmail and ChangePassword apart: the messages next to the fields with
// the status of the page without HTMX, or an error that belongs to no field. Both nil: changed.
func splitChangeError(err error) (fieldErrors web.FieldErrors, status int, remaining error) {
	if errors.As(err, &fieldErrors) {
		return fieldErrors, http.StatusUnprocessableEntity, nil
	}
	if message, status := describeOwnPasswordError(err); message != "" {
		return web.FieldErrors{"current_password": message}, status, nil
	}
	return nil, 0, err
}

// describeOwnPasswordError returns the message below the field of the current password and the status of the
// page without HTMX; an empty message if err has nothing to do with the current password.
func describeOwnPasswordError(err error) (message string, status int) {
	switch {
	case errors.Is(err, credentials.ErrNoPassword):
		return messages.Text("account.no_password"), http.StatusUnprocessableEntity
	case errors.Is(err, credentials.ErrInvalidCredentials):
		return messages.Text("account.current_password_wrong"), http.StatusUnprocessableEntity
	case errors.Is(err, ratelimit.ErrTooManyRunning): // before ErrTooManyAttempts, which it wraps
		return messages.Text("account.password_check_running"), http.StatusTooManyRequests
	case errors.Is(err, ratelimit.ErrTooManyAttempts):
		return messages.Text("account.too_many_attempts"), http.StatusTooManyRequests
	}
	return "", 0
}

// ---------- Impersonation ----------

// endImpersonation (POST /impersonation/end, logged in only) ends the impersonation;
// the session continues as the real user. Success: flash and redirect to
// the page of the taken-over account in user management. Without a running
// impersonation simply to the home page.
func (h *Handler) endImpersonation(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if !currentUser.IsImpersonating() {
		web.Redirect(w, r, "/")
		return
	}
	if err := h.service.EndImpersonation(r.Context(), currentUser); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindInfo, messages.Text("account.impersonation_ended"))
	web.Redirect(w, r, fmt.Sprintf("/admin/users/%d", currentUser.ID))
}
