package main

import (
	"io"
	"log/slog"

	"respawn/internal/textcheck"
)

const (
	// maxLoggedRequestCharacters limits what a visitor chooses with every request: path, method and, behind a proxy that hands it on
	// unchecked, the client address (an IPv6 zone may be any text). The longest paths of Respawn have about half of that.
	maxLoggedRequestCharacters = 200
	// maxLoggedCharacters limits every other value. Long enough for each error with its causes.
	maxLoggedCharacters = 2000
)

// newLogger returns the log of the program: one line of text per entry, each value cut to a sensible length. Go accepts requests with
// about 1 MB of headers, and without the limit each of them could write that much. Once the disk is full, the database stops too.
func newLogger(output io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{ReplaceAttr: limitLogValue}))
}

// limitLogValue cuts the value of one attribute and marks the cut with "…". It sits in the handler instead of at the callers, so that no
// entry can be forgotten. Values that fit stay as they are, so that numbers, durations and errors keep their usual form. The
// stack trace of a panic is never cut: the program writes it, not the visitor.
func limitLogValue(_ []string, attribute slog.Attr) slog.Attr {
	maxCharacters := maxLoggedCharacters
	switch attribute.Key {
	case "stack":
		return attribute
	case "path", "method", "client":
		maxCharacters = maxLoggedRequestCharacters
	}
	text := attribute.Value.String()
	if shortened := textcheck.Truncate(text, maxCharacters); shortened != text {
		return slog.String(attribute.Key, shortened+"…")
	}
	return attribute
}
