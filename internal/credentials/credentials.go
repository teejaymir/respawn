// Package credentials is the one place for everything that checks or changes login
// credentials (e-mail, password, creating an account), so that the local database and
// Keycloak never drift apart. Users never notice Keycloak: the login form, the
// registration and "Mein Konto" stay the same, Respawn decides in the background where a
// password is checked.
//
// The rules in short (the login rule itself is commented step by step in authenticate.go):
//   - Only team members belong in Keycloak (auth.User.BelongsInKeycloak): a Keycloak account
//     also opens the other apps of the orga. Everybody else is created, checked and changed
//     locally, and a local password of theirs is never handed to Keycloak. Whoever leaves the
//     team is disabled in Keycloak and unlinked (internal/keycloaksync); while an account is
//     still linked it is handled as a linked account.
//   - The first administrator always lives in the local database; it is never linked to
//     and never created in Keycloak, so a broken Keycloak cannot lock everybody out.
//   - Linked accounts (users.keycloak_subject set) are checked by Keycloak's token
//     endpoint. A local copy of the password (setting "keep local passwords") is only the
//     fallback when Keycloak is down.
//   - Local accounts of team members move to Keycloak on their first successful login: the
//     account is created there (or found, if the e-mail address is known and verified) and linked, then the
//     password is set in Keycloak and the local hash is deleted.
//   - A new password for a team member that is not linked yet (set by the user administration or through a
//     reset link) goes to Keycloak first if there is an account with exactly its address, proven on both sides, and
//     with a password. Linking may come at any time, and from then on only that password counts
//     (unlinked_password.go).
//   - Unknown Keycloak users get a Respawn account on their first login (if the setting
//     allows it) and complete their profile afterwards. It starts with the default roles;
//     unless one of them is a team role, the account is not linked: it keeps a hash of the
//     password Keycloak just verified, lives on its own from then on, and Respawn never
//     changes that Keycloak user.
//   - A self-registration of a team member (a default role is a team role) that must confirm
//     its address first (Admin → E-Mail) is created in
//     Keycloak disabled and with emailVerified false, so it cannot log in to other apps
//     before; confirming the address (internal/emailconfirm → ConfirmEmailInKeycloak) enables
//     it and marks it verified.
//   - Self-healing: the account is found by the Keycloak subject first. If a user changed
//     the e-mail address in Keycloak, the next login follows the new address instead of
//     creating a second account.
//
// Who calls what: internal/account uses Authenticate, Register, ChangePassword and
// ChangeOwnEmail, or CheckNewEmail while a new address has to be confirmed first; internal/emailconfirm then puts it in place
// with ReplaceWithConfirmedEmail; the user administration (internal/admin) uses the same service; the password
// reset uses ResetPassword, and FindKeycloakUserForReset plus ResetPasswordOfKeycloakUser for
// Keycloak users without a Respawn account yet (reset.go). Nothing in
// internal/auth or internal/keycloak imports this package – the dependency only points
// from here to both of them (and to internal/keycloaksync, which pushes groups and account
// status to Keycloak after each change). Credentials of accounts must only be changed through this
// package, never through auth.Store directly.
package credentials

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/discordsync"
	"respawn/internal/hooks"
	"respawn/internal/keycloak"
	"respawn/internal/keycloaksync"
	"respawn/internal/messages"
	"respawn/internal/secondfactor"
	"respawn/web"
)

// ---------- Errors ----------

