// Package paypaltest is a fake PayPal for tests: an httptest server in the process with the
// parts of the REST API Respawn uses – the token endpoint, Orders v2 (create, get, capture),
// captures (get, refund) – plus the checkout page the payer approves on. It checks Basic auth
// and bearer tokens like PayPal, answers repeated write requests with the same
// PayPal-Request-Id with the first answer, and records everything, so tests can look at what
// Respawn sent.
//
// Tests steer it: Approve an order without the checkout page, choose what the next captures
// and refunds do (SetCaptureOutcome, SetRefundOutcome), finish a pending capture or one whose answer
// never arrived (FinishLateCapture), refund in the PayPal account behind Respawn's back (RefundOutside), make the
// whole API, one order or one capture unavailable, revoke tokens. Point
// config.PayPalBaseURL at URL(); the approval links then lead to this server, too.
//
// How PayPal reports refunds was measured in its sandbox on 2026-12-26: The order lists every refund under
// payments.refunds, also those made by hand in the PayPal account, each with its own ID, in no fixed order; without a
// refund the field is missing. The capture is COMPLETED, PARTIALLY_REFUNDED or REFUNDED and keeps its amount, the order
// stays COMPLETED. The same refund request again (same PayPal-Request-Id) answers 200 instead of 201 with the ID of the
// first refund, and no money moves.
//
// The package does not import internal/paypal, so the unit tests of paypal can use it.
package paypaltest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Credentials the fake accepts at its token endpoint.
const (
	ClientID     = "respawn-test-client"
	ClientSecret = "respawn-test-secret"
	// PayerID is what the checkout page appends to the return address (like PayPal's PayerID).
	PayerID = "TESTPAYER"
)

// tokenLifetimeSeconds is the expires_in of every token (like PayPal: nine hours).
const tokenLifetimeSeconds = 32400

// Outcome decides what captures or refunds do until it is changed again.
type Outcome string

// Outcomes of SetCaptureOutcome and SetRefundOutcome.
const (
	// OutcomeCompleted: the capture or refund is COMPLETED (the default).
	OutcomeCompleted Outcome = "completed"
	// OutcomePending: the capture or refund is PENDING (PayPal still holds the money).
	OutcomePending Outcome = "pending"
	// OutcomeAnswerLost (refunds only): the refund is made, but the answer is 503 – Respawn does not know that the money
	// went back. The same request again gets the answer.
	OutcomeAnswerLost Outcome = "answer_lost"
	// OutcomeDeclined: a capture comes back with status DECLINED (201); a refund is refused
	// with 422 TRANSACTION_REFUSED.
	OutcomeDeclined Outcome = "declined"
	// OutcomeInstrumentDeclined: a capture is refused with 422 INSTRUMENT_DECLINED, the order
	// stays approved. For refunds the same as OutcomeDeclined.
	OutcomeInstrumentDeclined Outcome = "instrument_declined"
	// OutcomeNotApproved: a capture is refused with 422 ORDER_NOT_APPROVED although the lookup says
	// APPROVED (the approval was withdrawn in between). Not for refunds.
	OutcomeNotApproved Outcome = "not_approved"
	// OutcomeUnavailable: 503, nothing changes (the request may be repeated). For Respawn this is the same
	// as a capture that runs into the timeout; FinishLateCapture carries it out afterwards.
	OutcomeUnavailable Outcome = "unavailable"
)

// Order is an order as the fake keeps it, with what Respawn sent when creating it.
type Order struct {
	ID                 string
	Status             string // PAYER_ACTION_REQUIRED, APPROVED, COMPLETED, VOIDED
	RequestID          string // PayPal-Request-Id of the creating request
	Intent             string
	ReferenceID        string
	CustomID           string
	Description        string
	Amount             string // e.g. "25.00"
	Currency           string
	HasInvoiceID       bool
	BrandName          string
	Locale             string
	ShippingPreference string
	UserAction         string
	ReturnURL          string
	CancelURL          string
	CaptureID          string // "" until captured
	LookupCount        int    // how often Respawn asked for the order
}

// Capture is the money of a captured order.
type Capture struct {
	ID        string
	OrderID   string
	Status    string // COMPLETED, PENDING, DECLINED, REFUNDED …
	Amount    string
	Currency  string
	RequestID string // PayPal-Request-Id of the capture request
}

