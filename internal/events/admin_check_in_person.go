// The person panel of the check-in desk: the data of a person, the orga's internal note on their
// account, the button of the next step (register, paid, check in) and – for registered people
// only – the short form for first name, last name, birth date and LAN card and the form of the
// note.

package events

import (
	"errors"
	"html/template"
	"net/http"
	"strconv"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// checkInProfileFields are the fields of the short form, in their order on the page.
var checkInProfileFields = []string{"first_name", "last_name", "birth_date", "lan_card_id"}

// ---------- Steps ----------

// checkInStep is what the desk does next with a person; the panel has one button for it.
type checkInStep int

const (
	stepRegister  checkInStep = iota // not registered for the event
	stepPay                          // the entry fee is due
	stepCheckIn                      // ready to get in
	stepCheckedIn                    // in already; only taking it back is left
)

// IsRegister reports whether the person has to be registered first.
func (step checkInStep) IsRegister() bool { return step == stepRegister }

// IsPay reports whether the entry fee is due.
func (step checkInStep) IsPay() bool { return step == stepPay }

// IsCheckIn reports whether the person can be checked in.
func (step checkInStep) IsCheckIn() bool { return step == stepCheckIn }

// IsCheckedIn reports whether the person is in already.
func (step checkInStep) IsCheckedIn() bool { return step == stepCheckedIn }

// nextCheckInStep returns the step of a person. A check-in wins over the status, which the orga
// may set back afterwards; with a pending PayPal payment the step stays "paid", its button is
// disabled.
func nextCheckInStep(isRegistered bool, attendee CheckInAttendee, entryFeeCents int) checkInStep {
	switch {
	case !isRegistered:
		return stepRegister
	case attendee.CheckedInAt != nil:
		return stepCheckedIn
	case attendee.Status == attendance.StatusRegistered && entryFeeCents > 0:
		return stepPay
	}
	return stepCheckIn
}

// ---------- Full event ----------

// fullEventWarning is the hint of the person panel if all places are paid: before registering
// somebody and before taking their money, so that the orga knows in time. Nothing is blocked. ""
// for every other step and while places are free.
func fullEventWarning(event Event, step checkInStep) string {
	if !event.IsFull() || !(step.IsRegister() || step.IsPay()) {
		return ""
	}
	return allPlacesPaidText(event)
}

// allPlacesPaidText says that all places of the event are paid, with the numbers.
func allPlacesPaidText(event Event) string {
	return messages.TextWith("events.all_places_paid",
		map[string]any{"PaidCount": event.PaidCount, "MaxParticipants": event.MaxParticipants})
}

// ---------- Panel ----------

// checkInPersonView feeds the fragment check_in_person. It names exactly the details the desk
// shows – never the whole account (auth.User). For somebody who is not registered it carries less:
// no e-mail address, birth date (only the age), status, seat or form. The internal note is shown
// for both: the desk must see "do not let in" before registering somebody.
type checkInPersonView struct {
	Row          checkInRow // registration with status, seat and check-in; without them if not registered
	IsRegistered bool
	Step         checkInStep
	// IsStepFocused puts the focus on the button of the next step, so that Enter takes it: after a
	// card scan, a click on a row or hit and after registering and paying.
	IsStepFocused bool
	UserID        int64
	EntryFeeCents int
	RegisterURL   string // address "Anmelden" posts to
	// FullEventWarning is shown before registering somebody or taking their money at a full event
	// (fullEventWarning); empty = none.
	FullEventWarning string
	// Details of the account, as stored
	Clan      string
	Email     string
	LANCardID string
	BirthDate string // formatted; empty = missing
	// Values of the short form (on errors what was entered)
	Values checkInProfileValues
	Errors map[string]string
	// InternalNote is the stored note of the orga ("" = none). InternalNoteValue is the text of
	// its form (on errors what was entered), InternalNoteURL the address it posts to; empty = no
	// form (not registered or read-only).
	InternalNote      string
	InternalNoteValue string
	InternalNoteURL   string
	// ReadOnlyReason says why the form is missing; empty = the viewer may edit the account.
	ReadOnlyReason string
	ProfileURL     string // address the form posts to
	AccountURL     string // the account in Admin → Nutzer; empty without the permission
	// FocusField is the first field with an error; empty = none.
	FocusField string
}

// checkInProfileValues are the values of the short form.
type checkInProfileValues struct {
	FirstName string
	LastName  string
	BirthDate string // value of <input type="date">
	LANCardID string
}

// loadPersonView builds the panel of a person for the rights of the viewer (Service.LoadDeskPerson): the full
// one for a registration of the event, the read-only one with "Anmelden" for an active account without one.
func (h *CheckInHandler) loadPersonView(r *http.Request, event Event, userID int64) (*checkInPersonView, error) {
	currentUser := auth.CurrentUserFrom(r.Context())
	person, err := h.service.LoadDeskPerson(r.Context(), currentUser, event.ID, userID)
	if err != nil {
		return nil, err
	}

	// 1. What everybody at the desk sees
	query, presence, page := checkInFilterFrom(r.URL.Query())
	filterQuery := template.URL(web.ListQuery(checkInParameters(query, presence), page))
	view := &checkInPersonView{
		Row:           h.newCheckInRow(event, person.Attendee, filterQuery),
		IsRegistered:  person.IsRegistered,
		Step:          nextCheckInStep(person.IsRegistered, person.Attendee, event.EntryFeeCents),
		UserID:        userID,
		EntryFeeCents: event.EntryFeeCents,
		RegisterURL:   withFilterQuery(checkInURL(event.ID)+"/attendees", filterQuery),
		Clan:          person.Clan,
		LANCardID:     person.Details.LANCardID,
		InternalNote:  person.InternalNote,
	}
	view.FullEventWarning = fullEventWarning(event, view.Step)
	if currentUser.Can(auth.PermAdminAccess) && currentUser.Can(auth.PermUsersView) {
		view.AccountURL = "/admin/users/" + strconv.FormatInt(userID, 10)
	}
	// Without a registration the panel only reads: the desk edits the people of this event, or a
	// search would become a way to change any account
	if !person.IsRegistered {
		return view, nil
	}

	// 2. Details and forms of a registered person
	view.Email = person.Email
	view.Values = checkInProfileValues{FirstName: person.Details.FirstName, LastName: person.Details.LastName,
		BirthDate: auth.Profile{BirthDate: person.Details.BirthDate}.BirthDateValue(), LANCardID: person.Details.LANCardID}
	if !person.Details.BirthDate.IsZero() {
		view.BirthDate = web.FormatDate(person.Details.BirthDate)
	}
	view.ProfileURL = withFilterQuery(view.Row.ActionURL+"/profile", filterQuery)
	if person.EditRefusal != nil {
		view.ReadOnlyReason = person.EditRefusal.Message
		return view, nil
	}
	view.InternalNoteValue = view.InternalNote
	view.InternalNoteURL = withFilterQuery(view.Row.ActionURL+"/internal-note", filterQuery)
	return view, nil
}

// showPerson (GET /management/check-in/{id}/attendees/{userID}) shows the panel of a person: with
// HTMX the fragment check_in_person, otherwise the whole desk with the panel open. 404 for unknown
// accounts and blocked ones that are not registered for the event.
func (h *CheckInHandler) showPerson(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadDeskEvent(w, r)
	if !found {
		return
	}
	userID, found := web.PathID(r, "userID")
	if !found {
		h.render.Fail(w, r, errAttendeeNotFound)
		return
	}
	person, err := h.loadPersonView(r, event, userID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	person.IsStepFocused = true
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "check_in_person", person)
		return
	}
	results, err := h.loadCheckInResults(r, event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderDesk(w, r, http.StatusOK, event, results, person)
}

// ---------- Forms ----------

// updateProfile (POST /management/check-in/{id}/attendees/{userID}/profile, fields first_name,
// last_name, birth_date, lan_card_id) saves the short form. Everything else stays as stored, also
// what somebody else changes at the same moment. 404 if the account is gone or not registered for
// the event, 403 during an impersonation and for an account with more rights than one's own.
// Field errors answer 200 with HTMX (422 without); success reloads panel and list, and Keycloak
// gets the new names.
func (h *CheckInHandler) updateProfile(w http.ResponseWriter, r *http.Request) {
	// 1. Read only the four fields and save them
	eventID, userID := deskPathIDs(r)
	form := auth.ReadProfileForm(r)
	details := auth.IdentityDetails{FirstName: form.FirstName, LastName: form.LastName, BirthDate: form.BirthDate,
		LANCardID: r.PostFormValue("lan_card_id")}
	details.Normalize()
	saved, err := h.service.UpdateIdentityDetails(r.Context(), auth.CurrentUserFrom(r.Context()), eventID, userID, details)
	var fieldErrors web.FieldErrors
	if err != nil && !errors.As(err, &fieldErrors) {
		h.render.Fail(w, r, deskError(err))
		return
	}

	// 2. Answer: the panel (with the entered values on errors), after success also the list
	person, err := h.loadPersonView(r, saved.Event, userID)
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	if len(fieldErrors) > 0 {
		person.Errors = fieldErrors
		person.Values = checkInProfileValues{FirstName: details.FirstName, LastName: details.LastName,
			BirthDate: r.PostFormValue("birth_date"), LANCardID: details.LANCardID}
		for _, field := range checkInProfileFields {
			if _, hasError := fieldErrors[field]; hasError {
				person.FocusField = field
				break
			}
		}
		h.respondWithInvalidForm(w, r, saved.Event, person)
		return
	}
	message := messages.TextWith("events.check_in_profile_saved", saved.Attendee.Nickname)
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, person.Row.ActionURL)
		return
	}
	results, err := h.loadCheckInResults(r, saved.Event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "check_in_profile_response", checkInResponse{Results: results, Person: person})
}

