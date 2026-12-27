// Which incidents are stored. Anonymous requests cause them, so without limits anybody could fill
// the table – or hide an attack behind thousands of made-up incidents.

package security

import (
	"maps"
	"strings"
	"sync"
	"time"

	"respawn/internal/ratelimit"
)

const (
	// maxIncidentsPerKindAndHour bounds the new rows. The limit is per kind, so that forged CSP
	// reports cannot keep blocked logins out of the list.
	maxIncidentsPerKindAndHour = 200
	// admissionWindow is the period of the limit and the time in which the same incident of the
	// same client counts as a repetition.
	admissionWindow = time.Hour
)

// admission decides in memory, per instance, whether an incident is stored, and counts the ones
// beyond the limit. It is safe for concurrent use.
type admission struct {
	mutex sync.Mutex
	// repetitions knows the incidents of the last hour by their repetition key.
	repetitions *ratelimit.Window
	// perKind counts the stored incidents of the last hour per kind.
	perKind *ratelimit.Window
	// suppressedCounts are the incidents beyond the limit since the last takeSuppressed.
	suppressedCounts map[Kind]int
}

// newAdmission creates an admission that allows maxPerKind incidents per kind and hour.
func newAdmission(maxPerKind int) *admission {
	return &admission{repetitions: ratelimit.NewWindow(1, admissionWindow), perKind: ratelimit.NewWindow(maxPerKind, admissionWindow),
		suppressedCounts: map[Kind]int{}}
}

// repetitionKey builds the key under which an incident counts as the same one.
func repetitionKey(kind Kind, parts ...string) string {
	return string(kind) + "\x00" + strings.Join(parts, "\x00")
}

// admits reports whether an incident is to be stored. repetitionKey names the incident; an empty
// one is never a repetition. A key is only remembered for stored incidents, so the limit also
// bounds the memory, however many different incidents somebody makes up.
func (admission *admission) admits(kind Kind, repetitionKey string) bool {
	admission.mutex.Lock()
	defer admission.mutex.Unlock()
	if repetitionKey != "" && !admission.repetitions.Allows(repetitionKey) {
		return false
	}
	if !admission.perKind.Allow(string(kind)) {
		admission.suppressedCounts[kind]++
		return false
	}
	if repetitionKey != "" {
		admission.repetitions.Record(repetitionKey)
	}
	return true
}

// takeSuppressed returns the numbers of incidents beyond the limit per kind and starts counting
// anew.
func (admission *admission) takeSuppressed() map[Kind]int {
	admission.mutex.Lock()
	defer admission.mutex.Unlock()
	taken := maps.Clone(admission.suppressedCounts)
	clear(admission.suppressedCounts)
	return taken
}

// returnSuppressed adds a number back that could not be stored.
func (admission *admission) returnSuppressed(kind Kind, count int) {
	admission.mutex.Lock()
	defer admission.mutex.Unlock()
	admission.suppressedCounts[kind] += count
}
