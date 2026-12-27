// Permanent redirects from old addresses: areas that moved to another prefix (issues #67, #102)
// keep their bookmarks and the links in mails and Discord messages that were sent before the
// move working.

package server

import (
	"net/http"
	"strings"

	"respawn/web"
)

// legacyPrefix maps an old address prefix to the prefix that replaced it.
type legacyPrefix struct {
	oldPrefix string
	newPrefix string
}

// legacyPrefixes are the moved areas. A new move only needs a new row. Every prefix is a whole
// path segment: "/admin/support" does not cover "/admin/support-categories", which has its own row.
var legacyPrefixes = []legacyPrefix{
	{"/admin/news", "/management/news"},
	{"/admin/events", "/management/events"},
	{"/admin/tournament-templates", "/management/tournament-templates"},
	{"/admin/locations", "/management/locations"},
	{"/admin/support", "/management/support"},
	{"/admin/support-categories", "/management/support-categories"},
	{"/admin/sponsors", "/management/sponsors"},
	{"/admin/sponsor-levels", "/management/sponsor-levels"},
	{"/admin/appearance", "/admin/settings/appearance"},
	{"/admin/mail", "/admin/settings/mail"},
	{"/admin/paypal", "/admin/settings/paypal"},
	{"/admin/discord", "/admin/settings/discord"},
	{"/admin/keycloak", "/admin/settings/keycloak"},
}

// registerLegacyRedirects registers GET <old> and GET <old>/{rest...} for every row of
// legacyPrefixes. They answer 301 without a login check – the target route checks the login
// and the permissions itself.
//
// Only GET is redirected: forms and HTMX requests are always rendered with the new addresses,
// so a POST or DELETE to an old address can only come from a page that was open during the
// update; browsers turn a redirected POST into a GET (301/302/303) or would resend the body
// without the user noticing (307/308), so such requests fall through to the 404 page instead.
func registerLegacyRedirects(mux web.Router) {
	for _, prefix := range legacyPrefixes {
		redirect := redirectLegacyPrefix(prefix)
		mux.HandleFunc("GET "+prefix.oldPrefix, redirect)
		mux.HandleFunc("GET "+prefix.oldPrefix+"/{rest...}", redirect)
	}
}

// redirectLegacyPrefix returns the handler for one row: GET <old>[/rest][?query] → 301 to
// <new>[/rest][?query]. The target is always the fixed new prefix plus the own (already
// cleaned) path of the request, so it can never point to another host.
func redirectLegacyPrefix(prefix legacyPrefix) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		target := prefix.newPrefix + strings.TrimPrefix(r.URL.EscapedPath(), prefix.oldPrefix)
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", target)
		w.WriteHeader(http.StatusMovedPermanently)
	}
}