// Refund is a refund of a capture.
type Refund struct {
	ID        string
	CaptureID string
	Status    string // COMPLETED, PENDING, FAILED, CANCELLED
	Amount    string
	Currency  string
	RequestID string // PayPal-Request-Id of the refund request, "" for a refund made in the PayPal account
}

// storedAnswer is the answer to a write request, repeated for the same PayPal-Request-Id.
type storedAnswer struct {
	status int
	body   []byte
}

// Server is the fake PayPal. All methods are safe for concurrent use.
type Server struct {
	httpServer *httptest.Server

	mutex             sync.Mutex
	tokens            map[string]bool
	tokenRequestCount int
	orders            map[string]*Order
	orderIDs          []string // in the order of creation
	captures          map[string]*Capture
	captureIDs        []string
	refunds           []*Refund
	answers           map[string]storedAnswer // path + request ID → first successful answer
	captureOutcome    Outcome
	refundOutcome     Outcome
	isUnavailable     bool
	tokenStatus       int             // status of the token endpoint instead of its regular answer; 0 = regular (SetTokenStatus)
	rejectedOrderIDs  map[string]bool // orders whose lookup and capture answer 400 (SetOrderRejected)
	unavailableOrders map[string]bool // order IDs whose lookup and capture answer 503 (SetOrderUnavailable)
	forgottenCaptures map[string]bool // captures whose lookup answers 404 (SetCaptureForgotten)
	// unavailableCaptures: capture IDs whose lookup answers 503 (SetCaptureUnavailable)
	unavailableCaptures map[string]bool
	// unansweredCaptures: order ID → PayPal-Request-Id of a capture that ended with OutcomeUnavailable
	// (FinishLateCapture)
	unansweredCaptures map[string]string
	capturedAmount     string // amount of the following captures; "" = the amount of the order
	checkoutBaseURL    string // "" = this server; tests set a foreign one
	nextNumber         int
}

