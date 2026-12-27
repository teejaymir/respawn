// The calls of the PayPal client: orders, captures and refunds, with the amounts and the JSON they need.

package paypal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"respawn/web"
)

// ---------- Amounts ----------

// FormatAmount writes cents the way PayPal expects them: a dot and two decimals ("25.00"),
// independent of how the site shows amounts.
func FormatAmount(cents int) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// parseAmount reads an amount of PayPal ("25.00", "25.5" or "25") into cents.
func parseAmount(value string) (int, error) {
	whole, fraction, hasFraction := strings.Cut(value, ".")
	if whole == "" || len(fraction) > 2 || (hasFraction && fraction == "") {
		return 0, fmt.Errorf("%w: unreadable amount %q", ErrUnavailable, value)
	}
	for len(fraction) < 2 {
		fraction += "0"
	}
	wholeNumber, wholeErr := strconv.Atoi(whole)
	fractionNumber, fractionErr := strconv.Atoi(fraction)
	if wholeErr != nil || fractionErr != nil || wholeNumber < 0 || fractionNumber < 0 {
		return 0, fmt.Errorf("%w: unreadable amount %q", ErrUnavailable, value)
	}
	return wholeNumber*100 + fractionNumber, nil
}

// ---------- JSON of PayPal ----------

// moneyJSON is an amount of PayPal.
type moneyJSON struct {
	CurrencyCode string `json:"currency_code"`
	Value        string `json:"value"`
}

// captureJSON is a capture as PayPal sends it (inside an order or alone).
type captureJSON struct {
	ID     string    `json:"id"`
	Status string    `json:"status"`
	Amount moneyJSON `json:"amount"`
}

// orderJSON is the part of an order Respawn reads.
type orderJSON struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	PurchaseUnits []struct {
		CustomID string `json:"custom_id"`
		Payments struct {
			Captures []captureJSON `json:"captures"`
			Refunds  []refundJSON  `json:"refunds"` // missing until something was refunded
		} `json:"payments"`
	} `json:"purchase_units"`
	Links []struct {
		Href string `json:"href"`
		Rel  string `json:"rel"`
	} `json:"links"`
}

// firstCapture returns the first capture of the first purchase unit (Respawn's orders have
// exactly one of each), or false.
func (order orderJSON) firstCapture() (captureJSON, bool) {
	if len(order.PurchaseUnits) == 0 || len(order.PurchaseUnits[0].Payments.Captures) == 0 {
		return captureJSON{}, false
	}
	return order.PurchaseUnits[0].Payments.Captures[0], true
}

// toCapture checks and converts a capture of PayPal.
func (capture captureJSON) toCapture() (Capture, error) {
	if !IsValidID(capture.ID) {
		return Capture{}, fmt.Errorf("%w: capture without a valid id", ErrUnavailable)
	}
	amountCents, err := parseAmount(capture.Amount.Value)
	if err != nil {
		return Capture{}, err
	}
	return Capture{ID: capture.ID, Status: capture.Status, AmountCents: amountCents,
		Currency: capture.Amount.CurrencyCode}, nil
}

// ---------- Orders ----------

// OrderRequest describes a new order: one purchase unit with the entry fee of an event.
type OrderRequest struct {
	// RequestKey is the UUID of the payment (event_payments.request_key): base of the
	// PayPal-Request-Id and the custom_id, never the row ID (IDs repeat after a dev reset).
	RequestKey  string
	EventID     int64  // becomes the reference_id "event-<id>"
	Description string // the event name; cut to 127 characters
	AmountCents int    // 1 … 100000
	BrandName   string // the site title on PayPal's page; cut to 127 characters
	ReturnURL   string // absolute http(s) address PayPal sends the payer back to after approving
	CancelURL   string // absolute http(s) address PayPal sends the payer back to after cancelling
}

// Order is an order of PayPal. ApproveURL is the checked "payer-action" link (only from
// CreateOrder); Capture is set once the order was captured (ID non-empty).
type Order struct {
	ID         string
	Status     string // OrderStatus…
	ApproveURL string
	CustomID   string // the request key the order was created with
	Capture    Capture
}

// Capture is the money of an order. OrderStatus is only set by CaptureOrder.
type Capture struct {
	OrderStatus string
	ID          string
	Status      string // CaptureStatus…
	AmountCents int
	Currency    string
}

// HoldsMoney reports whether PayPal has money of the payer for this capture: it arrived, PayPal still checks it, or
// only a part went back. False for a declined or fully refunded capture, an unknown status and no capture at all.
func (capture Capture) HoldsMoney() bool {
	switch capture.Status {
	case CaptureStatusCompleted, CaptureStatusPending, CaptureStatusPartiallyRefunded:
		return true
	}
	return false
}

