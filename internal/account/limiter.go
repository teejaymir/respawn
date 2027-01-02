// Lockouts against guessing: passwords at the login and under "Mein Konto", and e-mail addresses that have an account.

package account

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/ratelimit"
	"respawn/internal/secondfactor"
)

// ---------- Login guard ----------

// Limits of the login lockout (see loginGuard).
const (
	maxLoginFailuresPerAccount = 5
	maxLoginFailuresPerNetwork = 50
	// maxRunningLoginsPerNetwork is generous: a hall behind one connection logs in at the same moment.
	maxRunningLoginsPerNetwork = 200
	loginFailureWindow         = 10 * time.Minute
	// maxOutageLoginsPerNetwork is far above what a hall needs whose members cannot log in for a while.
	maxOutageLoginsPerNetwork = 300
	// outageMemory is how long one login that failed because of Keycloak proves the outage.
	outageMemory = time.Minute
	// crowdedWarningInterval is how often the log names the same network for too many logins at once.
	crowdedWarningInterval = time.Minute
	// loginAnswerStep: a login that failed is answered at the next multiple of it (waitForAnswerStep). Measured, a check takes up to 0.3
	// seconds; one second leaves room for a slower computer and a small rush, and whoever mistypes hardly notices it.
	loginAnswerStep = time.Second
)

// maxBusyAnswers limits the attempts that end without a result because all places for hashing are taken, within the window of the failures: for a
// login per e-mail address and network, and as often again on a known device; under "Mein Konto" per account. Each has waited 15 seconds, so whoever
// reaches it one by one has tried for almost four minutes without a break. A rush at the entrance is over by then (docs/entwicklung/sicherheit.md).
const maxBusyAnswers = 15

// loginGuard limits failed logins (in memory, per instance) – protection against password
// guessing. It keeps two counters:
//   - per e-mail address and client network: few attempts, so one account cannot be guessed.
//     The network is part of the key so that strangers cannot lock an account for
//     everybody by failing on purpose.
//   - per client network alone: more attempts, against trying one password on many
//     addresses (password spraying), which the first counter never notices.
//
// Attempts that are still being checked count as well (ratelimit.AttemptLimiter), so a burst of guesses does
// not get past the limits. IPv6 client addresses count per /64 network (see ratelimit.ClientNetworkKey): one
// connection usually has a whole /64, so single addresses would give an attacker unlimited keys.
//
// A third counter is for an outage of Keycloak. Unknown addresses then count for no network, or a whole hall
// would be locked out, but each one costs as much work as a real login: with ever new addresses a single
// connection could keep everybody in its own network waiting. So these count apart, with a large limit, and only turn anybody away
// as long as Keycloak is really down.
//
// All of that also hits people who did nothing, if the app sees them under the address of somebody who guesses: without an own
// account, five wrong passwords lock one account and fifty the whole hall. So a device on which the account has logged in before
// (known_devices.go) has attempts of its own, which nobody without such a device can use up.
//
// Logins without a result count apart (maxBusyAnswers, busyOutcome): otherwise whoever keeps all places for hashing taken could guess for ever.
type loginGuard struct {
	attempts *ratelimit.AttemptLimiter
	// knownDeviceAttempts counts per account, for all its known devices together. Per device would be no limit: whoever has an
	// account can make as many devices as they like. It turns nobody away (see attempt), so Admin → Sicherheit does not show it.
	knownDeviceAttempts *ratelimit.AttemptLimiter
	// outageLogins counts the unknown addresses during an outage per client network. They are counted when they
	// end, so the limit can be exceeded by the logins running at that moment (maxRunningLoginsPerNetwork at most).
	outageLogins *ratelimit.Window
	// lastOutage is when a login last failed because of an outage, in Unix nanoseconds; 0 = never.
	lastOutage atomic.Int64
	// crowdedWarnings keeps the log readable; it turns nobody away.
	crowdedWarnings *ratelimit.Window
	// answerStep is loginAnswerStep; 0 = answer at once (integration tests).
	answerStep time.Duration
	log        *slog.Logger
	// now returns the current time; tests replace it.
	now func() time.Time
}

