// The service: everything the pages and other packages do with the seats of an event. It fires the hook
// SeatChanged after the orga changed the seat of a person – internal/notifications (e-mail and push) hears
// of it without seats having to import it.

package seats

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/hooks"
)

// SeatChange is a seat of a person that the orga assigned, moved or released, reported after it
// is saved. The current seat is read again when the notification is built.
type SeatChange struct {
	EventID int64
	UserID  int64 // whose seat changed
	// Reason is the optional explanation of the orga for an assignment or move, or why seats were freed by
	// themselves (at most MaxSeatChangeReasonLength characters). It is not stored at the seat: the notification carries it.
	Reason string
}

// Service reads and changes the seats for the pages and the notifications.
type Service struct {
	store *Store

	// SeatChanged fires after every committed change of a person's seat by the orga (assign, move,
	// release, free everything) and when an event starts to cost an entry fee (ReportReleased) – not for the
	// participants' own choices and not for seats freed by a status change. The receivers run in the request, so they should be quick (e.g. queue a message).
	SeatChanged *hooks.Hook[SeatChange]
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{store: NewStore(db), SeatChanged: hooks.New[SeatChange]("seat changed", log)}
}

// ---------- The participants' own seat ----------

// Choose puts a participant on the free seat they picked while the seat selection is open; a seat they had
// before becomes free. For the errors see Store.Reserve. The hook SeatChanged does not fire: they know.
func (s *Service) Choose(ctx context.Context, eventID, userID int64, seat Seat) (ReserveResult, error) {
	return s.store.Reserve(ctx, reserveRequest{EventID: eventID, UserID: userID, Seat: seat})
}

// ReleaseOwn frees the seat of a participant who gives it up while the seat selection is open and returns
// it; nil if they had none. For the errors see Store.ReleaseOwn. The hook SeatChanged does not fire.
func (s *Service) ReleaseOwn(ctx context.Context, eventID, userID int64) (*Seat, error) {
	return s.store.ReleaseOwn(ctx, eventID, userID)
}

// ---------- Seat assignment by the orga ----------

// Assign puts a person on a seat for the orga, also outside the window of the seat selection and on a
// blocked seat, whose block is lifted then (ReserveResult.HasLiftedBlock). The reason goes into the message
// to the person. A reason that cannot be sent is refused before anything is saved (validateChangeReason);
// for the other errors see Store.Reserve. A person who already sits there changes nothing and is not told.
func (s *Service) Assign(ctx context.Context, eventID, userID int64, seat Seat, reason string) (ReserveResult, error) {
	if err := validateChangeReason(reason); err != nil {
		return ReserveResult{}, err
	}
	result, err := s.store.Reserve(ctx, reserveRequest{EventID: eventID, UserID: userID, Seat: seat, IsByOrga: true})
	if err == nil && !result.IsUnchanged {
		s.SeatChanged.Fire(ctx, SeatChange{EventID: eventID, UserID: userID, Reason: reason})
	}
	return result, err
}

// Release frees the seat of a person for the orga at any time and returns it; nil if they have none.
// The person is told.
func (s *Service) Release(ctx context.Context, eventID, userID int64) (*Seat, error) {
	releasedSeat, err := s.store.ReleaseByOrga(ctx, eventID, userID)
	if err == nil && releasedSeat != nil {
		s.SeatChanged.Fire(ctx, SeatChange{EventID: eventID, UserID: userID})
	}
	return releasedSeat, err
}

// ClearAll frees every seat of the event – reservations and blocks of the orga – and brings back the blocks
// of the seating plan that were lifted for it. Returns the freed reservations and the number of blocks of
// the orga; every person who loses their seat is told.
func (s *Service) ClearAll(ctx context.Context, eventID int64) ([]ReleasedSeat, int, error) {
	releasedSeats, blockCount, err := s.store.ClearAll(ctx, eventID)
	if err != nil {
		return nil, 0, err
	}
	s.ReportReleased(ctx, eventID, releasedSeats, "")
	return releasedSeats, blockCount, nil
}