// amountPattern is the form of an amount PayPal accepts from Respawn ("25.00").
var amountPattern = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{2}$`)

// NewServer starts the fake. Close it at the end of the test.
func NewServer() *Server {
	server := &Server{
		tokens: map[string]bool{}, orders: map[string]*Order{}, captures: map[string]*Capture{},
		answers: map[string]storedAnswer{}, rejectedOrderIDs: map[string]bool{}, unavailableOrders: map[string]bool{},
		forgottenCaptures: map[string]bool{}, unavailableCaptures: map[string]bool{}, unansweredCaptures: map[string]string{},
		captureOutcome: OutcomeCompleted, refundOutcome: OutcomeCompleted,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/oauth2/token", server.handleToken)
	mux.HandleFunc("POST /v2/checkout/orders", server.withToken(server.handleCreateOrder))
	mux.HandleFunc("GET /v2/checkout/orders/{id}", server.withToken(server.handleGetOrder))
	mux.HandleFunc("POST /v2/checkout/orders/{id}/capture", server.withToken(server.handleCaptureOrder))
	mux.HandleFunc("GET /v2/payments/captures/{id}", server.withToken(server.handleGetCapture))
	mux.HandleFunc("POST /v2/payments/captures/{id}/refund", server.withToken(server.handleRefundCapture))
	mux.HandleFunc("GET /checkoutnow", server.handleCheckoutPage)
	server.httpServer = httptest.NewServer(mux)
	return server
}

// URL is the base address to configure (config.PayPalBaseURL).
func (s *Server) URL() string {
	return s.httpServer.URL
}

// Close stops the server.
func (s *Server) Close() {
	s.httpServer.Close()
}

// ---------- Steering ----------

// Approve approves an order as if the payer had clicked "Jetzt bezahlen" – without the
// redirect of the checkout page. False if the order is unknown or no longer approvable.
func (s *Server) Approve(orderID string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	order := s.orders[orderID]
	if order == nil || (order.Status != "PAYER_ACTION_REQUIRED" && order.Status != "APPROVED") {
		return false
	}
	order.Status = "APPROVED"
	return true
}

// Void voids an order that was not captured (PayPal does that after a while). False if the
// order is unknown or already captured.
func (s *Server) Void(orderID string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	order := s.orders[orderID]
	if order == nil || order.Status == "COMPLETED" {
		return false
	}
	order.Status = "VOIDED"
	return true
}

// SetCaptureOutcome decides what the following captures do (default OutcomeCompleted).
func (s *Server) SetCaptureOutcome(outcome Outcome) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.captureOutcome = outcome
}

// SetRefundOutcome decides what the following refunds do (default OutcomeCompleted).
func (s *Server) SetRefundOutcome(outcome Outcome) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.refundOutcome = outcome
}

// CompletePendingCapture turns a PENDING capture into COMPLETED (PayPal released the money).
// False if the capture is unknown or not pending.
func (s *Server) CompletePendingCapture(captureID string) bool {
	return s.changeCaptureStatus(captureID, "PENDING", "COMPLETED")
}

// FinishLateCapture carries out a capture that ended with OutcomeUnavailable before: PayPal took the money
// (COMPLETED) although Respawn never got an answer, and the order is COMPLETED from now on. False if there
// was no such capture or the order has been captured or voided since.
func (s *Server) FinishLateCapture(orderID string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	requestID, isUnanswered := s.unansweredCaptures[orderID]
	order := s.orders[orderID]
	if !isUnanswered || order == nil || order.Status != "APPROVED" {
		return false
	}
	s.captureOrderLocked(order, "COMPLETED", requestID)
	return true
}

// SetCaptureStatus sets the status of a capture directly (e.g. DECLINED or REFUNDED for a
// pending one). False if the capture is unknown.
func (s *Server) SetCaptureStatus(captureID, status string) bool {
	return s.changeCaptureStatus(captureID, "", status)
}

// changeCaptureStatus sets the status of a capture if it currently has fromStatus ("" = any).
func (s *Server) changeCaptureStatus(captureID, fromStatus, toStatus string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	capture := s.captures[captureID]
	if capture == nil || (fromStatus != "" && capture.Status != fromStatus) {
		return false
	}
	capture.Status = toStatus
	return true
}

// RefundOutside refunds amount (e.g. "20.00") of a capture in the PayPal account, behind Respawn's back, and returns the
// ID of the refund; "" if the capture is unknown or does not hold that much money any more.
func (s *Server) RefundOutside(captureID, amount string) string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	capture := s.captures[captureID]
	amountCents, isAmount := parseCents(amount)
	if capture == nil || !isAmount || (capture.Status != "COMPLETED" && capture.Status != "PARTIALLY_REFUNDED") {
		return ""
	}
	if captureCents, _ := parseCents(capture.Amount); s.refundedCentsLocked(captureID)+amountCents > captureCents {
		return ""
	}
	return s.addRefundLocked(capture, "COMPLETED", amount, "").ID
}

// SetRefundStatus sets the status of a refund (e.g. FAILED) and the status of its capture that follows from it. False if
// the refund is unknown.
func (s *Server) SetRefundStatus(refundID, status string) bool {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for _, refund := range s.refunds {
		if refund.ID == refundID {
			refund.Status = status
			s.updateRefundedCaptureLocked(s.captures[refund.CaptureID])
			return true
		}
	}
	return false
}

// SetUnavailable makes the whole API (token endpoint included) answer 503 – or work again.
func (s *Server) SetUnavailable(isUnavailable bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.isUnavailable = isUnavailable
}

// SetTokenStatus makes the token endpoint answer with this status and no JSON, like a proxy or a firewall in between –
// or work again (0). Tokens that were issued before stay valid.
func (s *Server) SetTokenStatus(status int) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.tokenStatus = status
}

// SetOrderRejected makes lookups and captures of one order answer 400 INVALID_REQUEST for good
// (e.g. an order of another PayPal account after the credentials changed) – or work again.
func (s *Server) SetOrderRejected(orderID string, isRejected bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.rejectedOrderIDs[orderID] = isRejected
}

// SetOrderUnavailable makes lookups and captures of one order answer 503 while PayPal works for all
// others – or work again.
func (s *Server) SetOrderUnavailable(orderID string, isUnavailable bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.unavailableOrders[orderID] = isUnavailable
}

// writeOrderRejected answers like PayPal to a request about an order it refuses to handle.
func writeOrderRejected(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "PERMISSION_DENIED",
		"you do not have permission to access or perform operations on this resource.")
}

// SetCaptureForgotten makes lookups of one capture answer 404 RESOURCE_NOT_FOUND, as if PayPal had
// never heard of it – or work again.
func (s *Server) SetCaptureForgotten(captureID string, isForgotten bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.forgottenCaptures[captureID] = isForgotten
}

// SetCaptureUnavailable makes lookups of one capture answer 503 while PayPal works for all others – or
// work again.
func (s *Server) SetCaptureUnavailable(captureID string, isUnavailable bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.unavailableCaptures[captureID] = isUnavailable
}

// SetCapturedAmount makes the following captures take value (e.g. "15.00") instead of the amount of
// their order; "" = the amount of the order again.
func (s *Server) SetCapturedAmount(value string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.capturedAmount = value
}

// SetCheckoutBaseURL makes new orders carry an approval link on another address (to test
// that Respawn refuses foreign hosts); "" = this server again.
func (s *Server) SetCheckoutBaseURL(baseURL string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.checkoutBaseURL = baseURL
}

// ExpireTokens revokes all issued tokens: the next API call answers 401 and the client has
// to fetch a new one.
func (s *Server) ExpireTokens() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.tokens = map[string]bool{}
}

// ---------- Inspection ----------

// TokenRequestCount is the number of successful token requests so far.
func (s *Server) TokenRequestCount() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.tokenRequestCount
}

// Orders returns copies of all orders in the order of creation.
func (s *Server) Orders() []Order {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	orders := make([]Order, 0, len(s.orderIDs))
	for _, orderID := range s.orderIDs {
		orders = append(orders, *s.orders[orderID])
	}
	return orders
}

// Captures returns copies of all captures in the order they were made.
func (s *Server) Captures() []Capture {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	captures := make([]Capture, 0, len(s.captureIDs))
	for _, captureID := range s.captureIDs {
		captures = append(captures, *s.captures[captureID])
	}
	return captures
}

// CaptureCount is the number of captures made so far (whatever their status).
func (s *Server) CaptureCount() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return len(s.captureIDs)
}

// Refunds returns copies of all refunds in the order they were made.
func (s *Server) Refunds() []Refund {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	refunds := make([]Refund, 0, len(s.refunds))
	for _, refund := range s.refunds {
		refunds = append(refunds, *refund)
	}
	return refunds
}

// ---------- Answers ----------

// writeJSON writes value as JSON with status.
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// writeError writes an error body like PayPal's REST API. The messages are lower-case
// (PayPal capitalises them): capitalised phrases in Go strings count as UI text for
// scripts/check-language.
func writeError(w http.ResponseWriter, status int, name, issue, message string) {
	body := map[string]any{"name": name, "message": message, "debug_id": "fakedebug0001"}
	if issue != "" {
		body["details"] = []map[string]string{{"issue": issue, "description": message}}
	}
	writeJSON(w, status, body)
}

// writeUnavailable answers 503 like PayPal during an outage.
func writeUnavailable(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "", "service unavailable.")
}

// newID returns a fresh ID of PayPal's form (upper-case letters and digits) with prefix.
func (s *Server) newID(prefix string) string {
	s.nextNumber++
	return fmt.Sprintf("%s%013d", prefix, s.nextNumber)
}

// ---------- Token ----------

// handleToken (POST /v1/oauth2/token) issues a token for the right Basic auth and
// grant_type=client_credentials; otherwise 401 invalid_client like PayPal.
func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.isUnavailable {
		writeUnavailable(w)
		return
	}
	if s.tokenStatus != 0 {
		http.Error(w, "refused by the proxy", s.tokenStatus)
		return
	}
	clientID, clientSecret, hasBasicAuth := r.BasicAuth()
	if !hasBasicAuth || clientID != ClientID || clientSecret != ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client",
			"error_description": "client Authentication failed"})
		return
	}
	if r.PostFormValue("grant_type") != "client_credentials" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type",
			"error_description": "grant Type is NULL"})
		return
	}
	s.tokenRequestCount++
	token := fmt.Sprintf("A21AAFAKE%06d", s.tokenRequestCount)
	s.tokens[token] = true
	writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer",
		"expires_in": tokenLifetimeSeconds, "scope": "https://uri.paypal.com/services/payments/payment"})
}

// withToken guards an API route: 503 while unavailable, 401 without a valid bearer token,
// and for write requests the stored answer of an earlier request with the same
// PayPal-Request-Id. The mutex is held while next runs.
func (s *Server) withToken(next func(w http.ResponseWriter, r *http.Request) (int, any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mutex.Lock()
		defer s.mutex.Unlock()
		if s.isUnavailable {
			writeUnavailable(w)
			return
		}
		token, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !hasBearer || !s.tokens[token] {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token",
				"error_description": "token signature verification failed"})
			return
		}

		// Idempotency: only successful answers are kept, so a retry after a refusal (order not
		// approved yet, outage) runs again
		requestID := r.Header.Get("PayPal-Request-Id")
		answerKey := r.URL.Path + "|" + requestID
		if r.Method == http.MethodPost && requestID != "" {
			if stored, isStored := s.answers[answerKey]; isStored {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/refund") {
					stored.status = http.StatusOK
				}
				w.WriteHeader(stored.status)
				_, _ = w.Write(stored.body)
				return
			}
		}

		status, value := next(w, r)
		if value == nil {
			return // next wrote an error itself
		}
		body, err := json.Marshal(value)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "", err.Error())
			return
		}
		if r.Method == http.MethodPost && requestID != "" {
			s.answers[answerKey] = storedAnswer{status: status, body: body}
		}
		if s.refundOutcome == OutcomeAnswerLost && strings.HasSuffix(r.URL.Path, "/refund") {
			writeUnavailable(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}
}

// ---------- Orders ----------

// orderJSON renders an order like PayPal (with the approval link and, once captured, the capture and its refunds).
func (s *Server) orderJSON(order *Order) map[string]any {
	purchaseUnit := map[string]any{
		"reference_id": order.ReferenceID, "custom_id": order.CustomID, "description": order.Description,
		"amount": map[string]string{"currency_code": order.Currency, "value": order.Amount},
	}
	if capture := s.captures[order.CaptureID]; capture != nil {
		payments := map[string]any{"captures": []any{captureJSON(capture)}}
		if refunds := s.refundsJSONLocked(capture.ID); len(refunds) > 0 {
			payments["refunds"] = refunds
		}
		purchaseUnit["payments"] = payments
	}
	checkoutBaseURL := s.checkoutBaseURL
	if checkoutBaseURL == "" {
		checkoutBaseURL = s.httpServer.URL
	}
	return map[string]any{
		"id": order.ID, "intent": order.Intent, "status": order.Status,
		"purchase_units": []any{purchaseUnit},
		"links": []map[string]string{
			{"href": s.httpServer.URL + "/v2/checkout/orders/" + order.ID, "rel": "self", "method": "GET"},
			{"href": checkoutBaseURL + "/checkoutnow?token=" + order.ID, "rel": "payer-action", "method": "GET"},
		},
	}
}

// handleCreateOrder (POST /v2/checkout/orders) checks and records a new order and answers
// with status PAYER_ACTION_REQUIRED and the approval link.
func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request) (int, any) {
	var request struct {
		Intent        string `json:"intent"`
		PurchaseUnits []struct {
			ReferenceID string  `json:"reference_id"`
			CustomID    string  `json:"custom_id"`
			Description string  `json:"description"`
			InvoiceID   *string `json:"invoice_id"`
			Amount      struct {
				CurrencyCode string `json:"currency_code"`
				Value        string `json:"value"`
			} `json:"amount"`
		} `json:"purchase_units"`
		PaymentSource struct {
			PayPal struct {
				ExperienceContext struct {
					BrandName          string `json:"brand_name"`
					Locale             string `json:"locale"`
					ShippingPreference string `json:"shipping_preference"`
					UserAction         string `json:"user_action"`
					ReturnURL          string `json:"return_url"`
					CancelURL          string `json:"cancel_url"`
				} `json:"experience_context"`
			} `json:"paypal"`
		} `json:"payment_source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "MALFORMED_REQUEST_JSON", "request is not well-formed.")
		return 0, nil
	}
	experience := request.PaymentSource.PayPal.ExperienceContext
	switch {
	case request.Intent != "CAPTURE":
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "INVALID_PARAMETER_VALUE", "intent must be CAPTURE")
		return 0, nil
	case len(request.PurchaseUnits) != 1:
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "INVALID_ARRAY_LENGTH", "exactly one purchase unit")
		return 0, nil
	case request.PurchaseUnits[0].Amount.CurrencyCode == "" || !amountPattern.MatchString(request.PurchaseUnits[0].Amount.Value):
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "INVALID_PARAMETER_VALUE", "invalid amount")
		return 0, nil
	case experience.ReturnURL == "" || experience.CancelURL == "":
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "MISSING_REQUIRED_PARAMETER", "return_url and cancel_url")
		return 0, nil
	}
	purchaseUnit := request.PurchaseUnits[0]
	order := &Order{
		ID: s.newID("ORD"), Status: "PAYER_ACTION_REQUIRED", RequestID: r.Header.Get("PayPal-Request-Id"),
		Intent: request.Intent, ReferenceID: purchaseUnit.ReferenceID, CustomID: purchaseUnit.CustomID,
		Description: purchaseUnit.Description, Amount: purchaseUnit.Amount.Value,
		Currency: purchaseUnit.Amount.CurrencyCode, HasInvoiceID: purchaseUnit.InvoiceID != nil,
		BrandName: experience.BrandName, Locale: experience.Locale, ShippingPreference: experience.ShippingPreference,
		UserAction: experience.UserAction, ReturnURL: experience.ReturnURL, CancelURL: experience.CancelURL,
	}
	s.orders[order.ID] = order
	s.orderIDs = append(s.orderIDs, order.ID)
	return http.StatusOK, s.orderJSON(order)
}

