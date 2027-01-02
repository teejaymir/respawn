// Registering for an event and withdrawing from it on one's own request. What the orga does with registrations
// is in service_attendees.go.

package events

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/messages"
	"respawn/internal/teamplan"
	"respawn/web"
)

// tournamentCleanUpTimeout limits how long a saved change waits for the tournaments it takes somebody out of. An
// entry holds its tournament while it waits for the registration of the person (tournaments.checkCanEnter), and a
// payment or refund holds that one during its call to PayPal, up to 20 seconds. The clean-up has to outlast that:
// nothing repeats the one after a status change, and the one after saving an event only runs again with the next save.
const tournamentCleanUpTimeout = 30 * time.Second

// Registration describes a new registration for an event, reported after it is saved (Service.Registered).
type Registration struct {
	EventID int64
	UserID  int64  // who is registered now
	Status  string // attendance.Status… the registration got
	// ActorUserID is who registered: the member themself or the orga member in the admin.
	ActorUserID int64
}

// Register registers the acting account with the status "angemeldet" and returns the event. An event with an entry
// fee takes registrations even if it is fully booked, because only paying takes a place; a free one refuses them
// then (*web.UserError). Whoever is registered already keeps their status, and nothing is reported. ErrNotFound if
// the event is gone, ErrAccountNotFound if the account is; a *web.UserError if the event is over, the registration has
// not started yet or the account is younger than the minimum age at the start.
func (s *Service) Register(ctx context.Context, actor *auth.CurrentUser, eventID int64) (Event, error) {
	// 1. Check the rules
	event, err := s.store.Get(ctx, eventID, actor.ID)
	if err != nil {
		return Event{}, err
	}
	switch {
	case event.HasEnded():
		return Event{}, errEventEnded
	case event.IsRegistrationPending():
		return Event{}, &web.UserError{Status: http.StatusConflict,
			Message: messages.TextWith("events.registration_not_open", web.FormatDateTime(*event.RegistrationOpensAt, s.timeZone))}
	case !isOldEnough(event, actor.BirthDate, s.timeZone):
		return Event{}, &web.UserError{Status: http.StatusForbidden, Message: messages.TextWith("events.too_young", event.MinAge)}
	}

	// 2. Register. Only a new registration gets a confirmation
	isNew, err := s.store.AddAttendee(ctx, event.ID, actor.ID)
	if errors.Is(err, ErrEventFull) {
		return Event{}, errEventFull
	}
	if err != nil {
		return Event{}, err
	}
	if isNew {
		s.Registered.Fire(ctx, Registration{EventID: event.ID, UserID: actor.ID,
			Status: attendance.StatusRegistered, ActorUserID: actor.ID})
	}
	return event, nil
}

// WithdrawResult tells what a withdrawal changed.
type WithdrawResult struct {
	EventName          string
	HasLeftTournaments bool // entries in tournaments in the registration phase went with the registration
	// HasLeftTeamPlan: the person was orga and the event has a team planning – they no longer see its section
	// on the event page.
	HasLeftTeamPlan bool
}

// Withdraw withdraws the acting account from an event; after that it leaves all tournaments in the registration
// phase (tokens are refunded). ErrNotFound if the event is gone, a *web.UserError once it is over. ErrAttendeePaid
// if the account has paid and ErrAttendeePaymentHeld while PayPal holds money of a payment (pending, or completed
// after the orga set the status back) – then only the orga can remove it.
func (s *Service) Withdraw(ctx context.Context, actor *auth.CurrentUser, eventID int64) (WithdrawResult, error) {
	event, err := s.store.Get(ctx, eventID, actor.ID)
	if err != nil {
		return WithdrawResult{}, err
	}
	if event.HasEnded() {
		return WithdrawResult{}, errEventEnded
	}
	if err := s.store.WithdrawAttendee(ctx, event.ID, actor.ID); err != nil {
		return WithdrawResult{}, err
	}
	result := WithdrawResult{EventName: event.Name}
	if result.HasLeftTournaments, err = s.removeIneligibleTournamentEntries(ctx, event.ID, actor.ID, ""); err != nil {
		return WithdrawResult{}, err
	}
	if event.IsViewerOrga() {
		result.HasLeftTeamPlan = s.hasTeamPlan(ctx, event.ID)
	}
	return result, nil
}

// hasTeamPlan reports whether the event has a team planning. The withdrawal is saved when this is asked, so a
// failure is only logged and counts as none.
func (s *Service) hasTeamPlan(ctx context.Context, eventID int64) bool {
	_, err := s.teamplan.GetPlan(ctx, eventID)
	if err != nil && !errors.Is(err, teamplan.ErrPlanNotFound) {
		s.log.Error("team plan not loaded after cancellation", "event", eventID, "err", err)
	}
	return err == nil
}

// removeIneligibleTournamentEntries removes the user from all tournaments of the event in the registration phase
// if they may no longer take part with newStatus (empty = withdrawn or removed), and reports whether there were
// any; as captain this dissolves their team. The entries are not linked to the event registration by a foreign
// key (running and finished tournaments keep their teams, migration 0012_tournaments) – without this call they
// would therefore remain even in the registration phase.
//
// Must run after the status change has been saved: entering a tournament locks the registration and reads its
// status (tournaments.checkCanEnter), so an entry at the same time either waits for the change and sees the new
// status, or came earlier and is removed here. Run before, an entry between both steps would keep a person who is
// no longer eligible; and a failed status change would have cost the entries anyway. Only newStatus counts, not
// the old status. The status is saved, so the entries go even if the request ends meanwhile.
func (s *Service) removeIneligibleTournamentEntries(ctx context.Context, eventID, userID int64, newStatus string) (bool, error) {
	ctx, cancel := detach.FromRequest(ctx, tournamentCleanUpTimeout)
	defer cancel()
	removedCount, err := s.tournaments.RemoveIneligibleEntries(ctx, eventID, userID, newStatus)
	return removedCount > 0, err
}
