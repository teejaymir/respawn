// Data model of the tournaments: templates, tournaments, teams, entries and matches,
// as Store (store*.go) and handlers exchange them. Modes, stages and states
// of the matches are constants of the package competition (tournament logic).

package tournaments

import (
	"time"

	"respawn/internal/attendance"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
)

// ---------- Data model ----------

// Status of a tournament: registration → drawn (after "Auslosen", bracket exists but
// is secret, still changeable by the orga) → running (after "Starten") → finished (final
// confirmed); the orga sets cancelled (frozen, bracket stays visible). Highscore has no
// draw: it goes from registration straight to running.
const (
	StatusRegistration = "registration"
	StatusDrawn        = "drawn"
	StatusRunning      = "running"
	StatusFinished     = "finished"
	StatusCancelled    = "cancelled"
)

// Template is a tournament template with its latest version, as the lists show it.
type Template struct {
	ID              int64
	Latest          TemplateVersion
	VersionCount    int // number of versions
	TournamentCount int // number of tournaments that refer to a version
}

// TemplateDetails is a template with everything its own pages show: the latest version with its rules and
// the list of all versions.
type TemplateDetails struct {
	Template
	Latest   VersionWithRules // hides Template.Latest, the same version without the rules
	Versions []VersionSummary // newest first
}

// TemplateVersion is an immutable version of a template. It leaves out the rules: they can be long
// (maxRulesLength), and every tournament carries its version, in lists and under the lock of each action.
// Only what shows, edits or compares the rules loads them (VersionWithRules).
type TemplateVersion struct {
	ID         int64
	TemplateID int64
	Version    int // 1, 2, …
	Name       string
	FormatSettings
	TeamSize          int
	RoundMinutes      int
	CreatedAt         time.Time
	CreatedByNickname string // empty if the account is deleted
}

// VersionWithRules is a version with its rules: for the pages that show or edit them, and for saving a template, which
// compares them with the latest version.
type VersionWithRules struct {
	TemplateVersion
	Rules string // Markdown
}

// VersionSummary is a version in the list of a template: without its rules, which can be long.
type VersionSummary struct {
	ID                int64
	TemplateID        int64
	Version           int // 1, 2, …
	CreatedAt         time.Time
	CreatedByNickname string // empty if the account is deleted
}

// NewerVersion is what the page of a tournament says about a newer version of its template.
type NewerVersion struct {
	Version  int // 1, 2, …
	TeamSize int
}

// FormatSettings are the mode and mode parameters of a template version. Each
// mode reads only its own parameters; the others keep the defaults
// (DefaultFormatSettings, like the defaults in migration 0012_tournaments).
type FormatSettings struct {
	Format                  string
	AllowsDraws             bool   // draws in group and Swiss matches
	IsThirdPlaceBeforeFinal bool   // knockout brackets (not double elimination): third-place match in its own time slot before the final instead of at the same time
	GroupSize               int    // group mode: teams per group (3–8)
	AdvancingPerGroup       int    // group mode: teams advancing per group (1–4)
	SwissRoundCount         int    // Swiss system: rounds, 0 = automatic
	PlayoffTeamCount        int    // Swiss system: teams of the knockout stage after it, 0 = none
	ScoreKind               string // highscore: competition.ScoreKindPoints or competition.ScoreKindTime
	SubmissionMinutes       int    // highscore: duration of submitting from the start (5–4320)
}

// DefaultFormatSettings returns single elimination with the defaults of the
// database for all other parameters.
func DefaultFormatSettings() FormatSettings {
	return FormatSettings{Format: competition.FormatSingleElimination, GroupSize: 4, AdvancingPerGroup: 2,
		ScoreKind: competition.ScoreKindPoints, SubmissionMinutes: 60}
}

// Tournament is a tournament of an event including the template version.
type Tournament struct {
	ID        int64
	EventID   int64
	Version   TemplateVersion
	Name      string
	StartsAt  time.Time
	MaxTeams  int
	TokenCost int // cost per person
	Status    string
	TeamCount int // all teams, including incomplete ones
	// Swiss system: number of rounds set at the start (SwissRoundCount), otherwise 0
	SwissRoundCount int
	// Highscore: end of submitting (set at the start), otherwise nil
	SubmissionsEndAt *time.Time
	// RoundMinutesOverride replaces the round time of the template version for this
	// tournament; nil = use the version's value
	RoundMinutesOverride *int
	// ChangeoverMinutes is the time between two rounds (not after a break), 0 = none
	ChangeoverMinutes int
}

