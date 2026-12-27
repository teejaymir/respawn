package discord

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"respawn/internal/discord/gateway"
)

// silentHandler ignores every gateway event.
type silentHandler struct{}

// OnReady does nothing.
func (silentHandler) OnReady(context.Context) {}

// OnMemberAdd does nothing.
func (silentHandler) OnMemberAdd(context.Context, gateway.Member) {}

// OnMemberUpdate does nothing.
func (silentHandler) OnMemberUpdate(context.Context, gateway.Member) {}

// OnMemberRemove does nothing.
func (silentHandler) OnMemberRemove(context.Context, string, string) {}

// replaceSettings plays a save: new settings in memory and the signal to the runner, like
// reload does (without the database).
func replaceSettings(service *Service, change func(settings *Settings)) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	change(&service.settings)
	close(service.settingsSignal)
	service.settingsSignal = make(chan struct{})
}

// waitUntil polls condition for up to two seconds.
func waitUntil(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", description)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// gatewayCheckState runs the gateway item of the checklist.
func gatewayCheckState(service *Service) Check {
	return service.checkGateway(service.Current())
}

// TestRunGateway checks the runner: it connects while the connection is enabled, keeps the
// session for unrelated changes, stops when switched off, reports a fatal close code and
// starts again once the intent is switched on.
func TestRunGateway(t *testing.T) {
	fake := newTestFake(t)
	application := fake.Application()
	application.Flags = ApplicationFlagGatewayGuildMembersLimited
	fake.SetApplication(application)
	service := newFakeService(t, fake)
	service.settings.IsEnabled, service.settings.ClientSecret = true, "secret"
	service.publicURL = func() string { return "https://lan.example.org" }

	ctx, cancel := context.WithCancel(context.Background())
	runnerDone := make(chan struct{})
	go func() {
		defer close(runnerDone)
		service.RunGateway(ctx, silentHandler{})
	}()
	defer func() {
		cancel()
		<-runnerDone
		if _, isRunning := service.GatewayStatus(); isRunning {
			t.Error("status kept after the runner ended")
		}
	}()

	// 1. Enabled: connected, the checklist says so
	waitUntil(t, "connected", func() bool { return gatewayCheckState(service).State == CheckOK && fake.IsGatewayConnected() })
	if since := gatewayCheckState(service).ConnectedSince; since.IsZero() {
		t.Error("connected without a time")
	}

	// 2. An unrelated change keeps the session
	replaceSettings(service, func(settings *Settings) { settings.AnnouncementChannelID = testChannelID })
	time.Sleep(50 * time.Millisecond)
	if count := fake.IdentifyCount(); count != 1 {
		t.Errorf("identify count after unrelated change = %d, want 1", count)
	}

	// 3. Switched off: disconnected, the item is skipped
	replaceSettings(service, func(settings *Settings) { settings.IsEnabled = false })
	waitUntil(t, "disconnected", func() bool { return !fake.IsGatewayConnected() })
	if state := gatewayCheckState(service).State; state != CheckSkipped {
		t.Errorf("switched off: state %q, want skipped", state)
	}

	// 4. Members intent missing: stopped with 4014
	application.Flags = 0
	fake.SetApplication(application)
	replaceSettings(service, func(settings *Settings) { settings.IsEnabled = true })
	waitUntil(t, "failed with 4014", func() bool {
		check := gatewayCheckState(service)
		return check.State == CheckFailed && check.CloseCode == gateway.CloseDisallowedIntents
	})

	// 5. Intent switched on through the service (like the button): connected again, without
	//    switching the connection off and on
	if err := service.EnableGuildMembersIntent(ctx, testActor); err != nil {
		t.Fatalf("EnableGuildMembersIntent: %v", err)
	}
	if fake.Application().Flags&ApplicationFlagGatewayGuildMembersLimited == 0 {
		t.Error("intent not switched on at the fake")
	}
	waitUntil(t, "connected again", func() bool { return gatewayCheckState(service).State == CheckOK && fake.IsGatewayConnected() })
}

// TestClientGatewayURL checks GET /gateway/bot and the rejected token.
func TestClientGatewayURL(t *testing.T) {
	fake := newTestFake(t)
	service := newFakeService(t, fake)
	client, err := service.Client()
	if err != nil {
		t.Fatal(err)
	}
	gatewayURL, err := client.GatewayURL(context.Background())
	if err != nil || !strings.HasPrefix(gatewayURL, "ws://") || !strings.HasSuffix(gatewayURL, "/gateway") {
		t.Errorf("GatewayURL = %q, %v", gatewayURL, err)
	}
	if _, err := newClient(fake.URL(), "wrong-token", service.httpClient).GatewayURL(context.Background()); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong token: %v, want ErrInvalidToken", err)
	}
	limitError := &SessionStartLimitError{ResetAfter: time.Minute}
	if !errors.Is(limitError, ErrRateLimited) || limitError.RetryAfter() != time.Minute {
		t.Errorf("session start limit error: %v", limitError)
	}
}