// Errors that the handlers translate into messages for the user. The first three are the
// sentinels of internal/auth, so errors.Is works with both packages.
var (
	// ErrInvalidCredentials: wrong e-mail or password (also for unknown users).
	ErrInvalidCredentials = auth.ErrInvalidCredentials
	// ErrNoPassword: a change needs the current password, but the account has none, e.g. one released from Keycloak. Nothing typed
	// would ever be right, so it is no wrong password. The way out is "Passwort vergessen?", which checks the mailbox.
	ErrNoPassword = errors.New("credentials: the account has no password")
	// ErrUserInactive: the account is locked in Respawn or disabled in Keycloak.
	ErrUserInactive = auth.ErrUserInactive
	// ErrEmailTaken: the e-mail address belongs to another account.
	ErrEmailTaken = auth.ErrEmailTaken
	// ErrUnavailable: Keycloak is needed but cannot be reached. The cause is logged.
	ErrUnavailable = errors.New("credentials: keycloak unavailable")
	// ErrAccountNotReady: Keycloak wants something from the user before anybody may log in, for example a one-time code that has to be set up.
	// That only works in Keycloak itself. It says so only after the right password.
	ErrAccountNotReady = errors.New("credentials: account not ready in keycloak")
	// ErrUnknownDuringOutage: no account has this address, and Keycloak, which might know it, does not answer.
	// It is an ErrInvalidCredentials, so an outage does not reveal which addresses are registered. The login
	// tells it apart because the password may well have been right: whoever exists only in Keycloak must not
	// lock everybody behind the same connection out by trying.
	ErrUnknownDuringOutage = fmt.Errorf("unknown e-mail address, keycloak unavailable: %w", auth.ErrInvalidCredentials)
	// errNoAnswer: Keycloak was asked for a password and did not answer.
	errNoAnswer = fmt.Errorf("no answer about a password: %w", ErrUnavailable)
	// errRefusedUnhashed: a login is refused although no password was hashed for it, because Keycloak has decided about the password or
	// the address. Only Authenticate turns it into the answer (finishRefusal), so that no refusal looks different from the others. A missing
	// or wrong one-time code of Respawn is none of them: it is only told after the valid password (requireOwnCode, checkAfterRefusal).
	errRefusedUnhashed = fmt.Errorf("refused without hashing: %w", auth.ErrInvalidCredentials)
	// ErrAccountRefused: Keycloak works but does not take a value of the account, which is not the password. For a name
	// that was just typed it is a *NameRefusedError. The cause is logged.
	ErrAccountRefused = fmt.Errorf("account refused by keycloak: %w", ErrUnavailable)
	// ErrPasswordRejected: Keycloak's password policy refuses the password. Its message is only
	// logged – users get a generic text, naming Keycloak would break the transparency.
	ErrPasswordRejected = errors.New("credentials: password rejected")
	// ErrEmailNotConfirmed: the password is correct, but the account registered itself while a
	// confirmation of the address was required and has not confirmed it yet. Only returned
	// after a correct password, so it never tells strangers that an account exists.
	ErrEmailNotConfirmed = errors.New("credentials: e-mail address not confirmed yet")
)

// NameRefusedError says that Keycloak does not take the first name, the last name or both of a new account, for example
// because of a bracket. It is an ErrAccountRefused.
type NameRefusedError struct {
	IsFirstNameRefused bool
	IsLastNameRefused  bool
}

// Error says which kind of refusal it is; the name itself belongs in no log.
func (err *NameRefusedError) Error() string {
	return "credentials: name refused by keycloak"
}

// Unwrap makes the error an ErrAccountRefused.
func (err *NameRefusedError) Unwrap() error {
	return ErrAccountRefused
}

// FieldErrors returns message at every refused name of the profile form (fragment profile_fields).
func (err *NameRefusedError) FieldErrors(message string) web.FieldErrors {
	fieldErrors := web.FieldErrors{}
	if err.IsFirstNameRefused {
		fieldErrors["first_name"] = message
	}
	if err.IsLastNameRefused {
		fieldErrors["last_name"] = message
	}
	return fieldErrors
}

// ErrBusy: too many passwords are being checked at once (auth.ErrPasswordCheckBusy). Nothing was changed, in
// Keycloak neither – everything that hashes does so before it changes Keycloak. The same request works a
// little later. It is a ready message, so web's Renderer.Fail answers it with 503.
var ErrBusy = &web.UserError{Status: http.StatusServiceUnavailable, Message: messages.Text("auth.password_check_busy")}

// ---------- Events ----------

// PasswordChange is what the hook PasswordChanged tells: the account has a new password, or may have one.
type PasswordChange struct {
	// UserID is the account; 0 if only the Keycloak user is known, because Keycloak gave no clear answer
	// or because finding or creating the account failed after it had taken the password.
	UserID int64
	// KeycloakSubject is the Keycloak user whose open reset links end as well: the one the account is linked to, or one that is not
	// linked (yet), because it got the new password before the link or because the reset link was its own. "" without one.
	KeycloakSubject string
	Email           string
}

// logFields names the account and its Keycloak user in a log message; without an account there is no user_id.
func (change PasswordChange) logFields() []any {
	fields := []any{"subject", change.KeycloakSubject}
	if change.UserID != 0 {
		fields = append([]any{"user_id", change.UserID}, fields...)
	}
	return fields
}

// EmailChange is what the hook EmailChanged tells: the address of the account was replaced, by its owner or in
// Keycloak.
type EmailChange struct {
	UserID int64
	// OldEmail is the address before the change. The new one is left out on purpose: whoever is told at the
	// old address may not be the one who chose it.
	OldEmail string
}

// ---------- Service ----------

