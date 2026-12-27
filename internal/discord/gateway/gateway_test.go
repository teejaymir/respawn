package gateway

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"respawn/internal/discord/discordtest"
)

// IDs on the fake for the gateway tests.
const (
	testGuildID  = "710000000000000001"
	testMemberID = "750000000000000001"
	testRoleID   = "720000000000000001"
)

// recordingHandler writes every event as a line ("ready", "add:<user>:<roles>:<nick>" …).
// blockReady, if set, keeps OnReady waiting until it is closed (a slow handler).
type recordingHandler struct {
	mutex      sync.Mutex
	lines      []string
	blockReady chan struct{}
}

// record appends a line.
func (h *recordingHandler) record(line string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.lines = append(h.lines, line)
}

// recorded returns the lines so far.
func (h *recordingHandler) recorded() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return slices.Clone(h.lines)
}

// OnReady records "ready" (after blockReady is closed, if set).
func (h *recordingHandler) OnReady(ctx context.Context) {
	if h.blockReady != nil {
		select {
		case <-h.blockReady:
		case <-ctx.Done():
		}
	}
	h.record("ready")
}

// OnMemberAdd records the member.
func (h *recordingHandler) OnMemberAdd(_ context.Context, member Member) {
	h.record("add:" + memberLine(member))
}

// OnMemberUpdate records the member.
func (h *recordingHandler) OnMemberUpdate(_ context.Context, member Member) {
	h.record("update:" + memberLine(member))
}

// OnMemberRemove records guild and user.
func (h *recordingHandler) OnMemberRemove(_ context.Context, guildID, userID string) {
	h.record("remove:" + guildID + ":" + userID)
}

// memberLine describes a member for the record.
func memberLine(member Member) string {
	return fmt.Sprintf("%s:%s:%s:%s:%t:%s", member.GuildID, member.UserID, member.Username,
		strings.Join(member.RoleIDs, ","), member.IsBot, member.Nick)
}

// statusRecorder keeps the reported statuses.
type statusRecorder struct {
	mutex    sync.Mutex
	statuses []Status
}

// add records a status.
func (recorder *statusRecorder) add(status Status) {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	recorder.statuses = append(recorder.statuses, status)
}

// last returns the last status.
func (recorder *statusRecorder) last() Status {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()
	if len(recorder.statuses) == 0 {
		return Status{}
	}
	return recorder.statuses[len(recorder.statuses)-1]
}

// newTestFake starts a fake Discord with the members intent, a short heartbeat interval and
// one guild.
func newTestFake(t *testing.T) *discordtest.Server {
	t.Helper()
	fake := discordtest.NewServer()
	t.Cleanup(fake.Close)
	application := fake.Application()
	application.Flags = 1 << 15
	fake.SetApplication(application)
	fake.SetGatewayHeartbeatInterval(40 * time.Millisecond)
	fake.AddGuild(discordtest.Guild{ID: testGuildID, Name: "LAN"})
	return fake
}

// testOptions are fast options against the fake.
func testOptions(fake *discordtest.Server, handler Handler, statuses *statusRecorder) Options {
	return Options{
		Token: discordtest.DefaultBotToken,
		GatewayURL: func(context.Context) (string, error) {
			return "ws" + strings.TrimPrefix(fake.URL(), "http") + "/gateway", nil
		},
		Intents:               IntentGuilds | IntentGuildMembers,
		Handler:               handler,
		OnStatus:              statuses.add,
		Backoffs:              []time.Duration{10 * time.Millisecond},
		MinInvalidSessionWait: 5 * time.Millisecond,
		MaxInvalidSessionWait: 10 * time.Millisecond,
	}
}

// startRun starts Run in the background. stop cancels it and returns its error; finished is
// closed when Run has returned, result then gives its error.
func startRun(t *testing.T, options Options) (stop func() error, finished <-chan struct{}, result func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = Run(ctx, options)
	}()
	result = func() error {
		<-done
		return runErr
	}
	stop = func() error {
		cancel()
		select {
		case <-done:
			return runErr
		case <-time.After(5 * time.Second):
			return errors.New("run did not return")
		}
	}
	t.Cleanup(func() { _ = stop() })
	return stop, done, result
}

// waitFor polls condition until it holds or two seconds passed.
func waitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", description)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitConnected waits until the fake has a ready session and the status says connected.
func waitConnected(t *testing.T, fake *discordtest.Server, statuses *statusRecorder) {
	t.Helper()
	waitFor(t, "connected", func() bool { return fake.IsGatewayConnected() && statuses.last().State == StateConnected })
}

