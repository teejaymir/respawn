package mail

// What SendTemplate, SendTemplateWithin and SendTestMail leave behind for Admin → E-Mail: which outcome is stored
// as the last error, and which is not because it says nothing about the mail server.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"respawn/internal/lasterror"
	"respawn/internal/mail/mailtest"
)

// earlierError is what the admin page shows before each case, so a cleared and an untouched value differ.
const earlierError = "earlier failure"

// newRecordingService builds a service without a database that sends to the fake. Like the database, its storage
// refuses to write once the context has ended.
func newRecordingService(fake *mailtest.Server) *Service {
	save := func(ctx context.Context, _ lasterror.LastError) error { return ctx.Err() }
	return &Service{now: time.Now, log: slog.New(slog.DiscardHandler), settings: fakeSettings(fake, EncryptionNone), sendTimeout: time.Hour,
		lastError: lasterror.NewTracker(lasterror.LastError{Message: earlierError, OccurredAt: time.Now()}, save)}
}

// sendingWays are the ways to send one mail right away; they share the rule what is recorded.
var sendingWays = map[string]func(ctx context.Context, service *Service) error{
	"SendTemplate": func(ctx context.Context, service *Service) error {
		return service.SendTemplate(ctx, testMessage.To, "test", nil)
	},
	"SendTemplateWithin": func(ctx context.Context, service *Service) error {
		return service.SendTemplateWithin(ctx, time.Hour, testMessage.To, "test", nil)
	},
	"SendTestMail": func(ctx context.Context, service *Service) error {
		return service.SendTestMail(ctx, testMessage.To)
	},
}

// sendAndAbort sends one mail and aborts the caller as soon as the fake hangs (reached, see
// mailtest.Server.HangAtCommand); it returns the error of the sending. A mail the fake has received is no sign that
// the client is done with it: the answer may still be on its way, and an abort then is a failed delivery.
func sendAndAbort(t *testing.T, service *Service, send func(ctx context.Context, service *Service) error, reached <-chan struct{}) error {
	t.Helper()
	ctx, abort := context.WithCancel(context.Background())
	defer abort()
	done := make(chan error, 1)
	go func() { done <- send(ctx, service) }()
	select {
	case <-reached:
		abort()
		return <-done
	case err := <-done:
		t.Fatalf("the sending ended before the fake was reached: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the fake was not reached")
	}
	return nil
}

// TestCallerGivesUp: whoever aborts a request must not cause an error everybody sees – but a mail the server
// has accepted counts as sent, even when the caller is gone by then.
func TestCallerGivesUp(t *testing.T) {
	for name, send := range sendingWays {
		// 1. Aborted while the server does not answer: not sent, nothing recorded
		fake := startFake(t, mailtest.Options{})
		service := newRecordingService(fake)
		if err := sendAndAbort(t, service, send, fake.HangAtCommand("MAIL")); !errors.Is(err, ErrTimeout) {
			t.Errorf("%s, aborted: want ErrTimeout, got %v", name, err)
		}
		if got := service.LastError().Message; got != earlierError {
			t.Errorf("%s, aborted: last error %q, want it unchanged", name, got)
		}

		// 2. Aborted after the server took the mail (it hangs at QUIT): sent, the earlier error is cleared
		fake.Reset()
		service = newRecordingService(fake)
		if err := sendAndAbort(t, service, send, fake.HangAtCommand("QUIT")); err != nil {
			t.Errorf("%s, aborted after acceptance: %v", name, err)
		}
		if got := service.LastError().Message; got != "" {
			t.Errorf("%s, aborted after acceptance: last error %q, want none", name, got)
		}
	}
}

// TestCallerDeadline: a deadline that passes is a failure of the mail server, also when the caller set it.
func TestCallerDeadline(t *testing.T) {
	for name, send := range sendingWays {
		fake := startFake(t, mailtest.Options{})
		fake.HangAtCommand("MAIL")
		service := newRecordingService(fake)
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := send(ctx, service)
		cancel()
		if !errors.Is(err, ErrTimeout) {
			t.Errorf("%s: want ErrTimeout, got %v", name, err)
		}
		if got := service.LastError().Message; !strings.HasPrefix(got, ErrTimeout.Error()) {
			t.Errorf("%s: last error %q, want the timeout", name, got)
		}
	}
}

