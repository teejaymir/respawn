// The participant list of an event and what the orga does with registrations: register, change the status, remove
// and refund, each with the clean-up that follows.

package events

import (
	"context"
	"errors"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/web"
)

const (
	// attendeesPerPage: entries per page in the participant list (like the user list).
	attendeesPerPage = 25
	// maxCandidatesShown: this many hits are shown by the search "Teilnehmer anmelden".
	maxCandidatesShown = 10
)

// ---------- Reading ----------

// AttendeePage is one page of the participant list. The counts always apply to all registrations, the attendees
// only to the filter.
type AttendeePage struct {
	Event          Event // reloaded, so that its numbers match the list after a change
	CountsByStatus map[string]int
	Attendees      []Attendee
	Total          int // hits of the filter
	Page           int // the page shown: a page behind the end shows the last one
	// SharesByUserID are the pending and completed PayPal shares of the registrations.
	SharesByUserID map[int64]payments.HeldShare
}

// LoadAttendeePage loads one page (from 1) of the participant list, filtered by search and status (empty = all).
func (s *Service) LoadAttendeePage(ctx context.Context, eventID int64, query, status string, page int) (AttendeePage, error) {
	event, err := s.store.Get(ctx, eventID, 0)
	if err != nil {
		return AttendeePage{}, err
	}
	loaded := AttendeePage{Event: event}
	if loaded.CountsByStatus, err = s.store.CountAttendeesByStatus(ctx, eventID); err != nil {
		return AttendeePage{}, err
	}
	loaded.Attendees, loaded.Total, loaded.Page, err = listExistingPage(page, attendeesPerPage, func(limit, offset int) ([]Attendee, int, error) {
		return s.store.ListAttendees(ctx, eventID, AttendeeFilter{Query: query, Status: status, Limit: limit, Offset: offset})
	})
	if err != nil {
		return AttendeePage{}, err
	}
	loaded.SharesByUserID, err = s.payments.ListSuccessfulByEvent(ctx, eventID)
	return loaded, err
}

// listExistingPage lists a page (from 1) with list, or the last page if page lies behind the end – the last row of
// the last page was just removed, or the link is old. It returns the rows, the total and the page shown.
func listExistingPage[Row any](page, perPage int, list func(limit, offset int) ([]Row, int, error)) ([]Row, int, int, error) {
	rows, total, err := list(perPage, web.Offset(page, perPage))
	if err != nil || len(rows) > 0 || page <= 1 {
		return rows, total, page, err
	}
	// The total comes from the rows, so it reads 0 here: count again
	if _, total, err = list(1, 0); err != nil {
		return nil, 0, page, err
	}
	page = max((total+perPage-1)/perPage, 1)
	rows, total, err = list(perPage, web.Offset(page, perPage))
	return rows, total, page, err
}

// SearchCandidates returns the first active accounts that match query and are not registered for the event yet;
// an empty query finds nobody.
func (s *Service) SearchCandidates(ctx context.Context, eventID int64, query string) ([]Candidate, error) {
	return s.store.SearchCandidates(ctx, eventID, query, maxCandidatesShown)
}

// ---------- Changes by the orga ----------

// AttendeeChange tells what a change of a registration by the orga changed besides the status, for the message.
type AttendeeChange struct {
	Nickname           string      // filled by AddAttendee, RefundAttendee and the desk; "" if the account is gone meanwhile
	HasLeftTeam        bool        // attendance and shifts removed (orga status lost)
	HasLeftTournaments bool        // tournament entries removed
	IsPaymentHeld      bool        // PayPal holds money of the person that is not refunded on its own
	ReleasedSeat       *seats.Seat // seat freed (the status may not hold one); nil = none
	RefundedCents      int         // amount RefundAttendee sent back
	IsRefundRepeated   bool        // PayPal had sent that amount back before, no new money went back (payments.RefundResult)
}

// AddAttendee registers an account through the orga – without checking minimum age, participant limit and
// registration start. If it is registered already, only the status is set. What the status no longer allows goes
// (attendance and shifts, the seat, entries in tournaments in the registration phase). A new registration is
// reported (Registered). An unknown status is a *web.UserError; ErrAccountNotFound for an unknown and for a
// blocked account, ErrNotFound if the event is gone.
func (s *Service) AddAttendee(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64, status string) (AttendeeChange, error) {
	if !attendance.IsKnownStatus(status) {
		return AttendeeChange{}, errUnknownAttendeeStatus
	}
	account, err := s.getActiveAccount(ctx, userID)
	if err != nil {
		return AttendeeChange{}, err
	}
	change, err := s.applyAttendeeChange(ctx, attendeeChangeRequest{EventID: eventID, UserID: account.ID,
		NewStatus: status, Save: func(ctx context.Context) (AttendeeSaveResult, error) {
			saveResult, err := s.store.AddAttendeeWithStatus(ctx, eventID, account.ID, status)
			// Reported right after the save: a failing clean-up must not swallow the confirmation
			if err == nil && saveResult.IsNew {
				s.Registered.Fire(ctx, Registration{EventID: eventID, UserID: account.ID, Status: status, ActorUserID: actor.ID})
			}
			return saveResult, err
		}})
	change.Nickname = account.Nickname
	return change, err
}

