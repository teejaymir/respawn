package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"respawn/internal/security"
	"respawn/web"
	"respawn/web/templates"
)

// newTestLogger returns a logger that writes into the returned buffer.
func newTestLogger() (*slog.Logger, *bytes.Buffer) {
	logOutput := &bytes.Buffer{}
	return slog.New(slog.NewTextHandler(logOutput, nil)), logOutput
}

// withoutAccountMiddleware stands in for sessions and the complete-profile check, which need
// a database.
func withoutAccountMiddleware(next http.Handler) http.Handler { return next }

// TestInlineScriptHash recomputes the CSP hash of the one inline script in base.html: a
// changed script would otherwise only show up as a CSP violation in the browser.
func TestInlineScriptHash(t *testing.T) {
	layout, err := templates.Files.ReadFile("layouts/base.html")
	if err != nil {
		t.Fatal(err)
	}
	// <script> without attributes = the inline bootstrap script (the others have src or type)
	inlineScripts := regexp.MustCompile(`<script>(.*?)</script>`).FindAllSubmatch(layout, -1)
	if len(inlineScripts) != 1 {
		t.Fatalf("found %d inline scripts in base.html, want exactly 1", len(inlineScripts))
	}
	digest := sha256.Sum256(inlineScripts[0][1])
	want := "sha256-" + base64.StdEncoding.EncodeToString(digest[:])
	if inlineScriptHash != want {
		t.Errorf("inlineScriptHash = %s, base.html needs %s", inlineScriptHash, want)
	}
}

// TestMiddlewareOrder checks that the security headers sit outside the CSRF check and the
// panic recovery (403 and 500 carry them) and that a panic still gets its request log line.
func TestMiddlewareOrder(t *testing.T) {
	log, logOutput := newTestLogger()
	routes := http.NewServeMux()
	routes.HandleFunc("POST /form", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	routes.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) { panic("broken helper") })
	handler := applyMiddleware(log, routes, withoutAccountMiddleware, nil)

	// 1. Cross-origin POST: rejected by the CSRF check, still with headers
	crossOriginRequest := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("a=1"))
	crossOriginRequest.Header.Set("Sec-Fetch-Site", "cross-site")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, crossOriginRequest)
	if response.Code != http.StatusForbidden {
		t.Errorf("cross-origin POST: status %d, want 403", response.Code)
	}
	if response.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Error("cross-origin POST: Content-Security-Policy missing")
	}

	// 2. Same-origin POST passes
	sameOriginRequest := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("a=1"))
	sameOriginRequest.Header.Set("Sec-Fetch-Site", "same-origin")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, sameOriginRequest)
	if response.Code != http.StatusNoContent {
		t.Errorf("same-origin POST: status %d, want 204", response.Code)
	}

	// 3. Panic: 500 with headers, stack and request line in the log
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if response.Code != http.StatusInternalServerError {
		t.Errorf("panic: status %d, want 500", response.Code)
	}
	if response.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("panic: security headers missing")
	}
	logText := logOutput.String()
	if !strings.Contains(logText, "msg=panic") || !strings.Contains(logText, "server_test.go") {
		t.Errorf("panic log without stack trace: %s", logText)
	}
	if !strings.Contains(logText, "msg=request") || !strings.Contains(logText, "status=500") {
		t.Errorf("panic without request log line: %s", logText)
	}
	if strings.Contains(response.Body.String(), "broken helper") || strings.Contains(response.Body.String(), "goroutine") {
		t.Errorf("panic details reached the browser: %q", response.Body.String())
	}
}

