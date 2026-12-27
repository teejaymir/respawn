package paypal

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"respawn/internal/paypal/paypaltest"
)

// Request keys of the tests (UUIDs like event_payments.request_key).
const (
	testRequestKey      = "0b6c2f1e-7d3a-4c8e-9f21-5a4b3c2d1e0f"
	otherTestRequestKey = "1c7d3a2f-8e4b-4d9f-a032-6b5c4d3e2f10"
)

// newTestClient starts a fake PayPal and returns a client with its credentials.
func newTestClient(t *testing.T) (*Client, *paypaltest.Server) {
	t.Helper()
	fake := paypaltest.NewServer()
	t.Cleanup(fake.Close)
	client := NewClient(ClientOptions{BaseURL: fake.URL(), IsSandbox: true,
		ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret})
	return client, fake
}

// testOrderRequest is a valid order for the entry fee of event 7.
func testOrderRequest(requestKey string) OrderRequest {
	return OrderRequest{RequestKey: requestKey, EventID: 7, Description: "Respawn 2026", AmountCents: 2500,
		BrandName: "Respawn LAN", ReturnURL: "https://lan.example.org/events/7/payment/return",
		CancelURL: "https://lan.example.org/events/7/payment/cancel"}
}

// createApprovedOrder creates an order and approves it at the fake.
func createApprovedOrder(t *testing.T, client *Client, fake *paypaltest.Server, requestKey string) Order {
	t.Helper()
	order, err := client.CreateOrder(context.Background(), testOrderRequest(requestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if !fake.Approve(order.ID) {
		t.Fatalf("approving %s failed", order.ID)
	}
	return order
}

// ---------- Token ----------

// TestTokenCache checks that the token is reused and renewed shortly before it runs out.
func TestTokenCache(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	currentTime := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	client.now = func() time.Time { return currentTime }

	for _, requestKey := range []string{testRequestKey, otherTestRequestKey} {
		if _, err := client.CreateOrder(ctx, testOrderRequest(requestKey)); err != nil {
			t.Fatalf("CreateOrder: %v", err)
		}
	}
	if count := fake.TokenRequestCount(); count != 1 {
		t.Fatalf("expected one token for two calls, got %d", count)
	}

	// The fake's tokens live nine hours; five minutes before that a new one is fetched
	currentTime = currentTime.Add(9*time.Hour - 4*time.Minute)
	if _, err := client.GetOrder(ctx, fake.Orders()[0].ID); err != nil {
		t.Fatalf("GetOrder: %v", err)
	}
	if count := fake.TokenRequestCount(); count != 2 {
		t.Fatalf("expected a new token before expiry, got %d token requests", count)
	}
}

// TestTokenRefusedOnce checks the single retry with a fresh token after a 401 of the API.
func TestTokenRefusedOnce(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order, err := client.CreateOrder(ctx, testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	fake.ExpireTokens()
	if _, err := client.GetOrder(ctx, order.ID); err != nil {
		t.Fatalf("GetOrder after revoked token: %v", err)
	}
	if count := fake.TokenRequestCount(); count != 2 {
		t.Fatalf("expected exactly one new token, got %d token requests", count)
	}
}

// TestWrongCredentials checks that a refused secret is ErrAuthentication and nothing else is sent.
func TestWrongCredentials(t *testing.T) {
	fake := paypaltest.NewServer()
	defer fake.Close()
	client := NewClient(ClientOptions{BaseURL: fake.URL(), ClientID: paypaltest.ClientID, ClientSecret: "wrong"})
	if err := client.FetchToken(context.Background()); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication, got %v", err)
	}
	if _, err := client.CreateOrder(context.Background(), testOrderRequest(testRequestKey)); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("CreateOrder: expected ErrAuthentication, got %v", err)
	}
	if len(fake.Orders()) != 0 {
		t.Fatalf("no order may be created without a token")
	}
	if err := NewClient(ClientOptions{BaseURL: fake.URL()}).FetchToken(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("without credentials: expected ErrNotConfigured, got %v", err)
	}
}

// TestTokenEndpointRefuses checks that an error of the token endpoint is never taken for an answer about the order that
// the caller asks for: with ErrNotFound or ErrRejected it would give up a payment that PayPal was never asked about.
func TestTokenEndpointRefuses(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order, err := client.CreateOrder(ctx, testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests, http.StatusBadGateway} {
		fake.SetTokenStatus(status)
		client.accessToken = "" // run out
		if _, err := client.GetOrder(ctx, order.ID); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrRejected) {
			t.Errorf("token endpoint answers %d: expected ErrUnavailable, got %v", status, err)
		}
	}
	fake.SetTokenStatus(http.StatusUnauthorized)
	if _, err := client.GetOrder(ctx, order.ID); !errors.Is(err, ErrAuthentication) {
		t.Errorf("token endpoint answers 401: expected ErrAuthentication, got %v", err)
	}
	fake.SetTokenStatus(0)
	if _, err := client.GetOrder(ctx, order.ID); err != nil {
		t.Errorf("token endpoint works again: %v", err)
	}
}

