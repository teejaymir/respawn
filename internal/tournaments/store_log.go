// Log of a tournament: write and read entries (store in store.go).

package tournaments

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// ---------- Log ----------

// Actions in the log (column action); the sections for the further
// interventions by the orga add their own here.
const (
	logActionStarted         = "started"
	logActionDrawn           = "drawn"          // bracket drawn, tournament not started yet
	logActionDrawWithdrawn   = "draw_withdrawn" // draw taken back, tournament back in registration
	logActionEdited          = "edited"
	logActionVersionUpgraded = "version_upgraded"
	logActionTeamRemoved     = "team_removed"
	logActionEntryRemoved    = "entry_removed"
	logActionTeamCreated     = "team_created"    // participant entered or team created by the orga
	logActionMemberAdded     = "member_added"    // member added by the orga (without team password)
	logActionScoreConfirmed  = "score_confirmed" // result report of a team confirmed
	logActionScoreEntered    = "score_entered"   // result entered by the orga
	logActionScoreCorrected  = "score_corrected" // decided result changed
	logActionReportChanged   = "report_changed"  // reported result overwritten with another one, by a team
	logActionWalkover        = "walkover"
	logActionMatchReset      = "match_reset"
	logActionNoteSaved       = "note_saved"

	// Interventions in teams (store_teams.go)
	logActionTeamRenamed            = "team_renamed"
	logActionCaptainChanged         = "captain_changed"
	logActionMemberReplaced         = "member_replaced"
	logActionTeamDisqualified       = "team_disqualified"
	logActionDisqualificationLifted = "disqualification_lifted"

	// Control of the whole tournament (store_control.go)
	logActionScheduleShifted     = "schedule_shifted"
	logActionPairingsSwapped     = "pairings_swapped"
	logActionTournamentReset     = "tournament_reset"
	logActionTournamentCancelled = "tournament_cancelled"

	// Schedule editor (store_schedule.go)
	logActionScheduleSettingsChanged = "schedule_settings_changed" // round time and changeover time
	logActionBreakAdded              = "break_added"
	logActionBreakRemoved            = "break_removed"
	logActionTimeSlotsSet            = "time_slots_set" // start of the rounds of a drawn tournament set one by one

	// Highscore (store_highscores.go)
	logActionHighscoreConfirmed = "highscore_confirmed" // submission confirmed
	logActionHighscoreRejected  = "highscore_rejected"  // submission rejected, or confirmed value withdrawn
	logActionHighscoreEntered   = "highscore_entered"   // value entered by the orga
	logActionHighscoreFinished  = "highscore_finished"  // submitting ended (automatic, without a person)
)

// LogPairing is one pairing in the details of a drawing: Opponent empty means
// the team has a bye.
type LogPairing struct {
	Team     string `json:"team"`
	Opponent string `json:"opponent,omitempty"`
}

// loadLogPairings returns the pairings of planned matches for the log, with
// the labels of the teams (loadTeamLabels); a match without a second team is
// a bye (Opponent empty).
func loadLogPairings(ctx context.Context, tx pgx.Tx, tournamentID int64, plannedMatches []competition.PlannedMatch) ([]LogPairing, error) {
	teamLabels, err := loadTeamLabels(ctx, tx, tournamentID)
	if err != nil {
		return nil, err
	}
	var logPairings []LogPairing
	for _, match := range plannedMatches {
		pairing := LogPairing{Team: teamLabels[*match.Team1ID]}
		if match.Team2ID != nil {
			pairing.Opponent = teamLabels[*match.Team2ID]
		}
		logPairings = append(logPairings, pairing)
	}
	return logPairings, nil
}

// ValueLabel returns the highscore value as currently displayed ("1:15,000"),
// empty without a value. The log stores the raw value, so the display follows
// the setting under Admin → Darstellung.
func (details LogDetails) ValueLabel() string {
	if details.Value == nil {
		return ""
	}
	return competition.FormatScoreValue(details.ScoreKind, *details.Value, web.DecimalSeparator())
}

// LogWalkover is a match that was awarded as a walkover (details of a disqualification).
type LogWalkover struct {
	Match  LabelParts `json:"match"`
	Winner string     `json:"winner"`
}

