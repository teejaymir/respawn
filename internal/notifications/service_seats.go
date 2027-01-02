// Seat messages (internal/seats) by e-mail and push, topic "events":
//
//   - event_seat_selection_opened: the scan of every run (RunOnce) finds seat selections that are
//     open now and not announced yet (notification_seat_selection_announcements, keyed by event
//     and opening time) and mails everybody without a seat who may choose one
//     (attendance.Rules: who has paid, in a free event everybody registered). The baseline records the
//     windows that are open when a channel is switched on, like the tournament starts.
//   - event_seat_changed: internal/seats reports a seat the orga assigned, moved or released
//     (QueueEventSeatChange, added to its hook SeatChanged in internal/app). An assignment or
//     move may carry a reason of the orga; the queued row holds it (seat_change_reason), mail and
//     push show it as "Grund".
//
// The mails are built when sending from the current state (buildSeatEmail): the opening mail is
// outdated once the window is closed, the recipient may no longer choose or has a seat; the seat
// mail is outdated when a newer one for the same event and recipient waits in the queue (only
// the last change is told) or the recipient is no longer registered.

package notifications

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/events"
	"respawn/internal/seats"
	"respawn/web"
)

// SeatEmailData feeds event_seat_selection_opened and event_seat_changed.
type SeatEmailData struct {
	Event    string
	Period   string // like EventEmailData
	Seat     string // the recipient's seat ("A-07"); "" = none (released)
	Reason   string // event_seat_changed: the reason the orga gave for the change; "" = none
	ClosesAt string // end of the seat selection; "" = until the end of the event
	Link     string // the seat section of the public event page
}

// ---------- Queueing ----------

// QueueEventSeatChange queues the mail about a seat the orga changed to the person whose seat it
// is, like QueueEventRegistration (preference "Events / E-Mail" or "Events / Push"). The reason
// the orga gave, if any, goes into the row (seat_change_reason): the message is built when it is
// sent and nothing else stores the reason. It runs inside the request and must not fail it: errors
// are logged as warnings.
func (s *Service) QueueEventSeatChange(ctx context.Context, change seats.SeatChange) {
	reason := web.TruncateRunes(strings.TrimSpace(change.Reason), seats.MaxSeatChangeReasonLength)
	s.queueEventMessages(ctx, change.EventID, plannedEventMessage{Kind: kindEventSeatChanged, RecipientUserID: change.UserID, AddReferences: func(message *newMessage) {
		if reason != "" {
			message.SeatChangeReason = &reason
		}
	}})
}

// queueSeatSelectionOpenings announces every seat selection that is open now and not announced
// yet: one mail per person who may choose a seat and has none, and channel that delivers the kind. Returns
// the number of queued mails. Each opening is announced in its own transaction; the INSERT …
// ON CONFLICT DO NOTHING decides, so two runs never queue the same opening twice.
func (s *Service) queueSeatSelectionOpenings(ctx context.Context, activeDeliverers []deliverer, now time.Time) (int, error) {
	if s.seats == nil || !isKindWanted(activeDeliverers, kindEventSeatSelectionOpened) {
		return 0, nil
	}
	openSelections, err := s.seats.ListOpenSelections(ctx, now)
	if err != nil {
		return 0, err
	}
	queuedCount := 0
	for _, openSelection := range openSelections {
		// 1. Recipients per channel – read before the transaction; the deliverer checks them again
		unseatedUserIDs, err := s.seats.ListUnseatedChoosers(ctx, openSelection.EventID)
		if err != nil {
			return queuedCount, err
		}
		recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, kindEventSeatSelectionOpened, unseatedUserIDs)
		if err != nil {
			return queuedCount, err
		}
		messages := buildPersonalMessages(activeDeliverers, recipientsByChannel, unseatedUserIDs, func(channel string, recipientUserID int64) newMessage {
			return newEventMessage(channel, kindEventSeatSelectionOpened, recipientUserID, openSelection.EventID, now)
		})

		// 2. Announce and queue in one transaction
		count, err := s.queueSeatSelectionOpening(ctx, openSelection, messages, now)
		if err != nil {
			return queuedCount, err
		}
		queuedCount += count
	}
	return queuedCount, nil
}

