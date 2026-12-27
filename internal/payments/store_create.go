// Starting a payment: the new row with one share per person, checked under the locks.

package payments

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/database"
)

// maxAttemptsPerHour limits the payments one payer may start for an event within an hour. Every
// start creates an order at PayPal; the limit keeps a script (or a stuck button) from
// flooding PayPal's API. Rows of every status count – also the ones that failed at PayPal.
const maxAttemptsPerHour = 5

// NewPayment is what Store.CreatePayment needs to create a payment.
type NewPayment struct {
	EventID     int64
	PayerUserID int64
	// AttendeeUserIDs of the people to pay for (at most maxSharesPerPayment, the payer is one of
	// them when they pay for themselves); order and repeats do not matter.
	AttendeeUserIDs []int64
	// NicknamesByUserID names these people as the payer knows them, for RecipientsUnavailableError; not
	// needed when the payer pays only for themselves.
	NicknamesByUserID map[int64]string
	// EntryFeeCents is the snapshot of the entry fee of one person.
	EntryFeeCents int
	IsSandbox     bool
}

// CreatePayment creates a payment in status "created" with one share per person; its amount is
// the entry fee times the number of people. In one transaction it locks the event
// (lockEventForPayment, ErrEventNotFound) and the registrations (ascending by user ID, see
// lockAttendeeStatuses) and checks: every person is registered with
// status "registered" and has no completed or pending share, and the payer started fewer than
// maxAttemptsPerHour payments for the event in the last hour (ErrTooManyAttempts). The lock of the
// payer's account (lockPayer, ErrPayerNotFound) makes two quick starts count one after the other, also
// when they pay for different people.
//
// A payer who pays only for themselves gets the exact error (ErrNotRegistered, ErrAlreadyPaid,
// ErrOrgaPaysNothing, ErrPaymentPending). With other people involved, every person who cannot be
// paid for is one case and ErrRecipientsUnavailable (a *RecipientsUnavailableError) names them
// as in NewPayment.NicknamesByUserID, in alphabetical order – the payer must not learn why.
func (s *Store) CreatePayment(ctx context.Context, newPayment NewPayment) (Payment, error) {
	// Ascending and without repeats: the lock order, and one share per person
	attendeeUserIDs := slices.Clone(newPayment.AttendeeUserIDs)
	slices.Sort(attendeeUserIDs)
	attendeeUserIDs = slices.Compact(attendeeUserIDs)
	if len(attendeeUserIDs) == 0 {
		return Payment{}, ErrNoPeople
	}
	if len(attendeeUserIDs) > maxSharesPerPayment {
		return Payment{}, ErrTooManyPeople
	}
	isOnlyPayer := len(attendeeUserIDs) == 1 && attendeeUserIDs[0] == newPayment.PayerUserID

	var payment Payment
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The event, then the registrations
		if err := lockEventForPayment(ctx, tx, newPayment.EventID); err != nil {
			return err
		}
		statusesByUserID, err := lockAttendeeStatuses(ctx, tx, newPayment.EventID, attendeeUserIDs)
		if err != nil {
			return err
		}

		// 2. Earlier shares of these registrations
		heldStatusesByUserID, err := listHeldShareStatuses(ctx, tx, newPayment.EventID, attendeeUserIDs)
		if err != nil {
			return err
		}

		// 3. Everybody payable? The first reason of each person decides
		var unavailableUserIDs []int64
		var exactError error
		for _, userID := range attendeeUserIDs {
			personError := personalStartError(statusesByUserID[userID], heldStatusesByUserID[userID])
			if personError != nil {
				unavailableUserIDs = append(unavailableUserIDs, userID)
				exactError = personError
			}
		}
		switch {
		case len(unavailableUserIDs) == 0:
		case isOnlyPayer:
			return exactError
		default:
			return newRecipientsUnavailableError(newPayment.NicknamesByUserID, unavailableUserIDs)
		}

		// 4. The attempts of the payer in the last hour, counted behind the lock of the account
		if err := lockPayer(ctx, tx, newPayment.PayerUserID); err != nil {
			return err
		}
		var recentAttempts int
		if err := tx.QueryRow(ctx, `
			SELECT count(*)::int FROM event_payments
			WHERE event_id = $1 AND payer_user_id = $2 AND created_at > now() - interval '1 hour'`,
			newPayment.EventID, newPayment.PayerUserID).Scan(&recentAttempts); err != nil {
			return err
		}
		if recentAttempts >= maxAttemptsPerHour {
			return ErrTooManyAttempts
		}

		// 5. The new rows
		payment, err = insertPaymentWithShares(ctx, tx, newPayment, attendeeUserIDs)
		return err
	})
	return payment, err
}

