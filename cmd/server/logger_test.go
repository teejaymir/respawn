package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// longText is about as long as the longest path a request can carry: Go accepts about 1 MB of request headers.
var longText = strings.Repeat("a", 1<<20)

// logLine writes one entry with the given attributes and returns its line.
func logLine(t *testing.T, message string, attributes ...any) string {
	t.Helper()
	output := &bytes.Buffer{}
	newLogger(output).Info(message, attributes...)
	line := output.String()
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
		t.Fatalf("want exactly one line, got %d line breaks", strings.Count(line, "\n"))
	}
	return strings.TrimSuffix(line, "\n")
}

// TestLongLogValuesAreCut checks what a single entry may write. A visitor chooses path and method freely and could otherwise fill the
// disk with a few requests.
func TestLongLogValuesAreCut(t *testing.T) {
	cases := []struct {
		name      string
		message   string
		attribute slog.Attr
		want      string
	}{
		{"path", "request", slog.String("path", "/"+longText), "path=/" + strings.Repeat("a", 199) + "…"},
		{"method", "request", slog.String("method", longText), "method=" + strings.Repeat("a", 200) + "…"},
		{"client", "request", slog.String("client", "fe80::1%"+longText), "client=fe80::1%" + strings.Repeat("a", 192) + "…"},
		{"error", "request failed", slog.Any("err", fmt.Errorf("parse %s", longText)), `err="parse ` + strings.Repeat("a", 1994) + `…"`},
		{"panic value", "panic", slog.Any("value", longText), "value=" + strings.Repeat("a", 2000) + "…"},
		{"list", "saved", slog.Any("changed", []string{longText}), "changed=[" + strings.Repeat("a", 1999) + "…"},
		{"group", "saved", slog.Group("mail", slog.String("host", longText)), "mail.host=" + strings.Repeat("a", 2000) + "…"},
		{"message", longText, slog.Bool("is_long", true), "msg=" + strings.Repeat("a", 2000) + "… is_long=true"},
		{"broken UTF-8", "request", slog.String("path", strings.Repeat("\xff", 201)), `path="` + strings.Repeat("\ufffd", 200) + `…"`},
		{"characters, not bytes", "request", slog.String("path", strings.Repeat("ä", 201)), "path=" + strings.Repeat("ä", 200) + "…"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			line := logLine(t, testCase.message, testCase.attribute)
			if !strings.HasSuffix(line, testCase.want) {
				t.Errorf("got a line of %d bytes ending in %q, want the end %q", len(line), line[max(0, len(line)-60):], testCase.want)
			}
		})
	}
}

// TestShortLogValuesStay checks that ordinary entries look exactly as without the limit, also values that just fit. The stack trace of a
// panic stays whole: the program writes it, not the visitor, and its end is needed to find the cause.
func TestShortLogValuesStay(t *testing.T) {
	stack := strings.Repeat("goroutine 1 [running]:\n", 1000)
	cases := []struct {
		name       string
		attributes []any
	}{
		{"request", []any{"method", "GET", "path", "/events/3", "client", "192.0.2.7", "status", 200, "duration", 1500 * time.Microsecond, "htmx", false}},
		{"longest path", []any{"path", strings.Repeat("ü", 200)}},
		{"longest value", []any{"err", errors.New(strings.Repeat("e", 2000))}},
		{"stack trace", []any{"stack", stack}},
		{"empty and missing values", []any{"path", "", "err", nil}},
		{"line break and broken UTF-8", []any{"path", "/a\nlevel=ERROR\xff\x00"}},
	}
	withoutTime := func(line string) string { _, rest, _ := strings.Cut(line, " "); return rest }
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			expected := &bytes.Buffer{}
			slog.New(slog.NewTextHandler(expected, nil)).Info("entry", testCase.attributes...)
			want := withoutTime(strings.TrimSuffix(expected.String(), "\n"))
			if got := withoutTime(logLine(t, "entry", testCase.attributes...)); got != want {
				t.Errorf("got  %.300s\nwant %.300s", got, want)
			}
		})
	}
}

// TestLongRequestWritesShortLine sends a request as long as Go accepts it and measures what it costs in the log. The path consists of
// characters that the log writes as ten each, the worst case.
func TestLongRequestWritesShortLine(t *testing.T) {
	output := &bytes.Buffer{}
	log := newLogger(output)
	isLogged := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		log.Info("request", "method", r.Method, "path", r.URL.Path)
		close(isLogged)
	}))
	defer server.Close()

	// 1. Send it by hand: the client of net/http refuses unusual methods
	connection, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	method, path := strings.Repeat("M", 300_000), "/"+strings.Repeat("%F3%A0%80%81", 50_000)
	if _, err := fmt.Fprintf(connection, "%s %s HTTP/1.1\r\nHost: respawn.test\r\nConnection: close\r\n\r\n", method, path); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d, the request never reached the log", response.StatusCode)
	}

	// 2. What it left behind
	<-isLogged
	if lines, length := strings.Count(output.String(), "\n"), output.Len(); lines != 1 || length > 3000 {
		t.Errorf("a request of %d bytes wrote %d lines with %d bytes, want one with at most 3000", len(method)+len(path), lines, length)
	}
}
