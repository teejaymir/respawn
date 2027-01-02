// Database access for the orga's interventions in teams: the persons the orga can
// enter (search), add a member, rename, change captain, swap one member for another
// person, disqualify and lift the disqualification.
//
// Each function locks the tournament (lockTournament), so that registration, matches
// and interventions do not work on the same tournament at the same time. Cancelled
// tournaments are frozen (ErrTournamentCancelled). Each intervention writes
// a log entry with team_id in the same transaction, so that it appears on the
// team page. What happens to the teams of a deleted captain is in store_deletion.go.

package tournaments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/attendance"
	"respawn/internal/database"
	"respawn/internal/tournaments/competition"
)

// ---------- Shared ----------

// lockedTeam is a team that was read under the tournament lock.
type lockedTeam struct {
	id             int64
	name           string
	captainUserID  int64
	isDisqualified bool
	label          string // team name or nickname for team size 1
}

// lockTeamOfTournament locks the tournament and reads the team. Cancelled →
// ErrTournamentCancelled; if the team does not belong to the tournament → ErrTeamNotFound
// (otherwise it could be changed via the address of another tournament).
func lockTeamOfTournament(ctx context.Context, tx pgx.Tx, tournamentID, teamID int64) (Tournament, lockedTeam, error) {
	tournament, err := lockTournament(ctx, tx, tournamentID)
	if err != nil {
		return Tournament{}, lockedTeam{}, err
	}
	if tournament.IsCancelled() {
		return Tournament{}, lockedTeam{}, ErrTournamentCancelled
	}
	team, err := findLockedTeam(ctx, tx, tournamentID, teamID)
	if err != nil {
		return Tournament{}, lockedTeam{}, err
	}
	return tournament, team, nil
}

// findLockedTeam reads a team of a tournament the caller has locked; ErrTeamNotFound if it does not belong to it.
func findLockedTeam(ctx context.Context, tx pgx.Tx, tournamentID, teamID int64) (lockedTeam, error) {
	team := lockedTeam{id: teamID}
	err := tx.QueryRow(ctx, `SELECT name, captain_user_id, is_disqualified, `+teamLabelSQL("$1::bigint")+`
		FROM tournament_teams WHERE id = $1 AND tournament_id = $2`, teamID, tournamentID).
		Scan(&team.name, &team.captainUserID, &team.isDisqualified, &team.label)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedTeam{}, ErrTeamNotFound
	}
	team.label = labelOrDeletedAccount(team.label)
	return team, err
}

// nicknameOfTeamMember returns the nickname of a member of the team;
// ErrNotEntered if the person is not in this team.
func nicknameOfTeamMember(ctx context.Context, tx pgx.Tx, teamID, userID int64) (string, error) {
	var nickname string
	err := tx.QueryRow(ctx, `SELECT COALESCE(u.nickname, '') FROM tournament_entries e
		LEFT JOIN users u ON u.id = e.user_id WHERE e.team_id = $1 AND e.user_id = $2`, teamID, userID).Scan(&nickname)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotEntered
	}
	return nickname, err
}

// lockNewCaptain returns the nickname of the member who becomes captain (ErrNotEntered if the
// person is not in this team) and keeps the account from being deleted until the end of the
// transaction. The tournament lock is not enough: captain_user_id has no foreign key, so without the
// account a deletion that is just finishing would leave a team with a deleted captain. It now waits
// and then finds the person as captain. The account that acts is locked in the same call and returned for the log. Only call
// it if the captain really changes – it can wait for a deletion.
func lockNewCaptain(ctx context.Context, tx pgx.Tx, teamID, userID, actorUserID int64) (string, lockedActor, error) {
	actor, err := lockActor(ctx, tx, actorUserID, userID)
	if err != nil {
		return "", lockedActor{}, err
	}
	nickname, err := nicknameOfTeamMember(ctx, tx, teamID, userID)
	return nickname, actor, err
}

// ---------- Name and captain ----------

