// The person panel of the check-in desk: what the desk sees of an account, and the two things it may change there –
// the short form (first name, last name, birth date, LAN card) and the internal note of the orga.

package events

import (
	"context"
	"errors"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Reading ----------

// DeskPerson is what the person panel needs of an account – not the whole account.
type DeskPerson struct {
	// Attendee is the registration. Without one it holds only names, birth date and whether the account is active.
	Attendee     CheckInAttendee
	IsRegistered bool
	Clan         string
	Email        string               // only for a registered person
	Details      auth.IdentityDetails // as stored, for the short form
	InternalNote string               // "" = none
	// EditRefusal says why the acting account may not change this one (checkDeskEdit); nil = it may. Only set for a
	// registered person: the desk never edits anybody else.
	EditRefusal *web.UserError
}

// LoadDeskPerson loads a person for the panel: a registration of the event, or an active account without one.
// ErrAttendeeNotFound for unknown accounts and for blocked ones that are not registered.
func (s *Service) LoadDeskPerson(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64) (DeskPerson, error) {
	// 1. Registration and account
	attendee, err := s.store.GetCheckInAttendee(ctx, eventID, userID)
	isRegistered := err == nil
	if err != nil && !errors.Is(err, ErrAttendeeNotFound) {
		return DeskPerson{}, err
	}
	account, err := s.accounts.GetUser(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) || (err == nil && !isRegistered && !account.IsActive) {
		return DeskPerson{}, ErrAttendeeNotFound
	}
	if err != nil {
		return DeskPerson{}, err
	}

	// 2. What the desk sees of them
	person := DeskPerson{Attendee: attendee, IsRegistered: isRegistered, Clan: account.Clan,
		Details: auth.IdentityDetails{FirstName: account.FirstName, LastName: account.LastName,
			BirthDate: account.BirthDate, LANCardID: account.LANCardID}}
	if person.InternalNote, err = s.accounts.GetInternalNote(ctx, userID); err != nil {
		return DeskPerson{}, err
	}
	if !isRegistered {
		person.Attendee = CheckInAttendee{UserID: account.ID, Nickname: account.Nickname, FirstName: account.FirstName,
			LastName: account.LastName, IsActive: account.IsActive, BirthDate: account.BirthDate}
		return person, nil
	}
	person.Email = account.Email
	person.EditRefusal = checkDeskEdit(actor, account)
	return person, nil
}

// ---------- Changing ----------

// Refusals of a change to an account at the desk.
var (
	errDeskImpersonating = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("events.check_in_locked_during_impersonation")}
	errDeskMoreRights    = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("events.check_in_more_rights")}
)

// checkDeskEdit says why the acting account may not change this one at the desk: during an impersonation nobody
// changes personal details, and an account with more rights than one's own is out of reach. nil = it may.
func checkDeskEdit(actor *auth.CurrentUser, account auth.User) *web.UserError {
	switch {
	case actor.IsImpersonating():
		return errDeskImpersonating
	case !actor.CanManage(account):
		return errDeskMoreRights
	}
	return nil
}

// loadEditableAttendee is loadDeskAttendee for changes to the account behind the registration: it also refuses what
// checkDeskEdit refuses. auth.ErrNotFound if the account is gone.
func (s *Service) loadEditableAttendee(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64) (DeskAttendee, error) {
	person, err := s.loadDeskAttendee(ctx, eventID, userID)
	if err != nil {
		return DeskAttendee{}, err
	}
	account, err := s.accounts.GetUser(ctx, userID)
	if err != nil {
		return DeskAttendee{}, err
	}
	if refusal := checkDeskEdit(actor, account); refusal != nil {
		return DeskAttendee{}, refusal
	}
	return person, nil
}

// UpdateIdentityDetails saves the short form (normalized details) of a registered person. Everything else of the
// account stays as stored, also what somebody else changes at the same moment; Keycloak and Discord get the new
// names. Errors as in loadEditableAttendee; invalid details and a LAN card of another account come back as
// web.FieldErrors together with the registration, which the form is shown for again.
func (s *Service) UpdateIdentityDetails(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64,
	details auth.IdentityDetails) (DeskAttendee, error) {
	person, err := s.loadEditableAttendee(ctx, actor, eventID, userID)
	if err != nil {
		return DeskAttendee{}, err
	}
	if fieldErrors := details.Validate(); len(fieldErrors) > 0 {
		return person, web.FieldErrors(fieldErrors)
	}
	err = s.credentials.UpdateIdentityDetails(ctx, userID, details)
	if errors.Is(err, auth.ErrLANCardTaken) {
		err = web.FieldErrors{"lan_card_id": messages.Text("common.lan_card_taken")}
	}
	return person, err
}

// UpdateInternalNote saves the orga's note (normalized) on the account of a registered person; an empty one removes
// it. Errors as in loadEditableAttendee; too long a note comes back as web.FieldErrors together with the
// registration.
func (s *Service) UpdateInternalNote(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64, note string) (DeskAttendee, error) {
	person, err := s.loadEditableAttendee(ctx, actor, eventID, userID)
	if err != nil {
		return DeskAttendee{}, err
	}
	if auth.ValidateInternalNote(note) != nil {
		return person, web.FieldErrors{"internal_note": messages.TextWith("auth.max_length", auth.MaxInternalNoteLength)}
	}
	if err := s.accounts.SetInternalNote(ctx, userID, note); err != nil {
		return person, err
	}
	// Who changed it, never the text
	s.log.Info("internal note saved", "user_id", userID, "by", actor.ID)
	return person, nil
}
