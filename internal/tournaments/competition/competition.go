// Package competition is the pure tournament logic – without database, without HTTP
// and without templates, using only the standard library and fully covered by
// unit tests. The package tournaments (store, handlers, display) uses
// it; competition does not know tournaments.
//
// Contents:
//   - Constants and errors of the logic (this file): modes, stages, match status,
//     scores and the errors the operations return.
//   - Plan generators (plans.go): bracket size, first round, single and double
//     elimination as PlannedMatch lists with references by index; every knockout bracket
//     in single-elimination style (bracket, playoff) gets a third-place match.
//   - Groups and standings (standings.go): forming groups, round-robin method,
//     standings with tie-breakers, seeding and the plan of the knockout stage.
//   - Swiss system (swiss.go): number of rounds and pairings based on the standings.
//   - Seeding before the start (seeding.go): ranking from the seeding list plus draw,
//     seeded brackets, snake distribution over groups, seeded first Swiss round.
//   - Highscore (highscore.go): reading and displaying values, leaderboard.
//   - Bracket engine (bracket_engine.go): State with all matches of a running
//     tournament and the orga's interventions (result, walkover, reset,
//     disqualify, swap), tournament end (IsFinished) and placements
//     (Placements) from the final and the third-place match.
//
// Interaction with tournaments: at the start, the store saves a plan
// (PlannedMatch) and turns the references into real match IDs. For every
// later change, it loads the rows of a tournament as []Match into a
// State (NewState), applies exactly one operation (e.g. SetResult), and
// then saves only ChangedMatches. Texts for the user interface (names of
// rounds and matches, messages) are built by tournaments – only the rule lives here.
package competition

import "errors"

// ---------- Constants ----------

// Modes of a template (the column format in the store).
const (
	FormatSingleElimination = "single_elimination" // knockout bracket
	FormatDoubleElimination = "double_elimination" // winners and losers bracket, grand final
	FormatSwiss             = "swiss"              // Swiss system, optionally followed by a knockout stage
	FormatGroups            = "groups"             // groups playing each other, then a knockout stage
	FormatHighscore         = "highscore"          // no bracket: submitted values form the leaderboard
)

// Scores of a highscore tournament (the column score_kind in the store).
const (
	ScoreKindPoints = "points" // whole points, higher is better
	ScoreKindTime   = "time"   // time in milliseconds, shorter is better
)

// Stages (column stage) of a match. Round and position are counted per stage
// (and group); where winner and loser go is stored as a reference on the match.
const (
	StageBracket    = "bracket"     // single elimination
	StageWinners    = "winners"     // double elimination: winners bracket
	StageLosers     = "losers"      // double elimination: losers bracket
	StageGrandFinal = "grand_final" // double elimination: grand final (round 2 = rematch)
	StageGroup      = "group"       // group match
	StageSwiss      = "swiss"       // Swiss round
	StagePlayoff    = "playoff"     // knockout stage after groups or Swiss rounds
	StageThirdPlace = "third_place" // third-place match in the knockout bracket (bracket, playoff)
)

// Status of a match: open, reported (waiting for the orga), confirmed, bye,
// walkover (winner set by the orga without points), skipped (rematch of the
// grand final, if it is not needed). A draw is confirmed
// without a winner.
const (
	MatchPending   = "pending"
	MatchReported  = "reported"
	MatchConfirmed = "confirmed"
	MatchBye       = "bye"
	MatchWalkover  = "walkover"
	MatchSkipped   = "skipped"
)

// CanEndInDraw reports whether a match in the stage may end in a draw:
// only if the template allows it and only in group and Swiss matches –
// a knockout match always needs a winner. Applies to the engine as well as to
// the checks of the forms in tournaments.
func CanEndInDraw(stage string, allowsDraws bool) bool {
	return allowsDraws && (stage == StageGroup || stage == StageSwiss)
}

// ---------- Errors ----------

// The errors of the engine. tournaments also returns some of them itself
// (e.g. ErrMatchClosed when a team reports a result), so that the same case
// always gets the same message; translateError there translates them.

// ErrMatchClosed: The match has (not yet) two teams, is a bye, is already
// confirmed, or the tournament is not running.
var ErrMatchClosed = errors.New("match closed")

// ErrTeamDisqualified: A disqualified team cannot win a match.
var ErrTeamDisqualified = errors.New("team disqualified")

// ErrTeamNotInMatch: The chosen winner is none of the two teams of the match.
var ErrTeamNotInMatch = errors.New("team not in this match")

// ErrTeamNotInBracket: The team is in no match of the tournament (Disqualify,
// SwapTeams). For the user interface this is the same as an unknown team.
var ErrTeamNotInBracket = errors.New("team not in bracket")

// ErrSwapNotAllowed: The two teams cannot be swapped (not both in
// matches of the first round that have not been played yet, or in the same match).
var ErrSwapNotAllowed = errors.New("swap not possible")

// ErrAlreadyDisqualified: The team is already disqualified.
var ErrAlreadyDisqualified = errors.New("team already disqualified")

// ErrNotDisqualified: The team is not disqualified – nothing to revoke.
var ErrNotDisqualified = errors.New("team not disqualified")