// TestUnavailable checks that an outage and an unreachable server are ErrUnavailable.
func TestUnavailable(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	fake.SetUnavailable(true)
	if err := client.FetchToken(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("token while unavailable: expected ErrUnavailable, got %v", err)
	}
	fake.SetUnavailable(false)
	order, err := client.CreateOrder(ctx, testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	fake.SetUnavailable(true)
	if _, err := client.GetOrder(ctx, order.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("GetOrder while unavailable: expected ErrUnavailable, got %v", err)
	}

	closedFake := paypaltest.NewServer()
	closedURL := closedFake.URL()
	closedFake.Close()
	unreachable := NewClient(ClientOptions{BaseURL: closedURL, ClientID: "id", ClientSecret: "secret"})
	if err := unreachable.FetchToken(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("closed server: expected ErrUnavailable, got %v", err)
	}
}

// ---------- Orders ----------

// TestCreateOrder checks what Respawn sends for a new order and the idempotency of the request.
func TestCreateOrder(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	orderRequest := testOrderRequest(testRequestKey)
	orderRequest.Description = strings.Repeat("ä", 200)
	order, err := client.CreateOrder(ctx, orderRequest)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if order.Status != OrderStatusPayerActionRequired || order.ApproveURL != fake.URL()+"/checkoutnow?token="+order.ID {
		t.Fatalf("unexpected order %+v", order)
	}

	sentOrders := fake.Orders()
	if len(sentOrders) != 1 {
		t.Fatalf("expected one order, got %d", len(sentOrders))
	}
	sent := sentOrders[0]
	checks := map[string][2]string{
		"request id":   {sent.RequestID, "order-" + testRequestKey},
		"intent":       {sent.Intent, "CAPTURE"},
		"reference id": {sent.ReferenceID, "event-7"},
		"custom id":    {sent.CustomID, testRequestKey},
		"amount":       {sent.Amount + " " + sent.Currency, "25.00 EUR"},
		"brand name":   {sent.BrandName, "Respawn LAN"},
		"locale":       {sent.Locale, "de-DE"},
		"shipping":     {sent.ShippingPreference, "NO_SHIPPING"},
		"user action":  {sent.UserAction, "PAY_NOW"},
		"return url":   {sent.ReturnURL, orderRequest.ReturnURL},
		"cancel url":   {sent.CancelURL, orderRequest.CancelURL},
		"description":  {sent.Description, strings.Repeat("ä", 127)},
	}
	for name, values := range checks {
		if values[0] != values[1] {
			t.Errorf("%s: got %q, want %q", name, values[0], values[1])
		}
	}
	if sent.HasInvoiceID {
		t.Errorf("no invoice_id may be sent")
	}

	// The same request key again: PayPal answers with the first order
	repeated, err := client.CreateOrder(ctx, orderRequest)
	if err != nil || repeated.ID != order.ID || len(fake.Orders()) != 1 {
		t.Fatalf("repeated request created another order: %+v, %v, %d orders", repeated, err, len(fake.Orders()))
	}
}

// TestCreateOrderRefusesInput checks the checks before anything is sent.
func TestCreateOrderRefusesInput(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	invalidRequests := map[string]func(*OrderRequest){
		"request key no uuid": func(orderRequest *OrderRequest) { orderRequest.RequestKey = "42" },
		"zero amount":         func(orderRequest *OrderRequest) { orderRequest.AmountCents = 0 },
		"amount too high":     func(orderRequest *OrderRequest) { orderRequest.AmountCents = 1000001 },
		"relative return url": func(orderRequest *OrderRequest) { orderRequest.ReturnURL = "/events/7/payment/return" },
		"javascript cancel":   func(orderRequest *OrderRequest) { orderRequest.CancelURL = "javascript:alert(1)" },
	}
	for name, change := range invalidRequests {
		orderRequest := testOrderRequest(testRequestKey)
		change(&orderRequest)
		if _, err := client.CreateOrder(ctx, orderRequest); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if len(fake.Orders()) != 0 || fake.TokenRequestCount() != 0 {
		t.Fatalf("refused input must not reach PayPal")
	}
}

// TestCheckoutHost checks that only approval links on PayPal's checkout host are accepted.
func TestCheckoutHost(t *testing.T) {
	client, fake := newTestClient(t)
	fake.SetCheckoutBaseURL("https://evil.example.org")
	if _, err := client.CreateOrder(context.Background(), testOrderRequest(testRequestKey)); !errors.Is(err, ErrUntrustedLink) {
		t.Fatalf("foreign host: expected ErrUntrustedLink, got %v", err)
	}

	live := NewClient(ClientOptions{IsSandbox: false})
	sandbox := NewClient(ClientOptions{IsSandbox: true})
	cases := []struct {
		client *Client
		link   string
		want   bool
	}{
		{live, "https://www.paypal.com/checkoutnow?token=5O190127TN364715T", true},
		{live, "https://www.sandbox.paypal.com/checkoutnow?token=X", false},
		{live, "http://www.paypal.com/checkoutnow?token=X", false},
		{live, "https://www.paypal.com.evil.example/checkoutnow", false},
		{live, "https://user@www.paypal.com/checkoutnow", false},
		{live, "//www.paypal.com/checkoutnow", false},
		{live, "", false},
		{sandbox, "https://www.sandbox.paypal.com/checkoutnow?token=X", true},
		{sandbox, "https://www.paypal.com/checkoutnow?token=X", false},
	}
	for _, testCase := range cases {
		if got := testCase.client.isCheckoutLink(testCase.link); got != testCase.want {
			t.Errorf("isCheckoutLink(%q) = %v, want %v", testCase.link, got, testCase.want)
		}
	}
	if live.apiBaseURL != liveAPIBaseURL || sandbox.apiBaseURL != sandboxAPIBaseURL {
		t.Errorf("unexpected api addresses %q, %q", live.apiBaseURL, sandbox.apiBaseURL)
	}
}

// TestCheckoutPage checks that the fake's checkout page approves and sends the payer back.
func TestCheckoutPage(t *testing.T) {
	client, _ := newTestClient(t)
	order, err := client.CreateOrder(context.Background(), testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	noRedirects := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := noRedirects.Get(order.ApproveURL)
	if err != nil {
		t.Fatalf("checkout page: %v", err)
	}
	response.Body.Close()
	wantLocation := "https://lan.example.org/events/7/payment/return?PayerID=" + paypaltest.PayerID + "&token=" + order.ID
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != wantLocation {
		t.Fatalf("expected 303 to %s, got %d %s", wantLocation, response.StatusCode, response.Header.Get("Location"))
	}
	approved, err := client.GetOrder(context.Background(), order.ID)
	if err != nil || approved.Status != OrderStatusApproved || approved.CustomID != testRequestKey {
		t.Fatalf("order not approved: %+v, %v", approved, err)
	}
}

// TestInvalidIDs checks that malformed IDs never reach PayPal.
func TestInvalidIDs(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	for _, id := range []string{"", "abc", "../v1/oauth2/token", "ORD 1", strings.Repeat("A", 51), "ORD%2F1"} {
		if _, err := client.GetOrder(ctx, id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("GetOrder(%q): expected ErrInvalidID, got %v", id, err)
		}
		if _, err := client.CaptureOrder(ctx, id, testRequestKey); !errors.Is(err, ErrInvalidID) {
			t.Errorf("CaptureOrder(%q): expected ErrInvalidID, got %v", id, err)
		}
		if _, err := client.GetCapture(ctx, id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("GetCapture(%q): expected ErrInvalidID, got %v", id, err)
		}
		if _, err := client.RefundCapture(ctx, id, testRequestKey, 100); !errors.Is(err, ErrInvalidID) {
			t.Errorf("RefundCapture(%q): expected ErrInvalidID, got %v", id, err)
		}
	}
	if _, err := client.CaptureOrder(ctx, "ORD1", "not-a-uuid"); !errors.Is(err, ErrInvalidID) {
		t.Errorf("capture with bad request key: expected ErrInvalidID, got %v", err)
	}
	if _, err := client.RefundCapture(ctx, "CAP1", "not-a-uuid", 100); !errors.Is(err, ErrInvalidID) {
		t.Errorf("refund with bad request key: expected ErrInvalidID, got %v", err)
	}
	if fake.TokenRequestCount() != 0 {
		t.Fatalf("invalid ids must not reach PayPal")
	}
	if !IsValidID("5O190127TN364715T") || IsValidID("5o190127") {
		t.Errorf("IsValidID: unexpected result")
	}
}

// TestNotFound checks 404 of unknown orders and captures.
func TestNotFound(t *testing.T) {
	ctx := context.Background()
	client, _ := newTestClient(t)
	if _, err := client.GetOrder(ctx, "UNKNOWN1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetOrder: expected ErrNotFound, got %v", err)
	}
	if _, err := client.GetCapture(ctx, "UNKNOWN2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetCapture: expected ErrNotFound, got %v", err)
	}
	if _, err := client.CaptureOrder(ctx, "UNKNOWN3", testRequestKey); !errors.Is(err, ErrNotFound) {
		t.Errorf("CaptureOrder: expected ErrNotFound, got %v", err)
	}
}

// TestVoidedOrder checks that a voided order shows as VOIDED and cannot be approved.
func TestVoidedOrder(t *testing.T) {
	client, fake := newTestClient(t)
	order, err := client.CreateOrder(context.Background(), testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if !fake.Void(order.ID) || fake.Approve(order.ID) {
		t.Fatalf("void/approve: unexpected result")
	}
	voided, err := client.GetOrder(context.Background(), order.ID)
	if err != nil || voided.Status != OrderStatusVoided {
		t.Fatalf("expected VOIDED, got %+v, %v", voided, err)
	}
}

// ---------- Captures ----------

// TestCaptureOrder checks capturing: not approved, completed, idempotent, already captured.
func TestCaptureOrder(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order, err := client.CreateOrder(ctx, testOrderRequest(testRequestKey))
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if _, err := client.CaptureOrder(ctx, order.ID, testRequestKey); !errors.Is(err, ErrOrderNotApproved) {
		t.Fatalf("before approval: expected ErrOrderNotApproved, got %v", err)
	}
	fake.Approve(order.ID)

	capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
	if err != nil {
		t.Fatalf("CaptureOrder: %v", err)
	}
	if capture.OrderStatus != OrderStatusCompleted || capture.Status != CaptureStatusCompleted ||
		capture.AmountCents != 2500 || capture.Currency != Currency || !IsValidID(capture.ID) {
		t.Fatalf("unexpected capture %+v", capture)
	}
	if captures := fake.Captures(); len(captures) != 1 || captures[0].RequestID != "capture-"+testRequestKey {
		t.Fatalf("unexpected captures at the fake: %+v", captures)
	}

	// The same request key again: the first answer, no second capture
	repeated, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
	if err != nil || repeated.ID != capture.ID || fake.CaptureCount() != 1 {
		t.Fatalf("repeated capture: %+v, %v, %d captures", repeated, err, fake.CaptureCount())
	}
	// Another request key: PayPal refuses
	if _, err := client.CaptureOrder(ctx, order.ID, otherTestRequestKey); !errors.Is(err, ErrAlreadyCaptured) {
		t.Fatalf("second capture: expected ErrAlreadyCaptured, got %v", err)
	}

	captured, err := client.GetOrder(ctx, order.ID)
	if err != nil || captured.Status != OrderStatusCompleted || captured.Capture.ID != capture.ID {
		t.Fatalf("GetOrder after capture: %+v, %v", captured, err)
	}
	loaded, err := client.GetCapture(ctx, capture.ID)
	if err != nil || loaded.Status != CaptureStatusCompleted || loaded.AmountCents != 2500 {
		t.Fatalf("GetCapture: %+v, %v", loaded, err)
	}
}

// TestCaptureOutcomes checks pending, declined, refused and unavailable captures.
func TestCaptureOutcomes(t *testing.T) {
	ctx := context.Background()

	t.Run("pending, then completed", func(t *testing.T) {
		client, fake := newTestClient(t)
		order := createApprovedOrder(t, client, fake, testRequestKey)
		fake.SetCaptureOutcome(paypaltest.OutcomePending)
		capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
		if err != nil || capture.Status != CaptureStatusPending {
			t.Fatalf("expected PENDING, got %+v, %v", capture, err)
		}
		if !fake.CompletePendingCapture(capture.ID) || fake.CompletePendingCapture(capture.ID) {
			t.Fatalf("CompletePendingCapture: unexpected result")
		}
		loaded, err := client.GetCapture(ctx, capture.ID)
		if err != nil || loaded.Status != CaptureStatusCompleted {
			t.Fatalf("expected COMPLETED, got %+v, %v", loaded, err)
		}
		if !fake.SetCaptureStatus(capture.ID, CaptureStatusDeclined) {
			t.Fatalf("SetCaptureStatus failed")
		}
		if loaded, _ := client.GetCapture(ctx, capture.ID); loaded.Status != CaptureStatusDeclined {
			t.Fatalf("expected DECLINED, got %+v", loaded)
		}
	})

	t.Run("declined capture", func(t *testing.T) {
		client, fake := newTestClient(t)
		order := createApprovedOrder(t, client, fake, testRequestKey)
		fake.SetCaptureOutcome(paypaltest.OutcomeDeclined)
		capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
		if err != nil || capture.Status != CaptureStatusDeclined {
			t.Fatalf("expected DECLINED, got %+v, %v", capture, err)
		}
	})

	t.Run("instrument declined", func(t *testing.T) {
		client, fake := newTestClient(t)
		order := createApprovedOrder(t, client, fake, testRequestKey)
		fake.SetCaptureOutcome(paypaltest.OutcomeInstrumentDeclined)
		_, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
		var apiError *APIError
		if !errors.Is(err, ErrDeclined) || !errors.As(err, &apiError) || apiError.Issue != "INSTRUMENT_DECLINED" {
			t.Fatalf("expected ErrDeclined with issue, got %v", err)
		}
		if fake.CaptureCount() != 0 {
			t.Fatalf("a refused capture must not count")
		}
	})

	t.Run("unavailable, then retried", func(t *testing.T) {
		client, fake := newTestClient(t)
		order := createApprovedOrder(t, client, fake, testRequestKey)
		fake.SetCaptureOutcome(paypaltest.OutcomeUnavailable)
		if _, err := client.CaptureOrder(ctx, order.ID, testRequestKey); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}
		fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
		capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
		if err != nil || capture.Status != CaptureStatusCompleted || fake.CaptureCount() != 1 {
			t.Fatalf("retry: %+v, %v, %d captures", capture, err, fake.CaptureCount())
		}
	})
}

// TestHoldsMoney checks for which captures PayPal has money of the payer.
func TestHoldsMoney(t *testing.T) {
	for status, want := range map[string]bool{
		CaptureStatusCompleted: true, CaptureStatusPending: true, CaptureStatusPartiallyRefunded: true,
		CaptureStatusDeclined: false, CaptureStatusFailed: false, CaptureStatusRefunded: false,
		"UNHEARD_OF": false, "": false,
	} {
		if got := (Capture{ID: "CAPTURE-1", Status: status}).HoldsMoney(); got != want {
			t.Errorf("status %q: HoldsMoney %v, want %v", status, got, want)
		}
	}
	if (Order{}).Capture.HoldsMoney() {
		t.Error("order without a capture: want no money")
	}
}

// TestLateCapture checks the two switches of the fake for a capture without an answer: it can be carried out
// afterwards exactly once, and one unavailable order does not affect the others.
func TestLateCapture(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order := createApprovedOrder(t, client, fake, testRequestKey)
	if fake.FinishLateCapture(order.ID) {
		t.Fatal("a capture nobody asked for must not succeed")
	}
	fake.SetCaptureOutcome(paypaltest.OutcomeUnavailable)
	if _, err := client.CaptureOrder(ctx, order.ID, testRequestKey); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)
	if loaded, err := client.GetOrder(ctx, order.ID); err != nil || loaded.Status != OrderStatusApproved || loaded.Capture.HoldsMoney() {
		t.Fatalf("before: %+v, %v, want an approved order without money", loaded, err)
	}
	if !fake.FinishLateCapture(order.ID) || fake.FinishLateCapture(order.ID) || fake.CaptureCount() != 1 {
		t.Fatalf("want exactly one late capture, got %d", fake.CaptureCount())
	}
	if loaded, err := client.GetOrder(ctx, order.ID); err != nil || loaded.Status != OrderStatusCompleted || !loaded.Capture.HoldsMoney() {
		t.Fatalf("after: %+v, %v, want a completed order with money", loaded, err)
	}

	otherOrder := createApprovedOrder(t, client, fake, otherTestRequestKey)
	fake.SetOrderUnavailable(order.ID, true)
	if _, err := client.GetOrder(ctx, order.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unavailable order: got %v, want ErrUnavailable", err)
	}
	if _, err := client.CaptureOrder(ctx, otherOrder.ID, otherTestRequestKey); err != nil {
		t.Fatalf("other order: %v", err)
	}
}

