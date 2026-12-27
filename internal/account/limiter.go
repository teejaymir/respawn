// Lockouts against password guessing: at the login and for the current password under "Mein Konto".

package account

import (
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"respawn/internal/auth"
	"respawn/internal/credentials"
	"respawn/internal/ratelimit"
	"respawn/web"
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
	// maxEmailLengthInKey cuts the typed e-mail address in the key of the per-account counter. No
	// account has a longer one (RFC 5321), and without the cut every failed login could keep a
	// whole request body in memory.
	maxEmailLengthInKey = 254
)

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
// connection could occupy the server. So these count apart, with a large limit, and only turn anybody away
// as long as Keycloak is really down.
type loginGuard struct {
	attempts *ratelimit.AttemptLimiter
	// outageLogins counts the unknown addresses during an outage per client network. They are counted when they
	// end, so the limit can be exceeded by the logins running at that moment (maxRunningLoginsPerNetwork at most).
	outageLogins *ratelimit.Window
	// lastOutage is when a login last failed because of an outage, in Unix nanoseconds; 0 = never.
	lastOutage atomic.Int64
	// crowdedWarnings keeps the log readable; it turns nobody away.
	crowdedWarnings *ratelimit.Window
	log             *slog.Logger
	// now returns the current time; tests replace it.
	now func() time.Time
}

// newLoginGuard creates the guard with the limits above.
func newLoginGuard(log *slog.Logger) *loginGuard {
	return &loginGuard{
		attempts: ratelimit.NewAttemptLimiter(maxLoginFailuresPerAccount, loginFailureWindow).
			LimitNetworks(maxLoginFailuresPerNetwork, maxRunningLoginsPerNetwork),
		outageLogins:    ratelimit.NewWindow(maxOutageLoginsPerNetwork, loginFailureWindow),
		crowdedWarnings: ratelimit.NewWindow(1, crowdedWarningInterval),
		log:             log,
		now:             time.Now,
	}
}

// attempt runs check, the login with the typed address email from clientIP, and counts its result. Without
// checking anything it returns ratelimit.ErrTooManyAttempts while the account or the network is blocked, and
// ratelimit.ErrTooManyRunning (which wraps the other one) while too many logins are being checked at once.
func (guard *loginGuard) attempt(email, clientIP string, check func() error) error {
	network := ratelimit.ClientNetworkKey(clientIP)
	if guard.isOutage() && !guard.outageLogins.Allows(network) {
		return ratelimit.ErrTooManyAttempts
	}
	keys := ratelimit.AttemptKeys{Account: accountKey(email, network), Network: network}
	err := guard.attempts.Attempt(keys, func() (ratelimit.AttemptOutcome, error) {
		err := check()
		return loginOutcome(err), err
	})
	if errors.Is(err, credentials.ErrUnknownDuringOutage) {
		guard.lastOutage.Store(guard.now().UnixNano())
		guard.outageLogins.Record(network)
	}
	// No block and no incident, because it is over in a moment. The log tells the operator that a limit is
	// too narrow for the hall, or that somebody tries to get past it.
	if errors.Is(err, ratelimit.ErrTooManyRunning) && guard.crowdedWarnings.Allow(network) {
		guard.log.Warn("too many logins at the same time", "client", network)
	}
	return err
}

// isOutage reports whether Keycloak is down as far as the logins of the last minute tell. The logins are the
// only sign, and none is checked for a network that is turned away. So when nobody else runs into the outage,
// some logins of that network get through once a minute; once Keycloak is back, it is free that soon. The sign
// counts for every network, so internal/credentials only reports an outage that no visitor can cause: neither a
// login broken off while Keycloak is asked nor input that Keycloak does not take is one.
func (guard *loginGuard) isOutage() bool {
	lastOutage := guard.lastOutage.Load()
	return lastOutage != 0 && guard.now().Sub(time.Unix(0, lastOutage)) < outageMemory
}

// loginOutcome tells how a login that ended with err counts. Only a wrong password (or an unknown address)
// is a failure; a locked account or an unreachable Keycloak says nothing about guessing.
func loginOutcome(err error) ratelimit.AttemptOutcome {
	switch {
	case err == nil:
		return ratelimit.AttemptSucceeded
	case errors.Is(err, credentials.ErrUnknownDuringOutage): // before ErrInvalidCredentials, which it wraps
		// The password may have been right, and people who exist only in Keycloak would otherwise lock a
		// whole hall behind one address out
		return ratelimit.AttemptFailedForAccountOnly
	case errors.Is(err, credentials.ErrInvalidCredentials), errors.Is(err, credentials.ErrIncompleteIdentity),
		errors.Is(err, auth.ErrNotFound): // deleted while logging in: unknown by now
		return ratelimit.AttemptFailed
	}
	return ratelimit.AttemptNotCounted
}

// accountKey builds the key of the per-account counter from the email address
// (case-insensitive) and the client network. The email address is whatever was typed and may
// contain newlines; the network never does, so the last newline separates the two.
func accountKey(email, clientNetwork string) string {
	return strings.ToLower(web.TruncateRunes(email, maxEmailLengthInKey)) + "\n" + clientNetwork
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

// attemptOwnPassword runs change, which checks the current password of the account before it changes anything, and
// counts its result: somebody with a stolen session could otherwise try passwords at leisure, because the login
// lockout does not notice. Without running it returns ratelimit.ErrTooManyAttempts or
// ratelimit.ErrTooManyRunning (which wraps the other one).
func attemptOwnPassword(attempts *ratelimit.AttemptLimiter, userID int64, change func() error) error {
	return attempts.Attempt(ratelimit.AttemptKeys{Account: ratelimit.UserKey(userID)}, func() (ratelimit.AttemptOutcome, error) {
		err := change()
		return ownPasswordOutcome(err), err
	})
}

// ownPasswordOutcome tells how a change that ended with err counts. A new address that is taken and a new password or
// address that Keycloak refuses come after the check, so the current password was right. An account without a password
// (credentials.ErrNoPassword) has nothing to guess.
func ownPasswordOutcome(err error) ratelimit.AttemptOutcome {
	switch {
	case err == nil, errors.Is(err, credentials.ErrEmailTaken), errors.Is(err, credentials.ErrPasswordRejected),
		errors.Is(err, credentials.ErrAccountRefused):
		return ratelimit.AttemptSucceeded
	case errors.Is(err, credentials.ErrInvalidCredentials):
		return ratelimit.AttemptFailed
	}
	return ratelimit.AttemptNotCounted
}