// Service checks and changes credentials. It is safe for concurrent use.
type Service struct {
	users *auth.Store
	// secondFactor checks the one-time codes Respawn keeps itself; every login asks it.
	secondFactor *secondfactor.Service
	keycloak     *keycloak.Service
	sync         *keycloaksync.Service // may be nil; nil-safe, so callers never check
	// discordSync gives Discord roles after UpdateUser (roles, lock); may be nil, nil-safe.
	discordSync *discordsync.Service
	log         *slog.Logger

	// PasswordChanged fires whenever a password was replaced: by its owner, by the user administration or
	// through a reset link, here or in Keycloak – also if a later step fails, because the new password is
	// valid by then, and if Keycloak fails without refusing the password: a lost answer may hide that it took
	// it, so receivers must bear an event too many. Not for a refused password (ErrPasswordRejected), nor for
	// one that only moves between here and Keycloak, nor for a new account.
	PasswordChanged *hooks.Hook[PasswordChange]
	// EmailChanged fires after ChangeOwnEmail replaced the address, also if only Keycloak took it, after
	// ReplaceWithConfirmedEmail saved a confirmed one, and when a login
	// (or a reset link) adopts an address that is different in Keycloak: changed there, or by a save that went no
	// further. After such a save of ChangeOwnEmail it fires twice, which receivers must bear. Not for a change of
	// case only, nor for one the user administration has saved.
	EmailChanged *hooks.Hook[EmailChange]
}

// NewService creates the service; keycloakService and syncService may be nil (then everything
// is local, respectively Keycloak's groups and account status are not synchronised). After
// every change of a linked account that is visible in Keycloak (linking, creating, roles,
// lock, names, e-mail) the service asks syncService to update that account; after roles or
// lock changed (UpdateUser) also discordSync, for the Discord member of a linked account. secondFactor may only be nil where nobody logs in.
func NewService(users *auth.Store, secondFactor *secondfactor.Service, keycloakService *keycloak.Service, syncService *keycloaksync.Service,
	discordSync *discordsync.Service, log *slog.Logger) *Service {
	return &Service{users: users, secondFactor: secondFactor, keycloak: keycloakService, sync: syncService, discordSync: discordSync, log: log,
		PasswordChanged: hooks.New[PasswordChange]("password changed", log),
		EmailChanged:    hooks.New[EmailChange]("e-mail address changed", log)}
}

// firePasswordChanged fires PasswordChanged for an account whose address is user.Email by now.
func (s *Service) firePasswordChanged(ctx context.Context, user auth.User) {
	s.PasswordChanged.Fire(ctx, passwordChangeOf(user))
}

// passwordChangeOf is what PasswordChanged tells about an account as it is stored.
func passwordChangeOf(user auth.User) PasswordChange {
	return PasswordChange{UserID: user.ID, KeycloakSubject: user.KeycloakSubject, Email: user.Email}
}

// currentSettings returns the Keycloak settings and whether the connection is enabled.
func (s *Service) currentSettings() (keycloak.Settings, bool) {
	if !s.keycloak.IsEnabled() {
		return keycloak.Settings{}, false
	}
	return s.keycloak.Current(), true
}

// IsKeycloakEnabled reports whether the connection is on: Keycloak then checks the passwords of some accounts, and of which ones a visitor
// must not find out.
func (s *Service) IsKeycloakEnabled() bool { return s.keycloak.IsEnabled() }

// usesKeycloak reports whether the credentials of this account are managed by Keycloak
// right now: the connection is on, the account is linked and it is not the first
// administrator (which stays local whatever the database says).
func (s *Service) usesKeycloak(user auth.User) bool {
	return s.keycloak.IsEnabled() && !user.IsFirstAdmin && user.KeycloakSubject != ""
}

// CanNeedCode reports whether the current password of this account may only be right together with a one-time code: Keycloak checks it, and
// one may be set up there. Whether one is, only Keycloak knows.
func (s *Service) CanNeedCode(user auth.User) bool { return s.usesKeycloak(user) }

// keycloakClient returns the Keycloak client. A failure (not configured, discovery
// failed) is logged and returned as ErrUnavailable.
func (s *Service) keycloakClient(ctx context.Context) (*keycloak.Client, error) {
	client, err := s.keycloak.Client(ctx)
	if err != nil {
		s.log.Warn("keycloak client not available", "error", err)
		return nil, ErrUnavailable
	}
	return client, nil
}

// confirmEmailFromKeycloak marks the address of an account as confirmed because Keycloak
// vouches for it (email_verified), when an account is linked to or adopts the address of a
// verified Keycloak user. Best effort: a failure is only logged.
func (s *Service) confirmEmailFromKeycloak(ctx context.Context, userID int64, email string) {
	if _, err := s.users.MarkEmailConfirmed(ctx, userID, email); err != nil {
		s.log.Warn("marking the e-mail address as confirmed failed", "user_id", userID, "error", err)
	}
}

// isPasswordPolicyError reports whether Keycloak refused a password because of its policy.
func isPasswordPolicyError(err error) bool {
	var policyError *keycloak.PasswordPolicyError
	return errors.As(err, &policyError)
}
