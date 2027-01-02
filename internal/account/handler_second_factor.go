// The page of the own one-time code (/account/second-factor) and its forms: set up an app, new recovery codes, remove it.

package account

import (
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/web"
)

// secondFactorPath is the page of the own one-time code.
const secondFactorPath = "/account/second-factor"

// secondFactorCard feeds the card "Zwei-Faktor-Anmeldung" on "Mein Konto" (fragment account_second_factor).
type secondFactorCard struct {
	Status   *secondfactor.Status // nil = not set up
	IsLocked bool                 // during an impersonation, which sees no status either
}

// secondFactorData feeds the page of the own one-time code (fragment second_factor_content). It shows exactly one of three states: the
// recovery codes just created, the app that is set up, or the form to set one up.
type secondFactorData struct {
	// RecoveryCodes are shown once. A function, so that the codes appear neither in {{dump .}} nor in a log line; nil without any.
	RecoveryCodes func() []string
	// Notice says which area has led here; nil without one. With RecoveryCodes it is the way back.
	Notice *secondFactorNotice
	// Status is the app that is set up; nil without one.
	Status *secondfactor.Status
	// Replace and Remove are the two forms for an app that is set up.
	Replace, Remove secondFactorChangeForm
	// Setup is the QR code for a new app; nil without APP_SECRET_KEY.
	Setup      *secondfactor.Setup
	SetupError string            // above the form: the QR code is not valid any more
	Errors     map[string]string // next to its fields
	// ServerTime is shown because phone and server have to agree on it.
	ServerTime time.Time
}

// secondFactorChangeForm feeds the fields of the forms that need the password and a code (fragment second_factor_change_fields).
type secondFactorChangeForm struct {
	Name        string // prefix of the ids, which have to differ on one page
	CanNeedCode bool   // shows the field for the one-time code of Keycloak (Service.CanNeedCode)
	Error       string
}

