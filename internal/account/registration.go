// The page /register.

package account

import (
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/web"
)

const (
	// honeypotFieldName is the form field that only bots fill in (hidden by CSS).
	honeypotFieldName = "website"
	// formStampFieldName is the hidden form field with the signed stamp.
	formStampFieldName = "form_stamp"
)

// registrationData feeds the page register: the credential fields plus the form stamp and
// an optional notice above the form.
type registrationData struct {
	credentialsData
	// FormStamp is written into the hidden field form_stamp.
	FormStamp string
	// Notice is a message above the form (e.g. "please try again").
	Notice string
}

// showRegisterForm (GET /register) shows the registration form with a fresh form stamp. Without any
// account it goes to the initial setup.
func (h *Handler) showRegisterForm(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if h.redirectIfSetupPending(w, r) {
		return
	}
	h.renderRegister(w, r, http.StatusOK, registrationData{FormStamp: h.service.NewFormStamp()})
}

// redirectIfSetupPending redirects to the initial setup as long as there is no account, and reports
// whether the response is thereby already written. A participant registered before the first administrator
// would close /setup for good, and nobody could ever open the admin area.
func (h *Handler) redirectIfSetupPending(w http.ResponseWriter, r *http.Request) bool {
	hasAccounts, err := h.service.HasAccounts(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return true
	}
	if !hasAccounts {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return true
	}
	return false
}

// renderRegister shows the registration page with the entered values, never with the password.
func (h *Handler) renderRegister(w http.ResponseWriter, r *http.Request, status int, data registrationData) {
	data.Values.Password = ""
	h.render.Page(w, r, status, "register", web.PageData{
		Title:    messages.Text("account.register_title"),
		MenuItem: "register",
		Data:     data,
	})
}

// register (POST /register) creates an account (Service.Register) and logs it in directly. If its address has
// to be confirmed first, the page "Bitte bestätige deine E-Mail-Adresse" follows instead (it offers to send the
// mail again). Without any account it goes to the initial setup. Refused as automated: the form again with 422
// and a new stamp, without saying which trap fired; too many accounts or address lookups from one network: 429.
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfSetupPending(w, r) {
		return
	}

	// 1. Read the form and create the account
	input, fieldErrors := readCredentials(r)
	submission := registrationSubmission{Input: input, FieldErrors: fieldErrors, TypedEmail: r.PostFormValue("email"),
		Honeypot: r.PostFormValue(honeypotFieldName), FormStamp: r.PostFormValue(formStampFieldName), ClientIP: clientip.From(r)}
	created, err := h.service.Register(r.Context(), submission)

	// 2. Refused: show the form again. The valid stamp is reused, so a person fixing a typo does not have to
	//    wait for the minimum fill time again.
	data := registrationData{credentialsData: credentialsData{Values: input}, FormStamp: submission.FormStamp}
	var invalidFields web.FieldErrors
	switch {
	case errors.Is(err, errAutomatedRegistration):
		data.Notice, data.FormStamp = messages.Text("account.register_try_again"), h.service.NewFormStamp()
		h.renderRegister(w, r, http.StatusUnprocessableEntity, data)
		return
	case errors.Is(err, errTooManyRegistrations):
		data.Notice = messages.Text("account.register_rate_limited")
		h.renderRegister(w, r, http.StatusTooManyRequests, data)
		return
	case errors.Is(err, errTooManyAddressLookups):
		data.Notice = messages.Text("account.address_lookups_limited")
		h.renderRegister(w, r, http.StatusTooManyRequests, data)
		return
	case errors.As(err, &invalidFields):
		data.Errors = invalidFields
		h.renderRegister(w, r, http.StatusUnprocessableEntity, data)
		return
	case err != nil:
		h.render.Fail(w, r, err)
		return
	}

	// 3. Created: ask for the confirmation of the address or log in
	if created.Pending != nil {
		emailconfirm.RenderPendingPage(h.render, w, r, http.StatusOK,
			emailconfirm.PendingPageData{Email: created.Pending.Email, Error: created.Pending.Error})
		return
	}
	if err := h.sessions.Login(w, r, created.UserID, auth.WaivedPasswordProof(), auth.SecondFactorProof{}); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, web.ErrAccountNotFound))
		return
	}
	h.rememberDevice(w, r, input.Email)
	web.SetFlash(w, web.KindSuccess, messages.TextWith("account.registered", input.Nickname))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
