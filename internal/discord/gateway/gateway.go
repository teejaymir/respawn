// Package gateway keeps one bot session with Discord's gateway (API v10): the websocket
// over which Discord pushes events to the bot and which makes the bot appear online.
//
// Protocol overview (https://discord.com/developers/docs/events/gateway):
//  1. The caller asks Discord for the gateway address (GET /gateway/bot, Options.GatewayURL);
//     Run connects to it with ?v=10&encoding=json, without compression.
//  2. Discord greets with Hello (op 10) and the heartbeat interval. Run sends the first
//     heartbeat (op 1 with the last sequence number, null before the first) after
//     interval × random(0..1), then one per interval. Discord acknowledges each (op 11); no
//     ACK by the time the next heartbeat is due means a dead ("zombie") connection: Run
//     closes it and resumes. A heartbeat request from Discord (op 1) is answered at once.
//  3. Identify (op 2: token, intents, presence "online") starts a new session; Discord answers
//     with the event READY (session_id, resume_gateway_url). Resume (op 6: token, session_id,
//     last sequence) continues a session on resume_gateway_url: Discord replays what was
//     missed and sends RESUMED. Discord allows only about 1000 identifies a day, so Run resumes
//     wherever it can.
//  4. Events (op 0, "dispatch") carry a sequence number s and a type t. Run hands
//     GUILD_MEMBER_ADD, GUILD_MEMBER_UPDATE and GUILD_MEMBER_REMOVE to the Handler and READY as
//     OnReady; everything else is ignored.
//  5. Reconnect (op 7): close and resume. Invalid Session (op 9): d=true resume, d=false
//     identify anew – after a random 1–5 s, as Discord asks.
//  6. Close codes of Discord: 4004 (token), 4010–4012 (shards, API version), 4013 and 4014
//     (intents invalid or not enabled in the developer portal) end Run with a *FatalError –
//     reconnecting cannot help. 4007 and 4009 need a fresh identify; anything else, and
//     network errors, resume after a backoff (1 s, 2 s, 5 s, 10 s, 30 s, 60 s with jitter,
//     reset by READY or RESUMED).
//
// Concurrency: per connection one goroutine reads (the one that called Run), one sends the
// heartbeats; writes are serialised. The handler runs on a separate worker goroutine fed by a
// buffered channel, so events keep their order and a slow handler never delays a heartbeat.
// If the buffer is full, the event is dropped with a warning – the caller's periodic full
// synchronisation repairs what was missed.
//
// Why an own implementation and no Discord library: the protocol part Respawn needs is small,
// the fake in internal/discord/discordtest can speak its server side completely (so every
// path is tested without the real Discord), and behaviour and logs stay in Respawn's hands.
// The package only uses github.com/coder/websocket and the standard library and knows
// neither the database nor the rest of Respawn – internal/discord runs it with the stored
// bot token and internal/discordsync handles the events. The token and the identify and
// resume payloads are never logged.
package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"
)

// Gateway intents: which events Discord sends. GUILD_MEMBERS is privileged – the Server
// Members Intent must be switched on for the application, otherwise Discord closes with 4014.
const (
	IntentGuilds       = 1 << 0
	IntentGuildMembers = 1 << 1
)

// Close codes of Discord's gateway that Run tells apart.
const (
	CloseAuthenticationFailed = 4004
	CloseInvalidSequence      = 4007
	CloseSessionTimedOut      = 4009
	CloseInvalidShard         = 4010
	CloseShardingRequired     = 4011
	CloseInvalidAPIVersion    = 4012
	CloseInvalidIntents       = 4013
	CloseDisallowedIntents    = 4014
)

// IsFatalCloseCode reports whether Discord closed with a code after which reconnecting cannot
// help (wrong token, sharding, API version, intents); Run then returns a *FatalError.
func IsFatalCloseCode(code int) bool {
	switch code {
	case CloseAuthenticationFailed, CloseInvalidShard, CloseShardingRequired, CloseInvalidAPIVersion,
		CloseInvalidIntents, CloseDisallowedIntents:
		return true
	}
	return false
}