// Refund is a refund of a capture.
type Refund struct {
	ID     string
	Status string // RefundStatus…
}

// CreateOrder creates an order (intent CAPTURE) for the payer to approve and returns its ID,
// status and the approval link. The link is checked: https (or the scheme of the fake) and
// the checkout host of the mode, otherwise ErrUntrustedLink – the payer is only ever
// redirected to PayPal. No invoice_id: PayPal demands it to be unique for all time, which a
// dev reset would break.
func (c *Client) CreateOrder(ctx context.Context, orderRequest OrderRequest) (Order, error) {
	// 1. Check the input before anything leaves the house
	if !requestKeyPattern.MatchString(orderRequest.RequestKey) {
		return Order{}, fmt.Errorf("%w: request key %q", ErrInvalidID, orderRequest.RequestKey)
	}
	if orderRequest.AmountCents < 1 || orderRequest.AmountCents > maxOrderAmountCents {
		return Order{}, fmt.Errorf("paypal: amount %d cents out of range", orderRequest.AmountCents)
	}
	if !isAbsoluteWebURL(orderRequest.ReturnURL) || !isAbsoluteWebURL(orderRequest.CancelURL) {
		return Order{}, errors.New("paypal: return and cancel url must be absolute http(s) addresses")
	}

	// 2. Create
	type experienceContext struct {
		BrandName          string `json:"brand_name,omitempty"`
		Locale             string `json:"locale"`
		ShippingPreference string `json:"shipping_preference"`
		UserAction         string `json:"user_action"`
		ReturnURL          string `json:"return_url"`
		CancelURL          string `json:"cancel_url"`
	}
	type purchaseUnit struct {
		ReferenceID string    `json:"reference_id"`
		CustomID    string    `json:"custom_id"`
		Description string    `json:"description,omitempty"`
		Amount      moneyJSON `json:"amount"`
	}
	requestBody := struct {
		Intent        string         `json:"intent"`
		PurchaseUnits []purchaseUnit `json:"purchase_units"`
		PaymentSource struct {
			PayPal struct {
				ExperienceContext experienceContext `json:"experience_context"`
			} `json:"paypal"`
		} `json:"payment_source"`
	}{
		Intent: "CAPTURE",
		PurchaseUnits: []purchaseUnit{{
			ReferenceID: "event-" + strconv.FormatInt(orderRequest.EventID, 10),
			CustomID:    orderRequest.RequestKey,
			Description: web.TruncateRunes(orderRequest.Description, maxDescriptionLength),
			Amount:      moneyJSON{CurrencyCode: Currency, Value: FormatAmount(orderRequest.AmountCents)},
		}},
	}
	requestBody.PaymentSource.PayPal.ExperienceContext = experienceContext{
		BrandName: web.TruncateRunes(orderRequest.BrandName, maxBrandNameLength), Locale: "de-DE",
		ShippingPreference: "NO_SHIPPING", UserAction: "PAY_NOW",
		ReturnURL: orderRequest.ReturnURL, CancelURL: orderRequest.CancelURL,
	}
	var answer orderJSON
	if err := c.callAPI(ctx, http.MethodPost, "/v2/checkout/orders", "order-"+orderRequest.RequestKey,
		requestBody, &answer); err != nil {
		return Order{}, err
	}

	// 3. Check the answer and the approval link
	if !IsValidID(answer.ID) {
		return Order{}, fmt.Errorf("%w: order without a valid id", ErrUnavailable)
	}
	order := Order{ID: answer.ID, Status: answer.Status, CustomID: orderRequest.RequestKey}
	for _, rel := range []string{payerActionLinkRelation, payerActionLinkRelationFallback} {
		for _, link := range answer.Links {
			if link.Rel == rel && order.ApproveURL == "" {
				order.ApproveURL = link.Href
			}
		}
	}
	if !c.isCheckoutLink(order.ApproveURL) {
		return Order{}, fmt.Errorf("%w: %q", ErrUntrustedLink, order.ApproveURL)
	}
	return order, nil
}

// isCheckoutLink reports whether link is an absolute address on PayPal's checkout host of
// the mode (or on the host of config.PayPalBaseURL), without user info.
func (c *Client) isCheckoutLink(link string) bool {
	parsed, err := url.Parse(link)
	return err == nil && parsed.Scheme == c.checkoutScheme && parsed.Host == c.checkoutHost && parsed.User == nil
}

