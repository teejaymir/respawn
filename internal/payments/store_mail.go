// Reading a payment for the notification mails (internal/notifications builds them when they are
// sent, from the IDs the queued message carries): the payment or one share with the nicknames
// of the people it names.

package payments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// MailShare is a share together with the nickname of its participant ("" after the account was
// deleted).
type MailShare struct {
	Share    Share
	Nickname string
}

// MailPayment is a payment as the mails need it: the payment, the payer's nickname ("" for a
// deleted account) and the shares to talk about – all shares of the payment (LoadMailPayment) or
// just one of them (LoadMailShare), in the order they were created.
type MailPayment struct {
	Payment       Payment
	PayerNickname string
	Shares        []MailShare
}

// LoadMailPayment reads a payment with all its shares and their participants' nicknames;
// ErrNotFound if the payment is gone.
func (s *Store) LoadMailPayment(ctx context.Context, paymentID int64) (MailPayment, error) {
	// 1. The payment and its payer
	payment, err := collectPayment(s.db.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE id = $1`, paymentID))
	if err != nil {
		return MailPayment{}, err
	}
	payerNickname, err := s.loadNickname(ctx, payment.PayerUserID)
	if err != nil {
		return MailPayment{}, err
	}
	// 2. Its shares with the nicknames of the participants
	shares, err := loadSharesOfPayment(ctx, s.db, paymentID)
	if err != nil {
		return MailPayment{}, err
	}
	mailShares := make([]MailShare, 0, len(shares))
	for _, share := range shares {
		nickname, err := s.loadNickname(ctx, share.UserID)
		if err != nil {
			return MailPayment{}, err
		}
		mailShares = append(mailShares, MailShare{Share: share, Nickname: nickname})
	}
	return MailPayment{Payment: payment, PayerNickname: payerNickname, Shares: mailShares}, nil
}

// LoadMailShare reads one share with its payment, the payer's nickname and the participant's
// nickname; ErrNotFound if the share is gone.
func (s *Store) LoadMailShare(ctx context.Context, shareID int64) (MailPayment, error) {
	share, err := loadShareByID(ctx, s.db, shareID)
	if err != nil {
		return MailPayment{}, err
	}
	payment, err := collectPayment(s.db.Query(ctx, `SELECT `+paymentColumns+` FROM event_payments WHERE id = $1`, share.PaymentID))
	if err != nil {
		return MailPayment{}, err
	}
	payerNickname, err := s.loadNickname(ctx, payment.PayerUserID)
	if err != nil {
		return MailPayment{}, err
	}
	participantNickname, err := s.loadNickname(ctx, share.UserID)
	if err != nil {
		return MailPayment{}, err
	}
	return MailPayment{Payment: payment, PayerNickname: payerNickname,
		Shares: []MailShare{{Share: share, Nickname: participantNickname}}}, nil
}

// loadNickname returns the nickname of an account; "" for user ID 0 (deleted account) or an
// unknown account.
func (s *Store) loadNickname(ctx context.Context, userID int64) (string, error) {
	if userID == 0 {
		return "", nil
	}
	var nickname string
	err := s.db.QueryRow(ctx, `SELECT nickname FROM users WHERE id = $1`, userID).Scan(&nickname)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return nickname, err
}