// LogDetails are the parameters of a log entry (column details, JSON). The
// log stores no finished sentence: the message tournaments.log_entry builds the
// text from the action and these details when the log is shown. Names of teams and
// matches are captured at the time of the action, because they can change
// later. Which fields an action uses, see the message.
type LogDetails struct {
	Match             *LabelParts   `json:"match,omitempty"`         // affected match
	Round             *LabelParts   `json:"round,omitempty"`         // drawn round (Swiss system)
	ResetMatches      []LabelParts  `json:"reset_matches,omitempty"` // follow-up matches whose result was reset
	TimeSlot          []LabelParts  `json:"time_slot,omitempty"`     // schedule: first shifted time slot
	Team              string        `json:"team,omitempty"`          // affected team (or the participant)
	OtherTeam         string        `json:"other_team,omitempty"`    // second team when swapping, new name when renaming
	Team1             string        `json:"team1,omitempty"`         // teams of the match; empty = slot still open
	Team2             string        `json:"team2,omitempty"`
	Score1            int           `json:"score1"` // always stored: 0 is a real score
	Score2            int           `json:"score2"`
	PreviousScore1    *int          `json:"previous_score1,omitempty"` // changed report: the result before; a pointer, because 0 is a real score
	PreviousScore2    *int          `json:"previous_score2,omitempty"`
	Winner            string        `json:"winner,omitempty"`      // winner of a walkover or of a highscore tournament
	Opponent          string        `json:"opponent,omitempty"`    // opponent of the walkover winner
	Nickname          string        `json:"nickname,omitempty"`    // person concerned
	Replacement       string        `json:"replacement,omitempty"` // nickname of the replacing person
	Note              string        `json:"note,omitempty"`        // note of the match; empty = deleted
	Value             *int64        `json:"value,omitempty"`       // highscore value (points or milliseconds)
	ScoreKind         string        `json:"score_kind,omitempty"`  // competition.ScoreKind* of Value
	Version           int           `json:"version,omitempty"`     // template version
	TeamCount         int           `json:"team_count,omitempty"`
	RemovedCount      int64         `json:"removed_count,omitempty"`      // incomplete teams removed at the start
	Minutes           int           `json:"minutes,omitempty"`            // shift in minutes (always positive)
	RoundMinutes      int           `json:"round_minutes,omitempty"`      // schedule settings: round time now in force
	ChangeoverMinutes int           `json:"changeover_minutes,omitempty"` // schedule settings: changeover time (0 = none)
	BreakName         string        `json:"break_name,omitempty"`         // break added or removed (may be empty)
	BreakMinutes      int           `json:"break_minutes,omitempty"`      // duration of that break
	Pairings          []LogPairing  `json:"pairings,omitempty"`
	Walkovers         []LogWalkover `json:"walkovers,omitempty"`
	SeededTeams       []string      `json:"seeded_teams,omitempty"`     // start: seeding list actually used, in order
	IsSinglePlayer    bool          `json:"is_single_player,omitempty"` // team size 1: participants instead of teams
	IsCaptain         bool          `json:"is_captain,omitempty"`       // the person is / becomes the captain
	IsNotEligible     bool          `json:"is_not_eligible,omitempty"`  // removed because the person may no longer take part
	IsTokensRefunded  bool          `json:"is_tokens_refunded,omitempty"`
	IsLater           bool          `json:"is_later,omitempty"`           // shifted backwards (later), otherwise forwards
	IsSubmissionsEnd  bool          `json:"is_submissions_end,omitempty"` // highscore: the end of submitting was shifted
	IsRestarted       bool          `json:"is_restarted,omitempty"`       // a finished tournament runs again
	IsWithdrawal      bool          `json:"is_withdrawal,omitempty"`      // highscore: a confirmed value was withdrawn
}

// logEntryInput is a new log entry. MatchID and TeamID are
// optional; Details are the parameters of the action, Reason the reason (optional).
// Who acted is a parameter of insertLogEntry.
type logEntryInput struct {
	TournamentID    int64
	MatchID, TeamID *int64
	Action          string
	Details         LogDetails
	Reason          string
}

// lockedActor is the account that acts, held until the end of the transaction. Only lockActor returns one, so nobody
// can write a log entry without having locked the account first; the exception is serverActor.
type lockedActor struct {
	userID int64 // 0 = nobody: the account is gone, or the server itself acts
}

