// The Discord REST client: one bot token, plain net/http, JSON in both directions. This file sends the
// requests and sorts the errors; the calls themselves are in client_application.go (bot, application,
// gateway address), client_guilds.go (server, channels, roles, members), client_linking.go (OAuth2),
// client_messages.go and client_server_card.go.
//
// Discord sends snowflakes and permission bitfields as JSON strings; they are decoded
// into strings (and the bitfields parsed with strconv.ParseUint), never into float64,
// which would lose digits.

package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"respawn/internal/buildinfo"
	"respawn/web"
)

// Limits and fixed values for every call to Discord.
const (
	apiPathPrefix         = "/api/v10" // API version 10, appended to the base URL
	requestTimeout        = 10 * time.Second
	maxResponseBytes      = 4 << 20 // 4 MiB: a misbehaving server must not fill the memory
	maxRateLimitWait      = 5 * time.Second
	maxErrorMessageLength = 200 // longest piece of Discord's error message kept for the log
	// userAgent follows Discord's required form "DiscordBot ($url, $versionNumber)".
	userAgent = "DiscordBot (" + buildinfo.SourceURL + ", 1.0)"
)

// Discord error codes the client tells apart from the HTTP status.
const (
	errorCodeUnknownChannel    = 10003
	errorCodeCannotMessageUser = 50007
)

// Client talks to Discord's REST API with one bot token. It holds no state besides its
// configuration, so the Service builds a new one whenever it needs one.
type Client struct {
	httpClient *http.Client
	apiBaseURL string // baseURL + "/api/v10"
	botToken   string // never logged, only sent in the Authorization header
}

// NewClient builds a client for baseURL (https://discord.com or the fake Discord of
// discordtest) with the default timeout. The app gets its clients from Service.Client; tests
// of other packages build one directly against the fake.
func NewClient(baseURL, botToken string) *Client {
	return newClient(baseURL, botToken, &http.Client{Timeout: requestTimeout})
}

// newClient builds a client for baseURL (https://discord.com or a fake in tests).
func newClient(baseURL, botToken string, httpClient *http.Client) *Client {
	return &Client{httpClient: httpClient, apiBaseURL: strings.TrimRight(baseURL, "/") + apiPathPrefix, botToken: botToken}
}

// APIError is a non-successful answer of Discord. Code and Message are Discord's own
// error code and text – for the log only, never shown to users. It wraps the matching
// sentinel error (ErrInvalidToken, ErrForbidden, ErrNotFound, ErrRateLimited, else
// ErrUnavailable), so callers test with errors.Is.
type APIError struct {
	Status  int
	Code    int
	Message string
	kind    error
}

// Error names status, Discord's code and message.
func (err *APIError) Error() string {
	return fmt.Sprintf("discord: api answered %d (code %d): %s", err.Status, err.Code, err.Message)
}

// Unwrap returns the sentinel error of the status.
func (err *APIError) Unwrap() error {
	return err.kind
}

// ErrorLogAttributes returns the log attributes of a failed Discord call: status and
// Discord's error code of an *APIError, and the error itself (with Discord's shortened
// message, or the transport error). Never a token – the client does not put one into errors.
func ErrorLogAttributes(err error) []any {
	var apiError *APIError
	if errors.As(err, &apiError) {
		return []any{"status", apiError.Status, "discord_code", apiError.Code, "error", err}
	}
	return []any{"error", err}
}

// newAPIError reads Discord's error body ({"code": …, "message": …}) and picks the sentinel
// error for the status.
func newAPIError(status int, body []byte) *APIError {
	var discordError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &discordError) // a body that is no JSON just leaves both empty
	apiError := &APIError{Status: status, Code: discordError.Code,
		Message: web.TruncateRunes(discordError.Message, maxErrorMessageLength)}
	switch {
	// Codes first: they say more than the status (50007 comes as 403 like any missing
	// permission, but means the member cannot get direct messages at all).
	case discordError.Code == errorCodeCannotMessageUser:
		apiError.kind = ErrCannotMessageUser
	case discordError.Code == errorCodeUnknownChannel:
		apiError.kind = ErrNotFound
	case status == http.StatusUnauthorized:
		apiError.kind = ErrInvalidToken
	case status == http.StatusForbidden:
		apiError.kind = ErrForbidden
	case status == http.StatusNotFound:
		apiError.kind = ErrNotFound
	case status == http.StatusTooManyRequests:
		apiError.kind = ErrRateLimited
	default:
		apiError.kind = ErrUnavailable
	}
	return apiError
}