// showSecondFactor (GET /account/second-factor, logged in) shows the own one-time code or the form to set one up. 403 during an impersonation and
// for an account that has no code and gets into neither the admin nor the management area.
func (h *Handler) showSecondFactor(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	data, err := h.loadSecondFactorData(r, currentUser, r.URL.Query().Get(requiredAreaParameter))
	if err == nil && data.Status == nil {
		data.Setup, err = h.service.BeginSecondFactor(currentUser)
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.answerSecondFactor(w, r, http.StatusOK, data)
}

// loadSecondFactorData returns the page for the stored state of the account, without a QR code. requiredArea is the area that has led here, as sent by the
// browser. Errors as with Service.LoadSecondFactor.
func (h *Handler) loadSecondFactorData(r *http.Request, currentUser *auth.CurrentUser, requiredArea string) (secondFactorData, error) {
	status, err := h.service.LoadSecondFactor(r.Context(), currentUser)
	notice := h.service.newSecondFactorNotice(currentUser, requiredArea)
	if notice != nil {
		notice.HasOwnCode = status != nil
	}
	canNeedCode := h.service.CanNeedCode(currentUser.User)
	return secondFactorData{Status: status, Notice: notice, ServerTime: time.Now(), Replace: secondFactorChangeForm{Name: "replace", CanNeedCode: canNeedCode},
		Remove: secondFactorChangeForm{Name: "remove", CanNeedCode: canNeedCode}}, err
}

// answerSecondFactor answers with the page or, for HTMX, with its content and status 200.
func (h *Handler) answerSecondFactor(w http.ResponseWriter, r *http.Request, status int, data secondFactorData) {
	if web.IsPartial(r) {
		h.render.Partial(w, http.StatusOK, "second_factor_content", data)
		return
	}
	h.render.Page(w, r, status, "second_factor",
		web.PageData{Title: messages.Text("account.second_factor_title"), MenuItem: "account", Data: data})
}

// answerRecoveryCodes answers with new recovery codes, for the only time. It loads nothing any more: an error now would lose them. Whoever came because an area
// asks for the code finds the way back into it.
func (h *Handler) answerRecoveryCodes(w http.ResponseWriter, r *http.Request, recoveryCodes []string) {
	h.answerSecondFactor(w, r, http.StatusOK, secondFactorData{RecoveryCodes: func() []string { return recoveryCodes },
		Notice: h.service.newSecondFactorNotice(auth.CurrentUserFrom(r.Context()), r.PostFormValue(requiredAreaParameter))})
}

// answerRefusal shows the page once more after wrong input; complete adds the messages. Not for a visitor who is gone: loading the page would only leave an error
// in the log.
func (h *Handler) answerRefusal(w http.ResponseWriter, r *http.Request, status int, complete func(*secondFactorData, *auth.CurrentUser) error) {
	if r.Context().Err() != nil {
		h.render.Fail(w, r, credentials.ErrBusy)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	data, err := h.loadSecondFactorData(r, currentUser, r.PostFormValue(requiredAreaParameter))
	if err == nil {
		err = complete(&data, currentUser)
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.answerSecondFactor(w, r, status, data)
}

// setUpSecondFactor (POST /account/second-factor, fields setup_token, new_code, current_password, required) sets up the app of the QR code and shows the recovery
// codes, only in this answer (Service.SetUpSecondFactor). Wrong input shows the same QR code again, with 422 without HTMX. 403 like
// showSecondFactor, 409 if a code is set up already.
func (h *Handler) setUpSecondFactor(w http.ResponseWriter, r *http.Request) {
	token := r.PostFormValue("setup_token")
	recoveryCodes, err := h.service.SetUpSecondFactor(r.Context(), auth.CurrentUserFrom(r.Context()),
		secondFactorSetup{Token: token, NewCode: r.PostFormValue("new_code"), Password: r.PostFormValue("current_password")})
	if err == nil {
		h.answerRecoveryCodes(w, r, recoveryCodes)
		return
	}
	setupError, fieldErrors, status := describeSetupError(err)
	if status == 0 {
		h.render.Fail(w, r, err)
		return
	}
	h.answerRefusal(w, r, status, func(data *secondFactorData, currentUser *auth.CurrentUser) (err error) {
		if data.Status != nil {
			return errSecondFactorExists // set up in another tab since
		}
		data.SetupError, data.Errors = setupError, fieldErrors
		data.Setup, err = h.service.ResumeSecondFactor(currentUser, token)
		return err
	})
}

// describeSetupError returns the messages for a refused setup, above the form or next to a field, and the status of the page without HTMX. Status 0: err
// belongs to no field.
func describeSetupError(err error) (setupError string, fieldErrors map[string]string, status int) {
	switch {
	case errors.Is(err, secondfactor.ErrInvalidSetup):
		return messages.Text("account.second_factor_setup_expired"), nil, http.StatusUnprocessableEntity
	case errors.Is(err, secondfactor.ErrWrongCode):
		return "", map[string]string{"new_code": messages.Text("account.second_factor_new_code_wrong")}, http.StatusUnprocessableEntity
	case errors.Is(err, credentials.ErrPossiblyCodeInKeycloak): // before ErrInvalidCredentials, which it is as well
		return "", map[string]string{"current_password": messages.Text("account.second_factor_elsewhere")}, http.StatusUnprocessableEntity
	}
	message, status := describeOwnPasswordError(err, false) // the form has no field for a code of Keycloak
	return "", map[string]string{"current_password": message}, status
}

// replaceRecoveryCodes (POST /account/second-factor/recovery-codes, fields current_password, code, second_factor_code) shows new recovery codes, only in this
// answer (Service.ReplaceRecoveryCodes). 403 during an impersonation, 409 without a code; wrong input shows the page again.
func (h *Handler) replaceRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	recoveryCodes, err := h.service.ReplaceRecoveryCodes(r.Context(), auth.CurrentUserFrom(r.Context()), readSecondFactorChange(r))
	if err != nil {
		h.refuseSecondFactorChange(w, r, err, func(data *secondFactorData) *secondFactorChangeForm { return &data.Replace })
		return
	}
	h.answerRecoveryCodes(w, r, recoveryCodes)
}

// removeSecondFactor (POST /account/second-factor/remove, fields like replaceRecoveryCodes) removes the app (Service.RemoveSecondFactor) and goes back to the
// page with a message, or to "Mein Konto" if the account cannot set up a new one. Errors like replaceRecoveryCodes.
func (h *Handler) removeSecondFactor(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if err := h.service.RemoveSecondFactor(r.Context(), currentUser, readSecondFactorChange(r)); err != nil {
		h.refuseSecondFactorChange(w, r, err, func(data *secondFactorData) *secondFactorChangeForm { return &data.Remove })
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("account.second_factor_removed"))
	if canSetUpSecondFactor(currentUser) {
		web.Redirect(w, r, secondFactorPath)
		return
	}
	web.Redirect(w, r, "/account")
}

// readSecondFactorChange reads what both forms for an app that is set up ask for.
func readSecondFactorChange(r *http.Request) secondFactorChange {
	return secondFactorChange{Current: readCurrentPassword(r), Code: r.PostFormValue("second_factor_code")}
}

// refuseSecondFactorChange answers err of a change that needs password and code. selectForm returns the form that was sent; it gets the message. One message
// for both: it does not tell which one was wrong.
func (h *Handler) refuseSecondFactorChange(w http.ResponseWriter, r *http.Request, err error, selectForm func(*secondFactorData) *secondFactorChangeForm) {
	message, status := messages.Text("account.password_or_second_factor_wrong"), http.StatusUnprocessableEntity
	if !errors.Is(err, secondfactor.ErrWrongCode) && !errors.Is(err, credentials.ErrInvalidCredentials) {
		message, status = describeOwnPasswordError(err, false)
	}
	if status == 0 {
		h.render.Fail(w, r, err)
		return
	}
	h.answerRefusal(w, r, status, func(data *secondFactorData, _ *auth.CurrentUser) error {
		if data.Status == nil {
			return errNoSecondFactor // removed since
		}
		selectForm(data).Error = message
		return nil
	})
}
