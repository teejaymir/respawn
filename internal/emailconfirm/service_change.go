// A new address under Mein Konto that has to be confirmed first: noting it, sending the link again, dropping it, and putting it in
// place after the click.

package emailconfirm

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/detach"
)

// AddressChanger gives an account that still has oldEmail the proven address email, in Keycloak and here, and ends its sessions except
// keepSession (credentials.Service.ReplaceWithConfirmedEmail).
type AddressChanger func(ctx context.Context, userID int64, oldEmail, email, keepSession string) error

// SetAddressChanger registers what puts a confirmed new address in place. No hook, because the answer counts: whether the link is used
// up or works again depends on it. Call it once while wiring the app.
func (s *Service) SetAddressChanger(changeAddress AddressChanger) {
	s.changeAddress = changeAddress
}

// ---------- Noting ----------

// RequestAddressChange notes email as the new address of user and sends the link there; until the click the account keeps the old
// one. proof is that of the current password, and the caller has checked the address (credentials.CheckNewEmail). An address noted
// before is replaced; if the mail then fails, nothing is noted any more. Errors: those of sendLink, auth.ErrPasswordChanged, and
// database.ErrChanged or database.ErrNotFound if the account has another address by now or is gone.
func (s *Service) RequestAddressChange(ctx context.Context, user auth.User, email string, proof auth.PasswordProof) (AddressChange, error) {
	booked, err := s.sendLink(ctx, user.ID, PurposeChange, func(tokenHash string) (reservation, error) {
		return s.store.reserveChange(ctx, user, email, proof, tokenHash)
	})
	return AddressChange{Email: booked.email, ExpiresAt: booked.expiresAt}, err
}

// ResendAddressChange sends another link to the noted address; it is noted for another 48 hours then. If the mail
// fails, the links from before still work. Errors: ErrNoAddressChange and those of sendLink.
func (s *Service) ResendAddressChange(ctx context.Context, userID int64) (AddressChange, error) {
	booked, err := s.sendLink(ctx, userID, PurposeChange, func(tokenHash string) (reservation, error) {
		return s.store.reserveChangeAgain(ctx, userID, tokenHash)
	})
	return AddressChange{Email: booked.email, ExpiresAt: booked.expiresAt}, err
}

// LoadAddressChange returns the noted address of an account; ErrNoAddressChange without one.
func (s *Service) LoadAddressChange(ctx context.Context, userID int64) (AddressChange, error) {
	return s.store.loadChange(ctx, userID)
}

// DiscardAddressChange drops the noted address of an account, its links stop working. ErrNoAddressChange if there is none (any more).
func (s *Service) DiscardAddressChange(ctx context.Context, userID int64) error {
	err := s.store.discardChange(ctx, userID)
	if err == nil {
		s.log.Info("noted e-mail address discarded", "user_id", userID)
	}
	return err
}

// EndAddressChange drops what is noted for an account whose password is new, however it was changed: otherwise somebody who
// knew the old one could still take the account over with a link. internal/app adds it to credentials.Service.PasswordChanged.
// keycloakSubject names the account if the hook does not know its ID (userID 0).
func (s *Service) EndAddressChange(ctx context.Context, userID int64, keycloakSubject string) error {
	return s.store.closeChangesOf(ctx, userID, keycloakSubject)
}

// ---------- Confirming ----------

// replaceAddress puts the address of a claimed link in place. If that failed for now only, giveBack makes the link work again:
// errChangeUnavailable (Keycloak does not answer) or an internal error. It stays used if a second click would end the same way: errAddressTaken,
// errAddressRefused, ErrAddressChanged, errAccountLocked. ErrTokenUnknown if the account is gone, and the link with it.
func (s *Service) replaceAddress(ctx context.Context, link Link, keepSession string, giveBack func(ctx context.Context) error) error {
	err := s.changeAddress(ctx, link.UserID, link.oldEmail, link.Email, keepSession)
	refusal, isFinal := describeRefusal(err)
	if err == nil || isFinal {
		if err != nil {
			s.log.Info("confirmed e-mail address refused", "user_id", link.UserID, "reason", refusal.Error())
		}
		return refusal
	}
	ctx, cancel := detach.FromRequest(ctx, linkTimeout)
	defer cancel()
	if giveBackError := giveBack(ctx); giveBackError != nil {
		s.log.Warn("giving back the link of a new e-mail address failed", "user_id", link.UserID, "error", giveBackError)
	}
	return refusal
}

// closeOtherLinks ends the links that "erneut senden" has left for the same new address as link, which was just used. One is enough:
// should the account ever get its old address back, another one would replace that again.
func (s *Service) closeOtherLinks(ctx context.Context, link Link) {
	ctx, cancel := detach.FromRequest(ctx, linkTimeout)
	defer cancel()
	if err := s.store.closeChangesTo(ctx, link.UserID, link.Email); err != nil {
		s.log.Warn("closing the other links for a confirmed e-mail address failed", "user_id", link.UserID, "error", err)
	}
}

// describeRefusal translates the error of an AddressChanger into one of this package and says whether it is final, so that the same
// link can never succeed. Any other error is returned as it is and not final.
func describeRefusal(err error) (refusal error, isFinal bool) {
	switch {
	case errors.Is(err, credentials.ErrEmailTaken):
		return errAddressTaken, true
	case errors.Is(err, credentials.ErrAccountRefused): // before ErrUnavailable, which it is as well
		return errAddressRefused, true
	case errors.Is(err, auth.ErrEmailChanged):
		return ErrAddressChanged, true
	case errors.Is(err, auth.ErrUserInactive):
		return errAccountLocked, true
	case errors.Is(err, auth.ErrNotFound):
		return ErrTokenUnknown, true
	case errors.Is(err, credentials.ErrUnavailable):
		return errChangeUnavailable, false
	}
	return err, false
}
