// Shared address: when nearly everybody seems to come from the same address, the app cannot tell its visitors apart, and every limit
// per network (failed logins, registrations, mails) counts for all of them together. Usually the port forwarding of the container or a
// proxy that the app does not know hides them. This file notices it from the addresses of the latest logins, so that operators read about
// it in the admin area and not only after the first LAN party on which nobody could log in.
//
// Worse is a trusted address (APP_TRUSTED_PROXIES) from which visitors arrive. internal/clientip returns one only if the header
// X-Forwarded-For names nobody else, so with correct proxies only for somebody who sits at the server itself or at the
// machine of the proxy. Otherwise the entry is wrong or the proxy does not tell its visitors apart, and depending on the proxy every
// visitor can pretend to have any address.

package security

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"respawn/internal/clientip"
)

const (
	// maxRecentLogins is how many accounts the check looks at, those that logged in last. A small number, so that the hint
	// follows a change soon.
	maxRecentLogins = 20
	// minRecentLogins is how many there must be before it says anything: a few people at one table share an address for good reason.
	minRecentLogins = 10
	// sharedAddressPercent is how many of them must have the same address. Not all, because somebody often is on a second way in, such as
	// the server itself.
	sharedAddressPercent = 90
	// minTrustedLogins is how many of them are enough if their address is a trusted one. Far fewer, because people at one table are no
	// good reason for it: an administrator with a test account on the server does not cause it, a small team trying out the page does.
	minTrustedLogins = 3
)

// SharedAddressCause is what a shared address looks like. Each cause needs another next step.
type SharedAddressCause string

// The causes.
const (
	// CausePortForwarding: the address is one of the app itself. Podman without root puts it in place of every visitor.
	CausePortForwarding SharedAddressCause = "port_forwarding"
	// CauseInternal: some other address that does not exist in the internet, so a proxy in front of the app or a router with a
	// network of its own.
	CauseInternal SharedAddressCause = "internal"
	// CausePublic: a hall behind one internet connection, which is normal, or a proxy somewhere else.
	CausePublic SharedAddressCause = "public"
	// CauseTrustedProxy: a trusted address that visitors arrive from, whatever else it is. Several accounts, not nearly everybody.
	CauseTrustedProxy SharedAddressCause = "trusted_proxy"
)

// SharedAddress is the address that nearly everybody comes from, or the most used trusted one; the zero value means that there is none.
type SharedAddress struct {
	Address string
	Cause   SharedAddressCause
}

// IsFound reports whether there is one.
func (shared SharedAddress) IsFound() bool {
	return shared.Address != ""
}

// NeedsAction reports whether something is probably set up wrong. A public address alone does not tell.
func (shared SharedAddress) NeedsAction() bool {
	return shared.IsFound() && shared.Cause != CausePublic
}

// SharedAddressCheck is what internal/app knows for the check.
type SharedAddressCheck struct {
	// Since is the start of the app. Older logins may have come in another way: what closes the gap (another port, trusted proxies)
	// always restarts the app.
	Since time.Time
	// OwnAddresses are the addresses of the app itself, without loopback.
	OwnAddresses []netip.Addr
	// TrustedProxies are those that clientip believes. Fixed since the start, like Since.
	TrustedProxies []netip.Prefix
}

// CheckSharedAddress switches the check on. internal/app calls it in production only, before the first request; the development system
// is always used from one computer.
func (s *Service) CheckSharedAddress(check SharedAddressCheck) {
	s.sharedAddressCheck = &check
}

// SharedAddress returns the address that nearly all accounts used that logged in last, or a trusted one that several of them used, if
// there is one. It is only a hint: somebody with many accounts could cause the first and hide the second.
func (s *Service) SharedAddress(ctx context.Context) (SharedAddress, error) {
	if s.sharedAddressCheck == nil {
		return SharedAddress{}, nil
	}
	usage, err := s.store.countRecentLoginAddresses(ctx, s.sharedAddressCheck.Since, maxRecentLogins)
	if err != nil {
		return SharedAddress{}, err
	}
	return judgeAddressUsage(usage, *s.sharedAddressCheck), nil
}

// addressUsage says how many of the accounts that logged in last used an address.
type addressUsage struct {
	Address  string
	Accounts int
}

// judgeAddressUsage decides what the addresses of the latest logins tell, the most used one first. A trusted address comes before
// everything else. Both at once is impossible: beside minTrustedLogins of maxRecentLogins no other address reaches sharedAddressPercent.
func judgeAddressUsage(usage []addressUsage, check SharedAddressCheck) SharedAddress {
	if trusted := findTrustedAddress(usage, check.TrustedProxies); trusted.IsFound() {
		return trusted
	}
	recentlyLoggedIn := 0
	for _, used := range usage {
		recentlyLoggedIn += used.Accounts
	}
	if recentlyLoggedIn < minRecentLogins || usage[0].Accounts*100 < recentlyLoggedIn*sharedAddressPercent {
		return SharedAddress{}
	}
	address, err := netip.ParseAddr(usage[0].Address)
	if err != nil {
		return SharedAddress{}
	}
	address = address.Unmap().WithZone("")
	shared := SharedAddress{Address: address.String(), Cause: CausePublic}
	switch {
	case slices.Contains(check.OwnAddresses, address):
		shared.Cause = CausePortForwarding
	case isInternalAddress(address):
		shared.Cause = CauseInternal
	}
	return shared
}

// findTrustedAddress returns the most used trusted address if enough accounts came from trusted ones. They count together: with the
// network of the guests among the trusted proxies, every guest has another one.
func findTrustedAddress(usage []addressUsage, trustedProxies []netip.Prefix) SharedAddress {
	var trusted SharedAddress
	accounts := 0
	for _, used := range usage {
		address, err := netip.ParseAddr(used.Address)
		// Exactly the question that clientip asked, so with the zone of the address
		if err != nil || !clientip.IsTrusted(address, trustedProxies) {
			continue
		}
		accounts += used.Accounts
		if !trusted.IsFound() {
			trusted = SharedAddress{Address: address.Unmap().String(), Cause: CauseTrustedProxy}
		}
	}
	if accounts < minTrustedLogins {
		return SharedAddress{}
	}
	return trusted
}

// carrierNetwork (RFC 6598) is meant for the inner side of providers, and is popular for the networks of containers and VPNs.
var carrierNetwork = netip.MustParsePrefix("100.64.0.0/10")

// isInternalAddress reports whether the address cannot be one of the internet.
func isInternalAddress(address netip.Addr) bool {
	return address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || carrierNetwork.Contains(address)
}
