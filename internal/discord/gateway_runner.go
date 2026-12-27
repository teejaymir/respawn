// The gateway runner: keeps the bot's gateway session (package internal/discord/gateway)
// running while the connection is enabled, restarts it when the settings it depends on
// change and remembers its status for the checklist of Admin → Discord.

package discord

import (
	"context"
	"errors"

	"respawn/internal/discord/gateway"
)

// gatewayIntents are the events the bot asks for: servers and their members (the latter
// needs the Server Members Intent).
const gatewayIntents = gateway.IntentGuilds | gateway.IntentGuildMembers

// RunGateway runs the gateway until ctx ends (cmd/server starts it as a goroutine, the
// integration tests start it themselves). While the connection is enabled and complete it
// keeps a session with the stored bot token and passes the events to handler
// (internal/discordsync). A save under Admin → Discord wakes it: switched off or a new token
// ends the session (closed with 1000, the bot goes offline) and starts over with the new
// settings; other changes (channel, nickname switch) keep the session. A fatal close code
// (wrong token, intent not enabled) leaves the status "stopped" until the next save.
func (s *Service) RunGateway(ctx context.Context, handler gateway.Handler) {
	defer s.clearGatewayStatus()
	for {
		// 1. The signal is taken before the settings are read, so no save is missed
		changed := s.settingsChangedSignal()
		settings := s.Current()
		if !settings.IsUsable() {
			s.clearGatewayStatus()
			if !waitForSignal(ctx, changed) {
				return
			}
			continue
		}

		// 2. One session with the current token, until something ends it
		if !s.runGatewaySession(ctx, settings.BotToken, changed, handler) {
			return
		}
	}
}

// runGatewaySession runs one gateway session with botToken until it has to start over
// (true: switched off, new token, or a save after a fatal close code) or ctx ends (false).
// changed is the signal taken before the settings were read.
func (s *Service) runGatewaySession(ctx context.Context, botToken string, changed <-chan struct{}, handler gateway.Handler) bool {
	sessionContext, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	finished := make(chan error, 1)
	go func() { finished <- gateway.Run(sessionContext, s.gatewayOptions(botToken, handler)) }()
	for {
		select {
		case <-ctx.Done():
			<-finished
			return false
		case <-changed:
			// Only what the connection depends on restarts it: on/off and the token
			changed = s.settingsChangedSignal()
			current := s.Current()
			if current.IsUsable() && current.BotToken == botToken {
				continue
			}
			cancelSession()
			<-finished
			return true
		case err := <-finished:
			// Run only returns by itself on a fatal close code (logged there): wait for the
			// next save, the status stays "stopped" until then
			var fatalError *gateway.FatalError
			if err != nil && !errors.As(err, &fatalError) {
				s.log.Warn("discord gateway ended", "error", err)
			}
			return waitForSignal(ctx, changed)
		}
	}
}

// gatewayOptions builds the options of one session. The address comes from GET /gateway/bot;
// a token Discord rejects there ends the session like close code 4004.
func (s *Service) gatewayOptions(botToken string, handler gateway.Handler) gateway.Options {
	return gateway.Options{
		Token: botToken,
		GatewayURL: func(ctx context.Context) (string, error) {
			gatewayURL, err := newClient(s.baseURL, botToken, s.httpClient).GatewayURL(ctx)
			if errors.Is(err, ErrInvalidToken) {
				return "", &gateway.FatalError{Code: gateway.CloseAuthenticationFailed}
			}
			return gatewayURL, err
		},
		Intents:  gatewayIntents,
		Handler:  handler,
		OnStatus: s.setGatewayStatus,
		Log:      s.log,
	}
}

// waitForSignal waits until signal is closed (true) or ctx ends (false).
func waitForSignal(ctx context.Context, signal <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-signal:
		return true
	}
}

// settingsChangedSignal returns the channel the next reload closes.
func (s *Service) settingsChangedSignal() <-chan struct{} {
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.settingsSignal
}

// setGatewayStatus remembers the status of the running session (gateway.Options.OnStatus).
func (s *Service) setGatewayStatus(status gateway.Status) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.gatewayStatus, s.hasGatewayStatus = status, true
}

// clearGatewayStatus forgets the status: no session runs.
func (s *Service) clearGatewayStatus() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.gatewayStatus, s.hasGatewayStatus = gateway.Status{}, false
}

// GatewayStatus returns the status of the gateway session; false while none runs (connection
// off, or the runner not started). Nil-safe.
func (s *Service) GatewayStatus() (gateway.Status, bool) {
	if s == nil {
		return gateway.Status{}, false
	}
	s.mutex.RLock()
	defer s.mutex.RUnlock()
	return s.gatewayStatus, s.hasGatewayStatus
}