// TestRunDeliversEventsInOrder checks Hello, Identify, READY and the member events, and the
// clean end on cancel.
func TestRunDeliversEventsInOrder(t *testing.T) {
	fake := newTestFake(t)
	handler := &recordingHandler{}
	statuses := &statusRecorder{}
	stop, _, _ := startRun(t, testOptions(fake, handler, statuses))
	waitConnected(t, fake, statuses)

	fake.SendMemberAdd(testGuildID, discordtest.Member{UserID: testMemberID, Username: "anna"})
	fake.SendMemberUpdate(testGuildID, discordtest.Member{UserID: testMemberID, Username: "anna", RoleIDs: []string{testRoleID}, Nick: "Anna"})
	fake.SendMemberRemove(testGuildID, testMemberID)
	want := []string{
		"ready",
		"add:" + testGuildID + ":" + testMemberID + ":anna::false:",
		"update:" + testGuildID + ":" + testMemberID + ":anna:" + testRoleID + ":false:Anna",
		"remove:" + testGuildID + ":" + testMemberID,
	}
	waitFor(t, "four events", func() bool { return len(handler.recorded()) >= len(want) })
	if got := handler.recorded(); !slices.Equal(got, want) {
		t.Errorf("events = %q, want %q", got, want)
	}
	if fake.IdentifyCount() != 1 || fake.LastPresenceStatus() != "online" {
		t.Errorf("identify count %d, presence %q", fake.IdentifyCount(), fake.LastPresenceStatus())
	}

	if err := stop(); err != nil {
		t.Errorf("run after cancel = %v, want nil", err)
	}
	if state := statuses.last().State; state != StateStopped {
		t.Errorf("last state = %q, want stopped", state)
	}
	waitFor(t, "fake disconnected", func() bool { return !fake.IsGatewayConnected() })
}

// TestMissingHeartbeatAckResumes checks that a connection without ACKs is closed and resumed –
// with the same session, no second identify.
func TestMissingHeartbeatAckResumes(t *testing.T) {
	fake := newTestFake(t)
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, &recordingHandler{}, statuses))
	waitConnected(t, fake, statuses)

	fake.StopHeartbeatAcks(true)
	waitFor(t, "a resume", func() bool { return fake.ResumeCount() >= 1 })
	fake.StopHeartbeatAcks(false)
	waitConnected(t, fake, statuses)
	if count := fake.IdentifyCount(); count != 1 {
		t.Errorf("identify count = %d, want 1", count)
	}
}

// TestLostConnectionResumesAndReplays checks a connection closed by Discord with 4000: Run
// resumes and gets the event sent meanwhile exactly once.
func TestLostConnectionResumesAndReplays(t *testing.T) {
	fake := newTestFake(t)
	handler := &recordingHandler{}
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, handler, statuses))
	waitConnected(t, fake, statuses)

	fake.CloseGatewayConnections(4000)
	fake.SendMemberAdd(testGuildID, discordtest.Member{UserID: testMemberID, Username: "anna"})
	waitFor(t, "resumed with the event", func() bool { return fake.ResumeCount() == 1 && len(handler.recorded()) == 2 })
	waitConnected(t, fake, statuses)
	if got := handler.recorded(); got[1] != "add:"+testGuildID+":"+testMemberID+":anna::false:" {
		t.Errorf("events = %q", got)
	}
	if count := fake.IdentifyCount(); count != 1 {
		t.Errorf("identify count = %d, want 1", count)
	}
}

// TestReconnectRequestResumes checks op 7.
func TestReconnectRequestResumes(t *testing.T) {
	fake := newTestFake(t)
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, &recordingHandler{}, statuses))
	waitConnected(t, fake, statuses)

	fake.SendReconnect()
	waitFor(t, "a resume", func() bool { return fake.ResumeCount() == 1 })
	waitConnected(t, fake, statuses)
	if count := fake.IdentifyCount(); count != 1 {
		t.Errorf("identify count = %d, want 1", count)
	}
}

// TestInvalidSessionIdentifiesAgain checks op 9 with d=false: a fresh identify and READY again.
func TestInvalidSessionIdentifiesAgain(t *testing.T) {
	fake := newTestFake(t)
	handler := &recordingHandler{}
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, handler, statuses))
	waitConnected(t, fake, statuses)

	fake.SendInvalidSession(false)
	waitFor(t, "second ready", func() bool { return fake.IdentifyCount() == 2 && len(handler.recorded()) == 2 })
	if count := fake.ResumeCount(); count != 0 {
		t.Errorf("resume count = %d, want 0", count)
	}
}