// queueSeatSelectionOpening records one opening as announced and queues its messages in one transaction; it
// returns the number of queued mails, 0 when the event is gone or the opening was announced before (or by the baseline).
func (s *Service) queueSeatSelectionOpening(ctx context.Context, openSelection seats.OpenSelection, messages []newMessage, now time.Time) (int, error) {
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		isExisting, err := lockEventsInTx(ctx, tx, openSelection.EventID)
		if err != nil || !isExisting[openSelection.EventID] {
			return 0, err
		}
		isNew, err := insertAnnouncedSeatSelectionInTx(ctx, tx, openSelection, now)
		if err != nil || !isNew {
			return 0, err
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}

// recordOpenSeatSelectionsInTx records the open seat selections as announced, without queueing anything – part of
// the baseline (applyBaseline). An event that is gone is left out.
func recordOpenSeatSelectionsInTx(ctx context.Context, tx pgx.Tx, openSelections []seats.OpenSelection, now time.Time) error {
	eventIDs := make([]int64, 0, len(openSelections))
	for _, openSelection := range openSelections {
		eventIDs = append(eventIDs, openSelection.EventID)
	}
	isExisting, err := lockEventsInTx(ctx, tx, eventIDs...)
	if err != nil {
		return err
	}
	for _, openSelection := range openSelections {
		if !isExisting[openSelection.EventID] {
			continue
		}
		if _, err := insertAnnouncedSeatSelectionInTx(ctx, tx, openSelection, now); err != nil {
			return err
		}
	}
	return nil
}

// ---------- Building the mail ----------

// buildSeatEmail builds event_seat_selection_opened or event_seat_changed from the event, the
// recipient's registration and seat as they are now; false when the mail is outdated (see the
// file comment) or the event is gone.
func (s *Service) buildSeatEmail(ctx context.Context, message queuedMessage, publicURL string, now time.Time) (emailContent, bool, error) {
	if message.EventID == nil || message.RecipientUserID == nil || s.seats == nil {
		return emailContent{}, false, nil
	}
	eventID, recipientUserID := *message.EventID, *message.RecipientUserID

	// 1. Event and registration of the recipient
	event, err := s.events.Get(ctx, eventID, recipientUserID)
	if errors.Is(err, events.ErrNotFound) {
		return emailContent{}, false, nil
	}
	if err != nil || !event.IsAttending() {
		return emailContent{}, false, err
	}
	seatEvent, err := s.seats.GetEvent(ctx, eventID)
	if errors.Is(err, seats.ErrEventNotFound) {
		return emailContent{}, false, nil
	}
	if err != nil {
		return emailContent{}, false, err
	}
	seat, err := s.seats.GetSeatOf(ctx, eventID, recipientUserID)
	if err != nil {
		return emailContent{}, false, err
	}

	// 2. Still current?
	switch message.Kind {
	case kindEventSeatSelectionOpened:
		if !seatEvent.Window.IsOpen(now) || !event.Rules().CanChooseOwnSeat(event.ViewerStatus) || seat != nil {
			return emailContent{}, false, nil
		}
	case kindEventSeatChanged:
		hasNewer, err := s.store.hasNewerMessage(ctx, message)
		if err != nil || hasNewer {
			return emailContent{}, false, err
		}
	}

	// 3. The data
	data := SeatEmailData{
		Event:  event.Name,
		Period: web.FormatPeriod(event.StartsAt, event.EndsAt, s.location),
		Link:   publicURL + "/events/" + strconv.FormatInt(eventID, 10) + "#event-seats",
	}
	if seat != nil {
		data.Seat = seat.Label()
	}
	if message.Kind == kindEventSeatChanged && message.SeatChangeReason != nil {
		data.Reason = *message.SeatChangeReason
	}
	if seatEvent.Window.ClosesAt != nil {
		data.ClosesAt = web.FormatDateTime(*seatEvent.Window.ClosesAt, s.location)
	}
	return emailContent{templateName: message.Kind, data: data}, true, nil
}
