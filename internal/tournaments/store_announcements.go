// Read-only queries for the tournament notifications: running tournaments that have begun and matches that
// can be played, with teams and members (types in announcements.go, Store in store.go).

package tournaments

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// ---------- Started tournaments ----------

// startedTournamentsSQL selects running tournaments with the start of time slot 1 and the
// newest log entry "started" (tournaments without one are left out). The caller appends
// the condition.
const startedTournamentsSQL = `
	SELECT t.id, t.event_id, start_entry.id, t.name, e.name, e.is_restricted, v.format, v.team_size = 1,
		first_slot.starts_at, t.submissions_end_at
	FROM tournaments t
	JOIN events e ON e.id = t.event_id
	JOIN tournament_template_versions v ON v.id = t.template_version_id
	JOIN tournament_time_slots first_slot ON first_slot.tournament_id = t.id AND first_slot.time_slot = 1
	JOIN LATERAL (SELECT l.id FROM tournament_log_entries l
		WHERE l.tournament_id = t.id AND l.action = '` + logActionStarted + `'
		ORDER BY l.id DESC LIMIT 1) start_entry ON true
	WHERE t.status = '` + StatusRunning + `' `

// ListStartedTournaments returns all running tournaments whose first time slot has begun
// by now, oldest start first, with their teams (without disqualified ones).
func (s *Store) ListStartedTournaments(ctx context.Context, now time.Time) ([]StartedTournament, error) {
	return s.listStartedTournaments(ctx, `AND first_slot.starts_at <= $1 ORDER BY first_slot.starts_at, t.id`, now)
}

// GetStartedTournament returns a running tournament with its teams; false if it is not
// running (any more) or was never started. Unlike ListStartedTournaments it does not ask
// whether the first time slot has begun – the sender uses it for a start it already knows.
func (s *Store) GetStartedTournament(ctx context.Context, tournamentID int64) (StartedTournament, bool, error) {
	startedTournaments, err := s.listStartedTournaments(ctx, `AND t.id = $1`, tournamentID)
	if err != nil || len(startedTournaments) == 0 {
		return StartedTournament{}, false, err
	}
	return startedTournaments[0], true, nil
}

// listStartedTournaments runs startedTournamentsSQL with a fixed condition (never user
// input) and adds the teams.
func (s *Store) listStartedTournaments(ctx context.Context, condition string, arguments ...any) ([]StartedTournament, error) {
	// 1. The tournaments
	rows, err := s.db.Query(ctx, startedTournamentsSQL+condition, arguments...)
	if err != nil {
		return nil, err
	}
	startedTournaments, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (StartedTournament, error) {
		var tournament StartedTournament
		err := row.Scan(&tournament.TournamentID, &tournament.EventID, &tournament.StartLogEntryID, &tournament.Name,
			&tournament.EventName, &tournament.IsEventRestricted, &tournament.Format, &tournament.IsSinglePlayer, &tournament.FirstTimeSlotStartsAt,
			&tournament.SubmissionsEndAt)
		return tournament, err
	})
	if err != nil || len(startedTournaments) == 0 {
		return nil, err
	}

	// 2. Their teams
	tournamentIDs := make([]int64, 0, len(startedTournaments))
	for _, tournament := range startedTournaments {
		tournamentIDs = append(tournamentIDs, tournament.TournamentID)
	}
	teamsByTournament, err := listAnnouncedTeams(ctx, s.db, tournamentIDs)
	if err != nil {
		return nil, err
	}
	for index := range startedTournaments {
		tournament := &startedTournaments[index]
		tournament.Teams = teamsByTournament[tournament.TournamentID]
		tournament.TeamCount = len(tournament.Teams)
	}
	return startedTournaments, nil
}

// ---------- Teams ----------

// announcedTeamRow is one member of a team as the team query returns it (MemberUserID nil:
// a team without members).
type announcedTeamRow struct {
	TournamentID int64
	TeamID       int64
	Label        string
	MemberUserID *int64
}

// listAnnouncedTeams returns the teams that are not disqualified of the given tournaments
// (key = tournament ID), in order of founding, members by account ID.
func listAnnouncedTeams(ctx context.Context, connection database.Querier, tournamentIDs []int64) (map[int64][]AnnouncedTeam, error) {
	rows, err := connection.Query(ctx, `
		SELECT tt.tournament_id, tt.id, `+teamLabelExpression+`, entry.user_id
		FROM tournament_teams tt
		`+captainJoinSQL+`
		LEFT JOIN tournament_entries entry ON entry.team_id = tt.id
		WHERE tt.tournament_id = ANY($1) AND NOT tt.is_disqualified
		ORDER BY tt.tournament_id, tt.created_at, tt.id, entry.user_id`, tournamentIDs)
	if err != nil {
		return nil, err
	}
	teamRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (announcedTeamRow, error) {
		var teamRow announcedTeamRow
		err := row.Scan(&teamRow.TournamentID, &teamRow.TeamID, &teamRow.Label, &teamRow.MemberUserID)
		return teamRow, err
	})
	if err != nil {
		return nil, err
	}
	return groupAnnouncedTeams(teamRows), nil
}

