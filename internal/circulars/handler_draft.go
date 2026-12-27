// HTTP: writing a circular mail – the editor of a draft, saving, deleting and the test mail.

package circulars

import (
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/mail"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Editor of a draft ----------

// formData feeds the editor (page management_circular_edit, fragment admin_circular_form).
type formData struct {
	IsNew    bool
	Circular CircularMail // saved circular mail (empty when IsNew)
	Values   Input
	Errors   map[string]string
	Editor   web.MarkdownEditor // text field with toolbar and preview
	Sources  *sourcesData       // recipients card of the page; nil for a new draft
	CanSend  bool               // saved draft and permission to send
	TestMail *testMailCard      // card of the test mail; nil for a new draft
	// FormVersion is the state of the draft the form was loaded with (web.FormatFormVersion); "" when IsNew
	FormVersion string
}

// testMailCard feeds the card that sends the test mail (fragment admin_circular_test_card).
type testMailCard struct {
	CircularID int64
	OwnEmail   string // address of the current user, the only recipient
}

// newFormData builds the editor data incl. the Markdown editor.
func (h *Handler) newFormData(r *http.Request, circular *CircularMail, values Input, fieldErrors map[string]string) formData {
	data := formData{IsNew: circular == nil, Values: values, Errors: fieldErrors}
	data.Editor = web.NewMarkdownEditor("circular-body", "body", values.Body, editorPreviewURL, editorUploadURL,
		auth.CurrentUserFrom(r.Context()).Can(media.PermUpload))
	data.Editor.IsRequired = true
	data.Editor.Note = messages.Text("circulars.editor_note")
	if circular != nil {
		data.Circular = *circular
		data.FormVersion = web.FormatFormVersion(circular.UpdatedAt)
	}
	return data
}

// readForm reads the editor form.
func readForm(r *http.Request) Input {
	input := Input{Subject: r.PostFormValue("subject"), Body: r.PostFormValue("body")}
	input.Normalize()
	return input
}

// renderFormWithErrors shows the editor with errors (web.InvalidForm). It keeps the submitted state of the
// draft: with the current one the next attempt would overwrite what somebody saved meanwhile.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, data formData) {
	data.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	h.render.InvalidForm(w, r, "admin_circular_form", data, func(status int) {
		title := messages.Text("circulars.new_title")
		if !data.IsNew {
			title = data.Circular.Subject
			sources, err := h.loadSources(r, data.Circular)
			if err != nil {
				h.render.Fail(w, r, err)
				return
			}
			data.Sources = &sources
		}
		h.render.ManagementPage(w, r, status, "management_circular_edit", title, areaMenuItem, data)
	})
}

// showNewForm (GET /management/circulars/new, circulars.manage) shows the empty editor.
func (h *Handler) showNewForm(w http.ResponseWriter, r *http.Request) {
	h.render.ManagementPage(w, r, http.StatusOK, "management_circular_edit", messages.Text("circulars.new_title"),
		areaMenuItem, h.newFormData(r, nil, Input{}, nil))
}

// createCircular (POST /management/circulars, circulars.manage) creates a draft and opens it.
// Invalid input shows the editor again (HTMX 200, otherwise 422).
func (h *Handler) createCircular(w http.ResponseWriter, r *http.Request) {
	// 1. Save; the editor shows invalid input again
	input := readForm(r)
	circular, err := h.service.Create(r.Context(), auth.CurrentUserFrom(r.Context()), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, nil, input, fieldErrors))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 2. Redirect to the draft
	web.SetFlash(w, web.KindSuccess, messages.Text("circulars.draft_saved"))
	web.Redirect(w, r, circularURL(circular.ID))
}

// updateCircular (POST /management/circulars/{id}, circulars.manage) saves a draft. With HTMX
// the form is replaced and a message shown, without HTMX a redirect with flash follows. A
// scheduled or sent circular mail answers 409, and so does a draft whose text somebody saved since the form
// was loaded.
func (h *Handler) updateCircular(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	if !circular.IsDraft() {
		h.render.Fail(w, r, errNotEditable)
		return
	}

	// 1. Save (the service checks the status again under the lock); the editor shows invalid input again
	input := readForm(r)
	updated, err := h.service.Update(r.Context(), circular.ID, web.ReadFormVersion(r), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		h.renderFormWithErrors(w, r, h.newFormData(r, &circular, input, fieldErrors))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}

	// 2. Response
	message := messages.Text("common.changes_saved")
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, circularURL(updated.ID), http.StatusSeeOther)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "admin_circular_form",
		h.newFormData(r, &updated, Input{Subject: updated.Subject, Body: updated.Body}, nil))
}

// deleteCircular (DELETE /management/circulars/{id}, circulars.manage) deletes a draft; its
// images stay in the media library. From the editor (?from=editor) it goes back to the list, in
// the list only the row disappears. A scheduled or sent circular mail answers 409.
func (h *Handler) deleteCircular(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	if err := h.service.Delete(r.Context(), circular.ID); err != nil {
		h.fail(w, r, err)
		return
	}

	message := messages.TextWith("circulars.deleted", circular.Subject)
	if r.URL.Query().Get("from") == "editor" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, listPath)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// ---------- Test mail ----------

// sendTestMail (POST /management/circulars/{id}/test-mail, circulars.manage) sends the saved
// circular mail to the confirmed address of the current user only and waits for the mail
// server. It needs the mail server switched on and the public address (503), a confirmed own
// address (422) and no user takeover (403: the mail would go to somebody else). With HTMX the
// answer is a toast, otherwise a flash message and a redirect.
func (h *Handler) sendTestMail(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	// An invalid ID gives 0, which no circular mail has: the service answers like for a missing one
	circularID, _ := web.PathID(r, "id")
	err := h.service.SendTestMail(r.Context(), currentUser, circularID)

	kind, message := web.KindSuccess, messages.TextWith("circulars.test_sent", currentUser.Email)
	var testMailError *TestMailError
	switch {
	case errors.As(err, &testMailError):
		kind, message = web.KindError, messages.TextWith("circulars.test_failed", mail.DescribeError(testMailError.Cause))
	case err != nil:
		h.fail(w, r, err)
		return
	}
	if web.IsPartial(r) {
		web.Toast(w, kind, message)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	web.SetFlash(w, kind, message)
	web.Redirect(w, r, circularURL(circularID))
}