// newRecipientsUnavailableError names the people of userIDs, sorted alphabetically (ignoring case).
func newRecipientsUnavailableError(nicknamesByUserID map[int64]string, userIDs []int64) *RecipientsUnavailableError {
	nicknames := make([]string, len(userIDs))
	for i, userID := range userIDs {
		nicknames[i] = nicknamesByUserID[userID]
	}
	slices.SortFunc(nicknames, func(first, second string) int {
		return cmp.Compare(strings.ToLower(first), strings.ToLower(second))
	})
	return &RecipientsUnavailableError{Nicknames: nicknames}
}

// insertPaymentWithShares inserts the payment and one share per person of attendeeUserIDs.
func insertPaymentWithShares(ctx context.Context, tx pgx.Tx, newPayment NewPayment, attendeeUserIDs []int64) (Payment, error) {
	payment, err := collectPayment(tx.Query(ctx, `
		INSERT INTO event_payments (event_id, payer_user_id, amount_cents, is_sandbox)
		VALUES ($1, $2, $3, $4)
		RETURNING `+paymentColumns, newPayment.EventID, newPayment.PayerUserID,
		newPayment.EntryFeeCents*len(attendeeUserIDs), newPayment.IsSandbox))
	if err != nil {
		return Payment{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO event_payment_shares (payment_id, event_id, user_id, amount_cents)
		SELECT $1, $2, attendee_user_id, $4 FROM unnest($3::bigint[]) AS attendee_user_id
		ORDER BY attendee_user_id`, payment.ID, newPayment.EventID, attendeeUserIDs, newPayment.EntryFeeCents)
	return payment, err
}

// personalStartError returns why a person cannot be paid for now, nil if they can: their
// registration status ("" = not registered) and the status of their pending or completed share
// ("" = none).
func personalStartError(attendeeStatus, heldShareStatus string) error {
	switch {
	case attendeeStatus == "":
		return ErrNotRegistered
	case attendeeStatus == attendance.StatusPaid:
		return ErrAlreadyPaid
	case attendeeStatus == attendance.StatusOrga:
		return ErrOrgaPaysNothing
	case heldShareStatus == StatusCompleted:
		return ErrAlreadyPaid
	case heldShareStatus != "":
		return ErrPaymentPending
	}
	return nil
}

// listHeldShareStatuses returns, per user ID, the status ("pending" or "completed") of the share
// that holds the person's money; people without such a share are missing (the unique index
// event_payment_shares_one_successful_idx allows at most one per person).
func listHeldShareStatuses(ctx context.Context, q database.Querier, eventID int64, userIDs []int64) (map[int64]string, error) {
	rows, err := q.Query(ctx, `
		SELECT user_id, status FROM event_payment_shares
		WHERE event_id = $1 AND user_id = ANY($2) AND status IN ('pending', 'completed')`, eventID, userIDs)
	if err != nil {
		return nil, err
	}
	statusesByUserID := make(map[int64]string)
	for rows.Next() {
		var userID int64
		var status string
		if err := rows.Scan(&userID, &status); err != nil {
			rows.Close()
			return nil, err
		}
		statusesByUserID[userID] = status
	}
	return statusesByUserID, rows.Err()
}

// SetOrderID stores PayPal's order ID of a new payment.
func (s *Store) SetOrderID(ctx context.Context, paymentID int64, orderID string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE event_payments SET paypal_order_id = $2, updated_at = now() WHERE id = $1`, paymentID, orderID)
	return err
}
