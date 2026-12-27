// The people one payment pays for: the input of a start, the normalising of the nicknames the
// payer typed, and finding the accounts behind them. The payer learns nothing about the other
// accounts except the nicknames they typed themselves: a person who cannot be paid for is
// always the same case – whether the nickname is unknown, the account inactive, the person not
// registered, already paid, orga or waiting for PayPal (see RecipientsUnavailableError).

package payments

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"respawn/internal/ratelimit"
)

// Limits of the people of one payment.
const (
	// maxSharesPerPayment is how many people one payment pays for at most (the payer included).
	maxSharesPerPayment = 10
	// maxNicknameLength is the longest nickname (same limit as auth.Profile.Validate); a longer
	// entry cannot belong to any account.
	maxNicknameLength = 64
	// MaxNicknamesRead is how many nickname values the start route reads at all; more are
	// refused as ErrTooManyPeople before anything is looked up (the body is not to be trusted).
	MaxNicknamesRead = 50
	// maxLookupsPerHour is how many nicknames that cannot be paid for one account may type per
	// hour, see ErrTooManyLookups.
	maxLookupsPerHour = 30
	// lookupWindow is the time of maxLookupsPerHour.
	lookupWindow = time.Hour
)

// StartInput is what a payer asks for when starting a payment.
type StartInput struct {
	EventID     int64
	PayerUserID int64
	// PayerNickname is the payer's own nickname, for naming them when they cannot be paid for.
	PayerNickname string
	// IsSelfIncluded: the payer pays their own entry fee, too.
	IsSelfIncluded bool
	// Nicknames of the other people to pay for, as typed (any case, may repeat). The payer's own
	// nickname in the list counts as IsSelfIncluded.
	Nicknames []string
}

// RecipientsUnavailableError is the concrete error behind ErrRecipientsUnavailable: the
// nicknames of the people who cannot be paid for, as the payer typed them. The stored spelling would
// tell that the account exists.
type RecipientsUnavailableError struct {
	Nicknames []string
}

// Error describes the error for the log (never shown to users).
func (err *RecipientsUnavailableError) Error() string {
	return fmt.Sprintf("%s: %s", ErrRecipientsUnavailable.Error(), strings.Join(err.Nicknames, ", "))
}

// Is makes errors.Is(err, ErrRecipientsUnavailable) true.
func (err *RecipientsUnavailableError) Is(target error) bool {
	return target == ErrRecipientsUnavailable
}

// NotEnoughSeatsError is the concrete error behind ErrEventFull when the event has fewer free
// seats than the payment has people.
type NotEnoughSeatsError struct {
	PeopleCount int // how many people the payment is for
}

// Error describes the error for the log.
func (err *NotEnoughSeatsError) Error() string {
	return ErrEventFull.Error() + " for " + strconv.Itoa(err.PeopleCount) + " people"
}

// Is makes errors.Is(err, ErrEventFull) true.
func (err *NotEnoughSeatsError) Is(target error) bool {
	return target == ErrEventFull
}

// ---------- Normalising ----------

// normalizeNicknames trims the typed nicknames, drops empty ones and repeats (ignoring case; the
// first spelling stays) and keeps the order.
func normalizeNicknames(typedNicknames []string) []string {
	var nicknames []string
	seenNicknames := map[string]bool{}
	for _, typedNickname := range typedNicknames {
		nickname := strings.TrimSpace(typedNickname)
		if nickname == "" || seenNicknames[strings.ToLower(nickname)] {
			continue
		}
		seenNicknames[strings.ToLower(nickname)] = true
		nicknames = append(nicknames, nickname)
	}
	return nicknames
}

// ---------- Resolving ----------

// resolvedPeople is the outcome of resolvePeople: who the payment is for.
type resolvedPeople struct {
	// AttendeeUserIDs of everybody to pay for, ascending, without repeats; includes the payer
	// when IsSelfIncluded.
	AttendeeUserIDs []int64
	IsSelfIncluded  bool
	// NicknamesByUserID names each of them as the payer typed it, the payer with their own nickname.
	NicknamesByUserID map[int64]string
}

// isOnlyPayer reports whether the payment is for the payer alone, the case with exact error
// messages (ErrNotRegistered …).
func (people resolvedPeople) isOnlyPayer(payerUserID int64) bool {
	return len(people.AttendeeUserIDs) == 1 && people.AttendeeUserIDs[0] == payerUserID
}

// resolvePeople turns the input of a start into the accounts to pay for. The steps:
//
//  1. Normalise the nicknames and count the people (ErrNoPeople, ErrTooManyPeople).
//  2. Look the nicknames up. An entry that is the payer's own account counts as "self"; the
//     others must be payable, else ErrRecipientsUnavailable names them. Every entry that cannot
//     be paid for counts against the hourly limit of the payer (ErrTooManyLookups) – Allow checks
//     and counts in one step, so parallel requests cannot slip past it.
//
// Nothing is locked here; Store.CreatePayment checks everybody again under locks.
func (s *Service) resolvePeople(ctx context.Context, input StartInput) (resolvedPeople, error) {
	// 1. Count
	nicknames := normalizeNicknames(input.Nicknames)
	selfCount := 0
	if input.IsSelfIncluded {
		selfCount = 1
	}
	switch {
	case selfCount+len(nicknames) == 0:
		return resolvedPeople{}, ErrNoPeople
	case selfCount+len(nicknames) > maxSharesPerPayment:
		return resolvedPeople{}, ErrTooManyPeople
	}

	// 2. Look up
	people := resolvedPeople{IsSelfIncluded: input.IsSelfIncluded, NicknamesByUserID: map[int64]string{}}
	var unavailableNicknames []string
	if len(nicknames) > 0 {
		lookups, err := s.store.lookUpRecipients(ctx, input.EventID, nicknames)
		if err != nil {
			return resolvedPeople{}, err
		}
		for _, lookup := range lookups {
			switch {
			case lookup.UserID == input.PayerUserID:
				people.IsSelfIncluded = true
			case !lookup.IsPayable:
				unavailableNicknames = append(unavailableNicknames, lookup.displayNickname())
			default:
				people.AttendeeUserIDs = append(people.AttendeeUserIDs, lookup.UserID)
				people.NicknamesByUserID[lookup.UserID] = lookup.displayNickname()
			}
		}
	}
	for range unavailableNicknames {
		if !s.lookupLimiter.Allow(ratelimit.UserKey(input.PayerUserID)) {
			return resolvedPeople{}, ErrTooManyLookups
		}
	}
	if len(unavailableNicknames) > 0 {
		return resolvedPeople{}, &RecipientsUnavailableError{Nicknames: unavailableNicknames}
	}
	if people.IsSelfIncluded {
		people.AttendeeUserIDs = append(people.AttendeeUserIDs, input.PayerUserID)
		people.NicknamesByUserID[input.PayerUserID] = input.PayerNickname
	}
	slices.Sort(people.AttendeeUserIDs)
	people.AttendeeUserIDs = slices.Compact(people.AttendeeUserIDs)
	if len(people.AttendeeUserIDs) == 0 {
		return resolvedPeople{}, ErrNoPeople
	}
	return people, nil
}

// Limiters returns the counter of this package that turns people away, for the registry behind
// Admin → Sicherheit.
func (s *Service) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{{Name: ratelimit.LimiterPaymentLookup, Window: s.lookupLimiter, Describe: ratelimit.DescribeUser}}
}