// ReportReleased tells everybody whose seat was freed (the hook SeatChanged), with the reason if there is one (at
// most MaxSeatChangeReasonLength characters). Call it after the commit; internal/events does when it saved an event
// that costs an entry fee now (ReleaseAllIneligible).
func (s *Service) ReportReleased(ctx context.Context, eventID int64, releasedSeats []ReleasedSeat, reason string) {
	for _, releasedSeat := range releasedSeats {
		s.SeatChanged.Fire(ctx, SeatChange{EventID: eventID, UserID: releasedSeat.UserID, Reason: reason})
	}
}

// Block blocks a free seat for this event; note says why (validateBlockNote). For the other errors see
// Store.Block. Nobody loses a seat, so the hook SeatChanged does not fire.
func (s *Service) Block(ctx context.Context, eventID int64, seat Seat, note string) error {
	if err := validateBlockNote(note); err != nil {
		return err
	}
	return s.store.Block(ctx, eventID, seat, note)
}

// Unblock frees a blocked seat and returns where the block came from (BlockOriginEvent or BlockOriginPlan);
// a block of the seating plan is lifted for this event only. ErrBlockNotFound if the seat is not blocked.
func (s *Service) Unblock(ctx context.Context, eventID int64, seat Seat) (string, error) {
	return s.store.Unblock(ctx, eventID, seat)
}

// ---------- Reading ----------

// GetEvent returns what the seats need of an event; ErrEventNotFound if it does not exist.
func (s *Service) GetEvent(ctx context.Context, eventID int64) (Event, error) {
	return s.store.GetEvent(ctx, eventID)
}

// LoadOccupancy returns the seating plan of the event with every seat that is not free, people and blocks
// of both origins; ErrNoSeatingPlan if the event has none. It holds nicknames and the reasons of blocks: the
// page decides what its viewer may see (mapOptions).
func (s *Service) LoadOccupancy(ctx context.Context, event Event) (Occupancy, error) {
	return s.store.LoadOccupancy(ctx, event)
}

// GetAttendeeStatus returns the registration status of a person for the event; "" if they are not
// registered.
func (s *Service) GetAttendeeStatus(ctx context.Context, eventID, userID int64) (string, error) {
	return s.store.GetAttendeeStatus(ctx, eventID, userID)
}

// GetNickname returns the nickname of an account for the messages of the seat assignment; empty if the
// account is gone.
func (s *Service) GetNickname(ctx context.Context, userID int64) (string, error) {
	return s.store.GetNickname(ctx, userID)
}

// ListSeatHolders returns one page of the people who may hold a seat with their seat, and the
// total number that matches the filter.
func (s *Service) ListSeatHolders(ctx context.Context, eventID int64, filter SeatHolderFilter) ([]SeatHolder, int, error) {
	return s.store.ListSeatHolders(ctx, eventID, filter)
}

// GetSeatHolder returns a person who may hold a seat, with their seat; ErrNotRegistered or ErrNotEligible
// for everyone else.
func (s *Service) GetSeatHolder(ctx context.Context, event Event, userID int64) (SeatHolder, error) {
	return s.store.GetSeatHolder(ctx, event, userID)
}

// CountSeatHolders counts the people who may hold a seat.
func (s *Service) CountSeatHolders(ctx context.Context, eventID int64) (int, error) {
	return s.store.CountSeatHolders(ctx, eventID)
}

// ---------- For the notifications ----------

// ListOpenSelections returns the seat selections that are open at the given time.
func (s *Service) ListOpenSelections(ctx context.Context, now time.Time) ([]OpenSelection, error) {
	return s.store.ListOpenSelections(ctx, now)
}

// ListUnseatedChoosers returns the accounts that may choose a seat of the event themselves and have none yet.
func (s *Service) ListUnseatedChoosers(ctx context.Context, eventID int64) ([]int64, error) {
	return s.store.ListUnseatedChoosers(ctx, eventID)
}

// GetSeatOf returns the seat of a person in the event; nil if they have none.
func (s *Service) GetSeatOf(ctx context.Context, eventID, userID int64) (*Seat, error) {
	return s.store.GetSeatOf(ctx, eventID, userID)
}
