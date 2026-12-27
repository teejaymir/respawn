package payments

import (
	"context"
	"testing"
	"time"

	"respawn/internal/paypal"
	"respawn/internal/paypal/paypaltest"
)

// lostOrderStage is a service with its own clock and an order that PayPal has but may refuse to show.
type lostOrderStage struct {
	fake    *paypaltest.Server
	client  *paypal.Client
	service *Service
	orderID string
	now     time.Time
}

// newLostOrderStage creates the stage; PayPal works.
func newLostOrderStage(t *testing.T) *lostOrderStage {
	t.Helper()
	stage := &lostOrderStage{fake: paypaltest.NewServer(), now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	t.Cleanup(stage.fake.Close)
	stage.client = paypal.NewClient(paypal.ClientOptions{BaseURL: stage.fake.URL(), ClientID: paypaltest.ClientID,
		ClientSecret: paypaltest.ClientSecret, IsSandbox: true})
	order, err := stage.client.CreateOrder(context.Background(), paypal.OrderRequest{
		RequestKey: "3f0c5f2e-6f0b-4a55-9a53-0d5a0c1d2e3f", EventID: 1, Description: "LAN", AmountCents: 1000, BrandName: "Respawn",
		ReturnURL: "https://respawn.example/return", CancelURL: "https://respawn.example/cancel"})
	if err != nil {
		t.Fatalf("creating the order: %v", err)
	}
	stage.orderID = order.ID
	stage.service = &Service{now: func() time.Time { return stage.now }, unshownOrders: newUnshownOrders()}
	return stage
}

// look asks PayPal for the order of a payment of this age like the ticker, and reports whether the order counts as lost.
func (stage *lostOrderStage) look(t *testing.T, age time.Duration) bool {
	t.Helper()
	payment := Payment{ID: 7, Status: StatusCreated, OrderID: stage.orderID, IsSandbox: true, CreatedAt: stage.now.Add(-age)}
	_, err := stage.service.lookUpOrder(context.Background(), stage.client, payment)
	return err != nil && stage.service.isOrderLost(context.Background(), stage.client, payment, err)
}

// lookHourly looks once an hour until the period is over, and returns after how long the order counted as lost (-1 = never).
func (stage *lostOrderStage) lookHourly(t *testing.T, age, period time.Duration) time.Duration {
	t.Helper()
	startedAt := stage.now
	for ; stage.now.Sub(startedAt) <= period; stage.now = stage.now.Add(time.Hour) {
		if stage.look(t, age) {
			return stage.now.Sub(startedAt)
		}
	}
	return -1
}

const day = 24 * time.Hour

// TestOrderLostAfterADay checks that an old order is lost only after PayPal has not shown it for a whole day.
func TestOrderLostAfterADay(t *testing.T) {
	stage := newLostOrderStage(t)
	stage.fake.SetOrderUnavailable(stage.orderID, true)
	if lostAfter := stage.lookHourly(t, 31*day, 3*day); lostAfter != day {
		t.Errorf("31 days old: lost after %v, want %v", lostAfter, day)
	}

	stage = newLostOrderStage(t)
	stage.fake.SetOrderUnavailable(stage.orderID, true)
	if lostAfter := stage.lookHourly(t, 29*day, 3*day); lostAfter != -1 {
		t.Errorf("29 days old: lost after %v, want never", lostAfter)
	}
}

// TestOrderLostStartsAnew checks what begins the day anew: PayPal shows the order, cannot be reached at all, or was
// not asked for some hours.
func TestOrderLostStartsAnew(t *testing.T) {
	testCases := []struct {
		description string
		interrupt   func(stage *lostOrderStage) // after 20 hours without the order
	}{
		{"PayPal shows the order once", func(stage *lostOrderStage) {
			stage.fake.SetOrderUnavailable(stage.orderID, false)
			stage.look(t, 31*day)
			stage.fake.SetOrderUnavailable(stage.orderID, true)
		}},
		{"PayPal is down as a whole", func(stage *lostOrderStage) {
			stage.fake.SetUnavailable(true)
			stage.look(t, 31*day)
			stage.fake.SetUnavailable(false)
		}},
		{"only the token endpoint refuses", func(stage *lostOrderStage) {
			stage.fake.SetTokenStatus(403)
			stage.look(t, 31*day)
			stage.fake.SetTokenStatus(0)
		}},
		{"nobody asked for a week", func(stage *lostOrderStage) { stage.now = stage.now.Add(7 * day) }},
	}
	for _, testCase := range testCases {
		stage := newLostOrderStage(t)
		stage.fake.SetOrderUnavailable(stage.orderID, true)
		if lostAfter := stage.lookHourly(t, 31*day, 20*time.Hour); lostAfter != -1 {
			t.Fatalf("%s: lost after %v already", testCase.description, lostAfter)
		}
		testCase.interrupt(stage)
		if lostAfter := stage.lookHourly(t, 31*day, 3*day); lostAfter != day {
			t.Errorf("%s: lost %v after that, want %v", testCase.description, lostAfter, day)
		}
	}
}

// TestOrderRefused checks that a refusal of PayPal counts after 72 hours without any waiting, but an error of the token
// endpoint is no refusal, however old the payment.
func TestOrderRefused(t *testing.T) {
	stage := newLostOrderStage(t)
	stage.fake.SetOrderRejected(stage.orderID, true)
	if stage.look(t, 71*time.Hour) || !stage.look(t, 73*time.Hour) {
		t.Errorf("refused order: want lost after 72 hours, not before")
	}
	stage.fake.SetTokenStatus(403)
	stage.client = paypal.NewClient(paypal.ClientOptions{BaseURL: stage.fake.URL(), ClientID: paypaltest.ClientID,
		ClientSecret: paypaltest.ClientSecret, IsSandbox: true}) // without a token
	if lostAfter := stage.lookHourly(t, 40*day, 3*day); lostAfter != -1 {
		t.Errorf("token refused: lost after %v, want never", lostAfter)
	}
}

// TestUnshownOrdersForgetGaps checks that the memory does not keep payments that nobody looks at any more.
func TestUnshownOrdersForgetGaps(t *testing.T) {
	orders, now := newUnshownOrders(), time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	orders.note(1, now)
	orders.note(2, now.Add(maxUnshownGap))
	if len(orders.periods) != 2 {
		t.Errorf("within the gap: %d periods, want 2", len(orders.periods))
	}
	orders.note(2, now.Add(maxUnshownGap+time.Minute))
	if _, isKept := orders.periods[1]; isKept || len(orders.periods) != 1 {
		t.Errorf("after the gap: %d periods, want only that of payment 2", len(orders.periods))
	}
}