// RoundMinutes returns the round time of the tournament: the own value if set,
// otherwise the one of the template version. All schedule times use this.
func (tournament Tournament) RoundMinutes() int {
	if tournament.RoundMinutesOverride != nil {
		return *tournament.RoundMinutesOverride
	}
	return tournament.Version.RoundMinutes
}

// Schedule returns the schedule of the tournament (round time, changeover time and
// the given breaks) for computing the starts of the time slots.
func (tournament Tournament) Schedule(breaks []competition.Break) competition.Schedule {
	return competition.Schedule{RoundMinutes: tournament.RoundMinutes(), ChangeoverMinutes: tournament.ChangeoverMinutes, Breaks: breaks}
}

// TemplateTournament is a tournament in the list "Turniere mit dieser Vorlage".
type TemplateTournament struct {
	Tournament
	EventName string
}

// Team is a team of a tournament (with team size 1 exactly one member, name empty).
type Team struct {
	ID             int64
	Name           string
	CaptainUserID  int64
	JoinPassword   string   // team password to join (empty for team size 1); only captain and orga show it
	Members        []Member // captain first
	IsComplete     bool     // as many members as the team size
	IsDisqualified bool     // disqualified by the orga (stays in the tournament, marked)
	Seed           int      // draw number from the start (last tie-break of the standings), 0 = none
	GroupNumber    int      // group in group mode (1 = A), otherwise 0
	// SeedingPosition is the ordering key in the seeding list (only the orga sees it),
	// 0 = not seeded; the rank follows from the order of all seeded teams (store_seeding.go)
	SeedingPosition int
}

// HasMember reports whether the user userID is a member of the team.
func (team Team) HasMember(userID int64) bool {
	for _, member := range team.Members {
		if member.UserID == userID {
			return true
		}
	}
	return false
}

// Member is a person in a team with the paid tokens.
type Member struct {
	UserID     int64
	Nickname   string
	TokensPaid int
}

// Match is a match in the bracket. Team1/Team2 are nil as long as the slot is empty
// (or Team2 for a bye).
type Match struct {
	ID          int64
	Stage       string // Stage… constant
	GroupNumber int    // group (1 = A) in group mode, otherwise 0
	Round       int    // 1 = first round of the stage
	Position    int    // 0-based within the round
	TimeSlot    int    // time slot from 1 (start of the round in tournament_time_slots)
	// Where winner and loser go (nil = nowhere) – as in the engine,
	// so that the display computes the placement from the actual references
	// (newPlacements) instead of guessing it from stage and round.
	WinnerNext, LoserNext *competition.SlotRef
	Team1, Team2          *TeamRef
	Score1, Score2        *int
	WinnerTeamID          *int64
	Status                string
	ReportedByNickname    string
	Note                  string // note from the orga, visible to all (server/IP, table …)
}

// TeamRef names a team in the bracket: team name or nickname for team size 1.
type TeamRef struct {
	ID             int64
	Label          string
	IsDisqualified bool
}

// LogEntry is an entry in the log of a tournament: who changed what
// and when. Action and Details are stored; Message builds the sentence from them.
type LogEntry struct {
	ID            int64
	CreatedAt     time.Time
	ActorNickname string     // empty if the account is deleted
	Action        string     // logAction… constant
	Details       LogDetails // parameters of the action (names as of that time)
	Reason        string     // reason from the orga (optional)
	MatchID       *int64     // affected match, otherwise nil
	TeamID        *int64     // affected team, otherwise nil
}

// EventInfo is the event data that tournaments need (read via SQL).
type EventInfo struct {
	ID                  int64
	Name                string
	StartsAt, EndsAt    time.Time
	MaxTournamentTokens int
	Rules               attendance.Rules // who may take part
}

// Message returns the sentence of the log entry, built from Action and Details
// by the message tournaments.log_entry.
func (entry LogEntry) Message() string {
	return messages.TextWith("tournaments.log_entry", entry)
}
