// The use case of the registration and its protection against bots.

package account

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/emailconfirm"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/internal/secrets"
	"respawn/web"
)

var (
	// errAutomatedRegistration: the registration fell into one of the traps. Which one is only in the log and
	// under Admin → Sicherheit, never in the answer.
	errAutomatedRegistration = errors.New("account: registration refused as automated")
	// errTooManyRegistrations: the client network has created too many accounts.
	errTooManyRegistrations = errors.New("account: too many registrations from this network")
)

// ---------- Protection against automated registrations ----------

const (
	// registrationMinimumFillTime is how long a form must have been open before it is accepted;
	// bots post within milliseconds, people need longer to type a name and a password.
	registrationMinimumFillTime = 3 * time.Second
	// registrationStampMaxAge is how long a form stamp stays valid; a form open for longer is
	// shown again with a fresh stamp.
	registrationStampMaxAge = 6 * time.Hour
	// maxRegistrationsPerClientNetwork is the number of accounts one client network may create
	// per registrationWindow. Generous, so a LAN behind one address still works.
	maxRegistrationsPerClientNetwork = 10
	// registrationWindow is the period of maxRegistrationsPerClientNetwork.
	registrationWindow = time.Hour
)

// Reasons why a registration was refused as automated (BotRejection.Reason). They are written to
// the log and stored with the security incident, so an existing one never changes.
const (
	RefusalHoneypot     = "honeypot"
	RefusalTooFast      = "too_fast"
	RefusalStampMissing = "stamp_missing"
	RefusalStampExpired = "stamp_expired"
	RefusalStampInvalid = "stamp_invalid"
)

// BotRejection is a registration that fell into one of the traps.
type BotRejection struct {
	ClientNetwork string // ratelimit.ClientNetworkKey
	Email         string // as typed, unchecked
	Reason        string // Refusal…
}

// RegistrationOptions configures /register.
type RegistrationOptions struct {
	// IsOpen enables the routes (APP_REGISTRATION).
	IsOpen bool
	// MinimumFillTimeOverride replaces registrationMinimumFillTime when not nil; only the
	// integration tests set it (0), so they can register without waiting.
	MinimumFillTimeOverride *time.Duration
	// StampKey signs the form stamps, derived from APP_SECRET_KEY. Empty = a random key per
	// process is used, so stamps stay valid until the next restart (shown forms then reload once).
	StampKey []byte
}

// registrationProtection holds what the registration needs to refuse bots.
type registrationProtection struct {
	stampKey        []byte
	minimumFillTime time.Duration
	// accountsPerNetwork counts created accounts per client network (ratelimit.ClientNetworkKey).
	accountsPerNetwork *ratelimit.Window
}

// newRegistrationProtection builds the protection from the options.
func newRegistrationProtection(options RegistrationOptions) registrationProtection {
	minimumFillTime := registrationMinimumFillTime
	if options.MinimumFillTimeOverride != nil {
		minimumFillTime = *options.MinimumFillTimeOverride
	}
	return registrationProtection{
		stampKey:           secrets.KeyOrRandom(options.StampKey), // a random one makes stamps unforgeable as well
		minimumFillTime:    minimumFillTime,
		accountsPerNetwork: ratelimit.NewWindow(maxRegistrationsPerClientNetwork, registrationWindow),
	}
}

// refusalReason returns the trap the submission fell into, "" = none: a filled honeypot or a stamp that is
// missing, forged, expired or too young.
func (protection registrationProtection) refusalReason(submission registrationSubmission) string {
	if submission.Honeypot != "" {
		return RefusalHoneypot
	}
	stampResult := checkFormStamp(protection.stampKey, submission.FormStamp, time.Now(), protection.minimumFillTime)
	if stampResult != formStampValid {
		return stampResult.refusalReason()
	}
	return ""
}

// ---------- Registration ----------

// NewFormStamp returns the stamp for a registration form that is shown now.
func (s *Service) NewFormStamp() string {
	return newFormStamp(s.registration.stampKey, time.Now())
}

// registrationSubmission is a submitted registration form.
type registrationSubmission struct {
	Input auth.UserInput
	// FieldErrors are what the form found wrong with the input (readCredentials).
	FieldErrors web.FieldErrors
	// TypedEmail is the address as typed, for the report about a bot.
	TypedEmail string
	Honeypot   string // the field only bots fill in
	FormStamp  string
	ClientIP   string
}

// registeredAccount is a new account.
type registeredAccount struct {
	UserID int64
	// Pending is set when the address has to be confirmed first; the account cannot log in before that.
	Pending *pendingConfirmation
}

// pendingConfirmation is what the page "Bitte bestätige deine E-Mail-Adresse" shows.
type pendingConfirmation struct {
	Email string
	Error string // why the mail did not go out; "" = it did
}