// getActiveAccount returns an account the orga or the desk wants to register. A blocked account is refused like an
// unknown one (ErrAccountNotFound): the searches do not offer it either, and a crafted request must not get it into
// the event or the team.
func (s *Service) getActiveAccount(ctx context.Context, userID int64) (auth.User, error) {
	account, err := s.accounts.GetUser(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) || (err == nil && !account.IsActive) {
		return auth.User{}, ErrAccountNotFound
	}
	return account, err
}

// ChangeAttendeeStatus changes the status of a registration. What the new status no longer allows goes as in
// AddAttendee. An unknown status is a *web.UserError, ErrAttendeeNotFound if the account is not registered.
func (s *Service) ChangeAttendeeStatus(ctx context.Context, eventID, userID int64, status string) (AttendeeChange, error) {
	if !attendance.IsKnownStatus(status) {
		return AttendeeChange{}, errUnknownAttendeeStatus
	}
	return s.applyAttendeeChange(ctx, attendeeChangeRequest{EventID: eventID, UserID: userID, NewStatus: status,
		IsPaymentWarned: true, Save: func(ctx context.Context) (AttendeeSaveResult, error) {
			return s.store.UpdateAttendeeStatus(ctx, eventID, userID, status)
		}})
}

// RemoveAttendee withdraws an account from an event – also after the end (e.g. for clean-up) and whatever the
// status. If it was not registered, nothing happens.
func (s *Service) RemoveAttendee(ctx context.Context, eventID, userID int64) (AttendeeChange, error) {
	return s.applyAttendeeChange(ctx, attendeeChangeRequest{EventID: eventID, UserID: userID,
		IsPaymentWarned: true, Save: func(ctx context.Context) (AttendeeSaveResult, error) {
			return AttendeeSaveResult{}, s.store.RemoveAttendee(ctx, eventID, userID)
		}})
}

// RefundAttendee refunds the newest completed PayPal share of a registration in full (payments.Service.Refund,
// whose errors pass): the share becomes "refunded", a status "paid" goes back to "registered" – then, unless the event
// is free, the person loses their seat and leaves the tournaments in the registration phase like after every status change.
func (s *Service) RefundAttendee(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64) (AttendeeChange, error) {
	// 1. At PayPal and in Respawn
	refund, err := s.payments.Refund(ctx, actor, eventID, userID)
	if err != nil {
		return AttendeeChange{}, err
	}
	change := AttendeeChange{RefundedCents: refund.Share.AmountCents, ReleasedSeat: refund.ReleasedSeat, IsRefundRepeated: refund.IsRepeated}

	// 2. Tournaments: "registered" may take part only in a free event. As after every status change this runs after the change –
	//    only a successful refund may cost the entries. The seat went in the transaction of the refund already
	if refund.IsRegistrationReset {
		change.HasLeftTournaments, err = s.removeIneligibleTournamentEntries(ctx, eventID, userID, attendance.StatusRegistered)
		if err != nil {
			return change, err
		}
	}

	// 3. Whom it went to; the account may be deleted meanwhile
	account, err := s.accounts.GetUser(ctx, userID)
	if err != nil && !errors.Is(err, auth.ErrNotFound) {
		return change, err
	}
	change.Nickname = account.Nickname
	return change, nil
}

// attendeeChangeRequest is one change of a registration by the orga (register, change the status, remove) for
// applyAttendeeChange.
type attendeeChangeRequest struct {
	EventID int64
	UserID  int64
	// NewStatus is the status after the change; "" = the registration is removed.
	NewStatus string
	// IsPaymentWarned: tell when PayPal holds money of the person (isMoneyLeftAtPayPal).
	// Registering through the orga has never warned – it only sets a status, see AddAttendee.
	IsPaymentWarned bool
	// Save writes the change and takes away the seat, attendance and shifts the new status no longer
	// allows, all in one transaction; an error stops everything after it.
	Save func(ctx context.Context) (AttendeeSaveResult, error)
}

// applyAttendeeChange runs a change of a registration by the orga with its follow-up work in a
// fixed order:
//
//  1. ask for money at PayPal (if IsPaymentWarned)
//  2. save the change (Save)
//  3. remove tournament entries the new status no longer allows – only after the save, see
//     removeIneligibleTournamentEntries
func (s *Service) applyAttendeeChange(ctx context.Context, request attendeeChangeRequest) (AttendeeChange, error) {
	var change AttendeeChange

	// 1. Money at PayPal
	if request.IsPaymentWarned {
		var err error
		if change.IsPaymentHeld, err = s.isMoneyLeftAtPayPal(ctx, request.EventID, request.UserID, request.NewStatus); err != nil {
			return change, err
		}
	}

	// 2. The change itself
	saveResult, err := request.Save(ctx)
	if err != nil {
		return change, err
	}
	change.HasLeftTeam, change.ReleasedSeat = saveResult.HasLeftTeam, saveResult.ReleasedSeat

	// 3. Tournaments
	change.HasLeftTournaments, err = s.removeIneligibleTournamentEntries(ctx, request.EventID, request.UserID, request.NewStatus)
	return change, err
}

// isMoneyLeftAtPayPal reports whether PayPal holds money of a person (a pending or completed payment) whom the
// orga removes (newStatus "") or gives another status than "paid": the payment is not refunded on its own.
func (s *Service) isMoneyLeftAtPayPal(ctx context.Context, eventID, userID int64, newStatus string) (bool, error) {
	if newStatus == attendance.StatusPaid {
		return false, nil
	}
	return s.payments.HasSuccessfulPayment(ctx, eventID, userID)
}
