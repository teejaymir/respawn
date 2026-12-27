// One gateway session across connections: its state (session ID, resume address, sequence
// number), opening the next connection, and the worker that hands events to the handler. A single connection
// is in connection.go, the messages on it in connection_messages.go.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"respawn/internal/buildinfo"
)

// userAgent follows Discord's form "DiscordBot ($url, $versionNumber)", like the REST client.
const userAgent = "DiscordBot (" + buildinfo.SourceURL + ", 1.0)"

// noSequence marks "no sequence number yet" (sent as null).
const noSequence = -1

// maxResumeDialFailures is how often in a row the resume address may fail to answer before
// the session is given up. Discord may take the node behind resume_gateway_url away (or its
// host may stop resolving) while the general gateway still works; without this limit Run
// would dial the dead address forever and the bot would stay offline.
const maxResumeDialFailures = 3

// session is the state of one Run. Everything but sequence is only touched by Run's
// goroutine (the reader runs on it); sequence is also read by the heartbeat goroutine.
type session struct {
	options Options
	log     *slog.Logger
	events  chan event

	sessionID string
	resumeURL string
	sequence  atomic.Int64

	failureCount int // reconnects since the last READY or RESUMED, for the backoff
	// resumeDialFailures counts the failed dials of the resume address in a row (see
	// maxResumeDialFailures); a connection that answers, or a new session, starts it over.
	resumeDialFailures int
	isConnected        bool
	// disconnectedSince, lastCloseCode and lastDetail feed the "connecting" status.
	disconnectedSince time.Time
	lastCloseCode     int
	lastDetail        string
}

// newSession creates the state for Run; options already have their defaults.
func newSession(options Options) *session {
	s := &session{options: options, log: options.Log, events: make(chan event, options.EventBufferSize)}
	s.sequence.Store(noSequence)
	return s
}

// canResume reports whether there is a session to resume.
func (s *session) canResume() bool {
	return s.sessionID != "" && s.resumeURL != ""
}

// forgetSession drops session and sequence, so the next connection identifies anew.
func (s *session) forgetSession() {
	s.sessionID, s.resumeURL = "", ""
	s.sequence.Store(noSequence)
	s.resumeDialFailures = 0
}

// random returns a number in [0, 1) from the configured source.
func (s *session) random() float64 {
	return s.options.Random()
}

// nextBackoff returns the wait before the next reconnect after a failure: the configured step
// (the last one repeats) between half and all of it, so many clients do not reconnect in step.
func (s *session) nextBackoff() time.Duration {
	step := s.options.Backoffs[min(s.failureCount, len(s.options.Backoffs)-1)]
	s.failureCount++
	return step/2 + time.Duration(float64(step/2)*s.random())
}

// invalidSessionWait returns the random wait after Invalid Session (1–5 s by default).
func (s *session) invalidSessionWait() time.Duration {
	spread := s.options.MaxInvalidSessionWait - s.options.MinInvalidSessionWait
	return s.options.MinInvalidSessionWait + time.Duration(float64(spread)*s.random())
}

// report passes a status on.
func (s *session) report(status Status) {
	s.options.OnStatus(status)
}

// reportConnecting reports "connecting"; Since stays at the moment the connection was lost.
func (s *session) reportConnecting() {
	if s.isConnected || s.disconnectedSince.IsZero() {
		s.disconnectedSince = time.Now()
	}
	s.isConnected = false
	s.report(Status{State: StateConnecting, Since: s.disconnectedSince, CloseCode: s.lastCloseCode, Detail: s.lastDetail})
}

// markConnected records READY or RESUMED: the backoff starts over.
func (s *session) markConnected(isResumed bool) {
	s.failureCount, s.isConnected = 0, true
	s.lastCloseCode, s.lastDetail = 0, ""
	s.log.Info("discord gateway connected", "resumed", isResumed)
	s.report(Status{State: StateConnected, Since: time.Now()})
}

// ---------- Events for the worker ----------

// eventKind is the kind of an event for the handler.
type eventKind int

// The events the handler receives.
const (
	eventReady eventKind = iota
	eventMemberAdd
	eventMemberUpdate
	eventMemberRemove
)

// event is one queued handler call.
type event struct {
	kind   eventKind
	member Member // add and update; remove uses GuildID and UserID only
}

// enqueue hands an event to the worker without blocking the reader. A full buffer drops it:
// a stalled handler must not stop the heartbeats, and the full synchronisation repairs it.
func (s *session) enqueue(queued event) {
	select {
	case s.events <- queued:
	default:
		s.log.Warn("discord gateway event dropped, the handler is too slow", "kind", int(queued.kind))
	}
}