// RenameTeam gives a team (team size > 1) a new name. Unchanged
// name: nothing to do, no log entry. Errors: ErrInvalidTeamName,
// ErrTournamentNotFound, ErrTournamentCancelled, ErrTeamNotFound,
// ErrWrongTeamSize, ErrTeamNameTaken.
func (s *Store) RenameTeam(ctx context.Context, tournamentID, teamID int64, name string, actorUserID int64) error {
	name, err := normalizeTeamName(name)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize // one-person teams are named like their participant
		}
		if name == team.name {
			return nil
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE tournament_teams SET name = $2 WHERE id = $1`, teamID, name)
		if database.IsUniqueViolation(err, "tournament_teams_name_key") {
			return ErrTeamNameTaken
		}
		if err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionTeamRenamed, Details: LogDetails{Team: team.name, OtherTeam: name}})
	})
}

// ChangeCaptain makes a member of the team (team size > 1) the captain.
// If it already is, nothing happens. Errors: ErrTournamentNotFound,
// ErrTournamentCancelled, ErrTeamNotFound, ErrWrongTeamSize, ErrNotEntered
// (not in this team).
func (s *Store) ChangeCaptain(ctx context.Context, tournamentID, teamID, newCaptainUserID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		if newCaptainUserID == team.captainUserID {
			return nil
		}
		nickname, actor, err := lockNewCaptain(ctx, tx, teamID, newCaptainUserID, actorUserID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET captain_user_id = $2 WHERE id = $1`, teamID, newCaptainUserID); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionCaptainChanged, Details: LogDetails{Nickname: nickname, Team: team.label}})
	})
}

// ---------- Persons the orga can enter ----------

// EntryCandidate is a person the orga can enter in a tournament (as participant, captain of a
// new team, new member or replacement): eligible, active account, not yet in the tournament and
// with enough free tokens.
type EntryCandidate struct {
	UserID     int64
	Nickname   string
	FreeTokens int // budget of the event minus all tokens paid in the event
}

// ListEntryCandidates returns all persons the orga can enter in the tournament, by nickname –
// for the choice "Tauschen gegen …" on the team page.
func (s *Store) ListEntryCandidates(ctx context.Context, tournamentID int64) ([]EntryCandidate, error) {
	return listEntryCandidates(ctx, s.db, tournamentID, "")
}

// SearchEntryCandidates returns up to limit persons the orga can enter in the tournament whose
// nickname contains query (ListEntryCandidates); hasMore reports that there are further hits.
// Empty query = no hits.
func (s *Store) SearchEntryCandidates(ctx context.Context, tournamentID int64, query string, limit int) (candidates []EntryCandidate, hasMore bool, err error) {
	searchPattern := database.SearchPattern(query)
	if searchPattern == "" {
		return nil, false, nil
	}
	candidates, err = listEntryCandidates(ctx, s.db, tournamentID, searchPattern)
	if err != nil || len(candidates) <= limit {
		return candidates, false, err
	}
	return candidates[:limit], true, nil
}

// listEntryCandidates reads the persons the orga can enter, by nickname – the same rules as
// checkCanEnter; searchPattern (database.SearchPattern, empty = all) filters the nickname.
// Eligibility is checked in Go with attendance.Rules, so that the rule lives in
// one place – that is also why a search cannot use LIMIT in SQL (the list is no longer than the
// attendees of one event).
func listEntryCandidates(ctx context.Context, connection database.Querier, tournamentID int64, searchPattern string) ([]EntryCandidate, error) {
	rows, err := connection.Query(ctx, `
		SELECT a.user_id, u.nickname, ev.max_tournament_tokens - spent.tokens AS free_tokens,
			a.status, ev.entry_fee_cents, ev.can_orga_join_tournaments
		FROM tournaments t
		JOIN events ev ON ev.id = t.event_id
		JOIN event_attendees a ON a.event_id = ev.id
		JOIN users u ON u.id = a.user_id
		CROSS JOIN LATERAL (SELECT `+spentTokensSQL("ev.id", "a.user_id")+` AS tokens) spent
		WHERE t.id = $1
			AND u.is_active
			AND ($2::text = '' OR u.nickname ILIKE $2)
			AND NOT EXISTS (SELECT 1 FROM tournament_entries WHERE tournament_id = t.id AND user_id = a.user_id)
			AND ev.max_tournament_tokens - spent.tokens >= t.token_cost
		ORDER BY lower(u.nickname), u.id`, tournamentID, searchPattern)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []EntryCandidate
	for rows.Next() {
		var candidate EntryCandidate
		var attendeeStatus string
		var entryFeeCents int
		var canOrgaJoin bool
		if err := rows.Scan(&candidate.UserID, &candidate.Nickname, &candidate.FreeTokens, &attendeeStatus, &entryFeeCents, &canOrgaJoin); err != nil {
			return nil, err
		}
		rules := attendance.Rules{IsFree: attendance.IsFree(entryFeeCents), CanOrgaJoinTournaments: canOrgaJoin}
		if rules.CanPlay(attendeeStatus) {
			candidates = append(candidates, candidate)
		}
	}
	return candidates, rows.Err()
}

