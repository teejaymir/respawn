// Package clientip determines the IP address of the visitor once per request.
//
// Behind a reverse proxy r.RemoteAddr is always the proxy; the visitor's address
// is only in the X-Forwarded-For header. That header can be forged by anyone, so
// it is evaluated only for requests coming from the proxies the operator named in
// APP_TRUSTED_PROXIES (config.Config.TrustedProxies). The result is stored in the
// request context and read with From by the login lockout (internal/account),
// the session list (internal/auth) and the request log (internal/server).
// The package is a leaf (standard library only) so that auth and web can both use it.
package clientip

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// contextKey is the private type of the context key, so no other package can collide with it.
type contextKey struct{}

// Middleware determines the client IP and stores it in the request context.
//
// Only if the direct peer is a trusted proxy is X-Forwarded-For read, because
// any client can send that header and would otherwise choose its own address
// (bypassing the lockout, faking the log).
func Middleware(trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			clientAddress := determine(r, trustedProxies)
			ctx := context.WithValue(r.Context(), contextKey{}, clientAddress)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// From returns the client IP stored by Middleware. Without the middleware
// (e.g. in unit tests) it is the host part of r.RemoteAddr.
func From(r *http.Request) string {
	if clientAddress, isStored := r.Context().Value(contextKey{}).(string); isStored {
		return clientAddress
	}
	return remoteHost(r)
}

// determine applies the trusted-proxy rules to one request.
func determine(r *http.Request, trustedProxies []netip.Prefix) string {
	remote := remoteHost(r)
	remoteAddress, err := netip.ParseAddr(remote)
	if err != nil || !isTrusted(remoteAddress, trustedProxies) {
		return remote
	}

	// Walk X-Forwarded-For from right to left: every proxy appends the address it
	// received the request from, so the right end is written by our own
	// infrastructure while the left end can contain anything the client sent.
	// The first entry that is not a trusted proxy is therefore the real client.
	var entries []string
	for _, headerValue := range r.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(headerValue, ",") {
			entries = append(entries, strings.TrimSpace(entry))
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		address, err := netip.ParseAddr(entries[i])
		if err != nil {
			// Garbage in the header: trust nothing from it.
			return remote
		}
		if isTrusted(address, trustedProxies) {
			continue
		}
		return address.String()
	}
	return remote
}

// isTrusted reports whether address lies inside one of the trusted prefixes.
func isTrusted(address netip.Addr, trustedProxies []netip.Prefix) bool {
	address = address.Unmap()
	for _, prefix := range trustedProxies {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// remoteHost returns the host part of r.RemoteAddr (without port).
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