// TestCSRFBypassOnlyCSPReport checks that only /csp-report accepts cross-origin POSTs.
func TestCSRFBypassOnlyCSPReport(t *testing.T) {
	log, _ := newTestLogger()
	routes := http.NewServeMux()
	routes.HandleFunc("POST /csp-report", handleCSPReport(log, func(security.CSPViolation) {}))
	routes.HandleFunc("POST /csp-report-other", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	routes.HandleFunc("POST /admin/media", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := applyMiddleware(log, routes, withoutAccountMiddleware, nil)

	tests := []struct {
		path       string
		wantStatus int
	}{
		{path: "/csp-report", wantStatus: http.StatusNoContent},
		{path: "/csp-report-other", wantStatus: http.StatusForbidden},
		{path: "/admin/media", wantStatus: http.StatusForbidden},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(`{"csp-report":{}}`))
		request.Header.Set("Sec-Fetch-Site", "cross-site")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.wantStatus {
			t.Errorf("cross-origin POST %s: status %d, want %d", test.path, response.Code, test.wantStatus)
		}
	}
}

// TestUploadRoutes pins which requests are exempt from the 2 MiB body limit: exactly the
// listed upload routes, only with POST.
func TestUploadRoutes(t *testing.T) {
	tests := []struct {
		method   string
		path     string
		isUpload bool
	}{
		{http.MethodPost, "/admin/media", true},
		{http.MethodPost, "/management/news/upload", true},
		{http.MethodPost, "/management/circulars/upload", true},
		{http.MethodPost, "/management/circulars/7/upload", false},
		{http.MethodPost, "/management/sponsors/upload", true},
		{http.MethodPost, "/management/tournament-templates/upload", true},
		{http.MethodPost, "/admin/gallery/7/upload", true},
		{http.MethodPost, "/management/sponsors/3/logo/upload", true},
		{http.MethodPost, "/admin/team/photo/upload", true},
		{http.MethodPost, "/admin/team/12/photo/upload", true},
		{http.MethodPost, "/admin/settings/appearance/banner/upload", true},
		{http.MethodPost, "/admin/settings/appearance/favicon/upload", true},
		{http.MethodGet, "/admin/media", false},
		{http.MethodPut, "/admin/gallery/7/upload", false},
		{http.MethodPost, "/admin/media/5/tags", false},
		{http.MethodPost, "/management/news/7/upload", false},
		{http.MethodPost, "/admin/x/csv-upload", false},
		{http.MethodPost, "/admin/gallery/7/upload/extra", false},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, nil)
		if isUploadRoute(request) != test.isUpload {
			t.Errorf("%s %s: isUploadRoute = %v, want %v", test.method, test.path, !test.isUpload, test.isUpload)
		}
	}
}

// TestLimitRequestBody checks the 413 for an announced oversized body, the cut-off of a
// chunked body without length and the exemption of upload routes.
func TestLimitRequestBody(t *testing.T) {
	var readError error
	var readBytes int64
	handler := limitRequestBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		readBytes, readError = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	oversizedBody := strings.Repeat("x", maxRequestBodyBytes+1)

	// 1. Announced length above the limit: 413 before the handler runs
	request := httptest.NewRequest(http.MethodPost, "/management/news", strings.NewReader(oversizedBody))
	response := httptest.NewRecorder()
	readError, readBytes = nil, 0
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge || readBytes != 0 {
		t.Errorf("announced oversized body: status %d, %d bytes read, want 413 and nothing read", response.Code, readBytes)
	}

	// 2. Unknown length (chunked): the reader stops after the limit
	request = httptest.NewRequest(http.MethodPost, "/management/news", strings.NewReader(oversizedBody))
	request.ContentLength = -1
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if readError == nil || readBytes > maxRequestBodyBytes {
		t.Errorf("chunked oversized body: %d bytes read, err %v, want a cut-off at %d", readBytes, readError, maxRequestBodyBytes)
	}

	// 3. Upload route: the body passes (the handler limits it itself)
	request = httptest.NewRequest(http.MethodPost, "/admin/media", strings.NewReader(oversizedBody))
	readError, readBytes = nil, 0
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if readError != nil || readBytes != int64(len(oversizedBody)) {
		t.Errorf("upload route: %d bytes read, err %v, want the whole body", readBytes, readError)
	}
}

// TestLogRequests checks that the request log leaves out the query string (tokens in
// confirmation links) and skips health checks and static files.
func TestLogRequests(t *testing.T) {
	log, logOutput := newTestLogger()
	handler := logRequests(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/account/confirm-email?token=secret123", nil))
	logText := logOutput.String()
	if strings.Contains(logText, "secret123") || strings.Contains(logText, "token") {
		t.Errorf("query string in the request log: %s", logText)
	}
	if !strings.Contains(logText, "path=/account/confirm-email") || !strings.Contains(logText, "status=418") {
		t.Errorf("request line incomplete: %s", logText)
	}

	logOutput.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/static/css/main.css", nil))
	if logOutput.Len() != 0 {
		t.Errorf("health check or static file logged: %s", logOutput.String())
	}
}

// TestRecoverPanics checks the three cases: panic before the response (500), panic after the
// response has started (no second answer) and http.ErrAbortHandler (passed on).
func TestRecoverPanics(t *testing.T) {
	log, logOutput := newTestLogger()

	// 1. Before anything was written: generic 500
	response := httptest.NewRecorder()
	recoverPanics(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("early")
	})).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/early", nil))
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "early") {
		t.Errorf("early panic: status %d, body %q", response.Code, response.Body.String())
	}

	// 2. After the response has started: the half page stays as it is
	response = httptest.NewRecorder()
	recoverPanics(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>half"))
		panic("late")
	})).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/late", nil))
	if response.Code != http.StatusOK || response.Body.String() != "<html>half" {
		t.Errorf("late panic: status %d, body %q, want the untouched partial response", response.Code, response.Body.String())
	}
	if !strings.Contains(logOutput.String(), "value=late") || !strings.Contains(logOutput.String(), "has_started_response=true") {
		t.Errorf("late panic not logged: %s", logOutput.String())
	}

	// 3. http.ErrAbortHandler is net/http's way to abort on purpose: passed on
	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Errorf("ErrAbortHandler: recovered %v, want it passed on", recovered)
		}
	}()
	recoverPanics(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
}