// handleGetOrder (GET /v2/checkout/orders/{id}) shows an order; 404 RESOURCE_NOT_FOUND if unknown,
// 400 for an order set with SetOrderRejected, 503 for one set with SetOrderUnavailable.
func (s *Server) handleGetOrder(w http.ResponseWriter, r *http.Request) (int, any) {
	if s.rejectedOrderIDs[r.PathValue("id")] {
		writeOrderRejected(w)
		return 0, nil
	}
	order := s.orders[r.PathValue("id")]
	if order == nil {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "INVALID_RESOURCE_ID", "specified resource ID does not exist.")
		return 0, nil
	}
	order.LookupCount++
	if s.unavailableOrders[order.ID] {
		writeUnavailable(w)
		return 0, nil
	}
	return http.StatusOK, s.orderJSON(order)
}

// handleCaptureOrder (POST /v2/checkout/orders/{id}/capture) captures an approved order with
// the current capture outcome. 422 ORDER_ALREADY_CAPTURED or ORDER_NOT_APPROVED like PayPal, 400 for
// an order set with SetOrderRejected, 503 for one set with SetOrderUnavailable.
func (s *Server) handleCaptureOrder(w http.ResponseWriter, r *http.Request) (int, any) {
	order := s.orders[r.PathValue("id")]
	switch {
	case s.rejectedOrderIDs[r.PathValue("id")]:
		writeOrderRejected(w)
		return 0, nil
	case order == nil:
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "INVALID_RESOURCE_ID", "specified resource ID does not exist.")
		return 0, nil
	case s.unavailableOrders[order.ID]:
		writeUnavailable(w)
		return 0, nil
	case order.Status == "COMPLETED":
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "ORDER_ALREADY_CAPTURED",
			"order already captured.")
		return 0, nil
	case order.Status != "APPROVED":
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "ORDER_NOT_APPROVED",
			"payer has not yet approved the Order for payment.")
		return 0, nil
	}

	captureStatus, requestID := "COMPLETED", r.Header.Get("PayPal-Request-Id")
	switch s.captureOutcome {
	case OutcomeUnavailable:
		s.unansweredCaptures[order.ID] = requestID
		writeUnavailable(w)
		return 0, nil
	case OutcomeInstrumentDeclined:
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "INSTRUMENT_DECLINED",
			"the instrument presented was either declined by the processor or bank.")
		return 0, nil
	case OutcomeNotApproved:
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "ORDER_NOT_APPROVED",
			"payer has not yet approved the Order for payment.")
		return 0, nil
	case OutcomePending:
		captureStatus = "PENDING"
	case OutcomeDeclined:
		captureStatus = "DECLINED"
	}
	s.captureOrderLocked(order, captureStatus, requestID)
	return http.StatusCreated, s.orderJSON(order)
}

