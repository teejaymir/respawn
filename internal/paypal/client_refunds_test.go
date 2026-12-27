package paypal

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"respawn/internal/paypal/paypaltest"
)

// captureTestOrder creates, approves and captures an order over 25.00 EUR and returns its capture.
func captureTestOrder(t *testing.T, client *Client, fake *paypaltest.Server) (Order, Capture) {
	t.Helper()
	order := createApprovedOrder(t, client, fake, testRequestKey)
	capture, err := client.CaptureOrder(context.Background(), order.ID, testRequestKey)
	if err != nil {
		t.Fatalf("CaptureOrder: %v", err)
	}
	return order, capture
}

// TestLookUpRefunds checks that refunds made by Respawn and by hand in the PayPal account are both listed with ID,
// status and amount, and the status of the capture that belongs to them.
func TestLookUpRefunds(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order, capture := captureTestOrder(t, client, fake)

	refunds, err := client.LookUpRefunds(ctx, order.ID, capture.ID)
	if err != nil || len(refunds.Refunds) != 0 || refunds.Capture.Status != CaptureStatusCompleted ||
		refunds.Capture.AmountCents != 2500 {
		t.Fatalf("nothing refunded: %+v, %v", refunds, err)
	}

	own, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 500)
	if err != nil {
		t.Fatalf("RefundCapture: %v", err)
	}
	outsideID := fake.RefundOutside(capture.ID, "12.50")
	refunds, err = client.LookUpRefunds(ctx, order.ID, capture.ID)
	if err != nil {
		t.Fatalf("LookUpRefunds: %v", err)
	}
	for _, want := range []ListedRefund{{own.ID, RefundStatusCompleted, 500}, {outsideID, RefundStatusCompleted, 1250}} {
		if !slices.Contains(refunds.Refunds, want) {
			t.Errorf("refund %+v is missing in %+v", want, refunds.Refunds)
		}
	}
	if len(refunds.Refunds) != 2 || refunds.Capture.Status != CaptureStatusPartiallyRefunded || refunds.Capture.AmountCents != 2500 {
		t.Errorf("a part refunded: %+v", refunds)
	}

	if fake.RefundOutside(capture.ID, "7.51") != "" {
		t.Error("the fake refunds more than the capture has")
	}
	fake.RefundOutside(capture.ID, "7.50")
	refunds, err = client.LookUpRefunds(ctx, order.ID, capture.ID)
	if err != nil || len(refunds.Refunds) != 3 || refunds.Capture.Status != CaptureStatusRefunded {
		t.Errorf("everything refunded: %+v, %v", refunds, err)
	}
}

// TestLookUpRefundsWithoutOrder checks the way out if PayPal has no usable answer about the order: only the status of
// the capture is known then.
func TestLookUpRefundsWithoutOrder(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	order, capture := captureTestOrder(t, client, fake)
	fake.RefundOutside(capture.ID, "10.00")
	isStatusOnly := func(refunds CaptureRefunds, err error) bool {
		return err == nil && len(refunds.Refunds) == 0 &&
			refunds.Capture.ID == capture.ID && refunds.Capture.Status == CaptureStatusPartiallyRefunded
	}

	if refunds, err := client.LookUpRefunds(ctx, "UNKNOWN", capture.ID); !isStatusOnly(refunds, err) {
		t.Errorf("order unknown: %+v, %v", refunds, err)
	}
	fake.SetOrderRejected(order.ID, true)
	if refunds, err := client.LookUpRefunds(ctx, order.ID, capture.ID); !isStatusOnly(refunds, err) {
		t.Errorf("order rejected: %+v, %v", refunds, err)
	}
	fake.SetOrderRejected(order.ID, false)
	fake.SetOrderUnavailable(order.ID, true)
	if refunds, err := client.LookUpRefunds(ctx, order.ID, capture.ID); !isStatusOnly(refunds, err) {
		t.Errorf("order unavailable: %+v, %v", refunds, err)
	}

	// The capture has no answer either
	fake.SetCaptureUnavailable(capture.ID, true)
	if _, err := client.LookUpRefunds(ctx, order.ID, capture.ID); !errors.Is(err, ErrUnavailable) {
		t.Errorf("both unavailable: expected ErrUnavailable, got %v", err)
	}
	if _, err := client.LookUpRefunds(ctx, "UNKNOWN", "UNKNOWN"); !errors.Is(err, ErrNotFound) {
		t.Errorf("both unknown: expected ErrNotFound, got %v", err)
	}
	if _, err := client.LookUpRefunds(ctx, "../x", capture.ID); !errors.Is(err, ErrInvalidID) {
		t.Errorf("invalid order: expected ErrInvalidID, got %v", err)
	}
}

