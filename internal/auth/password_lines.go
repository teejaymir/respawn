// The lines in which password checks wait for a place (password_limiter.go): whose turn it is, never what somebody may do.

package auth

import (
	"cmp"
	"context"
	"strings"

	"respawn/internal/clientip"
	"respawn/internal/ratelimit"
	"respawn/internal/textcheck"
)

// passwordLineLevels are the levels at which checks take turns, from the outside in: the connections among each other, then
// the networks of a connection, then the accounts of a network.
//
// With a single line anybody could make all others wait by asking for enough checks at once, and successful logins to own
// accounts count for no limit. Like this whoever asks for many mostly waits for themselves, and nobody is turned away, also no hall
// full of people behind one address.
const passwordLineLevels = 3

// passwordLineKey names a line at one level; the parts further in are empty.
type passwordLineKey struct {
	level                  int
	site, network, account string
}

// passwordLine is a line with at least one waiting check.
type passwordLine struct {
	// lastTurn orders the lines of a level: the lowest is next. It is the moment the line was opened or last had its turn, so a new
	// line starts at the end, and no line gets ahead of another one twice.
	lastTurn uint64
	// waitingCount is how many checks wait in it. A line without one is forgotten.
	waitingCount int
}

// passwordLineKeys returns the lines for a check that belongs to the request of ctx, from the outside in.
func passwordLineKeys(ctx context.Context) [passwordLineLevels]passwordLineKey {
	clientIP := clientip.FromContext(ctx)
	site, network := ratelimit.ClientSiteKey(clientIP), ratelimit.ClientNetworkKey(clientIP)
	return [passwordLineLevels]passwordLineKey{
		{level: 0, site: site},
		{level: 1, site: site, network: network},
		{level: 2, site: site, network: network, account: passwordCheckAccount(ctx)},
	}
}

// compareTurns orders two waiting checks by their lines, from the outside in. 0 for two checks in the same lines: the one that
// came first is next.
func compareTurns(first, second *waitingCheck) int {
	for level := range passwordLineLevels {
		if order := cmp.Compare(first.lines[level].lastTurn, second.lines[level].lastTurn); order != 0 {
			return order
		}
	}
	return 0
}

// ---------- The account of a check ----------

// passwordCheckAccountKey is the private key under which WithPasswordCheckAccount stores the account in the context.
type passwordCheckAccountKey struct{}

// WithPasswordCheckAccount says for which address the password checks of ctx are. Every way on which somebody who is not logged in
// makes the server hash a password calls it; without it all of them in a network share one line. Only /setup does not: the setup
// code comes first there. Call it before looking the address up: the line must not depend on whether there is an account, or the
// wait would tell.
//
// A known device (internal/account) has a line of its own next to that of the typed address. It is no faster, but strangers in the same
// network cannot put their attempts in front of it by typing the address.
//
// It travels in the context because about ten functions between the use cases and bcrypt would only pass it on. It decides when a
// check has its turn and nothing else.
func WithPasswordCheckAccount(ctx context.Context, email string, isKnownDevice bool) context.Context {
	return context.WithValue(ctx, passwordCheckAccountKey{}, passwordAccountName(email, isKnownDevice))
}

// passwordCheckAccount returns the account part of the line for ctx: the one of WithPasswordCheckAccount, otherwise the logged-in
// account, otherwise "".
func passwordCheckAccount(ctx context.Context) string {
	if account, isSet := ctx.Value(passwordCheckAccountKey{}).(string); isSet {
		return account
	}
	if currentUser := CurrentUserFrom(ctx); currentUser != nil {
		return passwordAccountName(currentUser.Email, true)
	}
	return ""
}

// passwordAccountName builds the account part of a line. isProven: the browser is logged in to the account or has been before.
func passwordAccountName(email string, isProven bool) string {
	if isProven {
		return "known " + LoginEmailKey(email)
	}
	return "typed " + LoginEmailKey(email)
}

// maxEmailLengthInKey cuts a typed e-mail address in the keys of counters and lines. No account has a longer one (RFC 5321), and
// without the cut every login could keep a whole request body in memory.
const maxEmailLengthInKey = 254

// LoginEmailKey is what counters, lines and the marks of known devices use for the typed e-mail address: case-insensitive like the
// login, and cut to maxEmailLengthInKey. A mark is computed from it and lies in the browser for 400 days, so any change here
// makes all known devices strange.
func LoginEmailKey(email string) string {
	return strings.ToLower(textcheck.Truncate(email, maxEmailLengthInKey))
}
