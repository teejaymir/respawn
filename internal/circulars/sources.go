// Recipient sources of a circular mail: participants of an event (by attendance status), the
// team, own groups and roles. A draft collects sources; who they stand for is only resolved when
// the mail is sent (recipients.go).

package circulars

import (
	"slices"
	"time"

	"respawn/internal/attendance"
)

// Kinds of recipient sources (column circular_mail_sources.kind).
const (
	SourceEvent = "event" // attendees of an event with one of the chosen statuses
	SourceTeam  = "team"  // everyone with a role marked "Team"
	SourceGroup = "group" // members of an own group
	SourceRole  = "role"  // everyone with a role
)

// Source is a recipient source of a circular mail as the pages show it.
type Source struct {
	ID       int64    `db:"id"`
	Kind     string   `db:"kind"`
	Statuses []string `db:"statuses"` // attendance statuses of an event source
	// Name is the current name of the event, group or role; after its deletion the name it had.
	Name      string `db:"name"`
	IsDeleted bool   `db:"is_deleted"` // the event, group or role no longer exists
	// MatchedCount and RecipientCount are filled at sending: accounts of the source and the
	// accounts counted under it (an account in several sources counts once).
	MatchedCount   *int `db:"matched_count"`
	RecipientCount *int `db:"recipient_count"`
}

// StatusLabels are the labels of the attendance statuses of an event source.
func (source Source) StatusLabels() []string {
	labels := make([]string, len(source.Statuses))
	for i, status := range source.Statuses {
		labels[i] = attendance.StatusLabel(status)
	}
	return labels
}

// ---------- Input ----------

// SourceInput is a source as the form sends it.
type SourceInput struct {
	Kind     string
	EventID  int64
	Statuses []string
	GroupID  int64
	RoleID   int64
}

// Normalize drops what the kind does not use and puts the statuses into the order of the
// attendance statuses without duplicates.
func (input *SourceInput) Normalize() {
	if input.Kind != SourceEvent {
		input.EventID, input.Statuses = 0, nil
	} else {
		var ordered []string
		for _, status := range attendance.Statuses {
			if slices.Contains(input.Statuses, status) {
				ordered = append(ordered, status)
			}
		}
		// an unknown status stays, so that IsValid refuses the input instead of ignoring it
		for _, status := range input.Statuses {
			if !attendance.IsKnownStatus(status) {
				ordered = append(ordered, status)
			}
		}
		input.Statuses = ordered
	}
	if input.Kind != SourceGroup {
		input.GroupID = 0
	}
	if input.Kind != SourceRole {
		input.RoleID = 0
	}
}

// IsValid reports whether the source names what its kind needs.
func (input SourceInput) IsValid() bool {
	switch input.Kind {
	case SourceEvent:
		return input.EventID > 0 && len(input.Statuses) > 0 &&
			!slices.ContainsFunc(input.Statuses, func(status string) bool { return !attendance.IsKnownStatus(status) })
	case SourceTeam:
		return true
	case SourceGroup:
		return input.GroupID > 0
	case SourceRole:
		return input.RoleID > 0
	}
	return false
}

// ---------- Choices of the forms ----------

// Choice is an event, group or role a source can be made of.
type Choice struct {
	ID   int64  `db:"id"`
	Name string `db:"name"`
}

// EventChoice is an event offered for an event source.
type EventChoice struct {
	ID       int64     `db:"id"`
	Name     string    `db:"name"`
	StartsAt time.Time `db:"starts_at"`
}