// ---------- Refunds ----------

// TestRefundCapture checks refunds: full amount, idempotent, already refunded, refused, unavailable.
func TestRefundCapture(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order := createApprovedOrder(t, client, fake, testRequestKey)
	capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
	if err != nil {
		t.Fatalf("CaptureOrder: %v", err)
	}

	// Refused and unavailable change nothing
	fake.SetRefundOutcome(paypaltest.OutcomeDeclined)
	if _, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500); !errors.Is(err, ErrDeclined) {
		t.Fatalf("refused refund: expected ErrDeclined, got %v", err)
	}
	fake.SetRefundOutcome(paypaltest.OutcomeUnavailable)
	if _, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("refund while unavailable: expected ErrUnavailable, got %v", err)
	}
	if len(fake.Refunds()) != 0 {
		t.Fatalf("no refund expected yet")
	}

	fake.SetRefundOutcome(paypaltest.OutcomeCompleted)
	refund, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500)
	if err != nil || refund.Status != RefundStatusCompleted || !IsValidID(refund.ID) {
		t.Fatalf("refund: %+v, %v", refund, err)
	}
	refunds := fake.Refunds()
	if len(refunds) != 1 || refunds[0].RequestID != "refund-"+testRequestKey || refunds[0].Amount != "25.00" ||
		refunds[0].Currency != Currency {
		t.Fatalf("unexpected refunds at the fake: %+v", refunds)
	}
	repeated, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500)
	if err != nil || repeated.ID != refund.ID || len(fake.Refunds()) != 1 {
		t.Fatalf("repeated refund: %+v, %v", repeated, err)
	}
	if loaded, _ := client.GetCapture(ctx, capture.ID); loaded.Status != CaptureStatusRefunded {
		t.Fatalf("capture after refund: %+v", loaded)
	}
	if _, err := client.RefundCapture(ctx, capture.ID, otherTestRequestKey, 2500); !errors.Is(err, ErrRejected) {
		t.Fatalf("second refund: expected ErrRejected, got %v", err)
	}
}