// updateInternalNote (POST /management/check-in/{id}/attendees/{userID}/internal-note, field
// internal_note) saves the orga's note on the account of a registered person; an empty field
// removes it. It has the limits of the short form: 404 if the account is not registered for the
// event, 403 during an impersonation and for an account with more rights than one's own. A too
// long text answers 200 with the panel with HTMX (422 without), success reloads the panel. The
// list does not show the note and stays as it is.
func (h *CheckInHandler) updateInternalNote(w http.ResponseWriter, r *http.Request) {
	// 1. Save
	eventID, userID := deskPathIDs(r)
	note := auth.NormalizeInternalNote(r.PostFormValue("internal_note"))
	saved, err := h.service.UpdateInternalNote(r.Context(), auth.CurrentUserFrom(r.Context()), eventID, userID, note)
	var fieldErrors web.FieldErrors
	if err != nil && !errors.As(err, &fieldErrors) {
		h.render.Fail(w, r, deskError(err))
		return
	}

	// 2. Answer: the panel, on errors with the entered text
	person, err := h.loadPersonView(r, saved.Event, userID)
	if err != nil {
		h.render.Fail(w, r, deskError(err))
		return
	}
	if len(fieldErrors) > 0 {
		person.Errors, person.InternalNoteValue, person.FocusField = fieldErrors, note, "internal_note"
		h.respondWithInvalidForm(w, r, saved.Event, person)
		return
	}
	message := messages.TextWith("events.check_in_internal_note_saved", saved.Attendee.Nickname)
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, person.Row.ActionURL)
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "check_in_person", person)
}

// respondWithInvalidForm answers a form of the panel with its errors: the panel with 200 for HTMX, otherwise the
// whole desk with 422.
func (h *CheckInHandler) respondWithInvalidForm(w http.ResponseWriter, r *http.Request, event Event, person *checkInPersonView) {
	h.render.InvalidForm(w, r, "check_in_person", person, func(status int) {
		results, err := h.loadCheckInResults(r, event)
		if err != nil {
			h.render.Fail(w, r, err)
			return
		}
		h.renderDesk(w, r, status, event, results, person)
	})
}
