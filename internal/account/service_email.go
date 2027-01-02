// The use cases of the own e-mail address under "Mein Konto": changing it, and what is noted until a new one was confirmed.

package account

import (
	"context"
	"errors"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// CanSendConfirmation reports whether the page offers to send the confirmation mail for the address.
func (s *Service) CanSendConfirmation() bool {
	return s.confirmation.IsAvailable()
}

// IsNewEmailNotedFirst reports whether a new address only replaces the old one after it was confirmed (Admin → E-Mail).
func (s *Service) IsNewEmailNotedFirst() bool {
	return s.confirmation.RequiresConfirmedAddresses()
}

// ---------- Changing the address ----------

// emailChange is the form "E-Mail ändern".
type emailChange struct {
	Email        string
	EmailConfirm string // repetition of the new address
	Current      credentials.CurrentPassword
	ClientIP     string // whose limit of address lookups counts
}

// emailsDifferMessage is the message when email and repetition do not match.
var emailsDifferMessage = messages.Text("account.emails_differ")

// ChangeEmail changes the address currentUser logs in with after checking the current password. The new address must be entered
// twice, so that a typo does not lock one out. While addresses have to be confirmed (Admin → E-Mail) the new one is only noted and
// returned: it replaces the old one with the click on the link sent there. Otherwise noted is nil and the address has changed, the
// other sessions are ended and the old address is told (credentials.ChangeOwnEmail).
//
// Errors: errLockedDuringImpersonation, web.FieldErrors, those of
// attemptOwnPassword, errTooManyAddressLookups, credentials.ErrInvalidCredentials, credentials.ErrNoPassword and other
// web.UserError.
func (s *Service) ChangeEmail(ctx context.Context, currentUser *auth.CurrentUser, change emailChange) (noted *emailconfirm.AddressChange, err error) {
	if currentUser.IsImpersonating() {
		return nil, errLockedDuringImpersonation
	}

	// 1. Check the new address and its repetition
	switch err := auth.ValidateEmail(change.Email); {
	case err != nil:
		return nil, web.FieldErrors{"email": err.Error()}
	case auth.IsSameEmail(change.Email, currentUser.Email):
		return nil, web.FieldErrors{"email": messages.Text("account.email_unchanged")}
	case !auth.IsSameEmail(change.Email, change.EmailConfirm):
		return nil, web.FieldErrors{"email_confirm": emailsDifferMessage}
	}

	// 2. Note it, or check the current password and save
	if s.IsNewEmailNotedFirst() {
		return s.noteNewEmail(ctx, currentUser, change)
	}
	return nil, s.tryNewEmail(ctx, currentUser, change.ClientIP, func() error {
		return s.credentials.ChangeOwnEmail(ctx, currentUser.User, change.Current, change.Email, currentUser.SessionHash())
	})
}

// noteNewEmail is ChangeEmail while addresses have to be confirmed. Only the check runs in the counters, not the mail: a slow mail server
// must not hold a place.
func (s *Service) noteNewEmail(ctx context.Context, currentUser *auth.CurrentUser, change emailChange) (*emailconfirm.AddressChange, error) {
	// 1. Without a public address no link could be built: refuse before the password is asked for
	if !s.confirmation.HasPublicURL() {
		return nil, emailconfirm.UserErrorFor(emailconfirm.ErrNoPublicURL)
	}

	// 2. Check the current password and the address
	var proof auth.PasswordProof
	err := s.tryNewEmail(ctx, currentUser, change.ClientIP, func() (err error) {
		proof, err = s.credentials.CheckNewEmail(ctx, currentUser.User, change.Current, change.Email)
		return err
	})
	if err != nil {
		return nil, err
	}

	// 3. Note it and send the link. A password replaced meanwhile counts as a wrong one
	noted, err := s.confirmation.RequestAddressChange(ctx, currentUser.User, change.Email, proof)
	if err != nil {
		return nil, emailconfirm.UserErrorFor(err)
	}
	return &noted, nil
}

// tryNewEmail runs attempt, which checks the current password and a new address, within the limits of both and translates its error
// for the form. Success counts as a lookup too: the address was free, and the next one can follow.
func (s *Service) tryNewEmail(ctx context.Context, currentUser *auth.CurrentUser, clientIP string, attempt func() error) error {
	err := s.attemptOwnPassword(ctx, currentUser, func() error {
		return attemptAddressLookup(s.addressLookups, ratelimit.ClientNetworkKey(clientIP), func() (isAnswered bool, err error) {
			err = attempt()
			return err == nil || tellsAboutAddress(ctx, err), err
		})
	})
	switch {
	case errors.Is(err, errTooManyAddressLookups):
		s.log.Info("e-mail change refused", append(currentUser.LogAttributes(), "reason", "address_lookups")...)
	case errors.Is(err, credentials.ErrEmailTaken):
		return web.FieldErrors{"email": messages.Text("account.email_taken")}
	}
	return translateChangeError(err)
}

// ---------- The noted address ----------

// LoadNotedEmail returns the new address that waits for its confirmation, nil without one. Also nil during an impersonation: whoever
// takes over an account has no business with its credentials.
func (s *Service) LoadNotedEmail(ctx context.Context, currentUser *auth.CurrentUser) (*emailconfirm.AddressChange, error) {
	if currentUser.IsImpersonating() {
		return nil, nil
	}
	noted, err := s.confirmation.LoadAddressChange(ctx, currentUser.ID)
	if errors.Is(err, emailconfirm.ErrNoAddressChange) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &noted, nil
}

// ResendNotedEmail sends the link to the noted address once more and returns it with its new time limit. Errors:
// errLockedDuringImpersonation and web.UserError, 409 if nothing is noted any more.
func (s *Service) ResendNotedEmail(ctx context.Context, currentUser *auth.CurrentUser) (*emailconfirm.AddressChange, error) {
	if currentUser.IsImpersonating() {
		return nil, errLockedDuringImpersonation
	}
	noted, err := s.confirmation.ResendAddressChange(ctx, currentUser.ID)
	if err != nil {
		return nil, emailconfirm.UserErrorFor(err)
	}
	return &noted, nil
}

// DiscardNotedEmail drops the noted address, the current one stays. Errors as ResendNotedEmail.
func (s *Service) DiscardNotedEmail(ctx context.Context, currentUser *auth.CurrentUser) error {
	if currentUser.IsImpersonating() {
		return errLockedDuringImpersonation
	}
	return emailconfirm.UserErrorFor(s.confirmation.DiscardAddressChange(ctx, currentUser.ID))
}
