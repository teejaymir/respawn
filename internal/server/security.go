package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/clientip"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/internal/security"
)

// ---------- Security headers and Content Security Policy ----------

// inlineScriptHash is the CSP hash source of the one inline script in
// web/templates/layouts/base.html (document.documentElement.classList.add("js")).
// When that script changes, recompute the value with
//
//	printf '%s' '<code>' | openssl dgst -sha256 -binary | base64
const inlineScriptHash = "sha256-qOhFsq0QMV2REqNwk5hGH5bZE9SkX6gt6yeyKdYPv+U="

// contentSecurityPolicy is the policy sent with every response. One directive
// per line, joined with "; " in securityHeaders.
var contentSecurityPolicy = strings.Join([]string{
	// Everything not listed below may only come from our own origin.
	"default-src 'self'",
	// Scripts: only our own files plus the one inline bootstrap script, allowed by
	// its hash. Inline event handlers and eval stay forbidden.
	"script-src 'self' '" + inlineScriptHash + "'",
	// Styles: templates set CSS variables in style= attributes (team planning,
	// seating plan, role colors). Attribute styles are low risk once scripts are locked down.
	"style-src 'self' 'unsafe-inline'",
	// Images: also external ones, because Markdown content may reference them.
	"img-src 'self' data: https: http:",
	// fetch/XHR (htmx, app.js) only to our own origin.
	"connect-src 'self'",
	"font-src 'self'",
	// The installed app: the service worker (/sw.js) and the manifest come from our own origin only.
	// Both would fall back to script-src and default-src, which say the same; naming them keeps the
	// policy readable and stays correct if either default is ever loosened.
	"worker-src 'self'",
	"manifest-src 'self'",
	// No plugins, no <base> hijacking.
	"object-src 'none'",
	"base-uri 'self'",
	// Forms post to ourselves. The external hosts are there because Chromium also checks
	// form-action against the target of a redirect that follows a form POST: "Mit PayPal
	// bezahlen" answers with a redirect to PayPal's checkout page and "Mit Discord verknüpfen"
	// with one to Discord's OAuth2 page – without the hosts Chromium blocks both (Firefox does
	// not enforce form-action on redirects so far). With config.PayPalBaseURL set (tests) the
	// policy stays the same: the tests follow redirects without a browser.
	"form-action 'self' https://www.paypal.com https://www.sandbox.paypal.com https://discord.com",
	// Nobody may embed the site in a frame (clickjacking).
	"frame-ancestors 'none'",
	// Violations are posted to handleCSPReport: the log and Admin → Sicherheit show them.
	"report-uri /csp-report",
}, "; ")

// appResponseHeader marks every answer of the app. The service worker
// (web/static/js/service-worker.js) tells a 502, 503 or 504 of the app from the error page of a
// proxy that cannot reach it by this header. The Content-Security-Policy cannot do that: some
// proxies (BunkerWeb) send a policy of their own with their error pages.
const appResponseHeader = "Respawn-App"

// securityHeaders sets the security headers and appResponseHeader on every response before the
// next handler runs. It is the outermost middleware so that even the 403 of the CSRF check and the
// 500 after a panic carry the headers.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		header.Set("Cross-Origin-Opener-Policy", "same-origin")
		header.Set(appResponseHeader, "1")
		next.ServeHTTP(w, r)
	})
}

// ---------- CSP report endpoint ----------

// maxCSPReportBytes limits the body of a violation report.
const maxCSPReportBytes = 16 << 10

