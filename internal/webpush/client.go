// The HTTP client that hands a message to a push service (RFC 8030): one POST per device with
// the encrypted body, the VAPID proof and the delivery hints (TTL, Urgency).

package webpush

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Limits of one request.
const (
	// requestTimeout limits one request to a push service – connecting, sending, answering.
	requestTimeout = 10 * time.Second
	// deviceHostTimeout is the shorter limit for a host that only the device names (see
	// endpointPolicy.isKnownHost): a run of the notifications ends with its slowest channel, so an invented host
	// that never answers must not cost much time.
	deviceHostTimeout = 3 * time.Second
	// maxResponseBytes limits how much of an answer is read; the answer is only used for the log.
	maxResponseBytes = 4096
)

// Urgency is the delivery hint of a message (RFC 8030 section 5.3): with "high" the push service
// wakes a phone that saves power, with "normal" it may wait until the phone is awake anyway.
type Urgency string

// The urgencies Respawn uses.
const (
	UrgencyNormal Urgency = "normal"
	UrgencyHigh   Urgency = "high"
)

// SendOptions are the delivery hints of a message.
type SendOptions struct {
	// TimeToLive is how long the push service keeps the message for a device that is offline
	// (header TTL, whole seconds, at least 1 s). After that it is dropped – a "next match" message
	// that arrives hours late would only mislead.
	TimeToLive time.Duration
	Urgency    Urgency
}

// newHTTPClient builds the client for push services: a time limit, and no redirects – a push
// service answers directly, and a redirect would be a way around the check of the endpoint.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// sendToDevice encrypts payload for the device and posts it to its endpoint. The result is nil when the
// push service accepted the message, otherwise one of the Err… sentinels (wrapped, with the
// status for the log):
//
//	201, 200, 202                 accepted
//	404, 410                      ErrSubscriptionGone – the device is gone for good
//	429, 5xx                      ErrTemporary – try again later
//	no answer, timeout            ErrConnection; ErrDeviceHostUnreachable for a host only the device names
//	413 and all other 4xx         ErrRejected – the message itself is refused
//
// The endpoint is checked first (policy), so a row from before a change of the rules never reaches
// a forbidden address. The endpoint is a secret of the device, so no error text carries it (the
// errors of net/http name the address, withoutAddress strips it).
func (s *Service) sendToDevice(ctx context.Context, subscription Subscription, payload []byte, options SendOptions) error {
	// 1. Only configured, and only to a push service
	settings := s.Current()
	if !settings.IsComplete() {
		return ErrNotConfigured
	}
	host, err := s.policy.check(subscription.Endpoint)
	if err != nil {
		return err
	}

	// 2. Keys of the device and the encrypted body
	browserKey, err := base64url.DecodeString(subscription.PublicKey)
	if err != nil {
		return fmt.Errorf("%w: device key", ErrInvalidSubscription)
	}
	authSecret, err := base64url.DecodeString(subscription.AuthSecret)
	if err != nil {
		return fmt.Errorf("%w: device secret", ErrInvalidSubscription)
	}
	body, err := encrypt(payload, browserKey, authSecret)
	if err != nil {
		return err
	}

	// 3. The proof of identity
	authorization, err := keyPair{PublicKey: settings.PublicKey, PrivateKey: settings.PrivateKey}.
		authorizationHeader(subscription.Endpoint, settings.Contact, s.now())
	if err != nil {
		return err
	}

	// 4. Post it; a host only the device names gets less time, and its failure stays its own
	unreachableError := ErrConnection
	if !s.policy.isKnownHost(host) {
		unreachableError = ErrDeviceHostUnreachable
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.deviceHostTimeout)
		defer cancel()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, subscription.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSubscription, withoutAddress(err))
	}
	request.Header.Set("Authorization", authorization)
	request.Header.Set("Content-Encoding", "aes128gcm")
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("TTL", strconv.Itoa(max(1, int(options.TimeToLive/time.Second))))
	if options.Urgency != "" {
		request.Header.Set("Urgency", string(options.Urgency))
	}
	response, err := s.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %v", unreachableError, withoutAddress(err))
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
	return classifyStatus(response.StatusCode, string(answer))
}

// withoutAddress returns the cause of an error of net/http without the address it names (a
// *url.Error prints the whole request address).
func withoutAddress(err error) error {
	var addressError *url.Error
	if errors.As(err, &addressError) {
		return addressError.Err
	}
	return err
}

// classifyStatus turns the status of the push service's answer into the result of send; the
// answer text goes into the error for the log and the last error (cut short already by maxResponseBytes).
func classifyStatus(status int, answer string) error {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusNotFound || status == http.StatusGone:
		return fmt.Errorf("%w (status %d)", ErrSubscriptionGone, status)
	case status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("%w (status %d)", ErrTemporary, status)
	}
	return fmt.Errorf("%w (status %d: %s)", ErrRejected, status, answer)
}