// newLoginGuard creates the guard with the limits above.
func newLoginGuard(answerStep time.Duration, log *slog.Logger) *loginGuard {
	return &loginGuard{
		attempts: ratelimit.NewAttemptLimiter(maxLoginFailuresPerAccount, loginFailureWindow).
			LimitNetworks(maxLoginFailuresPerNetwork, maxRunningLoginsPerNetwork).LimitBusy(maxBusyAnswers),
		knownDeviceAttempts: ratelimit.NewAttemptLimiter(maxLoginFailuresPerAccount, loginFailureWindow).LimitBusy(maxBusyAnswers),
		outageLogins:        ratelimit.NewWindow(maxOutageLoginsPerNetwork, loginFailureWindow),
		crowdedWarnings:     ratelimit.NewWindow(1, crowdedWarningInterval),
		answerStep:          answerStep,
		log:                 log,
		now:                 time.Now,
	}
}

// guardedLogin is what loginGuard has to know about a login.
type guardedLogin struct {
	email         string // as typed
	clientIP      string
	isKnownDevice bool
	// mayAskKeycloak: the connection to Keycloak is on. The same for every address, whoever checks its password: a difference would tell.
	mayAskKeycloak bool
}

// attempt runs check, the login of a visitor whose request has ctx, and counts its result. Without
// checking anything it returns ratelimit.ErrTooManyAttempts while the account or the network is blocked, and two errors that wrap it:
// ratelimit.ErrTooManyBusy after too many logins without a result, and ratelimit.ErrTooManyRunning while too many are being checked at once.
//
// A known device uses its own attempts first; what the network has done does not matter to them, and they do not count for the network.
// So a login there does not clear the failures that other devices in the same network have collected for the account.
// Once they are used up, the device is treated like any other instead of being turned away: a mark is valid for a long time and
// survives a new password, so somebody with an old one could otherwise lock the account out on all its devices, wherever they are. Now
// that only works together with a block of the network, as for everybody before there were known devices.
func (guard *loginGuard) attempt(ctx context.Context, login guardedLogin, check func() error) error {
	countedCheck := guard.countOutcome(ctx, login.mayAskKeycloak, check)
	if login.isKnownDevice {
		err := guard.knownDeviceAttempts.Attempt(ratelimit.AttemptKeys{Account: auth.LoginEmailKey(login.email)}, countedCheck)
		if !errors.Is(err, ratelimit.ErrTooManyAttempts) {
			return err
		}
	}
	network := ratelimit.ClientNetworkKey(login.clientIP)
	if guard.isOutage() && !guard.outageLogins.Allows(network) {
		return ratelimit.ErrTooManyAttempts
	}
	keys := ratelimit.AttemptKeys{Account: accountKey(login.email, network), Network: network}
	err := guard.attempts.Attempt(keys, countedCheck)
	if errors.Is(err, credentials.ErrUnknownDuringOutage) {
		guard.outageLogins.Record(network)
	}
	// No block and no incident, because it is over in a moment. The log tells the operator that a limit is
	// too narrow for the hall, or that somebody tries to get past it.
	if errors.Is(err, ratelimit.ErrTooManyRunning) && guard.crowdedWarnings.Allow(network) {
		guard.log.Warn("too many logins at the same time", "client", network)
	}
	return err
}

// countOutcome makes check tell how it counts, and notes an outage that it ran into. Unless the login succeeded or only lacks the code of the
// second step, which tells the same about the password, it returns late (waitForAnswerStep): the attempt counts as running until then. How it
// counts is settled before that wait, or hanging up during it would save the attempt.
func (guard *loginGuard) countOutcome(ctx context.Context, mayAskKeycloak bool, check func() error) func() (ratelimit.AttemptOutcome, error) {
	return func() (ratelimit.AttemptOutcome, error) {
		started := time.Now()
		err := check()
		if err != nil && !errors.Is(err, secondfactor.ErrCodeMissing) {
			defer guard.waitForAnswerStep(started)
		}
		if errors.Is(err, credentials.ErrUnknownDuringOutage) {
			guard.lastOutage.Store(guard.now().UnixNano())
		}
		if errors.Is(err, credentials.ErrBusy) {
			return busyOutcome(ctx, mayAskKeycloak), err
		}
		return loginOutcome(err), err
	}
}

// waitForAnswerStep waits until a multiple of answerStep has passed since started. How long a check takes tells which kind of account it
// was: Keycloak, the hash here or both. The answer would tell who has an account and who is in the team.
//
// It does not end with the visitor. Whoever hangs up and tries again could otherwise see by "too many at the same time" or "too many
// failures" how long the check has taken after all. No place for hashing and no database connection is held meanwhile.
func (guard *loginGuard) waitForAnswerStep(started time.Time) {
	if guard.answerStep > 0 {
		time.Sleep(guard.answerStep - time.Since(started)%guard.answerStep)
	}
}