// ---------- Add member ----------

// AddMember: the orga adds a person to a team (team size > 1) without the team password and
// books their tokens – in every phase except "abgebrochen": at the orga desk during the
// registration, or after the start for a team that lost a member (deleted account). Errors:
// ErrTournamentNotFound, ErrTournamentCancelled, ErrTeamNotFound, ErrWrongTeamSize, ErrTeamFull
// and those of checkCanEnter (ErrNotEligible, ErrAlreadyEntered, ErrNotEnoughTokens).
// actorUserID goes into the log.
func (s *Store) AddMember(ctx context.Context, tournamentID, teamID, userID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock, check the team – the tournament lock also keeps concurrent joins
		// from overfilling it
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if tournament.Version.TeamSize == 1 {
			return ErrWrongTeamSize
		}
		var memberCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tournament_entries WHERE team_id = $1`, teamID).Scan(&memberCount); err != nil {
			return err
		}
		if memberCount >= tournament.Version.TeamSize {
			return ErrTeamFull
		}

		// 2. Check the person – as at registration, but without "Anmeldung offen"
		// (beginRegistration) and without the team password
		event, err := getEventInfo(ctx, tx, tournament.EventID)
		if err != nil {
			return err
		}
		registration := registrationContext{tournament: tournament, event: event}
		if err := checkCanEnter(ctx, tx, registration, userID); err != nil {
			return err
		}

		// 3. Lock whoever acts, enter and log
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		if err := insertEntry(ctx, tx, registration, teamID, userID); err != nil {
			return err
		}
		nickname, err := nicknameOfTeamMember(ctx, tx, teamID, userID)
		if err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionMemberAdded, Details: LogDetails{Nickname: nickname, Team: team.label}})
	})
}

// ---------- Swap member ----------

// ReplaceMember swaps a member for another person – in every phase
// except "abgebrochen". The old entry disappears (tokens refunded), the
// new one pays the tournament costs; if the old one was captain, the new one becomes captain.
// Errors: ErrTournamentNotFound, ErrTournamentCancelled, ErrTeamNotFound,
// ErrNotEntered (userID not in the team) and those of checkCanEnter
// (ErrNotEligible, ErrAlreadyEntered, ErrNotEnoughTokens) for the replacement.
func (s *Store) ReplaceMember(ctx context.Context, tournamentID, teamID, userID, replacementUserID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock, check team and old member
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if _, err := nicknameOfTeamMember(ctx, tx, teamID, userID); err != nil {
			return err
		}

		// 2. Check the replacement – as at registration, but without "Anmeldung offen"
		// (beginRegistration), because swapping also happens in a running tournament
		event, err := getEventInfo(ctx, tx, tournament.EventID)
		if err != nil {
			return err
		}
		registration := registrationContext{tournament: tournament, event: event}
		if err := checkCanEnter(ctx, tx, registration, replacementUserID); err != nil {
			return err
		}

		// 3. Lock whoever acts. If that is the old member, their account may be deleted just now
		// and the entry gone after the wait
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		previousNickname, err := nicknameOfTeamMember(ctx, tx, teamID, userID)
		if err != nil {
			return err
		}

		// 4. Swap: first move the captain role, then delete the old entry
		// (refunded) and create the new one (pays token_cost)
		if team.captainUserID == userID {
			if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET captain_user_id = $2 WHERE id = $1`, teamID, replacementUserID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tournament_entries WHERE team_id = $1 AND user_id = $2`, teamID, userID); err != nil {
			return err
		}
		if err := insertEntry(ctx, tx, registration, teamID, replacementUserID); err != nil {
			return err
		}

		// 5. Log
		var replacementNickname string
		if err := tx.QueryRow(ctx, `SELECT nickname FROM users WHERE id = $1`, replacementUserID).Scan(&replacementNickname); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionMemberReplaced, Details: LogDetails{Nickname: previousNickname,
				Replacement: replacementNickname, Team: team.label, IsSinglePlayer: tournament.Version.TeamSize == 1,
				IsCaptain: team.captainUserID == userID && tournament.Version.TeamSize > 1}})
	})
}

// ---------- Disqualification ----------

// DisqualifyTeam disqualifies a team in a running or finished tournament:
// the engine awards its current match as a walkover to the opponent (see
// competition.State.Disqualify), the team stays marked in the bracket. With
// areTokensRefunded all members get their tokens back (tokens_paid 0).
// Errors: ErrReasonTooLong, ErrTournamentNotFound, ErrTournamentCancelled,
// ErrTeamNotFound, competition.ErrTeamNotInBracket (team in no match),
// ErrNotStarted (registration phase or drawn – there one removes the team resp. withdraws the draw),
// competition.ErrAlreadyDisqualified. isFinished reports whether the walkovers have finished the tournament.
func (s *Store) DisqualifyTeam(ctx context.Context, tournamentID, teamID int64, areTokensRefunded bool, reason string, actorUserID int64) (isFinished bool, err error) {
	reason, err = normalizeReason(reason)
	if err != nil {
		return false, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock and check
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if !tournament.HasStarted() {
			return ErrNotStarted
		}
		// Before the matches are read: they name who reported a result, which may be the account being deleted
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}

		// 2. Engine: disqualify, save changed matches, update the status
		// afterwards. Highscore has no matches – there the marker is enough
		// (the leaderboard leaves out disqualified teams).
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		if tournament.Version.Format == competition.FormatHighscore {
			if state.IsDisqualified(teamID) {
				return competition.ErrAlreadyDisqualified
			}
		} else if err := state.Disqualify(teamID); err != nil {
			return err
		}
		if err := saveBracketState(ctx, tx, state); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET is_disqualified = true WHERE id = $1`, teamID); err != nil {
			return err
		}
		if areTokensRefunded {
			if _, err := tx.Exec(ctx, `UPDATE tournament_entries SET tokens_paid = 0 WHERE team_id = $1`, teamID); err != nil {
				return err
			}
		}
		if isFinished, err = syncFinishedStatus(ctx, tx, tournament, state); err != nil {
			return err
		}

		// 3. Log with the matches that were awarded as walkovers as a result
		teamLabels, err := loadTeamLabels(ctx, tx, tournamentID)
		if err != nil {
			return err
		}
		var walkovers []LogWalkover
		for _, match := range state.ChangedMatches() {
			if match.Status == competition.MatchWalkover && match.WinnerID != nil {
				walkovers = append(walkovers, LogWalkover{Match: matchLabelPartsOf(state, match), Winner: teamLabels[*match.WinnerID]})
			}
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionTeamDisqualified, Reason: reason,
			Details: LogDetails{Team: team.label, IsSinglePlayer: tournament.Version.TeamSize == 1,
				IsTokensRefunded: areTokensRefunded, Walkovers: walkovers}})
	})
	return isFinished, err
}

// LiftDisqualification lifts the disqualification. Walkover matches
// stay (the orga resets them if needed on the match page),
// refunded tokens too. Errors: ErrTournamentNotFound,
// ErrTournamentCancelled, ErrTeamNotFound, ErrNotStarted (drawn: the team is not in the
// bracket, so lifting would leave it in limbo – withdraw the draw first),
// competition.ErrNotDisqualified.
func (s *Store) LiftDisqualification(ctx context.Context, tournamentID, teamID, actorUserID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tournament, team, err := lockTeamOfTournament(ctx, tx, tournamentID, teamID)
		if err != nil {
			return err
		}
		if tournament.IsDrawn() {
			return ErrNotStarted
		}
		actor, err := lockActor(ctx, tx, actorUserID)
		if err != nil {
			return err
		}
		state, err := loadBracketState(ctx, tx, tournament)
		if err != nil {
			return err
		}
		if err := state.LiftDisqualification(teamID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tournament_teams SET is_disqualified = false WHERE id = $1`, teamID); err != nil {
			return err
		}
		return insertLogEntry(ctx, tx, actor, logEntryInput{TournamentID: tournamentID, TeamID: &teamID,
			Action: logActionDisqualificationLifted, Details: LogDetails{Team: team.label}})
	})
}