// TestLookUpRefundsWrongCredentials checks that refused credentials are reported as such.
func TestLookUpRefundsWrongCredentials(t *testing.T) {
	client := NewClient(ClientOptions{BaseURL: newFakeURL(t), ClientID: paypaltest.ClientID, ClientSecret: "wrong"})
	if _, err := client.LookUpRefunds(context.Background(), "ORDER1", "CAPTURE1"); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("expected ErrAuthentication, got %v", err)
	}
}

// newFakeURL starts a fake PayPal and returns its address.
func newFakeURL(t *testing.T) string {
	t.Helper()
	fake := paypaltest.NewServer()
	t.Cleanup(fake.Close)
	return fake.URL()
}

// TestRefundsOf checks which orders are usable: A refund that cannot be read makes the whole list unusable, because left
// out it would look like money that is still there.
func TestRefundsOf(t *testing.T) {
	const captures = `"captures": [{"id": "CAPTURE1", "status": "PARTIALLY_REFUNDED", "amount": {"currency_code": "EUR", "value": "50.00"}}]`
	for name, testCase := range map[string]struct {
		payments string
		isUsable bool
	}{
		"no refunds":           {captures, true},
		"one refund":           {captures + `, "refunds": [{"id": "REFUND1", "status": "COMPLETED", "amount": {"currency_code": "EUR", "value": "20.00"}}]`, true},
		"unreadable amount":    {captures + `, "refunds": [{"id": "REFUND1", "status": "COMPLETED", "amount": {"currency_code": "EUR", "value": "x"}}]`, false},
		"amount missing":       {captures + `, "refunds": [{"id": "REFUND1", "status": "COMPLETED"}]`, false},
		"foreign currency":     {captures + `, "refunds": [{"id": "REFUND1", "status": "COMPLETED", "amount": {"currency_code": "USD", "value": "20.00"}}]`, false},
		"no refund id":         {captures + `, "refunds": [{"status": "COMPLETED", "amount": {"currency_code": "EUR", "value": "20.00"}}]`, false},
		"no capture":           {``, false},
		"another capture":      {`"captures": [{"id": "OTHER", "status": "COMPLETED", "amount": {"currency_code": "EUR", "value": "50.00"}}]`, false},
		"unreadable capture":   {`"captures": [{"id": "CAPTURE1", "status": "COMPLETED", "amount": {"currency_code": "EUR", "value": ""}}]`, false},
		"capture and no money": {`"captures": [{"id": "CAPTURE1", "status": "COMPLETED"}]`, false},
	} {
		var order orderJSON
		if err := json.Unmarshal([]byte(`{"purchase_units": [{"payments": {`+testCase.payments+`}}]}`), &order); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if refunds, isUsable := order.refundsOf("CAPTURE1"); isUsable != testCase.isUsable || (refunds.Capture.ID != "") != testCase.isUsable {
			t.Errorf("%s: usable %v, want %v (%+v)", name, isUsable, testCase.isUsable, refunds)
		}
	}
	if _, isUsable := (orderJSON{}).refundsOf("CAPTURE1"); isUsable {
		t.Error("an order without a purchase unit is usable")
	}
}

// TestFakeRefundAnswerLost checks the fake like the sandbox was measured: The refund whose answer got lost is made, and the
// same request again returns the same refund instead of a second one. A refund that fails later leaves the money there.
func TestFakeRefundAnswerLost(t *testing.T) {
	ctx := context.Background()
	client, fake := newTestClient(t)
	_, capture := captureTestOrder(t, client, fake)
	fake.SetRefundOutcome(paypaltest.OutcomeAnswerLost)
	if _, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 1000); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
	fake.SetRefundOutcome(paypaltest.OutcomeCompleted)
	made := fake.Refunds()
	repeated, err := client.RefundCapture(ctx, capture.ID, testRequestKey, 1000)
	if err != nil || len(made) != 1 || repeated.ID != made[0].ID || len(fake.Refunds()) != 1 {
		t.Fatalf("repeated: %+v, %v, refunds %+v", repeated, err, fake.Refunds())
	}

	if !fake.SetRefundStatus(repeated.ID, RefundStatusFailed) || fake.SetRefundStatus("UNKNOWN", RefundStatusFailed) {
		t.Fatal("SetRefundStatus changes the known refund only")
	}
	if loaded, _ := client.GetCapture(ctx, capture.ID); loaded.Status != CaptureStatusCompleted || fake.RefundedCents(capture.ID) != 0 {
		t.Fatalf("after the refund failed: %+v, refunded %d", loaded, fake.RefundedCents(capture.ID))
	}
}
