// Package hooks lets a service tell other areas that something was saved, without importing them: the
// service owns a Hook and fires it after the commit, internal/app adds the receivers when it wires the
// services.
//
// A hook is for events only. A question to another area that needs an answer, or a step that may refuse
// the save, stays an ordinary function. The package uses only internal/detach and the standard library.
package hooks

import (
	"context"
	"log/slog"
	"time"

	"respawn/internal/detach"
)

// fireTimeout limits all receivers of one Fire together. The context of the request does not end them
// (see Fire), so without a limit a receiver whose other side never answers would keep the save hanging.
// Five minutes are enough for a full synchronisation with Discord or Keycloak, the slowest receivers.
const fireTimeout = 5 * time.Minute

// Hook is an event that other areas can listen to; Event is what the receivers get (struct{} if there is
// nothing to tell). A nil *Hook has no receivers and can be fired, so a service built without wiring
// (tests, sample data) works.
type Hook[Event any] struct {
	name      string // for the log, e.g. "news published"
	log       *slog.Logger
	receivers []func(ctx context.Context, event Event) error
}

// New creates a hook without receivers; name says in the log which event failed.
func New[Event any](name string, log *slog.Logger) *Hook[Event] {
	return &Hook[Event]{name: name, log: log}
}

// Add registers a receiver. Only while the services are wired, before the first request: the list is not
// protected against simultaneous use.
func (hook *Hook[Event]) Add(receiver func(ctx context.Context, event Event) error) {
	hook.receivers = append(hook.receivers, receiver)
}

// Fire calls all receivers in the order they were added and returns when the last one is done. Call it
// only after the commit: the change is saved, so an error of a receiver is logged and neither reaches
// the caller nor keeps the other receivers from running. For the same reason the receivers do not end
// with the request (a closed browser), but with fireTimeout.
func (hook *Hook[Event]) Fire(ctx context.Context, event Event) {
	if hook == nil || len(hook.receivers) == 0 {
		return
	}
	receiverContext, cancel := detach.FromRequest(ctx, fireTimeout)
	defer cancel()
	for _, receiver := range hook.receivers {
		if err := receiver(receiverContext, event); err != nil {
			hook.log.Error("hook receiver failed", "hook", hook.name, "error", err)
		}
	}
}