// serverActor stands for an action without a person: the automatic end of a highscore tournament and the clean-up after
// an account deletion.
var serverActor = lockedActor{}

// nullableID returns the account for a column that refers to it; nil (NULL) if there is nobody.
func (actor lockedActor) nullableID() *int64 {
	if actor.userID == 0 {
		return nil
	}
	return &actor.userID
}

// lockActor keeps the account that acts from being deleted until the end of the transaction; if it is already gone, the
// action counts as done by nobody. Without it the log entry at the end would fail at its foreign key, and the whole action
// with it. Call it before the first change and read members, matches and submissions after it, or once more: only then is
// it settled who is still there. Two things come before it: the registrations of the event (checkCanEnter) and the check
// whether anything changes at all.
//
// Holding the tournament while waiting here is safe: a deletion that holds the account never waits for a tournament, it
// starts again instead (auth.Store.DeleteUser).
// otherUserIDs are further accounts the action writes (a new captain), all locked in ascending order in one statement.
func lockActor(ctx context.Context, tx pgx.Tx, actorUserID int64, otherUserIDs ...int64) (lockedActor, error) {
	isExisting, err := auth.LockUsersInTx(ctx, tx, append([]int64{actorUserID}, otherUserIDs...))
	if err != nil || !isExisting[actorUserID] {
		return lockedActor{}, err
	}
	return lockedActor{userID: actorUserID}, nil
}

// insertLogEntry writes a log entry – in the same transaction
// as the change, so there is no change without an entry (and vice versa).
// actor comes from lockActor or is serverActor.
func insertLogEntry(ctx context.Context, tx pgx.Tx, actor lockedActor, input logEntryInput) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO tournament_log_entries (tournament_id, match_id, team_id, actor_user_id, action, details, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		input.TournamentID, input.MatchID, input.TeamID, actor.nullableID(), input.Action, input.Details, input.Reason)
	return err
}

// ListLogEntries returns the log of a tournament, newest first – at most
// maxListedEntries; hasMore reports whether there are older entries.
func (s *Store) ListLogEntries(ctx context.Context, tournamentID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.listLogEntries(ctx, `l.tournament_id = $1`, tournamentID)
}

// ListLogEntriesOfMatch returns the log entries of a match of the tournament,
// newest first (a match of another tournament has none here); limit as ListLogEntries.
func (s *Store) ListLogEntriesOfMatch(ctx context.Context, tournamentID, matchID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.listLogEntries(ctx, `l.tournament_id = $1 AND l.match_id = $2`, tournamentID, matchID)
}

// ListLogEntriesOfTeam returns the log entries of a team of the tournament,
// newest first (a team of another tournament has none here); limit as ListLogEntries.
func (s *Store) ListLogEntriesOfTeam(ctx context.Context, tournamentID, teamID int64) (logEntries []LogEntry, hasMore bool, err error) {
	return s.listLogEntries(ctx, `l.tournament_id = $1 AND l.team_id = $2`, tournamentID, teamID)
}

// listLogEntries reads log entries by condition (alias l), newest
// first; for the same time (one transaction) the ID decides. At most
// maxListedEntries, hasMore = there are older ones.
func (s *Store) listLogEntries(ctx context.Context, condition string, arguments ...any) ([]LogEntry, bool, error) {
	limit, arguments := limitSQL(arguments)
	rows, err := s.db.Query(ctx, `
		SELECT l.id, l.created_at, COALESCE(u.nickname, ''), l.action, l.details, l.reason, l.match_id, l.team_id
		FROM tournament_log_entries l LEFT JOIN users u ON u.id = l.actor_user_id
		WHERE `+condition+` ORDER BY l.created_at DESC, l.id DESC`+limit, arguments...)
	if err != nil {
		return nil, false, err
	}
	logEntries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (LogEntry, error) {
		var entry LogEntry
		err := row.Scan(&entry.ID, &entry.CreatedAt, &entry.ActorNickname, &entry.Action, &entry.Details,
			&entry.Reason, &entry.MatchID, &entry.TeamID)
		return entry, err
	})
	if err != nil {
		return nil, false, err
	}
	logEntries, hasMore := cutToListLimit(logEntries)
	return logEntries, hasMore, nil
}