// captureOrderLocked records the capture of an order, which is COMPLETED from now on. The caller holds
// the mutex.
func (s *Server) captureOrderLocked(order *Order, captureStatus, requestID string) {
	capturedAmount := order.Amount
	if s.capturedAmount != "" {
		capturedAmount = s.capturedAmount
	}
	capture := &Capture{ID: s.newID("CAP"), OrderID: order.ID, Status: captureStatus, Amount: capturedAmount,
		Currency: order.Currency, RequestID: requestID}
	s.captures[capture.ID] = capture
	s.captureIDs = append(s.captureIDs, capture.ID)
	order.Status, order.CaptureID = "COMPLETED", capture.ID
}

// ---------- Checkout page ----------

// handleCheckoutPage (GET /checkoutnow?token=<order ID>) plays the payer: it approves the
// order and redirects (303) to its return_url with token and PayerID, like PayPal after
// "Jetzt bezahlen". Unknown or finished orders get 404.
func (s *Server) handleCheckoutPage(w http.ResponseWriter, r *http.Request) {
	s.mutex.Lock()
	order := s.orders[r.URL.Query().Get("token")]
	isApprovable := order != nil && (order.Status == "PAYER_ACTION_REQUIRED" || order.Status == "APPROVED")
	returnURL := ""
	if isApprovable {
		order.Status = "APPROVED"
		returnURL = order.ReturnURL
	}
	s.mutex.Unlock()
	if !isApprovable {
		http.NotFound(w, r)
		return
	}
	parsedReturnURL, err := url.Parse(returnURL)
	if err != nil {
		http.Error(w, "invalid return url", http.StatusBadRequest)
		return
	}
	query := parsedReturnURL.Query()
	query.Set("token", order.ID)
	query.Set("PayerID", PayerID)
	parsedReturnURL.RawQuery = query.Encode()
	http.Redirect(w, r, parsedReturnURL.String(), http.StatusSeeOther)
}

