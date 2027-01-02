// Tests of the cards of the personal page: how the seat situation follows from status, seat and
// selection window, and which shifts and tickets are shown.

package dashboard

import (
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/events"
	"respawn/internal/support"
)

// TestNewSeatCard checks the seat situation for every combination of status, own seat and
// phase of the selection window, and that an event without a seating plan has no card.
func TestNewSeatCard(t *testing.T) {
	now := time.Date(2026, 11, 13, 20, 0, 0, 0, time.UTC)
	hourBefore, hourAfter := now.Add(-time.Hour), now.Add(time.Hour)
	var seatingPlanID int64 = 1
	// seatEvent returns an event with an entry fee and a seating plan whose selection runs from opensAt to closesAt.
	seatEvent := func(viewerStatus string, opensAt, closesAt *time.Time, seatGroup string) events.Event {
		return events.Event{ID: 4, EntryFeeCents: 2500, SeatingPlanID: &seatingPlanID, ViewerStatus: viewerStatus,
			StartsAt: now.Add(-2 * time.Hour), EndsAt: now.Add(24 * time.Hour),
			SeatReservationOpensAt: opensAt, SeatReservationClosesAt: closesAt, ViewerSeatGroup: seatGroup, ViewerSeatNumber: 7}
	}
	// free returns the same event without an entry fee.
	free := func(event events.Event) events.Event {
		event.EntryFeeCents = 0
		return event
	}
	testCases := []struct {
		name          string
		event         events.Event
		wantSituation string
		wantSeatLabel string
	}{
		{"own seat wins over everything", seatEvent(attendance.StatusPaid, &hourBefore, nil, "A"), seatHasSeat, "A-07"},
		{"orga with seat", seatEvent(attendance.StatusOrga, nil, nil, "B"), seatHasSeat, "B-07"},
		{"selection off", seatEvent(attendance.StatusPaid, nil, nil, ""), seatOrgaAssigns, ""},
		{"orga has no selection", seatEvent(attendance.StatusOrga, &hourBefore, nil, ""), seatOrgaAssigns, ""},
		{"paid, selection open", seatEvent(attendance.StatusPaid, &hourBefore, nil, ""), seatCanChoose, ""},
		{"paid, selection opens later", seatEvent(attendance.StatusPaid, &hourAfter, nil, ""), seatOpensLater, ""},
		{"paid, selection closed", seatEvent(attendance.StatusPaid, &hourBefore, &hourBefore, ""), seatSelectionClosed, ""},
		{"registered, selection open", seatEvent(attendance.StatusRegistered, &hourBefore, nil, ""), seatNeedsPayment, ""},
		{"registered, selection opens later", seatEvent(attendance.StatusRegistered, &hourAfter, nil, ""), seatNeedsPayment, ""},
		{"registered, selection closed", seatEvent(attendance.StatusRegistered, &hourBefore, &hourBefore, ""), seatSelectionClosed, ""},
		{"free, registered, selection open", free(seatEvent(attendance.StatusRegistered, &hourBefore, nil, "")), seatCanChoose, ""},
		{"free, registered, selection opens later", free(seatEvent(attendance.StatusRegistered, &hourAfter, nil, "")), seatOpensLater, ""},
		{"free, orga has no selection", free(seatEvent(attendance.StatusOrga, &hourBefore, nil, "")), seatOrgaAssigns, ""},
	}
	for _, testCase := range testCases {
		card := newSeatCard(testCase.event, now, time.UTC)
		if card == nil {
			t.Errorf("%s: no card", testCase.name)
			continue
		}
		if card.Situation != testCase.wantSituation || card.SeatLabel != testCase.wantSeatLabel {
			t.Errorf("%s: situation %q seat %q, want %q seat %q", testCase.name, card.Situation, card.SeatLabel,
				testCase.wantSituation, testCase.wantSeatLabel)
		}
	}

	withoutPlan := events.Event{ID: 4, ViewerStatus: attendance.StatusPaid, EndsAt: now.Add(time.Hour)}
	if newSeatCard(withoutPlan, now, time.UTC) != nil {
		t.Error("an event without a seating plan must have no seat card")
	}
}

// TestNewEventSummary checks that only registered viewers are marked as unpaid, and nobody in a free event.
func TestNewEventSummary(t *testing.T) {
	for status, wantUnpaid := range map[string]bool{attendance.StatusRegistered: true, attendance.StatusPaid: false, attendance.StatusOrga: false} {
		summary := newEventSummary(events.Event{ID: 1, Name: "Respawn", ViewerStatus: status, EntryFeeCents: 2500})
		if summary.IsUnpaid != wantUnpaid || summary.StatusLabel == "" {
			t.Errorf("status %q: unpaid %v label %q, want unpaid %v and a label", status, summary.IsUnpaid, summary.StatusLabel, wantUnpaid)
		}
		if newEventSummary(events.Event{ID: 1, Name: "Respawn", ViewerStatus: status}).IsUnpaid {
			t.Errorf("status %q in a free event: marked as unpaid", status)
		}
	}
}

// TestNewTicketRows checks that a ticket is reduced to number, subject, status and the unread mark.
func TestNewTicketRows(t *testing.T) {
	ticketRows := newTicketRows([]support.Ticket{
		{ID: 3, Subject: "Netzwerk", Status: support.StatusOpen, IsUnread: true, AuthorNickname: "Spieler", AssigneeNickname: "Orga"},
		{ID: 2, Subject: "Strom", Status: support.StatusWaiting},
	})
	if len(ticketRows) != 2 || ticketRows[0] != (ticketRow{ID: 3, Subject: "Netzwerk", Status: support.StatusOpen, IsUnread: true}) ||
		ticketRows[1] != (ticketRow{ID: 2, Subject: "Strom", Status: support.StatusWaiting}) {
		t.Errorf("ticket rows: %+v", ticketRows)
	}
	if newTicketRows(nil) != nil {
		t.Error("no tickets must give no rows")
	}
}
