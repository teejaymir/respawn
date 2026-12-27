// Unit tests of the planned circular mails in the run of the core.

package notifications

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestLogWaitingCirculars(t *testing.T) {
	var logged bytes.Buffer
	service := &Service{log: slog.New(slog.NewTextHandler(&logged, nil))}
	count := func() int { return strings.Count(logged.String(), "planned circular mail is waiting") }

	steps := []struct {
		name    string
		waiting map[int64]string
		want    int // lines logged so far
	}{
		{"first time", map[int64]string{1: waitingForMailServer}, 1},
		{"same reason next run", map[int64]string{1: waitingForMailServer}, 1},
		{"another reason and another mail", map[int64]string{1: waitingForPublicURL, 2: waitingForPublicURL}, 3},
		{"nothing waits", map[int64]string{}, 3},
		{"waiting again", map[int64]string{1: waitingForPublicURL}, 4},
	}
	for _, step := range steps {
		service.logWaitingCirculars(step.waiting)
		if got := count(); got != step.want {
			t.Errorf("%s: %d log lines, want %d", step.name, got, step.want)
		}
	}
}
