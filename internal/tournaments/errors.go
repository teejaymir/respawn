// Errors of the package: sentinel errors and error types that store and handler
// share (the handler translates them into messages for the UI). The
// errors of the tournament logic (ErrMatchClosed, ErrSwapNotAllowed …) are defined in the
// package competition; store and translateError use them directly.
//
// What does not exist wraps database.ErrNotFound (404), except ErrTimeSlotNotFound: a round the
// schedule does not have is a conflict (409). Every kind has its own message in
// storeErrorMessages; without one the page would report a missing tournament.
// The other basics are in model.go, labels.go and inputs.go.

package tournaments

import (
	"errors"
	"fmt"

	"respawn/internal/database"
)

// ---------- Errors ----------

// ErrTemplateNotFound: the template does not exist (anymore).
var ErrTemplateNotFound = fmt.Errorf("tournament template: %w", database.ErrNotFound)

// ErrTemplateChanged: somebody has saved the template since the form was loaded.
var ErrTemplateChanged = fmt.Errorf("tournament template: %w", database.ErrChanged)

// ErrTemplateVersionNotFound: the template version does not exist (anymore).
var ErrTemplateVersionNotFound = fmt.Errorf("template version: %w", database.ErrNotFound)

// ErrNoNewerVersion: the tournament already uses the newest version of its template.
var ErrNoNewerVersion = errors.New("no newer template version")

// ErrTemplateInUse: a tournament refers to a version of the template – deleting is not possible.
var ErrTemplateInUse = errors.New("template in use")

// ErrNameTaken: another template already has this name (newest version, ignoring case).
var ErrNameTaken = errors.New("template name already taken")

// ErrEventNotFound: the event does not exist (anymore).
var ErrEventNotFound = fmt.Errorf("event of the tournament: %w", database.ErrNotFound)

// ErrTournamentNotFound: the tournament does not exist (anymore).
var ErrTournamentNotFound = fmt.Errorf("tournament: %w", database.ErrNotFound)

// ErrStartOutsideEvent: the start time is not within the period of the event.
var ErrStartOutsideEvent = errors.New("start time outside the event")

// ErrSubmissionsEndOutsideEvent: highscore – submitting (start + duration)
// would only end after the end of the event.
var ErrSubmissionsEndOutsideEvent = errors.New("submissions end after the event")

// ErrTeamSizeLocked: the new version would have another team size, but there are already registrations.
var ErrTeamSizeLocked = errors.New("team size locked")

// ErrFormatLocked: the new version would have another mode, but there are already registrations.
var ErrFormatLocked = errors.New("format locked")

// ErrMaxTeamsBelowTeamCount: the maximum number of teams would be lower than the
// number of teams already registered.
var ErrMaxTeamsBelowTeamCount = errors.New("max teams below team count")

// ErrTokenCostLocked: the token cost would change, but there are already registrations
// (they paid the old cost).
var ErrTokenCostLocked = errors.New("token cost locked")

// ErrAlreadyStarted: the tournament is already running or over.
var ErrAlreadyStarted = errors.New("tournament already started")

// ErrDrawNotAvailable: highscore tournaments have no pairings, so there is nothing to draw.
var ErrDrawNotAvailable = errors.New("no draw in this format")

// ErrNotEligible: the user may not take part (attendance.Rules, or the account is blocked).
var ErrNotEligible = errors.New("not eligible to take part")

// ErrRegistrationClosed: the tournament has started or the start time has been reached.
var ErrRegistrationClosed = errors.New("registration closed")

// ErrAlreadyEntered: the user is already in a team of this tournament.
var ErrAlreadyEntered = errors.New("already registered")

// ErrNotEntered: the user is not registered in this tournament.
var ErrNotEntered = fmt.Errorf("tournament entry: %w", database.ErrNotFound)

// ErrTournamentFull: the maximum number of teams has been reached.
var ErrTournamentFull = errors.New("tournament full")

// ErrTeamFull: the team already has as many members as the team size allows.
var ErrTeamFull = errors.New("team full")

// ErrTeamNotFound: the team does not exist in this tournament (anymore).
var ErrTeamNotFound = fmt.Errorf("tournament team: %w", database.ErrNotFound)

// ErrWrongTeamPassword: joining with a missing or wrong team password.
var ErrWrongTeamPassword = errors.New("wrong team password")

// ErrCaptainMeanwhile: the page offered leaving the team as a member, but the user is its captain by now.
var ErrCaptainMeanwhile = errors.New("captain meanwhile")

// ErrTooManyTeamChanges: the account has founded, joined and changed too many teams within an hour.
var ErrTooManyTeamChanges = errors.New("too many team changes")

// ErrNotCaptain: only the captain may remove members or generate a new team password.
var ErrNotCaptain = errors.New("no captain")

// ErrCannotRemoveSelf: the captain cannot remove themselves (use "Verlassen" for that).
var ErrCannotRemoveSelf = errors.New("captain cannot remove themselves")

// ErrNotEnoughTokens: the free tokens are not enough for the tournament costs.
var ErrNotEnoughTokens = errors.New("not enough tokens")

// ErrTeamNameTaken: the tournament already has a team with this name (ignoring case).
var ErrTeamNameTaken = errors.New("team name already taken")

// ErrInvalidTeamName: the team name is empty or longer than 40 characters.
var ErrInvalidTeamName = errors.New("invalid team name")

// ErrTeamNameCharacters: the team name contains characters nobody can see or that cannot be stored.
var ErrTeamNameCharacters = errors.New("invalid characters in team name")

// ErrWrongTeamSize: Register for team size > 1 resp. FoundTeam/JoinTeam for team size 1.
var ErrWrongTeamSize = errors.New("wrong team size")