// FatalError ends Run: Discord closed the connection with a code from IsFatalCloseCode (or
// Options.GatewayURL returned one, e.g. for a rejected token). Someone has to change the
// setup before a new Run makes sense.
type FatalError struct {
	Code int
}

// Error names the close code.
func (err *FatalError) Error() string {
	return fmt.Sprintf("discord gateway: closed with fatal code %d", err.Code)
}

// ---------- Events and handler ----------

// Member is a server member as the events GUILD_MEMBER_ADD and GUILD_MEMBER_UPDATE carry it.
// Snowflakes are strings; Nick "" means no server nickname.
type Member struct {
	GuildID  string
	UserID   string
	Username string
	IsBot    bool
	RoleIDs  []string // without @everyone
	Nick     string
}

// Handler receives the events of a session. The methods run one after another on a single
// worker goroutine, in the order Discord sent the events; ctx is the context of Run.
type Handler interface {
	// OnReady: a new session started (READY) – events may have been missed before.
	OnReady(ctx context.Context)
	// OnMemberAdd: someone joined a server (GUILD_MEMBER_ADD).
	OnMemberAdd(ctx context.Context, member Member)
	// OnMemberUpdate: roles, nickname or user of a member changed (GUILD_MEMBER_UPDATE).
	OnMemberUpdate(ctx context.Context, member Member)
	// OnMemberRemove: someone left a server or was kicked or banned (GUILD_MEMBER_REMOVE).
	OnMemberRemove(ctx context.Context, guildID, userID string)
}

// ---------- Status ----------

// The states of a gateway session (Status.State).
const (
	StateConnecting = "connecting" // connecting, or waiting to reconnect
	StateConnected  = "connected"  // READY or RESUMED received
	StateStopped    = "stopped"    // Run ended (shutdown or fatal close code)
)

// Status is reported through Options.OnStatus whenever the state changes.
type Status struct {
	State string
	// Since: connected – when READY or RESUMED arrived; connecting – when the connection was
	// lost (or the first attempt began); stopped – when Run ended.
	Since time.Time
	// CloseCode is the close code of the last connection (0 = none, e.g. a network error);
	// for StateStopped after a fatal close, the fatal code.
	CloseCode int
	// Detail says in English what happened – for logs only, never shown to users.
	Detail string
}

// ---------- Options ----------

// Defaults of the options and fixed limits.
const (
	defaultEventBufferSize       = 256
	defaultMinInvalidSessionWait = time.Second
	defaultMaxInvalidSessionWait = 5 * time.Second
	maxMessageBytes              = 8 << 20 // 8 MiB per message: a broken server must not fill the memory
	dialTimeout                  = 30 * time.Second
	helloTimeout                 = 30 * time.Second
	writeTimeout                 = 10 * time.Second
)

// defaultBackoffs are the waits before the 1st, 2nd … reconnect after failures; the last one
// repeats.
var defaultBackoffs = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second,
	30 * time.Second, time.Minute}

// Options configure Run. Token, GatewayURL and Handler are required; the rest has defaults.
type Options struct {
	// Token is the bot token (without "Bot "). Only sent in Identify and Resume, never logged.
	Token string
	// GatewayURL returns the address to connect to (ws:// or wss://, without query) – the
	// caller asks GET /gateway/bot. A *FatalError ends Run; an error with a method
	// RetryAfter() time.Duration makes Run wait at least that long (e.g. the daily limit of
	// new sessions is used up); other errors are retried with the backoff.
	GatewayURL func(ctx context.Context) (string, error)
	// Intents are the gateway intents (IntentGuilds | IntentGuildMembers).
	Intents int
	// Handler receives the events.
	Handler Handler
	// OnStatus (optional) is called from Run's goroutine whenever the state changes.
	OnStatus func(Status)
	// Log receives lowercase English messages; nil = discarded.
	Log *slog.Logger

	// Knobs for tests (zero = default).
	// Backoffs replace defaultBackoffs.
	Backoffs []time.Duration
	// MinInvalidSessionWait and MaxInvalidSessionWait bound the wait after Invalid Session.
	MinInvalidSessionWait time.Duration
	MaxInvalidSessionWait time.Duration
	// Random returns numbers in [0, 1) for the first heartbeat, the jitter and the wait after
	// Invalid Session; it must be safe for concurrent use.
	Random func() float64
	// EventBufferSize is the number of events waiting for the handler before new ones are dropped.
	EventBufferSize int
}

