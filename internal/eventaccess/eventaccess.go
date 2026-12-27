// Package eventaccess decides who may know of an event. The orga can restrict an event to the
// holders of selected roles (events.is_restricted, table event_visible_roles). To everybody else
// such an event does not exist: it is in no list, and every address below /events/{id} answers 404.
//
// Who sees a restricted event: the holders of one of its roles, everybody registered for it, and
// those who may manage or check in events.
//
// Why a separate small package: events (the lists), support (the event choice of a ticket) and the
// gate of the addresses in internal/server need the same rule, and it must not hang on events,
// which imports payments, seats, team planning and tournaments.
//
// The rule is a function of the package and has no service: the gate asks it before every handler,
// and there is no use case around it. The query is in store.go.
package eventaccess

import (
	"respawn/internal/auth"
)

// Permission keys of those who see every event. internal/events defines its permissions with
// these keys, so the rule and the permissions cannot drift apart.
const (
	ManagePermissionKey  = "events.manage"
	CheckInPermissionKey = "events.check_in"
)

// ---------- Viewer ----------

// Viewer is the person the rule is decided for. The zero value is a visitor without login, who
// sees unrestricted events only.
type Viewer struct {
	UserID  int64 // 0 = not logged in
	SeesAll bool  // may manage or check in events
}

// ViewerOf returns the viewer of a request (nil = not logged in). While an account is
// impersonated, this is the impersonated one with its roles.
func ViewerOf(currentUser *auth.CurrentUser) Viewer {
	if currentUser == nil {
		return Viewer{}
	}
	return ViewerOfUser(currentUser.User)
}

// ViewerOfUser returns the viewer a loaded account (roles included) is, for decisions about
// somebody else than the sender of the request (the payer a PayPal return belongs to).
func ViewerOfUser(user auth.User) Viewer {
	access := user.Access()
	return Viewer{UserID: user.ID, SeesAll: access.Can(ManagePermissionKey) || access.Can(CheckInPermissionKey)}
}

// ---------- The rule ----------

// Condition returns the SQL condition "the viewer may see this event" for a query on the events
// table. eventTable is the name or alias of that table, userIDSQL and seesAllSQL are the
// parameters that carry Viewer.UserID and Viewer.SeesAll ("$1", "$2"). All three are fixed SQL
// written by the caller, never input.
func Condition(eventTable, userIDSQL, seesAllSQL string) string {
	return `(NOT ` + eventTable + `.is_restricted OR ` + seesAllSQL + `::boolean
		OR EXISTS (SELECT 1 FROM event_visible_roles visible_role
			JOIN user_roles ON user_roles.role_id = visible_role.role_id
			WHERE visible_role.event_id = ` + eventTable + `.id AND user_roles.user_id = ` + userIDSQL + `)
		OR EXISTS (SELECT 1 FROM event_attendees viewer_registration
			WHERE viewer_registration.event_id = ` + eventTable + `.id AND viewer_registration.user_id = ` + userIDSQL + `))`
}