// handleCSPReport handles POST /csp-report (no permission, browsers send it
// anonymously). It logs the violation at warn level, passes it to recordViolation (the
// security incidents, which bound what anonymous reports can write) and answers 204; invalid
// JSON yields 400. Browsers send the report without a usable Origin header, so the
// route is excluded from the CSRF check in New.
func handleCSPReport(log *slog.Logger, recordViolation func(security.CSPViolation)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 1. Read the limited body
		r.Body = http.MaxBytesReader(w, r.Body, maxCSPReportBytes)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, messages.Text("server.invalid_request"), http.StatusBadRequest)
			return
		}

		// 2. Log the fields of the report (missing ones stay empty)
		report, _ := body["csp-report"].(map[string]any)
		violation := security.CSPViolation{
			ClientNetwork: ratelimit.ClientNetworkKey(clientip.From(r)),
			Document:      withoutQuery(reportField(report, "document-uri")),
			Directive:     reportField(report, "violated-directive"),
			BlockedURI:    withoutQuery(reportField(report, "blocked-uri")),
		}
		log.Warn("csp violation",
			"document", violation.Document,
			"directive", violation.Directive,
			"blocked", violation.BlockedURI,
			"source", withoutQuery(reportField(report, "source-file")),
			"line", reportField(report, "line-number"),
		)

		// 3. Keep it as a security incident
		recordViolation(violation)
		w.WriteHeader(http.StatusNoContent)
	}
}

// reportField returns a field of a CSP report as text, shortened so that a
// forged report cannot flood the log; missing fields yield "".
func reportField(report map[string]any, name string) string {
	value, exists := report[name]
	if !exists || value == nil {
		return ""
	}
	var text string
	switch typed := value.(type) {
	case string:
		text = typed
	case float64:
		text = strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
	const maxLength = 300
	if len(text) > maxLength {
		text = text[:maxLength]
	}
	return text
}

// withoutQuery cuts query string and fragment off an address of a report. The links of
// confirmation and reset mails carry their token there, and a token belongs neither into the log
// nor into the database (the request log leaves the query string out for the same reason).
func withoutQuery(address string) string {
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		return address[:end]
	}
	return address
}

// ---------- Request body limit ----------

// maxRequestBodyBytes is the largest body of a normal request (forms, JSON).
// Uploads have their own, larger limit in media.ParseUploads.
const maxRequestBodyBytes = 2 << 20

// limitRequestBody rejects oversized bodies for every route except uploads: first
// by the announced Content-Length (413), then with a MaxBytesReader that also
// catches chunked bodies without a length.
func limitRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isUploadRoute(r) {
			if r.ContentLength > maxRequestBodyBytes {
				http.Error(w, messages.Text("server.request_too_large"), http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// uploadRoutePatterns are the routes that accept file uploads and enforce their own, larger
// limit with media.ParseUploads (501 MB). They are listed explicitly instead of matched by a
// naming convention: a route that only happens to end in /upload but reads its form with
// r.FormValue must not escape the 2 MiB limit, and a new upload route has to be added here
// deliberately (otherwise the 2 MiB limit answers 413). TestUploadRoutes pins the list.
var uploadRoutePatterns = []string{
	"POST /admin/media",                              // media library and Markdown editor of the articles
	"POST /management/news/upload",                   // Markdown editor of the news
	"POST /management/circulars/upload",              // Markdown editor of the circular mails
	"POST /management/sponsors/upload",               // Markdown editor of the sponsor info texts
	"POST /management/tournament-templates/upload",   // Markdown editor of the tournament rules
	"POST /admin/gallery/{id}/upload",                // album images
	"POST /management/sponsors/{id}/logo/upload",     // sponsor logo
	"POST /admin/team/photo/upload",                  // group photo of the team page
	"POST /admin/team/{id}/photo/upload",             // photo of a team member
	"POST /admin/settings/appearance/banner/upload",  // page banner
	"POST /admin/settings/appearance/favicon/upload", // favicon
}

// uploadRoutes matches requests against uploadRoutePatterns with the same pattern rules as
// the real router (methods, wildcards, path cleaning).
var uploadRoutes = func() *http.ServeMux {
	routes := http.NewServeMux()
	for _, pattern := range uploadRoutePatterns {
		routes.Handle(pattern, http.NotFoundHandler())
	}
	return routes
}()

// isUploadRoute reports whether the request goes to one of the upload routes with their own
// size limit (uploadRoutePatterns).
func isUploadRoute(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	_, matchedPattern := uploadRoutes.Handler(r)
	return matchedPattern != ""
}