// withDefaults fills the unset options.
func (options Options) withDefaults() Options {
	if options.Log == nil {
		options.Log = slog.New(slog.DiscardHandler)
	}
	if len(options.Backoffs) == 0 {
		options.Backoffs = defaultBackoffs
	}
	if options.MinInvalidSessionWait <= 0 {
		options.MinInvalidSessionWait = defaultMinInvalidSessionWait
	}
	if options.MaxInvalidSessionWait < options.MinInvalidSessionWait {
		options.MaxInvalidSessionWait = max(defaultMaxInvalidSessionWait, options.MinInvalidSessionWait)
	}
	if options.Random == nil {
		options.Random = rand.Float64
	}
	if options.EventBufferSize <= 0 {
		options.EventBufferSize = defaultEventBufferSize
	}
	if options.OnStatus == nil {
		options.OnStatus = func(Status) {}
	}
	return options
}

// ---------- Run ----------

// Run keeps one bot session until ctx ends – then it closes the connection with 1000 (the
// bot goes offline) and returns nil – or until Discord closes with a fatal code, which it
// returns as *FatalError. Everything else (network errors, reconnect requests, invalid
// sessions) is handled inside by resuming or identifying anew. Handler calls still waiting
// when ctx ends are skipped; Run returns once the worker has stopped.
func Run(ctx context.Context, options Options) error {
	if options.Token == "" || options.GatewayURL == nil || options.Handler == nil {
		return errors.New("discord gateway: token, gateway url and handler are required")
	}
	session := newSession(options.withDefaults())

	// The worker delivers the events to the handler; it ends when the channel is closed,
	// which happens only after the last connection (the only sender) has ended
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		session.deliverEvents(ctx)
	}()
	defer func() {
		close(session.events)
		<-workerDone
	}()
	return session.run(ctx)
}

// action is what happens after a connection ended.
type action int

// The possible actions after a connection.
const (
	actionResume   action = iota // resume the session if there is one, else identify
	actionIdentify               // forget the session and identify anew
	actionStop                   // ctx ended: stop without error
	actionFatal                  // fatal close code: stop with *FatalError
)

// connectionEnd describes how a connection ended and what comes next.
type connectionEnd struct {
	action action
	// isFailure: the connection failed (network, close by Discord) – wait the backoff.
	isFailure bool
	// wait is a minimum wait before the next attempt (Invalid Session, session limit).
	wait      time.Duration
	closeCode int
	detail    string
}

// run is the reconnect loop of Run.
func (s *session) run(ctx context.Context) error {
	for {
		// 1. One connection, until it ends
		s.reportConnecting()
		end := s.connect(ctx)

		// 2. Stop?
		if ctx.Err() != nil || end.action == actionStop {
			s.report(Status{State: StateStopped, Since: time.Now(), Detail: "stopped"})
			return nil
		}
		if end.action == actionFatal {
			s.log.Warn("discord gateway closed with a fatal code", "close_code", end.closeCode, "detail", end.detail)
			s.report(Status{State: StateStopped, Since: time.Now(), CloseCode: end.closeCode, Detail: end.detail})
			return &FatalError{Code: end.closeCode}
		}

		// 3. Prepare the next attempt
		s.lastCloseCode, s.lastDetail = end.closeCode, end.detail
		if end.action == actionIdentify {
			s.forgetSession()
		}
		wait := end.wait
		if end.isFailure {
			wait = max(wait, s.nextBackoff())
		}
		s.log.Info("discord gateway reconnecting", "resume", s.canResume(), "close_code", end.closeCode,
			"detail", end.detail, "wait", wait)
		s.reportConnecting()
		if !sleep(ctx, wait) {
			s.report(Status{State: StateStopped, Since: time.Now(), Detail: "stopped"})
			return nil
		}
	}
}

// sleep waits for duration or until ctx ends; false if ctx ended.
func sleep(ctx context.Context, duration time.Duration) bool {
	if duration <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