// isOutage reports whether Keycloak is down as far as the logins of the last minute tell. The logins are the
// only sign, and none is checked for a network that is turned away. So when nobody else runs into the outage,
// some logins of that network get through once a minute; once Keycloak is back, it is free that soon. The sign
// counts for every network, so internal/credentials only reports an outage that no visitor can cause: a login broken
// off while Keycloak is asked still waits for its answer, and input that Keycloak does not take is a wrong password.
func (guard *loginGuard) isOutage() bool {
	lastOutage := guard.lastOutage.Load()
	return lastOutage != 0 && guard.now().Sub(time.Unix(0, lastOutage)) < outageMemory
}

// busyOutcome tells how a login or a change under "Mein Konto" counts that ended without a free place for hashing (credentials.ErrBusy). It counts
// if mayAskKeycloak: Keycloak may have refused the password before, and the right one gets in without a place, so this answer
// means "wrong". Where only Respawn checks passwords it says nothing, and a limit could only lock people out. It does not count either once the
// visitor is gone: while they waited nobody has checked anything (what Keycloak has refused is a wrong password by then,
// internal/credentials), and whoever reloads the page in a rush would lock themselves out.
func busyOutcome(ctx context.Context, mayAskKeycloak bool) ratelimit.AttemptOutcome {
	if mayAskKeycloak && ctx.Err() == nil {
		return ratelimit.AttemptBusy
	}
	return ratelimit.AttemptNotCounted
}

// loginOutcome tells how a login that ended with err counts; busyOutcome does so for credentials.ErrBusy. Only a wrong password (or an unknown address, or a wrong code)
// is a failure; a locked account or an unreachable Keycloak says nothing about guessing. A code that is only missing is none either: everybody with
// one passes here on the way to the second step. But it is no success, or whoever knows the password could clear the failures of guessing codes.
func loginOutcome(err error) ratelimit.AttemptOutcome {
	switch {
	case err == nil:
		return ratelimit.AttemptSucceeded
	case errors.Is(err, credentials.ErrUnknownDuringOutage): // before ErrInvalidCredentials, which it wraps
		// The password may have been right, and people who exist only in Keycloak would otherwise lock a
		// whole hall behind one address out
		return ratelimit.AttemptFailedForAccountOnly
	case errors.Is(err, credentials.ErrInvalidCredentials),
		errors.Is(err, secondfactor.ErrWrongCode),
		errors.Is(err, credentials.ErrCodeMissingAfterRefusal), // a failed login in Keycloak, so it is one here
		errors.Is(err, auth.ErrNotFound),                       // deleted while logging in: unknown by now
		errors.Is(err, auth.ErrSecondFactorChanged):            // changed again at every check
		return ratelimit.AttemptFailed
	}
	return ratelimit.AttemptNotCounted
}

// accountKey builds the key of the per-account counter from the email address and the client network.
// The email address is whatever was typed and may contain newlines; the network never does, so the
// last newline separates the two.
func accountKey(email, clientNetwork string) string {
	return auth.LoginEmailKey(email) + "\n" + clientNetwork
}

// describeAccountKey takes a key of the per-account counter apart again.
func describeAccountKey(key string) ratelimit.Subject {
	separator := strings.LastIndexByte(key, '\n')
	if separator < 0 {
		return ratelimit.Subject{Email: key}
	}
	return ratelimit.Subject{Email: key[:separator], ClientNetwork: key[separator+1:]}
}

// ---------- Current password ----------

// Limits of the current password that "Passwort ändern" and "E-Mail ändern" ask for, together per account.
const (
	maxOwnPasswordFailures   = 5
	ownPasswordFailureWindow = 10 * time.Minute
)

// newOwnPasswordAttempts creates the counter of attemptOwnPassword.
func newOwnPasswordAttempts() *ratelimit.AttemptLimiter {
	return ratelimit.NewAttemptLimiter(maxOwnPasswordFailures, ownPasswordFailureWindow).LimitBusy(maxBusyAnswers)
}

