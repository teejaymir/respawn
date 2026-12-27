// The dashboard service: loads everything the personal page shows from the services of the other areas.

package dashboard

import (
	"context"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/events"
	"respawn/internal/support"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
	"respawn/web"
)

// maxShiftRows limits the shifts shown; the event page lists all of them.
const maxShiftRows = 5

// Service puts the personal page together; it only reads.
type Service struct {
	events      *events.Service
	tournaments *tournaments.Service
	teamplan    *teamplan.Service
	support     *support.Service
	timeZone    *time.Location // time zone of the times shown
}

// Dependencies is everything the service needs.
type Dependencies struct {
	Events      *events.Service
	Tournaments *tournaments.Service
	Teamplan    *teamplan.Service
	Support     *support.Service
	TimeZone    *time.Location
}

// NewService creates the service.
func NewService(dependencies Dependencies) *Service {
	return &Service{events: dependencies.Events, tournaments: dependencies.Tournaments, teamplan: dependencies.Teamplan,
		support: dependencies.Support, timeZone: dependencies.TimeZone}
}

// Dashboard feeds the page dashboard and the fragment dashboard_content. Event is nil when
// the viewer attends no running or upcoming event (the page then points to the events); the
// cards that have nothing to say are nil or empty and the template leaves them out.
type Dashboard struct {
	Event          *eventSummary
	Seat           *seatCard
	Tournaments    *tournamentsCard
	Shifts         []shiftRow // only for orga members of the event
	Tickets        []ticketRow
	UpdatedAtLabel string // "18:04" – when the content was put together
}

// Load chooses the event of the viewer (running first, then the next one they attend)
// and loads one card after the other. now is a parameter so the phases of the seat selection
// and the running shifts are decided at one moment.
func (s *Service) Load(ctx context.Context, viewer *auth.CurrentUser, now time.Time) (Dashboard, error) {
	dashboard := Dashboard{UpdatedAtLabel: web.FormatTime(now, s.timeZone)}

	// 1. The event the page is about
	upcomingEvents, err := s.events.ListUpcoming(ctx, eventaccess.ViewerOf(viewer))
	if err != nil {
		return Dashboard{}, err
	}
	event, isAttendingAnyEvent := events.PickPersonalEvent(upcomingEvents)
	if isAttendingAnyEvent {
		dashboard.Event = newEventSummary(event)
		dashboard.Seat = newSeatCard(event, now, s.timeZone)
		if dashboard.Tournaments, err = s.loadTournamentsCard(ctx, event, viewer.ID); err != nil {
			return Dashboard{}, err
		}
		// Shifts exist only for orga members of the event
		if event.IsViewerOrga() {
			if dashboard.Shifts, err = s.loadShifts(ctx, event, viewer.ID, now); err != nil {
				return Dashboard{}, err
			}
		}
	}

	// 2. Open tickets do not depend on an event
	activeTickets, err := s.support.ListActiveOwnTickets(ctx, eventaccess.ViewerOf(viewer))
	if err != nil {
		return Dashboard{}, err
	}
	dashboard.Tickets = newTicketRows(activeTickets)
	return dashboard, nil
}

// loadTournamentsCard loads the card for the event; nil when the event has no tournaments at
// all. The free tokens only appear for people who may take part (same rule as the event page,
// attendance.IsEligibleForTournament).
func (s *Service) loadTournamentsCard(ctx context.Context, event events.Event, userID int64) (*tournamentsCard, error) {
	eventTournaments, err := s.tournaments.ListTournaments(ctx, event.ID)
	if err != nil || len(eventTournaments) == 0 {
		return nil, err
	}
	ownTournaments, err := s.tournaments.ListOwnTournaments(ctx, event.ID, userID)
	if err != nil {
		return nil, err
	}
	card := &tournamentsCard{EventID: event.ID, IsViewerUnpaid: event.ViewerStatus == attendance.StatusRegistered}
	for _, ownTournament := range ownTournaments {
		card.Rows = append(card.Rows, newTournamentRow(ownTournament, s.timeZone))
	}
	if attendance.IsEligibleForTournament(event.ViewerStatus, event.CanOrgaJoinTournaments) {
		spentTokens, maxTokens, err := s.tournaments.TokenBalance(ctx, event.ID, userID)
		if err != nil {
			return nil, err
		}
		card.HasTokenBalance, card.FreeTokens, card.MaxTokens = true, maxTokens-spentTokens, maxTokens
	}
	return card, nil
}

// loadShifts returns the next shifts of an orga member in the event (not yet over, at most
// maxShiftRows, by start); empty when they have none.
func (s *Service) loadShifts(ctx context.Context, event events.Event, userID int64, now time.Time) ([]shiftRow, error) {
	ownShifts, err := s.teamplan.ListShiftsOfUser(ctx, event.ID, userID)
	if err != nil {
		return nil, err
	}
	var shiftRows []shiftRow
	for _, shift := range ownShifts {
		if !shift.EndsAt.After(now) {
			continue
		}
		shiftRows = append(shiftRows, shiftRow{TypeName: shift.TypeName,
			StartsAtLabel: web.FormatWeekdayTime(shift.StartsAt, s.timeZone), EndsAtLabel: web.FormatTime(shift.EndsAt, s.timeZone),
			IsRunning: !shift.StartsAt.After(now)})
		if len(shiftRows) == maxShiftRows {
			break
		}
	}
	return shiftRows, nil
}