// TestSendTimeouts: SendTemplate and SendTestMail wait as long as the service is set to, SendTemplateWithin as
// long as its caller says. The other limit is an hour each time, so the wrong one would not end the test.
func TestSendTimeouts(t *testing.T) {
	const short = 200 * time.Millisecond
	ways := map[string]struct {
		sendTimeout time.Duration
		send        func(ctx context.Context, service *Service) error
	}{
		"SendTemplate": {short, sendingWays["SendTemplate"]},
		"SendTestMail": {short, sendingWays["SendTestMail"]},
		"SendTemplateWithin": {time.Hour, func(ctx context.Context, service *Service) error {
			return service.SendTemplateWithin(ctx, short, testMessage.To, "test", nil)
		}},
	}
	for name, way := range ways {
		fake := startFake(t, mailtest.Options{})
		fake.HangAtCommand("MAIL")
		service := newRecordingService(fake)
		service.sendTimeout = way.sendTimeout
		startedAt := time.Now()
		if err := way.send(context.Background(), service); !errors.Is(err, ErrTimeout) {
			t.Errorf("%s: want ErrTimeout, got %v", name, err)
		}
		if elapsed := time.Since(startedAt); elapsed < short || elapsed > 5*time.Second {
			t.Errorf("%s: gave up after %v, want about %v", name, elapsed, short)
		}
		if got := service.LastError().Message; !strings.HasPrefix(got, ErrTimeout.Error()) {
			t.Errorf("%s: last error %q, want the timeout", name, got)
		}
	}
}

// TestSendTemplateBroken: a mail whose template cannot be filled in is ErrTemplate. The mail server is neither
// contacted nor blamed, and administrators read the same sentence as before.
func TestSendTemplateBroken(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	service := newRecordingService(fake)
	cases := map[string]struct {
		templateName string
		data         any
	}{
		"unknown template": {"does_not_exist", nil},
		"missing data":     {"password_reset", map[string]any{}},
	}
	for name, testCase := range cases {
		for wayName, err := range map[string]error{
			"SendTemplate":       service.SendTemplate(context.Background(), testMessage.To, testCase.templateName, testCase.data),
			"SendTemplateWithin": service.SendTemplateWithin(context.Background(), time.Second, testMessage.To, testCase.templateName, testCase.data),
		} {
			if !errors.Is(err, ErrTemplate) || IsPermanentFailure(err) {
				t.Errorf("%s, %s: want ErrTemplate, got %v", name, wayName, err)
			}
			if got, want := DescribeError(err), DescribeError(ErrDelivery); got != want {
				t.Errorf("%s, %s: text %q, want %q", name, wayName, got, want)
			}
		}
	}
	if len(fake.Messages()) != 0 {
		t.Error("a mail went out although its template is broken")
	}
	if got := service.LastError().Message; got != earlierError {
		t.Errorf("last error %q, want it unchanged", got)
	}
}

// TestSendTemplateRecords: a delivered mail clears the last error, a refused one replaces it.
func TestSendTemplateRecords(t *testing.T) {
	fake := startFake(t, mailtest.Options{})
	service := newRecordingService(fake)
	if err := service.SendTemplate(context.Background(), testMessage.To, "test", nil); err != nil {
		t.Fatal(err)
	}
	if len(fake.MessagesTo(testMessage.To)) != 1 || service.LastError().IsSet() {
		t.Errorf("%d mails, last error %q; want one mail and no error", len(fake.Messages()), service.LastError().Message)
	}
	fake.FailRecipient(testMessage.To)
	if err := service.SendTemplateWithin(context.Background(), time.Minute, testMessage.To, "test", nil); !errors.Is(err, ErrRecipientRejected) {
		t.Errorf("want ErrRecipientRejected, got %v", err)
	}
	if got := service.LastError().Message; !strings.Contains(got, "550") {
		t.Errorf("last error %q, want the answer of the server", got)
	}
}
