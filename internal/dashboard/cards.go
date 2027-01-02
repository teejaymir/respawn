// The cards of the personal page: narrow view types (only what the viewer may see – their own
// data and public event facts, never whole accounts or admin fields) and the functions that
// build them from the data of the other areas. Loading that data is in service.go.

package dashboard

import (
	"time"

	"respawn/internal/attendance"
	"respawn/internal/events"
	"respawn/internal/seats"
	"respawn/internal/support"
	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Event ----------

// eventSummary is the head of the page: the event, and how the viewer takes part.
type eventSummary struct {
	ID                 int64
	Name               string
	StartsAt           time.Time
	EndsAt             time.Time
	IsRunning          bool
	LocationName       string // empty = no location
	LocationWebsiteURL string // http(s) website of the location; empty = none, the name is not a link then
	StatusLabel        string // "angemeldet", "bezahlt" or "Orga"
	PaidByNickname     string // who paid the viewer's entry fee when somebody else did; empty = nobody or the viewer
	IsUnpaid           bool   // registered but not paid, never in a free event: seat selection and tournaments wait for the payment
}

// newEventSummary builds the head of the page from the event loaded for the viewer.
func newEventSummary(event events.Event) *eventSummary {
	return &eventSummary{ID: event.ID, Name: event.Name, StartsAt: event.StartsAt, EndsAt: event.EndsAt,
		IsRunning: event.IsRunning(), LocationName: event.LocationName, LocationWebsiteURL: event.LocationWebsiteURL,
		StatusLabel: attendance.StatusLabel(event.ViewerStatus), PaidByNickname: event.PaidByNickname,
		IsUnpaid: isPaymentMissing(event)}
}

// isPaymentMissing reports whether the viewer is registered but still has to pay the entry fee; never in a free event.
func isPaymentMissing(event events.Event) bool {
	return event.ViewerStatus == attendance.StatusRegistered && !event.IsFree()
}

// ---------- Seat ----------

// How the viewer stands with their seat (seatCard.Situation); the template picks the words.
const (
	seatHasSeat         = "has_seat"         // the viewer has a seat
	seatCanChoose       = "can_choose"       // may choose, the selection is open: pick a seat now
	seatOpensLater      = "opens_later"      // may choose, the selection opens at OpensAtLabel
	seatNeedsPayment    = "needs_payment"    // registered, and the entry fee is not paid: picking a seat needs it
	seatOrgaAssigns     = "orga_assigns"     // no selection for the viewer: the orga places them
	seatSelectionClosed = "selection_closed" // the selection is over and the viewer has no seat
)

// seatCard is the card "Dein Platz"; nil when the event has no seating plan.
type seatCard struct {
	EventID       int64
	Situation     string // seat… constant
	SeatLabel     string // own seat ("A-07"); empty = none
	OpensAtLabel  string // when the selection opens; empty = off
	ClosesAtLabel string // empty = until the end of the event
}

// newSeatCard builds the card from the viewer's seat and the selection window of the event;
// nil without a seating plan. The phase of the window is decided at now.
func newSeatCard(event events.Event, now time.Time, location *time.Location) *seatCard {
	if event.SeatingPlanID == nil {
		return nil
	}
	window := seats.Window{OpensAt: event.SeatReservationOpensAt, ClosesAt: event.SeatReservationClosesAt, EndsAt: event.EndsAt}
	phase := window.Phase(now)
	card := &seatCard{EventID: event.ID, SeatLabel: event.ViewerSeatLabel()}
	if window.OpensAt != nil {
		card.OpensAtLabel = web.FormatDateTime(*window.OpensAt, location)
	}
	if window.ClosesAt != nil {
		card.ClosesAtLabel = web.FormatDateTime(*window.ClosesAt, location)
	}

	// Own seat first; otherwise what the viewer can still do about it
	switch {
	case card.SeatLabel != "":
		card.Situation = seatHasSeat
	case phase == seats.PhaseOff || event.IsViewerOrga():
		card.Situation = seatOrgaAssigns
	case phase == seats.PhaseClosed:
		card.Situation = seatSelectionClosed
	case !event.Rules().CanChooseOwnSeat(event.ViewerStatus):
		card.Situation = seatNeedsPayment
	case phase == seats.PhasePending:
		card.Situation = seatOpensLater
	default:
		card.Situation = seatCanChoose
	}
	return card
}

// ---------- Tournaments ----------

// tournamentsCard is the card "Meine Turniere": the viewer's tournaments with the next match
// and, for those who may take part, the free tokens. Shown when the event has tournaments.
type tournamentsCard struct {
	EventID         int64
	Rows            []tournamentRow
	HasTokenBalance bool // the viewer may take part, so the tokens are of interest
	FreeTokens      int  // budget − spent; can be negative after a budget reduction
	MaxTokens       int
	IsViewerUnpaid  bool // registered but not paid: explains why there is nothing to join
}

// tournamentRow is one tournament of the viewer with the times already formatted.
type tournamentRow struct {
	tournaments.OwnTournament
	StartsAtLabel       string // start of the tournament
	IsRunning           bool
	IsFinished          bool
	IsHighscore         bool   // no bracket, the viewer submits values until SubmissionsEndLabel
	SubmissionsEndLabel string // highscore end; empty = none
	NextMatchStartLabel string // start of the next match; empty = no time known yet
}

// newTournamentRow formats the times of an own tournament and its next match.
func newTournamentRow(own tournaments.OwnTournament, location *time.Location) tournamentRow {
	row := tournamentRow{OwnTournament: own, StartsAtLabel: web.FormatWeekdayTime(own.StartsAt, location),
		IsRunning: own.Status == tournaments.StatusRunning, IsFinished: own.Status == tournaments.StatusFinished,
		IsHighscore: own.Version.Format == competition.FormatHighscore}
	if own.SubmissionsEndAt != nil {
		row.SubmissionsEndLabel = web.FormatWeekdayTime(*own.SubmissionsEndAt, location)
	}
	if own.NextMatch != nil && own.NextMatch.StartsAt != nil {
		row.NextMatchStartLabel = web.FormatWeekdayTime(*own.NextMatch.StartsAt, location)
	}
	return row
}

// ---------- Shifts ----------

// shiftRow is one upcoming or running shift of an orga member.
type shiftRow struct {
	TypeName      string // "Einlass", "Catering" …
	StartsAtLabel string // "Fr 13.11., 18:00"
	EndsAtLabel   string // time of day only: "20:00"
	IsRunning     bool
}

// ---------- Tickets ----------

// ticketRow is one open support ticket of the viewer.
type ticketRow struct {
	ID       int64
	Subject  string
	Status   string // support.StatusOpen or support.StatusWaiting
	IsUnread bool   // the orga answered since the viewer last opened it
}

// newTicketRows reduces the viewer's open tickets to what the card shows.
func newTicketRows(activeTickets []support.Ticket) []ticketRow {
	var ticketRows []ticketRow
	for _, ticket := range activeTickets {
		ticketRows = append(ticketRows, ticketRow{ID: ticket.ID, Subject: ticket.Subject, Status: ticket.Status, IsUnread: ticket.IsUnread})
	}
	return ticketRows
}
