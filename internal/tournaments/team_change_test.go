package tournaments

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"respawn/internal/hooks"
)

// TestReportTeamChange checks that the hook only fires for real changes with someone to tell
// and that a failing receiver neither panics nor reaches the caller.
func TestReportTeamChange(t *testing.T) {
	service := &Service{TeamChanged: hooks.New[TeamChange]("test", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	// Without a receiver nothing happens
	service.reportTeamChange(context.Background(), TeamChange{Kind: TeamChangeDissolved, AffectedUserIDs: []int64{2}})

	var received []TeamChange
	service.TeamChanged.Add(func(_ context.Context, change TeamChange) error {
		received = append(received, change)
		return errors.New("queue unavailable")
	})
	service.reportTeamChange(context.Background(), TeamChange{})                          // empty change (handing over to oneself)
	service.reportTeamChange(context.Background(), TeamChange{Kind: TeamChangeDissolved}) // nobody to tell
	service.reportTeamChange(context.Background(), TeamChange{Kind: TeamChangeCaptainAssigned, TeamID: 7, ActorUserID: 1, AffectedUserIDs: []int64{2}})
	if len(received) != 1 || received[0].TeamID != 7 || received[0].AffectedUserIDs[0] != 2 {
		t.Fatalf("receiver got %+v, want exactly the captain change", received)
	}
}
