package app

import (
	"log/slog"
	"net"
	"net/netip"
	"time"

	"respawn/internal/security"
)

// checkSharedAddress lets the security service notice when nearly everybody comes from the same address, or several from one of the
// trusted proxies. Production only: the development system is always used from one computer.
func checkSharedAddress(securityService *security.Service, trustedProxies []netip.Prefix, log *slog.Logger) {
	interfaceAddresses, err := net.InterfaceAddrs()
	if err != nil {
		// The hint then names another cause, which is no reason not to start
		log.Warn("reading the own network addresses failed", "error", err)
	}
	var ownAddresses []netip.Addr
	for _, interfaceAddress := range interfaceAddresses {
		// Always "address/prefix length". Loopback is none that a port forwarding would show: it means a proxy on the same machine
		prefix, err := netip.ParsePrefix(interfaceAddress.String())
		if err == nil && !prefix.Addr().IsLoopback() {
			ownAddresses = append(ownAddresses, prefix.Addr().Unmap())
		}
	}
	securityService.CheckSharedAddress(security.SharedAddressCheck{Since: time.Now(), OwnAddresses: ownAddresses, TrustedProxies: trustedProxies})
}
