// The check-in desk: the event it works on, its list, registering on site, taking the entry fee and checking in.
// The person panel and the details the desk corrects are in service_check_in_person.go.
//
// The desk closes with the event. Every method that writes checks that itself (LoadDeskEvent), so no page and no
// other caller can work on an event that is over.

package events

import (
	"context"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/eventaccess"
)

const (
	// checkInPerPage: registrations per page of the desk list.
	checkInPerPage = 50
	// maxCheckInCandidates: this many hits are shown by the search for people to register on site.
	maxCheckInCandidates = 10
)

// ---------- The event ----------

// DeskChoice are the events a desk can open for.
type DeskChoice struct {
	Events         []Event // running and upcoming ones, the next one first
	RunningEventID int64   // the only running event; 0 = none or several
}

// LoadDeskChoice returns the running and upcoming events, restricted ones included: who works at the desk sees
// every event (events.check_in, internal/eventaccess).
func (s *Service) LoadDeskChoice(ctx context.Context) (DeskChoice, error) {
	upcomingEvents, err := s.store.ListUpcoming(ctx, eventaccess.Viewer{SeesAll: true})
	if err != nil {
		return DeskChoice{}, err
	}
	choice := DeskChoice{Events: upcomingEvents}
	runningCount := 0
	for _, event := range upcomingEvents {
		if event.IsRunning() {
			runningCount++
			choice.RunningEventID = event.ID
		}
	}
	if runningCount != 1 {
		choice.RunningEventID = 0
	}
	return choice, nil
}

// LoadDeskEvent returns an event for the desk: ErrNotFound if there is none, ErrCheckInEventEnded once it is over –
// what is left to correct then belongs in the participant list.
func (s *Service) LoadDeskEvent(ctx context.Context, eventID int64) (Event, error) {
	event, err := s.store.Get(ctx, eventID, 0)
	if err != nil {
		return Event{}, err
	}
	if event.HasEnded() {
		return Event{}, ErrCheckInEventEnded
	}
	return event, nil
}

// CountCheckIns counts who is in and who is expected at the event. Without an entry fee everybody registered is
// expected, otherwise only who has paid and the orga.
func (s *Service) CountCheckIns(ctx context.Context, event Event) (CheckInCounts, error) {
	return s.store.CountCheckIns(ctx, event.ID, event.EntryFeeCents == 0)
}

// ---------- The list ----------

// DeskPage is one page of the desk list and what else a search there finds.
type DeskPage struct {
	Attendees []CheckInAttendee
	Total     int // hits of the filter
	Page      int // the page shown: a page behind the end shows the last one
	// CardUserID is the registration whose LAN card has exactly the number searched for; 0 = none. The presence
	// filter does not apply to it.
	CardUserID int64
	// Candidates are accounts that could be registered; filled only if the search has no hit at all.
	Candidates []CheckInCandidate
}

// ListDeskAttendees loads one page (from 1) of the desk list, filtered by search and presence (one of the
// presence… values).
func (s *Service) ListDeskAttendees(ctx context.Context, eventID int64, query, presence string, page int) (DeskPage, error) {
	var loaded DeskPage
	var err error
	if loaded.CardUserID, err = s.store.FindAttendeeByLANCard(ctx, eventID, query); err != nil {
		return DeskPage{}, err
	}
	loaded.Attendees, loaded.Total, loaded.Page, err = listExistingPage(page, checkInPerPage, func(limit, offset int) ([]CheckInAttendee, int, error) {
		return s.store.ListCheckInAttendees(ctx, eventID, CheckInFilter{Query: query, Presence: presence, Limit: limit, Offset: offset})
	})
	if err != nil {
		return DeskPage{}, err
	}
	if loaded.Total == 0 && query != "" {
		if loaded.Candidates, err = s.SearchDeskCandidates(ctx, eventID, query); err != nil {
			return DeskPage{}, err
		}
	}
	return loaded, nil
}

// SearchDeskCandidates returns the first active accounts that match query and are not registered for the event; an
// empty query finds nobody.
func (s *Service) SearchDeskCandidates(ctx context.Context, eventID int64, query string) ([]CheckInCandidate, error) {
	return s.store.SearchCheckInCandidates(ctx, eventID, query, maxCheckInCandidates)
}

// ---------- Registering on site ----------

// DeskRegistration tells what registering somebody at the desk did.
type DeskRegistration struct {
	AttendeeChange
	IsUnderage bool // younger than MinAge or without a birth date: allowed, but the desk is warned
	MinAge     int
}

