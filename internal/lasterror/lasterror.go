// Package lasterror keeps the last failure of an external connection for its admin page –
// today the mail server (Admin → E-Mail), PayPal (Admin → PayPal) and Web Push (Admin → Web-Push). It holds the type
// LastError, the conversion from and to the columns last_error/last_error_at of a settings
// table, and Tracker, which keeps the value in memory and writes only when something changes.
// The SQL stays in the stores of the areas (they pass Tracker their save function); the
// pages show the value with the template fragment connection_last_error
// (web/templates/partials/admin.html).
package lasterror

import (
	"context"
	"sync"
	"time"

	"respawn/internal/textcheck"
	"respawn/web"
)

// MaxMessageLength is the length of the columns last_error (the migrations check the same
// limit). Longer messages are cut.
const MaxMessageLength = 500

// LastError is the last failure of a connection. Message is the technical description
// (English, like a log line); the zero value means "none".
type LastError struct {
	Message    string
	OccurredAt time.Time
}

// IsSet reports whether a failure is recorded.
func (lastError LastError) IsSet() bool {
	return lastError.Message != ""
}

// FromColumns builds the value from the columns last_error and last_error_at (NULL = nil).
func FromColumns(message string, occurredAt *time.Time) LastError {
	lastError := LastError{Message: message}
	if occurredAt != nil {
		lastError.OccurredAt = *occurredAt
	}
	return lastError
}

// OccurredAtColumn returns the value for the column last_error_at: NULL (nil) when no
// failure is recorded.
func (lastError LastError) OccurredAtColumn() *time.Time {
	if !lastError.IsSet() {
		return nil
	}
	return &lastError.OccurredAt
}

// fromError builds the record of a call outcome: nil is "none", an error its English text
// cut to MaxMessageLength characters with the time. The text often repeats what the other side answered, so what
// PostgreSQL refuses is left out here, once for all connections: otherwise the error could not be saved.
func fromError(callError error, occurredAt time.Time) LastError {
	if callError == nil {
		return LastError{}
	}
	return LastError{Message: web.TruncateRunes(textcheck.MakeStorable(callError.Error()), MaxMessageLength), OccurredAt: occurredAt}
}

// ---------- Tracker ----------

// Tracker keeps the last error of one connection in memory (the admin page reads it on every
// request) and saves every change through the store of its area.
type Tracker struct {
	save func(ctx context.Context, lastError LastError) error

	mutex   sync.RWMutex
	current LastError
}

// NewTracker starts with the stored value; save writes a new value into the settings table.
func NewTracker(stored LastError, save func(ctx context.Context, lastError LastError) error) *Tracker {
	return &Tracker{save: save, current: stored}
}

// Current returns the last recorded failure (zero value = none). Nil-safe, so services that
// tests build without a tracker still answer.
func (tracker *Tracker) Current() LastError {
	if tracker == nil {
		return LastError{}
	}
	tracker.mutex.RLock()
	defer tracker.mutex.RUnlock()
	return tracker.current
}

// Record remembers the outcome of a call: an error becomes the last error (cut to
// MaxMessageLength characters, at occurredAt), nil clears a recorded one. It writes only when
// something changes, so a stream of successful calls does not touch the database. Memory
// follows only after a successful save.
func (tracker *Tracker) Record(ctx context.Context, callError error, occurredAt time.Time) error {
	recorded := fromError(callError, occurredAt)
	if !recorded.IsSet() && !tracker.Current().IsSet() {
		return nil
	}
	if err := tracker.save(ctx, recorded); err != nil {
		return err
	}
	tracker.mutex.Lock()
	tracker.current = recorded
	tracker.mutex.Unlock()
	return nil
}
