// Tests of the limit for changes of teams (service_registration.go) – without database.

package tournaments

import (
	"errors"
	"io"
	"log/slog"
	"testing"
)

// TestTeamChangeLimit checks that changes are counted per account, that a failed one and one without effect are given
// back, and that a change counts while it is still running.
func TestTeamChangeLimit(t *testing.T) {
	const userID, otherUserID = 1, 2
	service := NewService(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	calls := 0
	outcome := func(isChanged bool, err error) func() (bool, error) {
		return func() (bool, error) {
			calls++
			return isChanged, err
		}
	}

	// 1. Neither failures nor changes without effect use up the limit
	errRefused := errors.New("refused")
	for range maxTeamChangesPerHour + 1 {
		if err := service.countTeamChange(userID, outcome(true, errRefused)); !errors.Is(err, errRefused) {
			t.Fatalf("failed change: %v, want %v", err, errRefused)
		}
		if err := service.countTeamChange(userID, outcome(false, nil)); err != nil {
			t.Fatalf("change without effect: %v", err)
		}
	}

	// 2. The last allowed change is counted while it runs: a second one at the same time is refused
	for i := range maxTeamChangesPerHour - 1 {
		if err := service.countTeamChange(userID, outcome(true, nil)); err != nil {
			t.Fatalf("change %d: %v", i+1, err)
		}
	}
	calls = 0
	err := service.countTeamChange(userID, func() (bool, error) {
		if err := service.countTeamChange(userID, outcome(true, nil)); !errors.Is(err, ErrTooManyTeamChanges) {
			t.Errorf("change during the last allowed one: %v, want ErrTooManyTeamChanges", err)
		}
		return true, nil
	})
	if err != nil {
		t.Errorf("last allowed change: %v", err)
	}
	if err := service.countTeamChange(userID, outcome(true, nil)); !errors.Is(err, ErrTooManyTeamChanges) || calls != 0 {
		t.Errorf("change beyond the limit: %v after %d calls, want ErrTooManyTeamChanges without a call", err, calls)
	}

	// 3. Another account is not affected, and Admin → Sicherheit sees the blocked one
	if err := service.countTeamChange(otherUserID, outcome(true, nil)); err != nil {
		t.Errorf("another account: %v", err)
	}
	blockedKeys := service.Limiters()[0].Window.Blocked()
	if len(blockedKeys) != 1 || service.Limiters()[0].Describe(blockedKeys[0].Key).UserID != userID {
		t.Errorf("blocked: %+v, want only account %d", blockedKeys, userID)
	}
}
