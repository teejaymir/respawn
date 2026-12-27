// Package locations manages the places where events take place, and their
// seating plans.
//
//   - Location: name and address (street and house number, postal code, city), optionally a
//     website
//   - SeatingPlan: a grid of fields (wall, table, seat …) with a freely
//     chosen size; only fields that are not floor are stored
//   - SeatGroup: group of seats (A, B, VIP …); every seat of a
//     group has a number, together the seat label (A-01)
//   - Events (internal/events) optionally refer to a location and one
//     of its seating plans; what an event uses cannot be deleted
//
// Everything is managed only in the management area (permission locations.manage).
//
// Files: the locations and all error values here, the seating plans in seating_plan.go, the check of
// what the editor sends in seating_plan_parse.go, the read-only view of a plan in plan_view.go, the use
// cases in service.go, SQL in store.go (locations) and store_seating_plans.go, HTTP in handler.go
// (locations) and seating_handler.go (seating plans and their editor).
package locations

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PermManage allows creating, editing and deleting locations and their seating plans.
var PermManage = auth.Define("locations.manage", messages.Text("locations.permission_group"), messages.Text("locations.permission_manage_label"),
	messages.Text("locations.permission_manage_description"))

// ErrNotFound: the location does not exist (anymore).
var ErrNotFound = fmt.Errorf("location: %w", database.ErrNotFound)

// ErrChanged: somebody has saved the location since the form was loaded.
var ErrChanged = fmt.Errorf("location: %w", database.ErrChanged)

// ErrSeatingPlanNotFound: the seating plan does not exist (anymore) or belongs to another location.
var ErrSeatingPlanNotFound = fmt.Errorf("seating plan: %w", database.ErrNotFound)

// ErrSeatingPlanChanged: the seating plan was saved by someone else (or in another
// tab) since the editor loaded it – saving would silently overwrite those changes. The editor has its own
// message for it.
var ErrSeatingPlanChanged = fmt.Errorf("seating plan: %w", database.ErrChanged)

// ErrInUse: the location or the seating plan is used by an event and
// therefore must not be deleted.
var ErrInUse = errors.New("used by an event")

// ReservedSeatsRemovedError: saving the seating plan would remove seats (or change their group
// or number) that an event which has not ended yet has reserved or blocked (internal/seats). The
// first such event is named with its affected seats; nothing is saved.
type ReservedSeatsRemovedError struct {
	EventName  string
	SeatLabels []string // A-07 …, in the order of group and number
}

// Error names the event and the seats in English for logs; users see locations.reserved_seats_removed.
func (removedSeats *ReservedSeatsRemovedError) Error() string {
	return fmt.Sprintf("seats %s reserved by event %q", strings.Join(removedSeats.SeatLabels, ", "), removedSeats.EventName)
}

// ErrNameTaken: another location (or another seating plan of the same
// location) already has this name – upper/lower case does not matter.
var ErrNameTaken = errors.New("name already taken")

// Limits of the details of a location (like the checks in migration 0009_locations).
const (
	maxNameLength       = 100 // also for seating plans
	maxStreetLength     = 200
	maxPostalCodeLength = 10
	maxCityLength       = 100
)

// ---------- Locations ----------

// Location is a place where events take place. SeatingPlanCount and
// EventCount are computed by the query.
type Location struct {
	ID               int64     `db:"id"`
	Name             string    `db:"name"`
	Street           string    `db:"street"` // street and house number
	PostalCode       string    `db:"postal_code"`
	City             string    `db:"city"`
	WebsiteURL       string    `db:"website_url"`        // http(s) address; empty = none
	SeatingPlanCount int       `db:"seating_plan_count"` // only in lists
	EventCount       int       `db:"event_count"`        // events that refer to the location
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// Address returns the address in one line, e.g. "Hauptstraße 12, 49074 Osnabrück".
func (location Location) Address() string {
	return location.Street + ", " + location.PostalCode + " " + location.City
}

// CanDelete reports whether the location may be deleted: only if no event refers to it.
func (location Location) CanDelete() bool {
	return location.EventCount == 0
}

// LocationInput holds the details of a location submitted by the form.
type LocationInput struct {
	Name       string
	Street     string
	PostalCode string
	City       string
	WebsiteURL string // optional
}

// Normalize removes spaces at the start and end of all details.
func (input *LocationInput) Normalize() {
	for _, field := range []*string{&input.Name, &input.Street, &input.PostalCode, &input.City, &input.WebsiteURL} {
		*field = strings.TrimSpace(*field)
	}
}

// Validate returns error messages per form field; empty means valid.
// Name and address are required, the postal code is checked as in the profile, the website is
// optional but, once given, an http(s) address (it becomes a link on the public pages).
func (input LocationInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	checkRequired := func(field, value, missingMessage string, maxLength int) {
		switch {
		case value == "":
			fieldErrors[field] = missingMessage
		case utf8.RuneCountInString(value) > maxLength:
			fieldErrors[field] = messages.TextWith("locations.too_long", maxLength)
		}
	}
	checkRequired("name", input.Name, messages.Text("locations.name_required"), maxNameLength)
	checkRequired("street", input.Street, messages.Text("common.street_required"), maxStreetLength)
	checkRequired("postal_code", input.PostalCode, messages.Text("common.postal_code_required"), maxPostalCodeLength)
	checkRequired("city", input.City, messages.Text("common.city_required"), maxCityLength)
	if _, hasError := fieldErrors["postal_code"]; !hasError && !auth.IsValidPostalCode(input.PostalCode) {
		fieldErrors["postal_code"] = messages.Text("common.postal_code_invalid")
	}
	if input.WebsiteURL != "" && !web.IsValidWebsiteURL(input.WebsiteURL) {
		fieldErrors["website_url"] = messages.Text("common.website_url_invalid")
	}
	// Characters the database refuses, also in the website: url.Parse accepts broken UTF-8
	for field, value := range map[string]string{"name": input.Name, "street": input.Street, "postal_code": input.PostalCode,
		"city": input.City, "website_url": input.WebsiteURL} {
		if fieldErrors[field] == "" && !textcheck.IsLine(value) {
			fieldErrors[field] = messages.Text("common.invalid_characters")
		}
	}
	return fieldErrors
}

// EventReference is an event that refers to a location – only what the
// page of the location shows. Its own type instead of events.Event, because the package
// events imports locations (otherwise an import cycle).
type EventReference struct {
	ID       int64     `db:"id"`
	Name     string    `db:"name"`
	StartsAt time.Time `db:"starts_at"`
}