// TestFatalCloseCodes checks that a wrong token (4004) and a missing members intent (4014)
// end Run with the code instead of reconnecting.
func TestFatalCloseCodes(t *testing.T) {
	cases := []struct {
		name     string
		prepare  func(fake *discordtest.Server, options *Options)
		wantCode int
	}{
		{name: "wrong token", wantCode: CloseAuthenticationFailed,
			prepare: func(_ *discordtest.Server, options *Options) { options.Token = "wrong-token" }},
		{name: "members intent off", wantCode: CloseDisallowedIntents,
			prepare: func(fake *discordtest.Server, _ *Options) {
				application := fake.Application()
				application.Flags = 0
				fake.SetApplication(application)
			}},
		{name: "gateway url says fatal", wantCode: CloseAuthenticationFailed,
			prepare: func(_ *discordtest.Server, options *Options) {
				options.GatewayURL = func(context.Context) (string, error) {
					return "", &FatalError{Code: CloseAuthenticationFailed}
				}
			}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := newTestFake(t)
			statuses := &statusRecorder{}
			options := testOptions(fake, &recordingHandler{}, statuses)
			testCase.prepare(fake, &options)
			_, finished, result := startRun(t, options)
			select {
			case <-finished:
				var fatalError *FatalError
				if err := result(); !errors.As(err, &fatalError) || fatalError.Code != testCase.wantCode {
					t.Fatalf("run = %v, want fatal code %d", result(), testCase.wantCode)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("run did not end")
			}
			if last := statuses.last(); last.State != StateStopped || last.CloseCode != testCase.wantCode {
				t.Errorf("last status = %+v", last)
			}
			if count := fake.IdentifyCount(); count > 1 {
				t.Errorf("identify count = %d, want at most 1 (no reconnect)", count)
			}
		})
	}
}

// retryLaterError is a gateway address error with a wait (like the session start limit).
type retryLaterError struct{}

// Error describes the error.
func (retryLaterError) Error() string { return "session start limit reached" }

// RetryAfter is the wait.
func (retryLaterError) RetryAfter() time.Duration { return time.Hour }

// TestGatewayURLErrorWaits checks that an address error with RetryAfter keeps Run waiting
// (status connecting) instead of retrying, and that cancel still ends it.
func TestGatewayURLErrorWaits(t *testing.T) {
	fake := newTestFake(t)
	statuses := &statusRecorder{}
	options := testOptions(fake, &recordingHandler{}, statuses)
	var attempts sync.Mutex
	attemptCount := 0
	options.GatewayURL = func(context.Context) (string, error) {
		attempts.Lock()
		defer attempts.Unlock()
		attemptCount++
		return "", retryLaterError{}
	}
	stop, _, _ := startRun(t, options)
	time.Sleep(50 * time.Millisecond)
	if err := stop(); err != nil {
		t.Errorf("run after cancel = %v, want nil", err)
	}
	attempts.Lock()
	defer attempts.Unlock()
	if attemptCount != 1 {
		t.Errorf("attempts = %d, want 1", attemptCount)
	}
}

// TestSlowHandlerKeepsHeartbeats checks that a handler stuck in OnReady does not stop the
// heartbeats: the fake keeps receiving them and nothing reconnects.
func TestSlowHandlerKeepsHeartbeats(t *testing.T) {
	fake := newTestFake(t)
	handler := &recordingHandler{blockReady: make(chan struct{})}
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, handler, statuses))
	waitConnected(t, fake, statuses)

	heartbeatsBefore := fake.HeartbeatCount()
	waitFor(t, "three more heartbeats", func() bool { return fake.HeartbeatCount() >= heartbeatsBefore+3 })
	if len(handler.recorded()) != 0 || fake.ResumeCount() != 0 || fake.IdentifyCount() != 1 {
		t.Errorf("events %q, resumes %d, identifies %d", handler.recorded(), fake.ResumeCount(), fake.IdentifyCount())
	}
	close(handler.blockReady)
	waitFor(t, "ready delivered", func() bool { return len(handler.recorded()) == 1 })
}

// TestWithAPIQuery checks the address check and the query.
func TestWithAPIQuery(t *testing.T) {
	if got, err := withAPIQuery("wss://gateway.discord.gg/?encoding=etf"); err != nil || got != "wss://gateway.discord.gg/?v=10&encoding=json" {
		t.Errorf("withAPIQuery = %q, %v", got, err)
	}
	for _, address := range []string{"https://gateway.discord.gg", "wss://", "::"} {
		if _, err := withAPIQuery(address); err == nil {
			t.Errorf("withAPIQuery(%q) accepted", address)
		}
	}
}

// TestUnreachableResumeAddressIdentifiesAnew checks that a resume address that stops answering
// is given up after maxResumeDialFailures dials: Run forgets the session, asks for a fresh
// address and identifies again instead of dialling the dead host forever.
func TestUnreachableResumeAddressIdentifiesAnew(t *testing.T) {
	// 1. A port nobody listens on any more
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddress := "ws://" + listener.Addr().String() + "/gateway"
	_ = listener.Close()

	// 2. Connected with a session whose resume address is the dead one
	fake := newTestFake(t)
	fake.SetResumeGatewayURL(deadAddress)
	statuses := &statusRecorder{}
	_, _, _ = startRun(t, testOptions(fake, &recordingHandler{}, statuses))
	waitConnected(t, fake, statuses)

	// 3. The connection drops: the resumes fail, then a fresh identify connects again
	fake.SetResumeGatewayURL("")
	fake.CloseGatewayConnections(4000)
	waitFor(t, "a second identify", func() bool { return fake.IdentifyCount() == 2 })
	waitConnected(t, fake, statuses)
	if count := fake.ResumeCount(); count != 0 {
		t.Errorf("resume count = %d, want 0 (the resume address never answered)", count)
	}
}
