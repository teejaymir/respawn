// Reading teams and matches for the pages, as well as the time slots of the matches
// (store in store.go).

package tournaments

import (
	"context"
	"time"

	"respawn/internal/database"
)

// ---------- Reading teams and matches ----------

// ListTeams returns the teams of a tournament in order of founding, with
// members (captain first, then by joining).
func (s *Store) ListTeams(ctx context.Context, tournamentID int64) ([]Team, error) {
	rows, err := s.db.Query(ctx, `
		SELECT tt.id, tt.name, tt.captain_user_id, tt.join_password, tt.is_disqualified, COALESCE(tt.seed, 0), tt.group_number,
			COALESCE(tt.seeding_position, 0), v.team_size, e.user_id, COALESCE(u.nickname, ''), e.tokens_paid
		FROM tournament_teams tt
		JOIN tournaments t ON t.id = tt.tournament_id
		JOIN tournament_template_versions v ON v.id = t.template_version_id
		LEFT JOIN tournament_entries e ON e.team_id = tt.id
		LEFT JOIN users u ON u.id = e.user_id
		WHERE tt.tournament_id = $1
		ORDER BY tt.created_at, tt.id, (e.user_id = tt.captain_user_id) DESC, e.joined_at, e.user_id`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var teams []Team
	for rows.Next() {
		var team Team
		var teamSize int
		var memberUserID *int64
		var member Member
		var tokensPaid *int
		if err := rows.Scan(&team.ID, &team.Name, &team.CaptainUserID, &team.JoinPassword, &team.IsDisqualified,
			&team.Seed, &team.GroupNumber, &team.SeedingPosition, &teamSize, &memberUserID, &member.Nickname, &tokensPaid); err != nil {
			return nil, err
		}
		// One row per member: start a new team when the ID changes.
		if len(teams) == 0 || teams[len(teams)-1].ID != team.ID {
			teams = append(teams, team)
		}
		current := &teams[len(teams)-1]
		if memberUserID != nil {
			member.UserID = *memberUserID
			member.TokensPaid = *tokensPaid
			current.Members = append(current.Members, member)
		}
		current.IsComplete = len(current.Members) == teamSize
	}
	return teams, rows.Err()
}

// teamLabelExpression is the label of a team in SQL: team name or the captain's
// nickname (empty for a deleted account, see labelOrDeletedAccount). It expects the
// team as alias tt and its captain joined with captainJoinSQL as alias u.
const teamLabelExpression = `COALESCE(NULLIF(tt.name, ''), u.nickname, '')`

// captainJoinSQL joins the captain of the team tt as alias u (for teamLabelExpression).
const captainJoinSQL = `LEFT JOIN users u ON u.id = tt.captain_user_id`

// teamLabelSQL returns the label of a team (alias as parameter) as a subquery:
// team name or the captain's nickname.
func teamLabelSQL(alias string) string {
	return `(SELECT ` + teamLabelExpression + ` FROM tournament_teams tt
		` + captainJoinSQL + ` WHERE tt.id = ` + alias + `)`
}

// teamDisqualifiedSQL returns whether the team (alias as parameter) is disqualified; NULL for an empty slot.
func teamDisqualifiedSQL(alias string) string {
	return `(SELECT is_disqualified FROM tournament_teams WHERE id = ` + alias + `)`
}

// ListMatches returns all matches of a tournament by stage, group, round
// and position (stages in the order they are played; the
// third-place match after the knockout bracket) – with the references to follow-up matches.
func (s *Store) ListMatches(ctx context.Context, tournamentID int64) ([]Match, error) {
	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.stage, m.group_number, m.round, m.position, m.time_slot,
			m.winner_next_match_id, m.winner_next_slot, m.loser_next_match_id, m.loser_next_slot,
			m.team1_id, `+teamLabelSQL("m.team1_id")+`, `+teamDisqualifiedSQL("m.team1_id")+`,
			m.team2_id, `+teamLabelSQL("m.team2_id")+`, `+teamDisqualifiedSQL("m.team2_id")+`,
			m.score1, m.score2, m.winner_team_id, m.status, COALESCE(u.nickname, ''), m.note
		FROM tournament_matches m LEFT JOIN users u ON u.id = m.reported_by_user_id
		WHERE m.tournament_id = $1
		ORDER BY array_position(ARRAY['group', 'swiss', 'bracket', 'winners', 'losers', 'grand_final', 'playoff',
				'third_place'], m.stage),
			m.group_number, m.round, m.position`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []Match
	for rows.Next() {
		var match Match
		var winnerNextMatchID, loserNextMatchID, team1ID, team2ID *int64
		var winnerNextSlot, loserNextSlot *int
		var team1Label, team2Label *string
		var isTeam1Disqualified, isTeam2Disqualified *bool
		if err := rows.Scan(&match.ID, &match.Stage, &match.GroupNumber, &match.Round, &match.Position, &match.TimeSlot,
			&winnerNextMatchID, &winnerNextSlot, &loserNextMatchID, &loserNextSlot,
			&team1ID, &team1Label, &isTeam1Disqualified, &team2ID, &team2Label, &isTeam2Disqualified,
			&match.Score1, &match.Score2, &match.WinnerTeamID, &match.Status, &match.ReportedByNickname, &match.Note); err != nil {
			return nil, err
		}
		match.WinnerNext = newSlotRef(winnerNextMatchID, winnerNextSlot)
		match.LoserNext = newSlotRef(loserNextMatchID, loserNextSlot)
		match.Team1 = newTeamRef(team1ID, team1Label, isTeam1Disqualified)
		match.Team2 = newTeamRef(team2ID, team2Label, isTeam2Disqualified)
		matches = append(matches, match)
	}
	return matches, rows.Err()
}

// newTeamRef builds a TeamRef from nullable columns (nil = slot empty).
func newTeamRef(teamID *int64, label *string, isDisqualified *bool) *TeamRef {
	if teamID == nil {
		return nil
	}
	teamRef := &TeamRef{ID: *teamID}
	if label != nil {
		teamRef.Label = labelOrDeletedAccount(*label)
	}
	if isDisqualified != nil {
		teamRef.IsDisqualified = *isDisqualified
	}
	return teamRef
}

// ---------- Time slots ----------

// TimeSlots are the saved time slots of a tournament with what their names need (nameOf).
type TimeSlots struct {
	Starts             map[int]time.Time // start per time slot; the numbers are consecutive from 1, empty before the draw
	PreliminaryCount   int               // time slots of the group or Swiss stage, the first ones; 0 in modes without
	ThirdPlaceTimeSlot int               // time slot of the third-place match, 0 = none
}

// GetTimeSlots returns the time slots of the tournament; empty before the draw.
func (s *Store) GetTimeSlots(ctx context.Context, tournamentID int64) (TimeSlots, error) {
	return loadTimeSlots(ctx, s.db, tournamentID)
}

// loadTimeSlots is GetTimeSlots for the pool and for a transaction. One statement reads starts and matches, so that a
// draw or a reset in between cannot mix two states.
func loadTimeSlots(ctx context.Context, connection database.Querier, tournamentID int64) (TimeSlots, error) {
	rows, err := connection.Query(ctx, `SELECT slots.time_slot, slots.starts_at, stages.preliminary_count, stages.third_place_time_slot
		FROM tournament_time_slots slots
		CROSS JOIN (SELECT COALESCE(max(time_slot) FILTER (WHERE stage IN ('group', 'swiss')), 0) AS preliminary_count,
				COALESCE(max(time_slot) FILTER (WHERE stage = 'third_place'), 0) AS third_place_time_slot
			FROM tournament_matches WHERE tournament_id = $1) stages
		WHERE slots.tournament_id = $1`, tournamentID)
	if err != nil {
		return TimeSlots{}, err
	}
	defer rows.Close()
	timeSlots := TimeSlots{Starts: map[int]time.Time{}}
	for rows.Next() {
		var timeSlot int
		var startsAt time.Time
		if err := rows.Scan(&timeSlot, &startsAt, &timeSlots.PreliminaryCount, &timeSlots.ThirdPlaceTimeSlot); err != nil {
			return TimeSlots{}, err
		}
		timeSlots.Starts[timeSlot] = startsAt
	}
	return timeSlots, rows.Err()
}

// ListTimeSlotStarts returns the start of each time slot of a started
// tournament (key = time slot); empty before the start.
func (s *Store) ListTimeSlotStarts(ctx context.Context, tournamentID int64) (map[int]time.Time, error) {
	rows, err := s.db.Query(ctx, `SELECT time_slot, starts_at FROM tournament_time_slots WHERE tournament_id = $1`, tournamentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	timeSlotStarts := map[int]time.Time{}
	for rows.Next() {
		var timeSlot int
		var startsAt time.Time
		if err := rows.Scan(&timeSlot, &startsAt); err != nil {
			return nil, err
		}
		timeSlotStarts[timeSlot] = startsAt
	}
	return timeSlotStarts, rows.Err()
}
