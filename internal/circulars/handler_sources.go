// HTTP: the recipient sources of a circular mail (part of the editor and of the read-only view).

package circulars

import (
	"net/http"
	"strconv"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// Messages of errors of the sources.
var (
	errSourceNotFound    = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.source_not_found")}
	errSourceInvalid     = &web.UserError{Message: messages.Text("circulars.source_invalid")}
	errReferenceNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("circulars.reference_not_found")}
	errTooManySources    = &web.UserError{Message: messages.TextWith("circulars.too_many_sources", maxSourcesPerCircular)}
)

// statusOption is a checkbox of an attendance status in the event source form.
type statusOption struct {
	Value string
	Label string
}

// sourcesData feeds the card of the recipients (fragment admin_circular_sources).
type sourcesData struct {
	Circular CircularMail
	Recipients
	CanEdit bool // draft and permission to write

	// Choices of the forms; only filled when CanEdit
	SourceChoices
	StatusOptions []statusOption
}

// HasSource reports whether the circular mail has a source of the kind (used for the team,
// which can only be added once).
func (data sourcesData) HasSource(kind string) bool {
	for _, source := range data.Sources {
		if source.Kind == kind {
			return true
		}
	}
	return false
}

// loadSources collects the recipients card of a circular mail.
func (h *Handler) loadSources(r *http.Request, circular CircularMail) (sourcesData, error) {
	ctx := r.Context()
	data := sourcesData{Circular: circular, CanEdit: circular.IsDraft() && auth.CurrentUserFrom(ctx).Can(PermManage)}

	// 1. Sources and who they stand for
	var err error
	if data.Recipients, err = h.service.LoadRecipients(ctx, circular); err != nil {
		return data, err
	}

	// 2. Choices of the forms
	if !data.CanEdit {
		return data, nil
	}
	if data.SourceChoices, err = h.service.LoadSourceChoices(ctx); err != nil {
		return data, err
	}
	for _, status := range attendance.Statuses {
		data.StatusOptions = append(data.StatusOptions, statusOption{Value: status, Label: attendance.StatusLabel(status)})
	}
	return data, nil
}

// readSourceForm reads one of the forms that add a source.
func readSourceForm(r *http.Request) (SourceInput, error) {
	if err := r.ParseForm(); err != nil {
		return SourceInput{}, err
	}
	// an unreadable number becomes 0, which no source accepts
	eventID, _ := parseID(r.PostFormValue("event_id"))
	groupID, _ := parseID(r.PostFormValue("group_id"))
	roleID, _ := parseID(r.PostFormValue("role_id"))
	return SourceInput{Kind: r.PostFormValue("kind"), EventID: eventID, Statuses: r.PostForm["statuses"],
		GroupID: groupID, RoleID: roleID}, nil
}

// parseID reads a positive ID from a form field; 0 and false otherwise.
func parseID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// addSource (POST /management/circulars/{id}/sources, circulars.manage) adds a recipient
// source to a draft (an event again replaces its statuses). With HTMX the recipients card is
// replaced, otherwise a redirect follows. Errors: 404 (circular mail, event, group, role),
// 409 (no draft), 422 (incomplete input, too many sources).
func (h *Handler) addSource(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	input, err := readSourceForm(r)
	if err != nil {
		h.render.Fail(w, r, errSourceInvalid)
		return
	}
	if err := h.service.AddSource(r.Context(), circular.ID, input); err != nil {
		h.fail(w, r, err)
		return
	}
	h.answerSources(w, r, circular.ID)
}

// removeSource (DELETE /management/circulars/{id}/sources/{sourceID}, circulars.manage)
// removes a recipient source from a draft; responses like addSource.
func (h *Handler) removeSource(w http.ResponseWriter, r *http.Request) {
	circular, found := h.loadCircular(w, r)
	if !found {
		return
	}
	sourceID, found := web.PathID(r, "sourceID")
	if !found {
		h.render.Fail(w, r, errSourceNotFound)
		return
	}
	if err := h.service.RemoveSource(r.Context(), circular.ID, sourceID); err != nil {
		h.fail(w, r, err)
		return
	}
	h.answerSources(w, r, circular.ID)
}

// answerSources answers a change of the sources with the current recipients card.
func (h *Handler) answerSources(w http.ResponseWriter, r *http.Request, circularID int64) {
	if !web.IsPartial(r) {
		web.Redirect(w, r, circularURL(circularID))
		return
	}
	circular, err := h.service.Get(r.Context(), circularID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	data, err := h.loadSources(r, circular)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "admin_circular_sources", data)
}
