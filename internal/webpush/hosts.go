// Which addresses a subscription may point to. The endpoint is chosen by the browser of the
// member – so it is input – and Respawn sends a request to it from the server. Without a check,
// a member could make the server call any address in its network (server-side request
// forgery). Only the push services of the big browser vendors are allowed: HTTPS, port 443, no
// user name in the address, and a host from a fixed list.

package webpush

import (
	"errors"
	"net/url"
	"slices"
	"strings"
)

// DefaultAllowedHosts are the push services the browsers use: Chrome and Edge on Android and
// desktop (Google), Firefox (Mozilla), Safari and iOS (Apple), Edge on Windows (Microsoft).
// "*.example.org" stands for any host below example.org (not for example.org itself).
var DefaultAllowedHosts = []string{
	"fcm.googleapis.com",
	"*.push.services.mozilla.com",
	"*.push.apple.com",
	"*.notify.windows.com",
}

// knownHostsBehindPatterns are the hosts the patterns of DefaultAllowedHosts stand for today: Firefox and
// Safari hand out endpoints there. Edge on Windows has no fixed name (one host per region).
var knownHostsBehindPatterns = []string{
	"updates.push.services.mozilla.com",
	"web.push.apple.com",
}

// maxEndpointLength is the longest endpoint that is accepted (the column push_subscriptions.endpoint).
const maxEndpointLength = 2048

// ErrEndpointNotAllowed: the endpoint is not the address of a known push service.
var ErrEndpointNotAllowed = errors.New("webpush: endpoint is not an allowed push service")

// endpointPolicy decides which endpoints are accepted.
type endpointPolicy struct {
	allowedHosts []string
	// areInsecureEndpointsAllowed accepts http and any port – only for the fake push service
	// of the tests, which listens on a random local port without TLS.
	areInsecureEndpointsAllowed bool
}

// newEndpointPolicy applies the options; without them the production rules hold.
func newEndpointPolicy(options Options) endpointPolicy {
	policy := endpointPolicy{allowedHosts: DefaultAllowedHosts}
	if len(options.AllowedHosts) > 0 {
		policy.allowedHosts = options.AllowedHosts
	}
	policy.areInsecureEndpointsAllowed = options.AreInsecureEndpointsAllowed
	return policy
}

// checkedHost is the host of an endpoint that passed endpointPolicy.check, in lower case. Only check makes one, so
// whatever is decided from a host is decided from the checked one.
type checkedHost string

// check returns the host of an endpoint that may be used, ErrEndpointNotAllowed otherwise. It is
// called when a device is added and again before every message, so a changed list or a row
// from an older version never reaches a forbidden address.
func (policy endpointPolicy) check(endpoint string) (checkedHost, error) {
	// 1. The text as it came, before anything reads meaning into it
	if endpoint == "" || len(endpoint) > maxEndpointLength || !isVisibleASCII(endpoint) {
		return "", ErrEndpointNotAllowed
	}

	// 2. The form of the address
	endpointURL, err := url.Parse(endpoint)
	if err != nil || endpointURL.User != nil || endpointURL.Fragment != "" || endpointURL.Opaque != "" {
		return "", ErrEndpointNotAllowed
	}
	if !policy.areInsecureEndpointsAllowed && (endpointURL.Scheme != "https" || (endpointURL.Port() != "" && endpointURL.Port() != "443")) {
		return "", ErrEndpointNotAllowed
	}
	if endpointURL.Scheme != "https" && endpointURL.Scheme != "http" {
		return "", ErrEndpointNotAllowed
	}

	// 3. The host as url.Parse decoded it, before it is changed: lower case turns some letters outside ASCII into
	//    ASCII ones (İ into i, the Kelvin sign into k), so "fcm.googleap%C4%B0s.com" would become the real
	//    name here while net/http connects to another domain
	hostname := endpointURL.Hostname()
	if !isPlainHostName(hostname) {
		return "", ErrEndpointNotAllowed
	}
	host := strings.ToLower(hostname)
	for _, allowedHost := range policy.allowedHosts {
		if matchesHost(allowedHost, host) {
			return checkedHost(host), nil
		}
	}
	return "", ErrEndpointNotAllowed
}

// isVisibleASCII reports whether text consists of visible ASCII characters only (0x21 to 0x7e): no spaces, no
// control characters, nothing PostgreSQL would refuse as text. Browsers escape everything else in an address.
func isVisibleASCII(text string) bool {
	for i := range len(text) {
		if text[i] < 0x21 || text[i] > 0x7e {
			return false
		}
	}
	return true
}

// isPlainHostName reports whether host consists of ASCII letters, digits, dots and hyphens only. That leaves out
// what url.Parse accepts as well: the "*" of a pattern, escaped letters outside ASCII and IPv6 addresses. The zone
// of such an address may be any text, so "[::ffff:10.0.0.5%25x.push.apple.com]" would end like a push service
// while net/http connects to 10.0.0.5. IPv4 addresses pass (the tests list one).
func isPlainHostName(host string) bool {
	return !strings.ContainsFunc(host, func(character rune) bool {
		isLetter := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
		isDigit := character >= '0' && character <= '9'
		return !isLetter && !isDigit && character != '.' && character != '-'
	})
}

// isKnownHost reports whether the host of an endpoint is certainly a push service: the
// list names it without a pattern, or it is one of knownHostsBehindPatterns. Any other host was chosen
// by whoever added the device ("x.push.apple.com"), so when it cannot be reached, that says nothing about the
// push services – one member could otherwise stop the messages for everybody with an invented name.
func (policy endpointPolicy) isKnownHost(host checkedHost) bool {
	return slices.Contains(policy.allowedHosts, string(host)) || slices.Contains(knownHostsBehindPatterns, string(host))
}

// matchesHost reports whether host (lower case) is the allowed host or, for a pattern with a
// leading "*.", any host below it.
func matchesHost(allowedHost, host string) bool {
	if suffix, isWildcard := strings.CutPrefix(allowedHost, "*"); isWildcard {
		// suffix still has its leading dot, so "*.apple.com" never matches "evilapple.com"
		return strings.HasSuffix(host, suffix) && len(host) > len(suffix)
	}
	return host == allowedHost
}