// TestPendingRefund checks a refund PayPal has not finished yet.
func TestPendingRefund(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order := createApprovedOrder(t, client, fake, testRequestKey)
	capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
	if err != nil {
		t.Fatalf("CaptureOrder: %v", err)
	}
	if _, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2501); !errors.Is(err, ErrRejected) {
		t.Fatalf("refund above the capture: expected ErrRejected, got %v", err)
	}
	fake.SetRefundOutcome(paypaltest.OutcomePending)
	refund, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500)
	if err != nil || refund.Status != RefundStatusPending {
		t.Fatalf("expected PENDING, got %+v, %v", refund, err)
	}
}

// ---------- Orders and refunds for several people ----------

const thirdTestRequestKey = "2d8e4b3a-9f5c-4eaa-b143-7c6d5e4f3a21"

// TestCreateOrderForSeveralPeople checks orders over 3 x 25.00 and 10 x 1000.00 EUR.
func TestCreateOrderForSeveralPeople(t *testing.T) {
	for _, totalCents := range []int{3 * 2500, 10 * 100000} {
		client, fake := newTestClient(t)
		orderRequest := testOrderRequest(testRequestKey)
		orderRequest.AmountCents = totalCents
		order, err := client.CreateOrder(context.Background(), orderRequest)
		if err != nil {
			t.Fatalf("CreateOrder %d: %v", totalCents, err)
		}
		if !fake.Approve(order.ID) {
			t.Fatalf("approving failed")
		}
		capture, err := client.CaptureOrder(context.Background(), order.ID, testRequestKey)
		if err != nil || capture.AmountCents != totalCents {
			t.Fatalf("capture of %d: %+v, %v", totalCents, capture, err)
		}
	}
}

