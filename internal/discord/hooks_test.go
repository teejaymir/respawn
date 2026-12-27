package discord

import (
	"context"
	"slices"
	"testing"
)

// TestUnlockUpdateFiresHooksAfterUnlock checks the order save → unlock → synchronise: the hooks
// of a setup step fire after updateMutex is free, mapping before settings, with a context that
// the ended request does not cancel.
func TestUnlockUpdateFiresHooksAfterUnlock(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	var calls []string
	service.RoleMappingChanged.Add(func(ctx context.Context, removedDiscordRoleIDs []string) error {
		calls = append(calls, "mapping")
		if !service.updateMutex.TryLock() {
			t.Error("mapping receiver ran while updateMutex was held")
		} else {
			service.updateMutex.Unlock()
		}
		if ctx.Err() != nil {
			t.Error("mapping receiver got the cancelled request context")
		}
		if !slices.Equal(removedDiscordRoleIDs, []string{"1", "2"}) {
			t.Errorf("removed roles = %v", removedDiscordRoleIDs)
		}
		return nil
	})
	service.SettingsChanged.Add(func(ctx context.Context, _ struct{}) error {
		calls = append(calls, "settings")
		if !service.updateMutex.TryLock() {
			t.Error("settings receiver ran while updateMutex was held")
		} else {
			service.updateMutex.Unlock()
		}
		if _, hasDeadline := ctx.Deadline(); ctx.Err() != nil || !hasDeadline {
			t.Error("settings receiver needs a live context with its own time limit")
		}
		return nil
	})

	// A step that saved settings and the mapping twice, in a request that has ended meanwhile
	requestContext, cancel := context.WithCancel(context.Background())
	cancel()
	service.updateMutex.Lock()
	service.dueHooks.isSettingsChanged = true
	service.markRoleMappingChanged([]string{"1"})
	service.markRoleMappingChanged([]string{"2"})
	service.unlockUpdate(requestContext)

	if !slices.Equal(calls, []string{"mapping", "settings"}) {
		t.Fatalf("calls = %v, want [mapping settings]", calls)
	}
	// Fired once: the next step starts without due hooks
	calls = nil
	service.updateMutex.Lock()
	service.unlockUpdate(context.Background())
	if len(calls) != 0 {
		t.Fatalf("hooks fired again: %v", calls)
	}
}

// TestLinkChangedDetachesContext checks that the receiver of LinkChanged survives the end of the
// request that saved the link.
func TestLinkChangedDetachesContext(t *testing.T) {
	service := newTestService(t, "http://127.0.0.1:1", newTestBox(t))
	var wasCalled bool
	service.LinkChanged.Add(func(ctx context.Context, _ LinkChange) error {
		wasCalled = true
		if ctx.Err() != nil {
			t.Error("link receiver got the cancelled request context")
		}
		return nil
	})
	requestContext, cancel := context.WithCancel(context.Background())
	cancel()
	service.NotifyLinked(requestContext, 1, "", "42")
	if !wasCalled {
		t.Fatal("link receiver not called")
	}
}
