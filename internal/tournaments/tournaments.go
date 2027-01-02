// Package tournaments implements tournaments on events in the modes Single
// Elimination (knockout bracket), Double Elimination, group stage (groups each
// against all, then a knockout stage), Swiss system (rounds drawn by table,
// if needed followed by a knockout stage) and highscore.
//
//   - Tournament templates (rules, team size, round time) are versioned and
//     independent of events; a tournament refers to exactly one version.
//   - A tournament belongs to an event and has a start time, a maximum number of
//     teams and costs in tokens. Who may take part is decided by attendance.Rules: with
//     an entry fee the status "paid", in a free event everybody registered, and "orga" if the event allows it.
//   - Each person pays the tournament costs from the token budget of the
//     event when entering; withdrawing before the start refunds them.
//   - The package deliberately does not import internal/events: it reads event data and the
//     registration status directly via SQL (as internal/teamplan does). That way
//     events may import this package.
//   - The tournament logic itself (plan generators, bracket engine, tables,
//     Swiss pairing, highscore scoring) lives without database and HTTP in the
//     subpackage competition. The store loads a tournament's matches as
//     competition.Match into a competition.State, applies an operation
//     and saves the changed matches.
//
// Errors are in errors.go, data model in model.go, names for the UI in
// labels.go, input validation in inputs.go, database access in store*.go,
// display in bracket_view.go, stage_view.go, highscore_view.go and display_labels.go, HTTP in admin_*.go and public*.go.
package tournaments