// TestPartialRefundsOfOneCapture checks several partial refunds, their idempotency, the
// limit by the capture amount and the final REFUNDED status.
func TestPartialRefundsOfOneCapture(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	orderRequest := testOrderRequest(testRequestKey)
	orderRequest.AmountCents = 7500
	order, err := client.CreateOrder(ctx, orderRequest)
	if err != nil || !fake.Approve(order.ID) {
		t.Fatalf("order: %v", err)
	}
	capture, err := client.CaptureOrder(ctx, order.ID, testRequestKey)
	if err != nil {
		t.Fatalf("CaptureOrder: %v", err)
	}

	// Two refunds with different keys succeed, the capture is partially refunded
	first, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500)
	if err != nil {
		t.Fatalf("first refund: %v", err)
	}
	if _, err := client.RefundCapture(ctx, capture.ID, otherTestRequestKey, 2500); err != nil {
		t.Fatalf("second refund: %v", err)
	}
	if loaded, _ := client.GetCapture(ctx, capture.ID); loaded.Status != "PARTIALLY_REFUNDED" {
		t.Fatalf("capture after two refunds: %+v", loaded)
	}

	// The same key again returns the same refund and refunds nothing twice
	repeated, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 2500)
	if err != nil || repeated.ID != first.ID || len(fake.Refunds()) != 2 || fake.RefundedCents(capture.ID) != 5000 {
		t.Fatalf("repeated refund: %+v, %v", repeated, err)
	}

	// A refund above the rest is refused and changes nothing
	if _, err := client.RefundCapture(ctx, capture.ID, thirdTestRequestKey, 2501); !errors.Is(err, ErrRejected) {
		t.Fatalf("too high refund: expected ErrRejected, got %v", err)
	}
	if fake.RefundedCents(capture.ID) != 5000 {
		t.Fatalf("refused refund must not count")
	}

	// The last share brings the capture to REFUNDED, a further refund fails
	if _, err := client.RefundCapture(ctx, capture.ID, thirdTestRequestKey, 2500); err != nil {
		t.Fatalf("last refund: %v", err)
	}
	if loaded, _ := client.GetCapture(ctx, capture.ID); loaded.Status != CaptureStatusRefunded {
		t.Fatalf("capture after all refunds: %+v", loaded)
	}
	if _, err := client.RefundCapture(ctx, capture.ID, "3e9f5c4b-a06d-4fbb-8254-8d7e6f5a4b32", 100); !errors.Is(err, ErrRejected) {
		t.Fatalf("refund of a refunded capture: expected ErrRejected, got %v", err)
	}
}

