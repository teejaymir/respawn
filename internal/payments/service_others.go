// The use cases behind the page "Clan-Anmeldung": what the page needs to know about the event, and
// whether one typed nickname can be paid for. Both only read; Service.Start checks everybody again.

package payments

import (
	"context"
	"time"

	"respawn/internal/ratelimit"
)

// RecipientCheck is the answer to "may I pay for this nickname": the account behind it and
// whether it can be paid for. Why somebody cannot be paid for is never part of it – unknown,
// inactive, not registered, already paid, orga and waiting for PayPal are the same case.
type RecipientCheck struct {
	UserID   int64
	Nickname string // as stored for the account; "" when there is none
	// IsSelf: the account is the payer's own (the page points to the checkbox instead).
	IsSelf bool
	// IsPayable: the account is registered for the event, holds no pending or completed share.
	IsPayable bool
}

// CheckRecipient looks up one nickname the payer typed on the page. Every call counts against
// the hourly limit of the payer (hits and misses alike, so the page cannot be used to list the
// accounts of the site), ErrTooManyLookups when it is used up. Reads only.
func (s *Service) CheckRecipient(ctx context.Context, eventID, payerUserID int64, typedNickname string) (RecipientCheck, error) {
	if !s.lookupLimiter.Allow(ratelimit.UserKey(payerUserID)) {
		return RecipientCheck{}, ErrTooManyLookups
	}
	typedNicknames := normalizeNicknames([]string{typedNickname})
	if len(typedNicknames) == 0 {
		return RecipientCheck{}, nil
	}
	lookups, err := s.store.lookUpRecipients(ctx, eventID, typedNicknames)
	if err != nil {
		return RecipientCheck{}, err
	}
	lookup := lookups[0]
	return RecipientCheck{UserID: lookup.UserID, Nickname: lookup.StoredNickname,
		IsSelf: lookup.UserID != 0 && lookup.UserID == payerUserID, IsPayable: lookup.IsPayable}, nil
}

// OthersFacts is what the page needs to know about the event and the payer.
type OthersFacts struct {
	EventID       int64
	EventName     string
	StartsAt      time.Time
	EndsAt        time.Time
	EntryFeeCents int
	// FreeSeats is how many more registrations can be set to "paid" (never below 0).
	FreeSeats int
	// IsOwnEntryPayable: the payer is registered for the event and can pay their own entry
	// fee – only then the page offers the checkbox for it.
	IsOwnEntryPayable bool
}

// LoadOthersFacts reads the facts of the page for the payer (whose nickname is payerNickname).
// The errors are the ones of Start for an event that cannot be paid for online: ErrUnavailable,
// ErrEventNotFound, ErrNoEntryFee, ErrEventEnded and ErrEventFull (no seat left at all).
func (s *Service) LoadOthersFacts(ctx context.Context, eventID, payerUserID int64, payerNickname string) (OthersFacts, error) {
	// 1. The event and whether it can be paid for at all
	if !s.IsAvailable() {
		return OthersFacts{}, ErrUnavailable
	}
	facts, err := loadEventFacts(ctx, s.store.db, eventID, false)
	if err != nil {
		return OthersFacts{}, err
	}
	switch {
	case facts.EntryFeeCents == 0:
		return OthersFacts{}, ErrNoEntryFee
	case facts.hasEnded(s.now()):
		return OthersFacts{}, ErrEventEnded
	case !facts.hasRoomFor(1):
		return OthersFacts{}, ErrEventFull
	}

	// 2. The payer's own entry fee
	ownLookups, err := s.store.lookUpRecipients(ctx, eventID, []string{payerNickname})
	if err != nil {
		return OthersFacts{}, err
	}
	return OthersFacts{EventID: facts.ID, EventName: facts.Name, StartsAt: facts.StartsAt, EndsAt: facts.EndsAt,
		EntryFeeCents: facts.EntryFeeCents, FreeSeats: facts.MaxParticipants - facts.PaidCount,
		IsOwnEntryPayable: len(ownLookups) == 1 && ownLookups[0].UserID == payerUserID && ownLookups[0].IsPayable}, nil
}
