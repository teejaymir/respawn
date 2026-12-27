// Error responses: messages for the user or – for unexpected errors –
// an entry in the log and a general message.

package web

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"respawn/internal/messages"
)

// UserError is an error whose message may be shown to the user
// (e.g. "Das Bild ist zu groß."), in contrast to internal errors, which are only
// logged. Status is the matching HTTP status; empty = 422.
type UserError struct {
	Status  int
	Message string
}

// Error returns the message.
func (userError *UserError) Error() string { return userError.Message }

// Shared user errors for the common.* messages that several areas answer with; errors of
// a single area stay in its package.
var (
	// ErrEventNotFound answers 404 for an event that does not exist (or is not visible).
	ErrEventNotFound = &UserError{Status: http.StatusNotFound, Message: messages.Text("common.event_not_found")}
	// ErrAccountNotFound answers 404 for an account that does not exist.
	ErrAccountNotFound = &UserError{Status: http.StatusNotFound, Message: messages.Text("common.account_not_found")}
)

// FieldErrors is the error of a service that validates a form itself: form field name →
// message for the user. The admin handlers of mail, PayPal, Keycloak and Discord show the
// messages next to the fields (errors.As(err, &fieldErrors)). Only returned when not empty.
type FieldErrors map[string]string

// Error names the invalid fields in English for logs; users see the messages.
func (fieldErrors FieldErrors) Error() string {
	return "invalid form fields: " + strings.Join(slices.Sorted(maps.Keys(fieldErrors)), ", ")
}

// statusCode returns the HTTP status (422 if none is set).
func (userError *UserError) statusCode() int {
	if userError.Status == 0 {
		return http.StatusUnprocessableEntity
	}
	return userError.Status
}

// Fail responds to an error: messages for the user (*UserError) with
// their status, anything else as 500 with an entry in the log. The log names the method
// and path so that the error can be matched to the request; the user sees
// only a general message (no internal details).
func (renderer *Renderer) Fail(w http.ResponseWriter, r *http.Request, err error) {
	var userError *UserError
	if errors.As(err, &userError) {
		renderer.Error(w, r, userError.statusCode(), userError.Message)
		return
	}
	renderer.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	renderer.Error(w, r, http.StatusInternalServerError, messages.Text("common.unexpected_error"))
}