// isAbsoluteWebURL reports whether address is an absolute http(s) address with host.
func isAbsoluteWebURL(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

// GetOrder loads an order with status and – once captured – its capture.
func (c *Client) GetOrder(ctx context.Context, orderID string) (Order, error) {
	if !IsValidID(orderID) {
		return Order{}, fmt.Errorf("%w: order %q", ErrInvalidID, orderID)
	}
	var answer orderJSON
	if err := c.callAPI(ctx, http.MethodGet, "/v2/checkout/orders/"+url.PathEscape(orderID), "", nil, &answer); err != nil {
		return Order{}, err
	}
	order := Order{ID: answer.ID, Status: answer.Status}
	if len(answer.PurchaseUnits) > 0 {
		order.CustomID = answer.PurchaseUnits[0].CustomID
	}
	if paypalCapture, hasCapture := answer.firstCapture(); hasCapture {
		capture, err := paypalCapture.toCapture()
		if err != nil {
			return Order{}, err
		}
		order.Capture = capture
	}
	return order, nil
}

// CaptureOrder takes the money of an approved order. requestKey is the payment's UUID
// (PayPal-Request-Id "capture-<key>", so a repeated call does not capture twice). Errors:
// ErrOrderNotApproved, ErrAlreadyCaptured, ErrDeclined, ErrUnavailable …; a capture that
// PayPal declines without an error answer comes back with Status DECLINED or FAILED.
func (c *Client) CaptureOrder(ctx context.Context, orderID, requestKey string) (Capture, error) {
	if !IsValidID(orderID) {
		return Capture{}, fmt.Errorf("%w: order %q", ErrInvalidID, orderID)
	}
	if !requestKeyPattern.MatchString(requestKey) {
		return Capture{}, fmt.Errorf("%w: request key %q", ErrInvalidID, requestKey)
	}
	var answer orderJSON
	if err := c.callAPI(ctx, http.MethodPost, "/v2/checkout/orders/"+url.PathEscape(orderID)+"/capture",
		"capture-"+requestKey, struct{}{}, &answer); err != nil {
		return Capture{}, err
	}
	paypalCapture, hasCapture := answer.firstCapture()
	if !hasCapture {
		return Capture{}, fmt.Errorf("%w: capture answer without a capture", ErrUnavailable)
	}
	capture, err := paypalCapture.toCapture()
	if err != nil {
		return Capture{}, err
	}
	capture.OrderStatus = answer.Status
	return capture, nil
}

// GetCapture loads a capture (the ticker looks at pending ones).
func (c *Client) GetCapture(ctx context.Context, captureID string) (Capture, error) {
	if !IsValidID(captureID) {
		return Capture{}, fmt.Errorf("%w: capture %q", ErrInvalidID, captureID)
	}
	var answer captureJSON
	if err := c.callAPI(ctx, http.MethodGet, "/v2/payments/captures/"+url.PathEscape(captureID), "", nil, &answer); err != nil {
		return Capture{}, err
	}
	return answer.toCapture()
}

// RefundCapture refunds amountCents of a capture. An order for several people has one shared
// capture, so it is refunded in several partial refunds, one per person. requestKey is a UUID
// that is unique per refund (PayPal-Request-Id "refund-<key>"): the same key repeats the same
// refund, a different key makes a new one, so the caller passes one key per person.
func (c *Client) RefundCapture(ctx context.Context, captureID, requestKey string, amountCents int) (Refund, error) {
	if !IsValidID(captureID) {
		return Refund{}, fmt.Errorf("%w: capture %q", ErrInvalidID, captureID)
	}
	if !requestKeyPattern.MatchString(requestKey) {
		return Refund{}, fmt.Errorf("%w: request key %q", ErrInvalidID, requestKey)
	}
	if amountCents < 1 || amountCents > maxRefundAmountCents {
		return Refund{}, fmt.Errorf("paypal: amount %d cents out of range", amountCents)
	}
	requestBody := struct {
		Amount moneyJSON `json:"amount"`
	}{Amount: moneyJSON{CurrencyCode: Currency, Value: FormatAmount(amountCents)}}
	var answer struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := c.callAPI(ctx, http.MethodPost, "/v2/payments/captures/"+url.PathEscape(captureID)+"/refund",
		"refund-"+requestKey, requestBody, &answer); err != nil {
		return Refund{}, err
	}
	if !IsValidID(answer.ID) {
		return Refund{}, fmt.Errorf("%w: refund without a valid id", ErrUnavailable)
	}
	return Refund{ID: answer.ID, Status: answer.Status}, nil
}