// ---------- Playable matches ----------

// playableMatchesSQL selects the playable matches (see PlayableMatch) as of $1; the caller
// appends further conditions.
const playableMatchesSQL = `
	SELECT m.id, m.tournament_id, t.event_id, t.name, m.note, slot.starts_at, m.team1_id, m.team2_id
	FROM tournament_matches m
	JOIN tournaments t ON t.id = m.tournament_id
	JOIN tournament_time_slots slot ON slot.tournament_id = m.tournament_id AND slot.time_slot = m.time_slot
	JOIN tournament_teams team1 ON team1.id = m.team1_id
	JOIN tournament_teams team2 ON team2.id = m.team2_id
	WHERE m.status = '` + competition.MatchPending + `' AND t.status = '` + StatusRunning + `'
		AND slot.starts_at <= $1 AND NOT team1.is_disqualified AND NOT team2.is_disqualified `

// playableMatchRow is a playable match before teams and label are filled in.
type playableMatchRow struct {
	match            PlayableMatch
	team1ID, team2ID int64
}

// ListPlayableMatches returns all matches that can be played by now (see PlayableMatch),
// earliest time slot first.
func (s *Store) ListPlayableMatches(ctx context.Context, now time.Time) ([]PlayableMatch, error) {
	return s.listPlayableMatches(ctx, `ORDER BY slot.starts_at, m.id`, now)
}

// GetPlayableMatch returns one match if it can still be played by now; false if it was
// played, reset, its tournament stopped or one of its teams was disqualified. The sender
// asks right before sending, so outdated messages are dropped.
func (s *Store) GetPlayableMatch(ctx context.Context, matchID int64, now time.Time) (PlayableMatch, bool, error) {
	playableMatches, err := s.listPlayableMatches(ctx, `AND m.id = $2`, now, matchID)
	if err != nil || len(playableMatches) == 0 {
		return PlayableMatch{}, false, err
	}
	return playableMatches[0], true, nil
}

// listPlayableMatches runs playableMatchesSQL with a fixed condition (never user input)
// and adds teams and labels. Everything is read in one read-only transaction, so matches,
// teams and the bracket fit together.
func (s *Store) listPlayableMatches(ctx context.Context, condition string, arguments ...any) ([]PlayableMatch, error) {
	var playableMatches []PlayableMatch
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		// 1. The matches
		rows, err := tx.Query(ctx, playableMatchesSQL+condition, arguments...)
		if err != nil {
			return err
		}
		matchRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (playableMatchRow, error) {
			var matchRow playableMatchRow
			err := row.Scan(&matchRow.match.MatchID, &matchRow.match.TournamentID, &matchRow.match.EventID,
				&matchRow.match.TournamentName, &matchRow.match.Note, &matchRow.match.TimeSlotStartsAt,
				&matchRow.team1ID, &matchRow.team2ID)
			return matchRow, err
		})
		if err != nil || len(matchRows) == 0 {
			return err
		}

		// 2. Teams and the bracket of each tournament involved (the bracket gives the
		//    round counts the labels need – "Finale" instead of "Runde 3")
		var tournamentIDs []int64
		statesByTournament := map[int64]*competition.State{}
		for _, matchRow := range matchRows {
			if _, isLoaded := statesByTournament[matchRow.match.TournamentID]; isLoaded {
				continue
			}
			tournament, err := getTournament(ctx, tx, matchRow.match.TournamentID)
			if err != nil {
				return err
			}
			state, err := loadBracketState(ctx, tx, tournament)
			if err != nil {
				return err
			}
			statesByTournament[tournament.ID] = state
			tournamentIDs = append(tournamentIDs, tournament.ID)
		}
		teamsByTournament, err := listAnnouncedTeams(ctx, tx, tournamentIDs)
		if err != nil {
			return err
		}

		// 3. Put it together
		for _, matchRow := range matchRows {
			match := matchRow.match
			teams := teamsByTournament[match.TournamentID]
			match.Team1 = findAnnouncedTeam(teams, matchRow.team1ID)
			match.Team2 = findAnnouncedTeam(teams, matchRow.team2ID)
			state := statesByTournament[match.TournamentID]
			if engineMatch := state.MatchByID(match.MatchID); engineMatch != nil {
				match.Label = matchLabelOf(state, engineMatch)
			}
			playableMatches = append(playableMatches, match)
		}
		return nil
	})
	return playableMatches, err
}