// ---------- Captures and refunds ----------

// captureJSON renders a capture like PayPal.
func captureJSON(capture *Capture) map[string]any {
	return map[string]any{"id": capture.ID, "status": capture.Status,
		"amount": map[string]string{"currency_code": capture.Currency, "value": capture.Amount}}
}

// handleGetCapture (GET /v2/payments/captures/{id}) shows a capture; 404 if unknown or set with
// SetCaptureForgotten, 503 if set with SetCaptureUnavailable.
func (s *Server) handleGetCapture(w http.ResponseWriter, r *http.Request) (int, any) {
	capture := s.captures[r.PathValue("id")]
	if capture != nil && s.unavailableCaptures[capture.ID] {
		writeUnavailable(w)
		return 0, nil
	}
	if capture == nil || s.forgottenCaptures[capture.ID] {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "INVALID_RESOURCE_ID", "specified resource ID does not exist.")
		return 0, nil
	}
	return http.StatusOK, captureJSON(capture)
}

// parseCents reads an amount of the form digits.two digits ("25.00") into cents.
func parseCents(value string) (int, bool) {
	whole, fraction, isSplit := strings.Cut(value, ".")
	wholeNumber, wholeErr := strconv.Atoi(whole)
	fractionNumber, fractionErr := strconv.Atoi(fraction)
	if !isSplit || wholeErr != nil || fractionErr != nil {
		return 0, false
	}
	return wholeNumber*100 + fractionNumber, true
}

