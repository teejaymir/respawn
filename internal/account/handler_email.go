// "Mein Konto": the form for the own e-mail address and the buttons for a new one that waits for its confirmation.

package account

import (
	"net/http"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
)

// emailForm feeds the "E-Mail ändern" form: the previous address and the
// new one including repetition (shown again on errors).
type emailForm struct {
	CurrentEmail string
	Email        string
	EmailConfirm string
	CanNeedCode  bool // shows the field for the one-time code (Service.CanNeedCode)
	Errors       map[string]string
	// EmailConfirmedAt is when the current address was confirmed (nil = not confirmed);
	// CanSendConfirmation shows the button "Bestätigung senden" (mail server on).
	EmailConfirmedAt    *time.Time
	CanSendConfirmation bool
	// Noted is a new address that replaces CurrentEmail once it was confirmed; nil without one. IsConfirmationRequired: a new address
	// will be noted first.
	Noted                  *emailconfirm.AddressChange
	IsConfirmationRequired bool
}

// newEmailForm returns the empty "E-Mail ändern" form for the stored state of user,
// including the confirmation status of the address. What is noted is loaded separately (Service.LoadNotedEmail).
func (h *Handler) newEmailForm(user auth.User) emailForm {
	return emailForm{CurrentEmail: user.Email, CanNeedCode: h.service.CanNeedCode(user), EmailConfirmedAt: user.EmailConfirmedAt,
		CanSendConfirmation: h.service.CanSendConfirmation(), IsConfirmationRequired: h.service.IsNewEmailNotedFirst()}
}

// changeEmail (POST /account/email, locked during an impersonation: 403) changes the own email address, with which
// one logs in, or notes the new one until it was confirmed (Service.ChangeEmail). With HTMX only the form is replaced (then with the
// new address as the current or the noted one), without HTMX a redirect follows.
func (h *Handler) changeEmail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	form := h.newEmailForm(currentUser.User)
	form.Email = strings.TrimSpace(r.PostFormValue("email"))
	form.EmailConfirm = strings.TrimSpace(r.PostFormValue("email_confirm"))

	noted, err := h.service.ChangeEmail(r.Context(), currentUser, emailChange{Email: form.Email, EmailConfirm: form.EmailConfirm,
		Current: readCurrentPassword(r), ClientIP: clientip.From(r)})
	fieldErrors, errorStatus, err := splitChangeError(err, form.CanNeedCode)
	// The form is shown again, with what was noted before. Not to a visitor who is gone: that would only leave an error in the log
	if err == nil && len(fieldErrors) > 0 && r.Context().Err() == nil {
		form.Noted, err = h.service.LoadNotedEmail(r.Context(), currentUser)
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	form.Errors = fieldErrors

	// A new address is not confirmed any more (auth.Store.ChangeOwnEmail); a noted one leaves the current one alone
	savedForm := emailForm{CurrentEmail: form.Email, CanNeedCode: form.CanNeedCode, CanSendConfirmation: form.CanSendConfirmation}
	successMessage := messages.Text("account.email_changed")
	if noted != nil {
		savedForm = h.newEmailForm(currentUser.User)
		savedForm.Noted = noted
		successMessage = messages.TextWith("account.email_noted", noted.Email)
	}
	h.respondAccountForm(w, r, currentUser, accountFormResponse{
		fieldErrors: form.Errors, errorStatus: errorStatus, partialName: "account_email_form", submittedForm: form,
		showSubmittedForm: func(data *accountData) { data.Email = form },
		successMessage:    successMessage, savedForm: savedForm,
	})
}

// resendNotedEmail (POST /account/email-change/resend, locked during an impersonation: 403) sends the link to the noted address once
// more. The form comes back with the new time limit (HTMX), without HTMX a redirect follows. Errors as message: 409 if nothing is
// noted any more, 429 by the limits, 502 or 503 if the mail cannot be sent.
func (h *Handler) resendNotedEmail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	noted, err := h.service.ResendNotedEmail(r.Context(), currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	form := h.newEmailForm(currentUser.User)
	form.Noted = noted
	h.respondAccountForm(w, r, currentUser, accountFormResponse{partialName: "account_email_form", savedForm: form,
		successMessage: messages.TextWith("account.email_noted", noted.Email)})
}

// discardNotedEmail (POST /account/email-change/discard, locked during an impersonation: 403) drops the noted address. The form
// comes back without it (HTMX), without HTMX a redirect follows. 409 if nothing is noted any more.
func (h *Handler) discardNotedEmail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	if err := h.service.DiscardNotedEmail(r.Context(), currentUser); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.respondAccountForm(w, r, currentUser, accountFormResponse{partialName: "account_email_form",
		savedForm: h.newEmailForm(currentUser.User), successMessage: messages.Text("account.email_note_discarded")})
}
