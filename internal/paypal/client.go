// The PayPal REST client: Orders API v2, captures and refunds, plain net/http with JSON in
// both directions. This file builds the client; the token and the sending are in client_requests.go,
// the calls in client_orders.go, the errors in client_errors.go.
//
// Every call needs an OAuth2 access token (client credentials). The client keeps it in
// memory until shortly before it expires and fetches a new one once when PayPal answers 401
// (the token may have been revoked). Client secret, token and the Authorization header are
// never logged and never part of an error text.
//
// Write calls carry a PayPal-Request-Id built from the payment's request key: PayPal answers
// a repeated request with the result of the first one, so retrying after a timeout never
// creates a second order, capture or refund.

package paypal

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Addresses of PayPal per mode. The API lives on api-m.…, the page the payer approves on
// (the "payer-action" link) on www.….
const (
	liveAPIBaseURL      = "https://api-m.paypal.com"
	sandboxAPIBaseURL   = "https://api-m.sandbox.paypal.com"
	liveCheckoutHost    = "www.paypal.com"
	sandboxCheckoutHost = "www.sandbox.paypal.com"
)

// Limits and fixed values for every call to PayPal.
const (
	requestTimeout   = 20 * time.Second
	maxResponseBytes = 1 << 20 // 1 MiB: a misbehaving server must not fill the memory
	userAgent        = "Respawn"
	// tokenRenewalMargin: a cached token is replaced this long before PayPal's expiry, so a
	// request never starts with a token that runs out on the way.
	tokenRenewalMargin = 5 * time.Minute
	// maxErrorMessageLength is the longest piece of PayPal's error message kept for the log.
	maxErrorMessageLength = 200
	// PayPal allows 127 characters for the description of a purchase unit and the brand name.
	maxDescriptionLength = 127
	maxBrandNameLength   = 127
	// maxOrderAmountCents is the highest order total the client sends: up to 10 people paying
	// one entry fee of at most 1000 EUR each in a single order.
	maxOrderAmountCents = 1000000
	// maxRefundAmountCents is the highest single refund: one share is at most one entry fee.
	maxRefundAmountCents = 100000
	// Currency is the only currency Respawn uses.
	Currency = "EUR"
)

// Status of an order (GET /v2/checkout/orders/{id}).
const (
	OrderStatusCreated             = "CREATED"
	OrderStatusPayerActionRequired = "PAYER_ACTION_REQUIRED"
	OrderStatusApproved            = "APPROVED"
	OrderStatusCompleted           = "COMPLETED"
	OrderStatusVoided              = "VOIDED"
)

// Relations of the approval link in the links of a new order.
const (
	payerActionLinkRelation         = "payer-action"
	payerActionLinkRelationFallback = "approve" // older answers name the link "approve"
)

// Status of a capture (the money of an order).
const (
	CaptureStatusCompleted = "COMPLETED"
	CaptureStatusPending   = "PENDING" // PayPal still holds the money (review, eCheck …)
	CaptureStatusDeclined  = "DECLINED"
	CaptureStatusFailed    = "FAILED"
	CaptureStatusRefunded  = "REFUNDED"
	// CaptureStatusPartiallyRefunded: a part of the money went back, PayPal still has the rest.
	CaptureStatusPartiallyRefunded = "PARTIALLY_REFUNDED"
)

// Status of a refund.
const (
	RefundStatusCompleted = "COMPLETED"
	RefundStatusPending   = "PENDING"
	RefundStatusFailed    = "FAILED"
	RefundStatusCancelled = "CANCELLED"
)

// idPattern is the form of order, capture and refund IDs (the database checks the same).
var idPattern = regexp.MustCompile(`^[A-Z0-9-]{1,50}$`)

// requestKeyPattern is a UUID as PostgreSQL writes it (event_payments.request_key).
var requestKeyPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsValidID reports whether id looks like an order, capture or refund ID of PayPal. The
// return route checks the token from the query string with it before any lookup.
func IsValidID(id string) bool {
	return idPattern.MatchString(id)
}

// ---------- Client ----------

// ClientOptions configures a client. BaseURL overrides the API address of the mode
// (config.PayPalBaseURL, only tests and the screenshot server set it); approval links must
// then point to the same host.
type ClientOptions struct {
	BaseURL      string
	IsSandbox    bool
	ClientID     string
	ClientSecret string
}

// Client talks to PayPal's REST API with one client ID and secret. It caches the access
// token; the Service keeps one client per set of settings and builds a new one when they change.
type Client struct {
	httpClient     *http.Client
	isSandbox      bool   // the PayPal system it talks to (IsSandbox)
	apiBaseURL     string // without trailing slash
	checkoutScheme string // scheme the approval link must have (https, or the fake's http)
	checkoutHost   string // host the approval link must have
	clientID       string
	clientSecret   string // never logged, only sent in the Basic auth header of the token request
	now            func() time.Time

	// tokenMutex serialises fetching the token, so parallel requests share one.
	tokenMutex     sync.Mutex
	accessToken    string
	tokenExpiresAt time.Time
}

// NewClient builds a client with the default timeout of 20 seconds.
func NewClient(options ClientOptions) *Client {
	client := &Client{
		httpClient:     &http.Client{Timeout: requestTimeout},
		isSandbox:      options.IsSandbox,
		apiBaseURL:     liveAPIBaseURL,
		checkoutScheme: "https",
		checkoutHost:   liveCheckoutHost,
		clientID:       options.ClientID,
		clientSecret:   options.ClientSecret,
		now:            time.Now,
	}
	if options.IsSandbox {
		client.apiBaseURL, client.checkoutHost = sandboxAPIBaseURL, sandboxCheckoutHost
	}
	if options.BaseURL != "" {
		client.apiBaseURL = strings.TrimRight(options.BaseURL, "/")
		if parsed, err := url.Parse(client.apiBaseURL); err == nil {
			client.checkoutScheme, client.checkoutHost = parsed.Scheme, parsed.Host
		}
	}
	return client
}

// IsSandbox reports whether the client talks to PayPal's sandbox. Whoever compares the mode of an order with it
// asks the client that makes the call and not Service.IsSandbox: an administrator may switch the mode while the
// call is still to come, and an order is unknown (404) to the other system.
func (c *Client) IsSandbox() bool {
	return c.isSandbox
}