// TestRefundAmountLimit checks that the client refuses refunds above one entry fee.
func TestRefundAmountLimit(t *testing.T) {
	client, fake := newTestClient(t)
	if _, err := client.RefundCapture(context.Background(), "CAPTURE1", testRequestKey, 100001); err == nil {
		t.Fatalf("expected an error")
	}
	if fake.TokenRequestCount() != 0 {
		t.Fatalf("refused input must not reach PayPal")
	}
}

// ---------- Service ----------

// TestServiceClient checks that the service hands out one shared client only while ready.
func TestServiceClient(t *testing.T) {
	fake := paypaltest.NewServer()
	defer fake.Close()
	service := &Service{baseURL: fake.URL(), now: time.Now,
		settings: Settings{IsSandbox: true, ClientID: paypaltest.ClientID, ClientSecret: paypaltest.ClientSecret}}
	if _, err := service.Client(); !errors.Is(err, ErrNotConfigured) || service.IsReady() {
		t.Fatalf("switched off: expected ErrNotConfigured, got %v", err)
	}
	service.settings.IsEnabled = true
	first, err := service.Client()
	if err != nil || !service.IsReady() || !service.IsSandbox() {
		t.Fatalf("switched on: %v", err)
	}
	second, _ := service.Client()
	if first != second {
		t.Fatalf("expected the same client (shared token)")
	}
	if err := first.FetchToken(context.Background()); err != nil {
		t.Fatalf("FetchToken: %v", err)
	}

	// A client keeps the mode it was built with: a call that has begun must not mix up the two systems
	service.settings.IsSandbox, service.client = false, nil // like Update
	live, err := service.Client()
	if err != nil {
		t.Fatalf("mode switched to live: %v", err)
	}
	if live.IsSandbox() || !first.IsSandbox() {
		t.Fatalf("mode switched to live: new client sandbox %v, old client sandbox %v", live.IsSandbox(), first.IsSandbox())
	}

	service.settings.ClientSecret = ""
	service.isSecretUnreadable = true
	if _, err := service.Client(); !errors.Is(err, ErrSecretUnreadable) || !service.IsSecretUnreadable() {
		t.Fatalf("lost secret: expected ErrSecretUnreadable, got %v", err)
	}

	var nilService *Service
	if nilService.IsReady() || nilService.HasSecretKey() {
		t.Fatalf("nil service must not be ready")
	}
	if _, err := nilService.Client(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil service: expected ErrNotConfigured, got %v", err)
	}
}