// Register creates an account with the default roles (e.g. participant). When Admin → E-Mail requires a
// confirmation, the login of the account is locked instead and the confirmation mail goes out right away; the
// account exists also when sending failed. Before that the submission must pass the traps
// (errAutomatedRegistration) and the limits per client network for new accounts (errTooManyRegistrations) and for
// answers about addresses (errTooManyAddressLookups, see createAccount). Other errors: web.FieldErrors and
// web.UserError.
func (s *Service) Register(ctx context.Context, submission registrationSubmission) (registeredAccount, error) {
	// 1. Traps: honeypot and form stamp
	clientNetwork := ratelimit.ClientNetworkKey(submission.ClientIP)
	if reason := s.registration.refusalReason(submission); reason != "" {
		s.log.Info("registration refused", "reason", reason)
		s.BotRejected.Fire(ctx, BotRejection{ClientNetwork: clientNetwork, Email: submission.TypedEmail, Reason: reason})
		return registeredAccount{}, errAutomatedRegistration
	}

	// 2. Without a public address no confirmation link could be built: refuse before an account exists
	input := submission.Input
	input.RequiresEmailConfirmation = s.confirmation.RequiresConfirmedAddresses()
	if input.RequiresEmailConfirmation && !s.confirmation.HasPublicURL() {
		return registeredAccount{}, emailconfirm.UserErrorFor(emailconfirm.ErrNoPublicURL)
	}

	// 3. Create the account
	if len(submission.FieldErrors) > 0 {
		return registeredAccount{}, submission.FieldErrors
	}
	userID, err := s.createAccount(ctx, input, clientNetwork)
	if err != nil {
		return registeredAccount{}, err
	}
	created := registeredAccount{UserID: userID}
	if input.RequiresEmailConfirmation {
		created.Pending, err = s.sendRegistrationConfirmation(ctx, userID)
	}
	return created, err
}

// createAccount creates the account within the limits of its client network. The slot in the limit is taken
// BEFORE creating (check and count are one step): creating an account hashes the password and takes tens of
// milliseconds, so a burst of parallel requests would all pass a plain "check now, count afterwards" before
// the first one is counted. An attempt that creates nothing (field errors from the database, unavailable
// Keycloak) gives its slot back, so a taken nickname cannot use up the quota of a whole LAN behind one address.
//
// What such an attempt tells about the address counts apart (attemptAddressLookup). A created account does not count
// there: it says that the address was free, but it has used up a slot of the smaller limit.
func (s *Service) createAccount(ctx context.Context, input auth.UserInput, clientNetwork string) (int64, error) {
	if !s.registration.accountsPerNetwork.Allow(clientNetwork) {
		s.log.Info("registration refused", "reason", "rate_limited")
		return 0, errTooManyRegistrations
	}
	ctx = auth.WithPasswordCheckAccount(ctx, input.Email, false)
	var userID int64
	err := attemptAddressLookup(s.addressLookups, clientNetwork, func() (isAnswered bool, err error) {
		userID, err = s.credentials.Register(ctx, input)
		return tellsAboutAddress(ctx, err), err
	})
	if err != nil {
		s.registration.accountsPerNetwork.Release(clientNetwork)
		if errors.Is(err, errTooManyAddressLookups) {
			s.log.Info("registration refused", "reason", "address_lookups")
		}
		return 0, translateRegistrationError(err)
	}
	return userID, nil
}

// translateRegistrationError turns the known reasons why an account was not created into messages for the visitor, without
// naming Keycloak; every other error stays as it is.
func translateRegistrationError(err error) error {
	var nameRefusal *credentials.NameRefusedError
	switch {
	case errors.Is(err, credentials.ErrEmailTaken):
		return web.FieldErrors{"email": messages.Text("account.email_taken")}
	case errors.Is(err, auth.ErrNicknameTaken):
		return web.FieldErrors{"nickname": messages.Text("common.nickname_taken")}
	case errors.Is(err, credentials.ErrPasswordRejected):
		return web.FieldErrors{"password": messages.Text("account.password_rejected")}
	case errors.As(err, &nameRefusal):
		return nameRefusal.FieldErrors(messages.Text("account.name_refused"))
	case errors.Is(err, credentials.ErrAccountRefused): // before ErrUnavailable, which it is as well
		return &web.UserError{Message: messages.Text("account.register_refused")}
	case errors.Is(err, credentials.ErrUnavailable):
		return &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("account.register_unavailable")}
	}
	return err
}

// sendRegistrationConfirmation sends the confirmation mail to a new account. A failure (limits, mail server)
// is part of the result: the account exists anyway, and the page offers to send the mail again.
func (s *Service) sendRegistrationConfirmation(ctx context.Context, userID int64) (*pendingConfirmation, error) {
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		return nil, web.TranslateStoreError(err, web.ErrAccountNotFound)
	}
	pending := &pendingConfirmation{Email: user.Email}
	if err := s.confirmation.SendConfirmation(ctx, user, emailconfirm.PurposeRegistration); err != nil {
		var userError *web.UserError
		if !errors.As(emailconfirm.UserErrorFor(err), &userError) {
			return nil, err
		}
		pending.Error = userError.Message
	}
	s.log.Info("account registered, waiting for the confirmation of its address", "user_id", user.ID)
	return pending, nil
}