// RegisterAtDesk registers an existing account on site – nothing else: no payment and no check-in. So status must be
// "registered", every other one is refused (*web.UserError): paying is a step of its own, and a crafted request
// must not skip it. Like the orga in the participant list the desk may exceed the participant limit and the
// minimum age. The registration is reported (Registered). ErrNotFound or ErrCheckInEventEnded for the event,
// ErrAccountNotFound for an unknown and for a blocked account, ErrAlreadyRegistered if there is a registration.
func (s *Service) RegisterAtDesk(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64, status string) (DeskRegistration, error) {
	// 1. Event, status and account, in this order
	event, err := s.LoadDeskEvent(ctx, eventID)
	if err != nil {
		return DeskRegistration{}, err
	}
	if status != attendance.StatusRegistered {
		return DeskRegistration{}, errUnknownAttendeeStatus
	}
	account, err := s.getActiveAccount(ctx, userID)
	if err != nil {
		return DeskRegistration{}, err
	}

	// 2. Register
	change, err := s.applyAttendeeChange(ctx, attendeeChangeRequest{EventID: event.ID, UserID: account.ID,
		NewStatus: status, Save: func(ctx context.Context) (AttendeeSaveResult, error) {
			if err := s.store.RegisterAttendee(ctx, event.ID, account.ID); err != nil {
				return AttendeeSaveResult{}, err
			}
			// Reported right after the save, as in AddAttendee
			s.Registered.Fire(ctx, Registration{EventID: event.ID, UserID: account.ID, Status: status, ActorUserID: actor.ID})
			return AttendeeSaveResult{IsNew: true}, nil
		}})
	if err != nil {
		return DeskRegistration{}, err
	}
	change.Nickname = account.Nickname
	_, _, isUnderage := ageOnDay(account.BirthDate, event.StartsAt.In(s.timeZone), event.MinAge)
	return DeskRegistration{AttendeeChange: change, IsUnderage: isUnderage, MinAge: event.MinAge}, nil
}

// ---------- Steps of a registered person ----------

// DeskAttendee is the registration an action of the desk works on, with its event, as loaded before the action.
type DeskAttendee struct {
	Event    Event
	Attendee CheckInAttendee
}

// loadDeskAttendee loads what every action on a registered person needs first: the event as in LoadDeskEvent, then
// the registration (ErrAttendeeNotFound, also for one of another event).
func (s *Service) loadDeskAttendee(ctx context.Context, eventID, userID int64) (DeskAttendee, error) {
	event, err := s.LoadDeskEvent(ctx, eventID)
	if err != nil {
		return DeskAttendee{}, err
	}
	attendee, err := s.store.GetCheckInAttendee(ctx, event.ID, userID)
	if err != nil {
		return DeskAttendee{}, err
	}
	return DeskAttendee{Event: event, Attendee: attendee}, nil
}

// CheckInResult tells what checking somebody in did.
type CheckInResult struct {
	Nickname string
	// EarlierCheckInAt: the person was in already, since then; nothing changed. nil = checked in now.
	EarlierCheckInAt *time.Time
}

// CheckIn records that a registered person has arrived, with the acting account as the one at the desk. Who is in
// already stays as they are. Errors as in loadDeskAttendee, and ErrCheckInUnpaid for an unpaid registration of an
// event with an entry fee.
func (s *Service) CheckIn(ctx context.Context, actor *auth.CurrentUser, eventID, userID int64) (CheckInResult, error) {
	person, err := s.loadDeskAttendee(ctx, eventID, userID)
	if err != nil {
		return CheckInResult{}, err
	}
	earlierCheckInAt, err := s.store.CheckIn(ctx, person.Event.ID, userID, actor.ID, person.Event.EntryFeeCents == 0)
	if err != nil {
		return CheckInResult{}, err
	}
	return CheckInResult{Nickname: person.Attendee.Nickname, EarlierCheckInAt: earlierCheckInAt}, nil
}

// UndoCheckIn takes a check-in back and returns the nickname of the person. Errors as in loadDeskAttendee.
func (s *Service) UndoCheckIn(ctx context.Context, eventID, userID int64) (nickname string, err error) {
	person, err := s.loadDeskAttendee(ctx, eventID, userID)
	if err != nil {
		return "", err
	}
	return person.Attendee.Nickname, s.store.UndoCheckIn(ctx, person.Event.ID, userID)
}

// MarkPaid records that a registered person paid the entry fee at the desk, without checking them in. Errors as in
// loadDeskAttendee, ErrNotAwaitingPayment for any status but "registered" and ErrPaymentPending while PayPal checks
// a payment of the person.
func (s *Service) MarkPaid(ctx context.Context, eventID, userID int64) (AttendeeChange, error) {
	person, err := s.loadDeskAttendee(ctx, eventID, userID)
	if err != nil {
		return AttendeeChange{}, err
	}
	change, err := s.applyAttendeeChange(ctx, attendeeChangeRequest{EventID: person.Event.ID, UserID: userID,
		NewStatus: attendance.StatusPaid, Save: func(ctx context.Context) (AttendeeSaveResult, error) {
			return AttendeeSaveResult{}, s.store.MarkPaid(ctx, person.Event.ID, userID)
		}})
	change.Nickname = person.Attendee.Nickname
	return change, err
}