// TestSecurityHeaders checks the full set of headers.
func TestSecurityHeaders(t *testing.T) {
	response := httptest.NewRecorder()
	securityHeaders(http.NotFoundHandler()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	want := map[string]string{
		"Content-Security-Policy":    contentSecurityPolicy,
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Referrer-Policy":            "strict-origin-when-cross-origin",
		"Permissions-Policy":         "camera=(), microphone=(), geolocation=()",
		"Cross-Origin-Opener-Policy": "same-origin",
		appResponseHeader:            "1",
	}
	for name, value := range want {
		if got := response.Header().Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	for _, directive := range []string{"script-src 'self' '" + inlineScriptHash + "'", "object-src 'none'", "frame-ancestors 'none'",
		"worker-src 'self'", "manifest-src 'self'"} {
		if !strings.Contains(contentSecurityPolicy, directive) {
			t.Errorf("policy without %q", directive)
		}
	}
	if strings.Contains(contentSecurityPolicy, "'unsafe-eval'") || strings.Contains(contentSecurityPolicy, "script-src 'self' 'unsafe-inline'") {
		t.Error("policy allows inline or eval scripts")
	}
}

// TestServiceWorkerChecksAppResponseHeader checks that the service worker asks for exactly the
// header securityHeaders sets: with another name every 502 of the app would show the offline page,
// or every error page of a proxy would pass as an app page.
func TestServiceWorkerChecksAppResponseHeader(t *testing.T) {
	serviceWorker, err := web.StaticFileContent("js/service-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	headerCheck := `response.headers.has("` + appResponseHeader + `")`
	if !bytes.Contains(serviceWorker, []byte(headerCheck)) {
		t.Errorf("service-worker.js does not contain %s", headerCheck)
	}
}

// TestHandleCSPReport checks the 204 for a report and the 400 for invalid JSON.
func TestHandleCSPReport(t *testing.T) {
	log, logOutput := newTestLogger()
	var violations []security.CSPViolation
	handler := handleCSPReport(log, func(violation security.CSPViolation) { violations = append(violations, violation) })

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/csp-report",
		strings.NewReader(`{"csp-report":{"violated-directive":"script-src","line-number":12}}`)))
	if response.Code != http.StatusNoContent || !strings.Contains(logOutput.String(), "directive=script-src") ||
		!strings.Contains(logOutput.String(), "line=12") {
		t.Errorf("report: status %d, log %s", response.Code, logOutput.String())
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/csp-report", strings.NewReader("not json")))
	if response.Code != http.StatusBadRequest || len(violations) != 1 {
		t.Errorf("invalid JSON: status %d with %d violations, want 400 and only the first one", response.Code, len(violations))
	}

	// A page opened through a link in a mail has its token in the query string
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/csp-report", strings.NewReader(
		`{"csp-report":{"document-uri":"https://lan.example.org/account/reset-password?token=geheim","violated-directive":"img-src",`+
			`"blocked-uri":"https://evil.example/x?token=geheim","source-file":"https://lan.example.org/account/reset-password?token=geheim"}}`)))
	want := security.CSPViolation{ClientNetwork: "192.0.2.1", Document: "https://lan.example.org/account/reset-password",
		Directive: "img-src", BlockedURI: "https://evil.example/x"}
	if len(violations) != 2 || violations[1] != want {
		t.Errorf("violations = %+v, want the last one to be %+v", violations, want)
	}
	if strings.Contains(logOutput.String(), "geheim") {
		t.Error("token of a mail link reached the log")
	}
}

// TestReportField checks shortening, numbers and unknown types.
func TestReportField(t *testing.T) {
	report := map[string]any{
		"long":   strings.Repeat("a", 500),
		"number": float64(42),
		"list":   []any{"x"},
		"null":   nil,
	}
	if got := reportField(report, "long"); len(got) != 300 {
		t.Errorf("long field: length %d, want 300", len(got))
	}
	if got := reportField(report, "number"); got != "42" {
		t.Errorf("number: %q, want 42", got)
	}
	for _, name := range []string{"list", "null", "missing"} {
		if got := reportField(report, name); got != "" {
			t.Errorf("%s: %q, want empty", name, got)
		}
	}
	if got := reportField(nil, "long"); got != "" {
		t.Errorf("nil report: %q, want empty", got)
	}
}
