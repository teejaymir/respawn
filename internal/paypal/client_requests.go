// Sending requests to PayPal: the access token and the calls with it.

package paypal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---------- Token ----------

// FetchToken fetches a new access token and keeps it – the connection test under Admin →
// PayPal. ErrAuthentication if PayPal refuses client ID or secret.
func (c *Client) FetchToken(ctx context.Context) error {
	c.tokenMutex.Lock()
	defer c.tokenMutex.Unlock()
	c.accessToken = ""
	_, err := c.lockedToken(ctx)
	return err
}

// token returns the cached access token or fetches a new one.
func (c *Client) token(ctx context.Context) (string, error) {
	c.tokenMutex.Lock()
	defer c.tokenMutex.Unlock()
	return c.lockedToken(ctx)
}

// lockedToken is token with tokenMutex already held.
func (c *Client) lockedToken(ctx context.Context) (string, error) {
	if c.accessToken != "" && c.now().Before(c.tokenExpiresAt) {
		return c.accessToken, nil
	}
	if c.clientID == "" || c.clientSecret == "" {
		return "", ErrNotConfigured
	}

	// 1. POST /v1/oauth2/token with Basic auth and grant_type=client_credentials
	newRequest := func(ctx context.Context) (*http.Request, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBaseURL+"/v1/oauth2/token",
			strings.NewReader(url.Values{"grant_type": {"client_credentials"}}.Encode()))
		if err != nil {
			return nil, err
		}
		request.SetBasicAuth(c.clientID, c.clientSecret)
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", userAgent)
		return request, nil
	}
	status, body, err := c.send(ctx, newRequest)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", newTokenError(status, body)
	}

	// 2. Keep it until shortly before it runs out (half its lifetime if that is shorter)
	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"` // seconds
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.AccessToken == "" {
		return "", fmt.Errorf("%w: unreadable token answer", ErrUnavailable)
	}
	lifetime := time.Duration(answer.ExpiresIn) * time.Second
	keepFor := lifetime - tokenRenewalMargin
	if keepFor < lifetime/2 {
		keepFor = lifetime / 2
	}
	c.accessToken, c.tokenExpiresAt = answer.AccessToken, c.now().Add(keepFor)
	return c.accessToken, nil
}

// forgetToken drops the cached token after PayPal refused it – but only if no other request
// has replaced it in the meantime.
func (c *Client) forgetToken(refusedToken string) {
	c.tokenMutex.Lock()
	defer c.tokenMutex.Unlock()
	if c.accessToken == refusedToken {
		c.accessToken = ""
	}
}

// ---------- Sending ----------

// send performs one request built by newRequest and returns status and body (at most 1 MiB).
// Transport errors (DNS, refused, timeout) are ErrUnavailable.
func (c *Client) send(ctx context.Context, newRequest func(ctx context.Context) (*http.Request, error)) (int, []byte, error) {
	request, err := newRequest(ctx)
	if err != nil {
		return 0, nil, err
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: reading the answer: %w", ErrUnavailable, err)
	}
	if len(body) > maxResponseBytes {
		return 0, nil, fmt.Errorf("%w: answer larger than %d bytes", ErrUnavailable, maxResponseBytes)
	}
	return response.StatusCode, body, nil
}

// callAPI sends a JSON request to the REST API with the access token and decodes a 2xx
// answer into answer (nil = ignore the body). requestID becomes the PayPal-Request-Id ("" =
// none, for reads). On 401 the token is fetched anew and the request repeated once; a
// second 401 is ErrAuthentication.
func (c *Client) callAPI(ctx context.Context, method, path, requestID string, requestBody, answer any) error {
	// 1. Encode the body once; every attempt sends the same bytes
	var encodedBody []byte
	if requestBody != nil {
		var err error
		if encodedBody, err = json.Marshal(requestBody); err != nil {
			return err
		}
	}

	// 2. Send, with one fresh token after a 401
	var status int
	var body []byte
	for attempt := 1; attempt <= 2; attempt++ {
		accessToken, err := c.token(ctx)
		if err != nil {
			return err
		}
		newRequest := func(ctx context.Context) (*http.Request, error) {
			var bodyReader io.Reader
			if encodedBody != nil {
				bodyReader = bytes.NewReader(encodedBody)
			}
			request, err := http.NewRequestWithContext(ctx, method, c.apiBaseURL+path, bodyReader)
			if err != nil {
				return nil, err
			}
			request.Header.Set("Authorization", "Bearer "+accessToken)
			request.Header.Set("Accept", "application/json")
			request.Header.Set("User-Agent", userAgent)
			if encodedBody != nil {
				request.Header.Set("Content-Type", "application/json")
				// The full order in the answer: with "minimal" the capture details may be missing
				request.Header.Set("Prefer", "return=representation")
			}
			if requestID != "" {
				request.Header.Set("PayPal-Request-Id", requestID)
			}
			return request, nil
		}
		if status, body, err = c.send(ctx, newRequest); err != nil {
			return err
		}
		if status != http.StatusUnauthorized {
			break
		}
		c.forgetToken(accessToken)
	}

	// 3. Decode
	if status < 200 || status > 299 {
		return newAPIError(status, body)
	}
	if answer == nil {
		return nil
	}
	if err := json.Unmarshal(body, answer); err != nil {
		return fmt.Errorf("%w: unreadable answer to %s %s: %w", ErrUnavailable, method, path, err)
	}
	return nil
}