// refundJSON renders a refund like PayPal.
func refundJSON(refund *Refund) map[string]any {
	return map[string]any{"id": refund.ID, "status": refund.Status,
		"amount": map[string]string{"currency_code": refund.Currency, "value": refund.Amount}}
}

// refundsJSONLocked renders all refunds of a capture, the latest first: PayPal's order is not fixed, so nobody may rely on
// the one in which they were made. The caller holds the mutex.
func (s *Server) refundsJSONLocked(captureID string) []any {
	var refunds []any
	for _, refund := range slices.Backward(s.refunds) {
		if refund.CaptureID == captureID {
			refunds = append(refunds, refundJSON(refund))
		}
	}
	return refunds
}

// addRefundLocked records a refund of a capture and sets the status of the capture. The caller holds the mutex.
func (s *Server) addRefundLocked(capture *Capture, status, amount, requestID string) *Refund {
	refund := &Refund{ID: s.newID("REF"), CaptureID: capture.ID, Status: status, Amount: amount, Currency: capture.Currency,
		RequestID: requestID}
	s.refunds = append(s.refunds, refund)
	s.updateRefundedCaptureLocked(capture)
	return refund
}

// updateRefundedCaptureLocked sets the status of a capture that follows from its completed refunds: COMPLETED,
// PARTIALLY_REFUNDED or, once they add up to the capture, REFUNDED. The caller holds the mutex.
func (s *Server) updateRefundedCaptureLocked(capture *Capture) {
	completedCents := 0
	for _, refund := range s.refunds {
		if refund.CaptureID == capture.ID && refund.Status == "COMPLETED" {
			cents, _ := parseCents(refund.Amount)
			completedCents += cents
		}
	}
	captureCents, _ := parseCents(capture.Amount)
	switch {
	case completedCents == 0:
		capture.Status = "COMPLETED"
	case completedCents < captureCents:
		capture.Status = "PARTIALLY_REFUNDED"
	default:
		capture.Status = "REFUNDED"
	}
}

