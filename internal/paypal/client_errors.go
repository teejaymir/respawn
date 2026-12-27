// The errors of the PayPal client: what PayPal's answer means for the callers.

package paypal

import (
	"encoding/json"
	"fmt"
	"net/http"

	"respawn/web"
)

// APIError is a non-successful answer of PayPal. Name, Issue, Message and DebugID come from
// PayPal's error body – for the log and the last error under Admin → PayPal, never shown to
// participants. It wraps the matching sentinel error, so callers test with errors.Is.
type APIError struct {
	Status  int
	Name    string // e.g. UNPROCESSABLE_ENTITY, RESOURCE_NOT_FOUND, invalid_client
	Issue   string // first details[].issue, e.g. INSTRUMENT_DECLINED
	Message string
	DebugID string // PayPal's reference for its support
	kind    error
}

// Error names status, name, issue, debug ID and message.
func (err *APIError) Error() string {
	text := fmt.Sprintf("paypal: api answered %d %s", err.Status, err.Name)
	if err.Issue != "" {
		text += " (issue " + err.Issue + ")"
	}
	if err.DebugID != "" {
		text += " [debug_id " + err.DebugID + "]"
	}
	if err.Message != "" {
		text += ": " + err.Message
	}
	return text
}

// Unwrap returns the sentinel error of the answer.
func (err *APIError) Unwrap() error {
	return err.kind
}

// declinedIssues are the issues with which PayPal refuses the payment itself: the payer has
// to pay differently, Respawn cannot fix that by retrying.
var declinedIssues = map[string]bool{
	"INSTRUMENT_DECLINED":                     true,
	"PAYER_ACTION_REQUIRED":                   true,
	"TRANSACTION_REFUSED":                     true,
	"PAYER_CANNOT_PAY":                        true,
	"PAYEE_BLOCKED_TRANSACTION":               true,
	"COMPLIANCE_VIOLATION":                    true,
	"REDIRECT_PAYER_FOR_ALTERNATE_FUNDING":    true,
	"MAX_NUMBER_OF_PAYMENT_ATTEMPTS_EXCEEDED": true,
	"PAYER_ACCOUNT_LOCKED_OR_CLOSED":          true,
	"PAYER_ACCOUNT_RESTRICTED":                true,
}

// newAPIError reads PayPal's error body – {name, message, debug_id, details[{issue}]} of the
// REST API or {error, error_description} of the token endpoint – and picks the sentinel
// error for status and issue.
func newAPIError(status int, body []byte) *APIError {
	var paypalError struct {
		Name    string `json:"name"`
		Message string `json:"message"`
		DebugID string `json:"debug_id"`
		Details []struct {
			Issue string `json:"issue"`
		} `json:"details"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &paypalError) // a body that is no JSON just leaves everything empty
	apiError := &APIError{Status: status, Name: paypalError.Name, DebugID: paypalError.DebugID,
		Message: web.TruncateRunes(paypalError.Message, maxErrorMessageLength)}
	if apiError.Name == "" {
		apiError.Name = paypalError.Error
		apiError.Message = web.TruncateRunes(paypalError.ErrorDescription, maxErrorMessageLength)
	}
	if len(paypalError.Details) > 0 {
		apiError.Issue = paypalError.Details[0].Issue
	}
	switch {
	case status == http.StatusUnauthorized:
		apiError.kind = ErrAuthentication
	case status == http.StatusTooManyRequests || status >= 500:
		apiError.kind = ErrUnavailable
	case status == http.StatusNotFound:
		apiError.kind = ErrNotFound
	case apiError.Issue == "ORDER_NOT_APPROVED":
		apiError.kind = ErrOrderNotApproved
	case apiError.Issue == "ORDER_ALREADY_CAPTURED":
		apiError.kind = ErrAlreadyCaptured
	case declinedIssues[apiError.Issue]:
		apiError.kind = ErrDeclined
	default:
		apiError.kind = ErrRejected
	}
	return apiError
}

// newTokenError is newAPIError for the token endpoint. Whatever went wrong there, PayPal was never asked about the
// order or capture of the caller. So it is ErrAuthentication or ErrUnavailable, never an answer like ErrNotFound or
// ErrRejected, with which the caller would give up a payment.
func newTokenError(status int, body []byte) *APIError {
	tokenError := newAPIError(status, body)
	if tokenError.kind != ErrAuthentication {
		tokenError.kind = ErrUnavailable
	}
	return tokenError
}