// deliverEvents is the worker: it calls the handler for every event, in order. Once ctx has
// ended, the remaining events are skipped.
func (s *session) deliverEvents(ctx context.Context) {
	handler := s.options.Handler
	for queued := range s.events {
		if ctx.Err() != nil {
			continue
		}
		switch queued.kind {
		case eventReady:
			handler.OnReady(ctx)
		case eventMemberAdd:
			handler.OnMemberAdd(ctx, queued.member)
		case eventMemberUpdate:
			handler.OnMemberUpdate(ctx, queued.member)
		case eventMemberRemove:
			handler.OnMemberRemove(ctx, queued.member.GuildID, queued.member.UserID)
		}
	}
}

// ---------- Connecting ----------

// connect opens one connection (to the resume address or a fresh one), runs it until it
// ends and says what comes next.
func (s *session) connect(ctx context.Context) connectionEnd {
	// 1. Address: resume address of the session, else a fresh one from the caller
	isResuming := s.canResume()
	address := s.resumeURL
	if !isResuming {
		var err error
		if address, err = s.options.GatewayURL(ctx); err != nil {
			return gatewayURLFailure(ctx, err)
		}
	}
	connectURL, err := withAPIQuery(address)
	if err != nil {
		// A broken resume address cannot get better; a fresh address is asked next time
		return connectionEnd{action: actionIdentify, isFailure: true, detail: err.Error()}
	}

	// 2. Dial. The connection outlives ctx on purpose: when ctx ends, the watcher in serve
	//    closes it with 1000. Only the handshake is bounded (timeout, or ctx ending).
	dialContext, cancelDial := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelDial()
	dialTimer := time.AfterFunc(dialTimeout, cancelDial)
	stopCancelOnShutdown := context.AfterFunc(ctx, cancelDial)
	conn, _, err := websocket.Dial(dialContext, connectURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"User-Agent": {userAgent}},
	})
	dialTimer.Stop()
	stopCancelOnShutdown()
	if err != nil {
		if ctx.Err() != nil {
			return connectionEnd{action: actionStop}
		}
		return s.dialFailure(isResuming, err)
	}
	conn.SetReadLimit(maxMessageBytes)
	if isResuming {
		s.resumeDialFailures = 0 // the resume address answers; whether Discord resumes is the next question
	}

	// 3. Run the connection
	connection := &connection{session: s, conn: conn, heartbeatNow: make(chan struct{}, 1)}
	return connection.serve(ctx, isResuming)
}

// dialFailure is the end of an attempt whose dial failed. A failed fresh address is tried
// again (a new one is asked for each time anyway); a resume address that failed
// maxResumeDialFailures times in a row is given up: the session is forgotten and the next
// attempt identifies with a fresh address from Options.GatewayURL.
func (s *session) dialFailure(isResuming bool, err error) connectionEnd {
	end := connectionEnd{action: actionResume, isFailure: true, detail: "dial: " + err.Error()}
	if !isResuming {
		return end
	}
	s.resumeDialFailures++
	if s.resumeDialFailures >= maxResumeDialFailures {
		s.log.Warn("discord gateway resume address unreachable, identifying anew", "attempts", s.resumeDialFailures)
		end.action = actionIdentify
	}
	return end
}

// gatewayURLFailure turns an error of Options.GatewayURL into the end of the attempt.
func gatewayURLFailure(ctx context.Context, err error) connectionEnd {
	if ctx.Err() != nil {
		return connectionEnd{action: actionStop}
	}
	var fatalError *FatalError
	if errors.As(err, &fatalError) {
		return connectionEnd{action: actionFatal, closeCode: fatalError.Code, detail: "gateway address: " + err.Error()}
	}
	end := connectionEnd{action: actionIdentify, isFailure: true, detail: "gateway address: " + err.Error()}
	var retryLater interface{ RetryAfter() time.Duration }
	if errors.As(err, &retryLater) {
		end.wait = retryLater.RetryAfter()
	}
	return end
}

// withAPIQuery checks a gateway address (ws:// or wss:// with a host) and sets the query
// ?v=10&encoding=json. Any query Discord added is replaced – the version is Respawn's choice.
func withAPIQuery(address string) (string, error) {
	parsed, err := url.Parse(address)
	if err != nil || (parsed.Scheme != "wss" && parsed.Scheme != "ws") || parsed.Host == "" {
		return "", fmt.Errorf("invalid gateway address %q", address)
	}
	parsed.RawQuery = "v=10&encoding=json"
	parsed.Fragment = ""
	return parsed.String(), nil
}