// ErrNotEnoughTeams: starting needs at least 2 complete teams.
var ErrNotEnoughTeams = errors.New("too few teams")

// ErrNotEnoughTeamsForDoubleElimination: double elimination needs at least
// 3 complete teams – with two, the losers' bracket would be empty.
var ErrNotEnoughTeamsForDoubleElimination = errors.New("too few teams for double elimination")

// ErrNotEnoughTeamsForGroups: the teams are not enough for group mode –
// at least 2 must advance in total, and each group needs more
// teams than advance (competition.CanFormGroups).
var ErrNotEnoughTeamsForGroups = errors.New("too few teams for group mode")

// ErrNotEnoughTeamsForSwiss: the Swiss system needs at least 4
// complete teams – with fewer there would hardly be any rounds without repetition.
var ErrNotEnoughTeamsForSwiss = errors.New("too few teams for the Swiss system")

// ErrNotEnoughTeamsForPlayoff: the template plans more teams in the knockout stage
// after the Swiss rounds than the tournament has complete teams.
var ErrNotEnoughTeamsForPlayoff = errors.New("too few teams for the template's knockout round")

// ErrSeedingNotAvailable: the tournament plays in highscore mode – there is no bracket,
// so there is nothing to seed (seeding list, store_seeding.go).
var ErrSeedingNotAvailable = errors.New("seeding not available in this format")

// ErrStageNotFinished: the knockout stage only starts when all matches before it
// (group matches or all Swiss rounds) are decided; the next
// Swiss round is only drawn once the current one is decided.
var ErrStageNotFinished = errors.New("preliminary stage not decided")

// ErrNoMoreRounds: all Swiss rounds have already been drawn.
var ErrNoMoreRounds = errors.New("all Swiss rounds drawn")

// ErrNoSwissRounds: the tournament does not play in the Swiss system – there are
// no rounds to draw.
var ErrNoSwissRounds = errors.New("not a Swiss system")

// ErrPlayoffAlreadyStarted: the knockout stage has already started.
var ErrPlayoffAlreadyStarted = errors.New("knockout round already started")

// ErrNoPlayoffStage: the mode of the tournament has no knockout stage that the organizers
// start separately (single and double elimination are a bracket from the start,
// Swiss system without knockout teams in the template ends with the table).
var ErrNoPlayoffStage = errors.New("no knockout round in this mode")

// ErrMatchNotFound: the match does not exist (anymore) or belongs to another tournament.
var ErrMatchNotFound = fmt.Errorf("tournament match: %w", database.ErrNotFound)

// ErrNotInMatch: the user is not captain of one of the two teams of the match.
var ErrNotInMatch = errors.New("not in this match")

// ErrNoReport: confirming without own points needs a report.
var ErrNoReport = errors.New("no reported result")

// ErrMatchChanged: other teams play the match than its page showed, or the form did not say which.
var ErrMatchChanged = fmt.Errorf("tournament match: %w", database.ErrChanged)

// ErrReportChanged: the report to confirm is no longer the one the page showed (other points or teams).
var ErrReportChanged = errors.New("reported result changed since the page was loaded")

// ErrTournamentCancelled: the tournament is cancelled and thus frozen.
var ErrTournamentCancelled = errors.New("tournament cancelled")

// ErrNotStarted: this is only possible once the tournament is running (e.g. disqualifying).
var ErrNotStarted = errors.New("tournament not started yet")

// ErrTooManyReportChanges: the account has already changed the report of this match maxReportChanges times.
var ErrTooManyReportChanges = errors.New("report of the match changed too often")

// ErrTooManyOpenHighscoreEntries: the team already has maxOpenHighscoreEntriesPerTeam submissions
// the orga has not confirmed or rejected yet.
var ErrTooManyOpenHighscoreEntries = errors.New("too many unconfirmed highscore entries")

// ErrNoteTooLong: the note of a match is longer than 300 characters.
var ErrNoteTooLong = errors.New("note too long")

// ErrNoteCharacters: the note of a match contains characters that cannot be stored.
var ErrNoteCharacters = errors.New("invalid characters in note")

// ErrReasonTooLong: the reason of an action is longer than 300 characters.
var ErrReasonTooLong = errors.New("reason too long")

// ErrReasonCharacters: the reason of an action contains control characters.
var ErrReasonCharacters = errors.New("invalid characters in reason")

// ErrTimeSlotNotFound: this time slot does not exist in the tournament (reschedule).
var ErrTimeSlotNotFound = errors.New("time slot not found")

// ErrScheduleOrderReversed: shifting earlier would let the first shifted time slot
// start at or before the time slot before it (reschedule).
var ErrScheduleOrderReversed = errors.New("time slot would start before the previous one")

// ErrNotHighscore: the tournament does not play in highscore mode (submissions only exist there).
var ErrNotHighscore = errors.New("not a highscore tournament")

// ErrSubmissionsClosed: submitting is not possible – the tournament is not running (anymore)
// or the end time has been reached.
var ErrSubmissionsClosed = errors.New("submissions closed")

// ErrSubmissionsEndInPast: the moved end of submissions would not be after now.
var ErrSubmissionsEndInPast = errors.New("submission deadline in the past")

// ErrHighscoreEntryNotFound: this submission does not exist (in this tournament).
var ErrHighscoreEntryNotFound = fmt.Errorf("highscore submission: %w", database.ErrNotFound)

// ErrHighscoreNotSubmitted: confirming is only possible for submitted (not yet checked) values.
var ErrHighscoreNotSubmitted = errors.New("submission not open")

// ErrHighscoreAlreadyRejected: the submission is already rejected.
var ErrHighscoreAlreadyRejected = errors.New("submission already rejected")
