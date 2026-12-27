// Looking up what went back to the payer – also what someone refunded by hand in the PayPal account.

package paypal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
)

// refundJSON is a refund as PayPal lists it inside an order.
type refundJSON struct {
	ID     string    `json:"id"`
	Status string    `json:"status"`
	Amount moneyJSON `json:"amount"`
}

// ListedRefund is one refund of a capture as PayPal lists it.
type ListedRefund struct {
	ID          string
	Status      string // RefundStatus…, or another one for a refund that failed or was cancelled
	AmountCents int
}

// CaptureRefunds is what PayPal says about a capture and the money that went back from it.
type CaptureRefunds struct {
	Capture Capture
	// Refunds are all refunds of the capture, whoever made them, in no particular order. Empty as well if PayPal did not
	// name them: Then only the status of the capture tells whether nothing, a part or everything went back, and a refund
	// that PayPal is still carrying out does not show.
	Refunds []ListedRefund
}

// Contains reports whether PayPal listed the refund with this ID.
func (refunds CaptureRefunds) Contains(refundID string) bool {
	return slices.ContainsFunc(refunds.Refunds, func(refund ListedRefund) bool { return refund.ID == refundID })
}

// LookUpRefunds asks PayPal which refunds of a capture there are. Only the order names them, with ID, status and amount
// – also those that someone made by hand in the PayPal account (measured in the sandbox, see package paypaltest). If
// PayPal has no usable answer about the order, the capture is asked alone and Refunds stays empty.
func (c *Client) LookUpRefunds(ctx context.Context, orderID, captureID string) (CaptureRefunds, error) {
	if !IsValidID(orderID) || !IsValidID(captureID) {
		return CaptureRefunds{}, fmt.Errorf("%w: order %q, capture %q", ErrInvalidID, orderID, captureID)
	}

	// 1. The order with its refunds
	var answer orderJSON
	err := c.callAPI(ctx, http.MethodGet, "/v2/checkout/orders/"+url.PathEscape(orderID), "", nil, &answer)
	if err == nil {
		if refunds, isUsable := answer.refundsOf(captureID); isUsable {
			return refunds, nil
		}
	} else if ctx.Err() != nil || !(errors.Is(err, ErrNotFound) || errors.Is(err, ErrRejected) || errors.Is(err, ErrUnavailable)) {
		return CaptureRefunds{}, err // nobody waits any more, or the credentials are refused: the capture would fail as well
	}

	// 2. Only the capture
	capture, err := c.GetCapture(ctx, captureID)
	if err != nil {
		return CaptureRefunds{}, err
	}
	return CaptureRefunds{Capture: capture}, nil
}

// refundsOf returns the capture with this ID and the refunds of the order (Respawn's orders have exactly one capture, so
// all refunds belong to it). isUsable is false if the order does not have the capture or something is unreadable: A
// refund that is left out would look like money that is still there.
func (order orderJSON) refundsOf(captureID string) (refunds CaptureRefunds, isUsable bool) {
	paypalCapture, hasCapture := order.firstCapture()
	if !hasCapture || paypalCapture.ID != captureID {
		return CaptureRefunds{}, false
	}
	capture, err := paypalCapture.toCapture()
	if err != nil {
		return CaptureRefunds{}, false
	}
	refunds = CaptureRefunds{Capture: capture}
	for _, refund := range order.PurchaseUnits[0].Payments.Refunds {
		amountCents, err := parseAmount(refund.Amount.Value)
		if err != nil || !IsValidID(refund.ID) || refund.Amount.CurrencyCode != capture.Currency {
			return CaptureRefunds{}, false
		}
		refunds.Refunds = append(refunds.Refunds, ListedRefund{ID: refund.ID, Status: refund.Status, AmountCents: amountCents})
	}
	return refunds, true
}