// ---------- Sending ----------

// send performs one request built by newRequest and returns status and body. On 429 it
// waits retry_after and tries once more if that is at most maxRateLimitWait; otherwise the
// answer (429) goes back to the caller. Transport errors are ErrUnavailable without the
// request URL (it never contains secrets, but keeps the log short and uniform).
func (c *Client) send(ctx context.Context, newRequest func(ctx context.Context) (*http.Request, error)) (int, []byte, error) {
	for attempt := 1; ; attempt++ {
		status, body, err := c.sendOnce(ctx, newRequest)
		if err != nil || status != http.StatusTooManyRequests || attempt > 1 {
			return status, body, err
		}
		retryAfter := readRetryAfter(body)
		if retryAfter > maxRateLimitWait {
			return status, body, nil
		}
		timer := time.NewTimer(retryAfter)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, nil, fmt.Errorf("%w: %w", ErrUnavailable, ctx.Err())
		case <-timer.C:
		}
	}
}

// sendOnce performs a single request with the per-call timeout and reads at most
// maxResponseBytes of the answer.
func (c *Client) sendOnce(ctx context.Context, newRequest func(ctx context.Context) (*http.Request, error)) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	request, err := newRequest(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrUnavailable, unwrapURLError(err))
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: reading answer: %w", ErrUnavailable, err)
	}
	return response.StatusCode, body, nil
}

// readRetryAfter reads Discord's retry_after (seconds, may have decimals) from a 429 body.
// A missing or broken value counts as "too long", so the caller gives up instead of
// hammering Discord.
func readRetryAfter(body []byte) time.Duration {
	var rateLimit struct {
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &rateLimit) != nil || rateLimit.RetryAfter == nil || *rateLimit.RetryAfter < 0 {
		return maxRateLimitWait + time.Second
	}
	return time.Duration(*rateLimit.RetryAfter * float64(time.Second))
}

// call sends a request with the bot token to apiPath (already escaped by the caller).
// requestBody (if not nil) is sent as JSON, a successful answer is decoded into
// responseBody (if not nil). Non-2xx answers become an *APIError.
func (c *Client) call(ctx context.Context, method, apiPath string, requestBody, responseBody any) error {
	_, err := c.callWithAuthorization(ctx, "Bot "+c.botToken, method, apiPath, requestBody, responseBody)
	return err
}

// callWithAuthorization is call with any Authorization header ("Bot …" for the bot,
// "Bearer …" for a member's OAuth2 access token) and returns the status of a successful
// answer as well – some endpoints tell different outcomes apart by it (201 or 204).
func (c *Client) callWithAuthorization(ctx context.Context, authorization, method, apiPath string, requestBody, responseBody any) (int, error) {
	var encodedBody []byte
	if requestBody != nil {
		var err error
		if encodedBody, err = json.Marshal(requestBody); err != nil {
			return 0, err
		}
	}
	status, body, err := c.send(ctx, func(ctx context.Context) (*http.Request, error) {
		var bodyReader io.Reader
		if encodedBody != nil {
			bodyReader = bytes.NewReader(encodedBody) // fresh reader per attempt
		}
		request, err := http.NewRequestWithContext(ctx, method, c.apiBaseURL+apiPath, bodyReader)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Authorization", authorization)
		if encodedBody != nil {
			request.Header.Set("Content-Type", "application/json")
		}
		return request, nil
	})
	if err != nil {
		return 0, err
	}
	if status < 200 || status > 299 {
		return status, newAPIError(status, body)
	}
	if responseBody == nil || len(body) == 0 {
		return status, nil
	}
	if err := json.Unmarshal(body, responseBody); err != nil {
		return status, fmt.Errorf("%w: decoding answer of %s %s: %w", ErrUnavailable, method, apiPath, err)
	}
	return status, nil
}

// unwrapURLError removes the request URL from a transport error.
func unwrapURLError(err error) error {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return urlError.Err
	}
	return err
}
