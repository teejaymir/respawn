// Tests of the tournament status helpers: what each of the five statuses allows and how the
// drawn status is shown to the organizers and to everyone else.

package tournaments

import "testing"

// allStatuses lists the five statuses of a tournament in their order of life.
var allStatuses = []string{StatusRegistration, StatusDrawn, StatusRunning, StatusFinished, StatusCancelled}

// TestStatusHelpers checks IsInRegistration, IsDrawn, HasStarted and IsCancelled for every
// status: exactly the expected helper answers true.
func TestStatusHelpers(t *testing.T) {
	expectations := map[string]struct{ isInRegistration, isDrawn, hasStarted, isCancelled bool }{
		StatusRegistration: {isInRegistration: true},
		StatusDrawn:        {isDrawn: true},
		StatusRunning:      {hasStarted: true},
		StatusFinished:     {hasStarted: true},
		StatusCancelled:    {isCancelled: true},
	}
	for _, status := range allStatuses {
		tournament := Tournament{Status: status}
		expected := expectations[status]
		if tournament.IsInRegistration() != expected.isInRegistration || tournament.IsDrawn() != expected.isDrawn ||
			tournament.HasStarted() != expected.hasStarted || tournament.IsCancelled() != expected.isCancelled {
			t.Errorf("status %q: got registration=%v drawn=%v started=%v cancelled=%v, want %+v", status,
				tournament.IsInRegistration(), tournament.IsDrawn(), tournament.HasStarted(), tournament.IsCancelled(), expected)
		}
	}
}

// TestStatusLabels checks that the orga sees "ausgelost" while public pages show a drawn
// tournament like one with closed registration, and that other statuses read the same for both.
func TestStatusLabels(t *testing.T) {
	expectations := []struct{ status, orgaLabel, publicLabel string }{
		{StatusRegistration, "Anmeldung", "Anmeldung"},
		{StatusDrawn, "ausgelost", "Anmeldung geschlossen"},
		{StatusRunning, "läuft", "läuft"},
		{StatusFinished, "beendet", "beendet"},
		{StatusCancelled, "abgebrochen", "abgebrochen"},
	}
	for _, expected := range expectations {
		tournament := Tournament{Status: expected.status}
		if got := tournament.StatusLabel(); got != expected.orgaLabel {
			t.Errorf("StatusLabel(%q) = %q, want %q", expected.status, got, expected.orgaLabel)
		}
		if got := tournament.PublicStatusLabel(); got != expected.publicLabel {
			t.Errorf("PublicStatusLabel(%q) = %q, want %q", expected.status, got, expected.publicLabel)
		}
	}
}

// TestControlDataCanSwap checks that swapping pairings is offered in the drawn and running
// phase only (and only with two swappable teams).
func TestControlDataCanSwap(t *testing.T) {
	swappableTeams := []SwappableTeam{{TeamID: 1}, {TeamID: 2}}
	for _, status := range allStatuses {
		canSwap := status == StatusDrawn || status == StatusRunning
		if got := (controlData{Tournament: Tournament{Status: status}, SwappableTeams: swappableTeams}).CanSwap(); got != canSwap {
			t.Errorf("CanSwap in status %q = %v, want %v", status, got, canSwap)
		}
		if (controlData{Tournament: Tournament{Status: status}, SwappableTeams: swappableTeams[:1]}).CanSwap() {
			t.Errorf("CanSwap in status %q with one swappable team = true, want false", status)
		}
	}
}

// TestControlDataSections checks which sections of the card "Turnierablauf" and the danger zone
// each status gets: a bracket exists from drawn on, reset/cancel only once started.
func TestControlDataSections(t *testing.T) {
	for _, status := range allStatuses {
		data := controlData{Tournament: Tournament{Status: status}}
		wantStarted := status == StatusRunning || status == StatusFinished
		wantBracket := wantStarted || status == StatusDrawn
		if data.IsStarted() != wantStarted || data.HasBracket() != wantBracket || data.IsDrawn() != (status == StatusDrawn) {
			t.Errorf("status %q: started=%v bracket=%v drawn=%v", status, data.IsStarted(), data.HasBracket(), data.IsDrawn())
		}
	}
}