// refundedCentsLocked sums the refunds of a capture that are completed or pending. The caller
// holds the mutex.
func (s *Server) refundedCentsLocked(captureID string) int {
	total := 0
	for _, refund := range s.refunds {
		if refund.CaptureID == captureID && (refund.Status == "COMPLETED" || refund.Status == "PENDING") {
			cents, _ := parseCents(refund.Amount)
			total += cents
		}
	}
	return total
}

// RefundedCents returns the sum of all refunds of a capture in cents (pending ones included).
func (s *Server) RefundedCents(captureID string) int {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.refundedCentsLocked(captureID)
}

// handleRefundCapture (POST /v2/payments/captures/{id}/refund) refunds a completed capture
// with the current refund outcome. Several partial refunds are allowed while the sum stays
// within the capture amount (else 422 REFUND_AMOUNT_EXCEEDED); the capture is
// PARTIALLY_REFUNDED until the completed refunds add up to it, then REFUNDED, and a further
// refund gets 422 CAPTURE_FULLY_REFUNDED like PayPal.
func (s *Server) handleRefundCapture(w http.ResponseWriter, r *http.Request) (int, any) {
	capture := s.captures[r.PathValue("id")]
	if capture == nil {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "INVALID_RESOURCE_ID", "specified resource ID does not exist.")
		return 0, nil
	}
	var request struct {
		Amount struct {
			CurrencyCode string `json:"currency_code"`
			Value        string `json:"value"`
		} `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !amountPattern.MatchString(request.Amount.Value) {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "INVALID_PARAMETER_VALUE", "invalid amount")
		return 0, nil
	}
	requestedCents, _ := parseCents(request.Amount.Value)
	captureCents, _ := parseCents(capture.Amount)
	switch {
	case capture.Status == "REFUNDED":
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "CAPTURE_FULLY_REFUNDED",
			"the capture has already been fully refunded.")
		return 0, nil
	case capture.Status != "COMPLETED" && capture.Status != "PARTIALLY_REFUNDED":
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "REFUND_NOT_ALLOWED",
			"the capture cannot be refunded.")
		return 0, nil
	case request.Amount.CurrencyCode != capture.Currency:
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "REFUND_CAPTURE_CURRENCY_MISMATCH",
			"refund must be in the currency of the capture.")
		return 0, nil
	case s.refundedCentsLocked(capture.ID)+requestedCents > captureCents:
		// Compared in cents; pending refunds count because PayPal has reserved that money
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "REFUND_AMOUNT_EXCEEDED",
			"the refund amount must be less than or equal to the capture amount.")
		return 0, nil
	}

	refundStatus := "COMPLETED"
	switch s.refundOutcome {
	case OutcomeUnavailable:
		writeUnavailable(w)
		return 0, nil
	case OutcomeDeclined, OutcomeInstrumentDeclined:
		writeError(w, http.StatusUnprocessableEntity, "UNPROCESSABLE_ENTITY", "TRANSACTION_REFUSED",
			"the request was refused.")
		return 0, nil
	case OutcomePending:
		refundStatus = "PENDING"
	}
	refund := s.addRefundLocked(capture, refundStatus, request.Amount.Value, r.Header.Get("PayPal-Request-Id"))
	return http.StatusCreated, refundJSON(refund)
}
