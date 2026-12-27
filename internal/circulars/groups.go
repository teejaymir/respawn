// Own recipient groups of the orga ("Aufbau-Team"): data model and validation.

package circulars

import (
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// ---------- Data ----------

// Group is an own recipient group.
type Group struct {
	ID          int64     `db:"id"`
	Name        string    `db:"name"`
	MemberCount int       `db:"member_count"`
	UpdatedAt   time.Time `db:"updated_at"`
}

// GroupMember is an account in a group: nickname and name – the member table never shows addresses.
type GroupMember struct {
	UserID   int64  `db:"user_id"`
	Nickname string `db:"nickname"`
	FullName string `db:"full_name"` // "Vorname Nachname", like auth.Profile.FullName; empty if neither is set
	IsActive bool   `db:"is_active"` // locked accounts get no mail
}

// MemberCandidate is an account the orga can add to a group (hit of the member search). Only the
// fields that tell two people apart: nickname, name and email – never the whole account.
type MemberCandidate struct {
	ID       int64  `db:"id"`
	Nickname string `db:"nickname"`
	FullName string `db:"full_name"` // "Vorname Nachname", like auth.Profile.FullName; empty if neither is set
	Email    string `db:"email"`
}

// GroupInput holds the values of the group form.
type GroupInput struct {
	Name string
}

// Normalize trims the name.
func (input *GroupInput) Normalize() { input.Name = strings.TrimSpace(input.Name) }

// Validate returns error messages per field name; empty means valid.
func (input GroupInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Name == "":
		fieldErrors["name"] = messages.Text("circulars.group_name_required")
	case utf8.RuneCountInString(input.Name) > maxGroupNameLength:
		fieldErrors["name"] = messages.Text("circulars.group_name_too_long")
	case !textcheck.IsLine(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	return fieldErrors
}