// attemptOwnPassword runs change, which checks the current password of currentUser before it changes anything, and
// counts its result: somebody with a stolen session could otherwise try passwords at leisure, because the login
// lockout does not notice. Without running it returns ratelimit.ErrTooManyAttempts or one of the errors that wrap it,
// ratelimit.ErrTooManyBusy and ratelimit.ErrTooManyRunning.
func (s *Service) attemptOwnPassword(ctx context.Context, currentUser *auth.CurrentUser, change func() error) error {
	return countOwnPassword(ctx, s.passwordAttempts, currentUser.ID, s.CanNeedCode(currentUser.User), change)
}

// countOwnPassword is attemptOwnPassword for the account userID; asksKeycloak says whether Keycloak checks its password. The
// account belongs to whoever is logged in, so unlike at the login the difference gives nothing away.
func countOwnPassword(ctx context.Context, attempts *ratelimit.AttemptLimiter, userID int64, asksKeycloak bool, change func() error) error {
	return attempts.Attempt(ratelimit.AttemptKeys{Account: ratelimit.UserKey(userID)}, func() (ratelimit.AttemptOutcome, error) {
		err := change()
		if errors.Is(err, credentials.ErrBusy) {
			return busyOutcome(ctx, asksKeycloak), err
		}
		return ownPasswordOutcome(err), err
	})
}

// ownPasswordOutcome tells how a change that ended with err counts; busyOutcome does so for credentials.ErrBusy. A new address that is taken and a new password or
// address that Keycloak refuses come after the check, so the current password was right. An account without a password
// (credentials.ErrNoPassword) has nothing to guess, and errTooManyAddressLookups comes before the check. A wrong one-time code of Respawn
// counts like a wrong password, because the answer is the same.
func ownPasswordOutcome(err error) ratelimit.AttemptOutcome {
	switch {
	case err == nil, errors.Is(err, credentials.ErrEmailTaken), errors.Is(err, credentials.ErrPasswordRejected),
		errors.Is(err, credentials.ErrAccountRefused):
		return ratelimit.AttemptSucceeded
	case errors.Is(err, credentials.ErrInvalidCredentials), errors.Is(err, credentials.ErrRefusalUnexplained), errors.Is(err, secondfactor.ErrWrongCode):
		return ratelimit.AttemptFailed
	}
	return ratelimit.AttemptNotCounted
}

// ---------- Address lookups ----------

// Limits of the answers that tell a client network whether an e-mail address has an account.
const (
	// maxAddressLookupsPerNetwork is three times the accounts a network may create in the same time, so a hall behind
	// one address has room for people who forgot that they are registered.
	maxAddressLookupsPerNetwork = 30
	addressLookupWindow         = time.Hour
)

// errTooManyAddressLookups: the client network has asked for too many addresses; nothing was looked up.
var errTooManyAddressLookups = errors.New("account: too many address lookups")

// attemptAddressLookup runs attempt, which looks up an e-mail address, unless clientNetwork has used up its answers; then it returns
// errTooManyAddressLookups. The place is taken before, so a burst of parallel requests cannot get past the limit, and given back if
// attempt says that the visitor learned nothing. Registration and "E-Mail ändern" share lookups: two counters would double the answers.
func attemptAddressLookup(lookups *ratelimit.Window, clientNetwork string, attempt func() (isAnswered bool, err error)) error {
	if !lookups.Allow(clientNetwork) {
		return errTooManyAddressLookups
	}
	isAnswered, err := attempt()
	if !isAnswered {
		lookups.Release(clientNetwork)
	}
	return err
}

// tellsAboutAddress reports whether the visitor learns from err, the error of a registration or a new address, if the address has an
// account. Not only "taken" does: everything that is checked afterwards means that the address is free. Otherwise a long list of
// addresses would only cost its hits.
//
// A request that was cut off counts whatever its error is. A taken address is refused at once, a free one only after the password was
// hashed, so whoever hangs up in between knows the answer.
//
// A busy server (credentials.ErrBusy) and a Keycloak that is down (credentials.ErrUnavailable) tell it as well, but do not count: a rush
// or an outage would lock out a whole hall, for up to an hour after it is over.
func tellsAboutAddress(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	return ctx.Err() != nil || errors.Is(err, credentials.ErrEmailTaken) || errors.Is(err, auth.ErrNicknameTaken) ||
		errors.Is(err, credentials.ErrPasswordRejected) || errors.Is(err, credentials.ErrAccountRefused)
}
