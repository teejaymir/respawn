// The service: everything the pages and other packages do with tournaments. This file holds the service itself, the
// hook TeamChanged and what is read about events and tournaments; the use cases are split by task:
//   - service_templates.go     templates and their versions
//   - service_tournaments.go   creating and changing tournaments, seeding, draw and start
//   - service_registration.go  what participants do themselves: enter, found a team, join, leave
//   - service_teams.go         what the orga does with teams and entries, and who may no longer take part
//   - service_schedule.go      time slots, breaks and moving the schedule
//   - service_matches.go       matches: reports of the teams and results of the orga
//   - service_highscores.go    values of highscore tournaments
//   - service_control.go       interventions in a running tournament: next stage, swap, cancel, disqualify

package tournaments

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/hooks"
	"respawn/internal/ratelimit"
)

// maxTeamChangesPerHour is how often an account may change teams – found, join, remove a member, hand over the
// captaincy – within teamChangeWindow; dissolving counts, but is always possible. The counter lives in memory,
// because none of this is stored anywhere.
const (
	maxTeamChangesPerHour = 30
	teamChangeWindow      = time.Hour
)

// Service reads and changes the tournaments for the pages, the ticker and other areas.
type Service struct {
	db    *pgxpool.Pool
	store *Store

	// TeamChanged fires after participants changed a team in a way others should hear about: the captain dissolved
	// it, removed a member or handed over the captaincy. Not when a plain member leaves, and not for changes by the
	// orga. The receivers run in the request, so they should be quick (e.g. queue a message).
	TeamChanged *hooks.Hook[TeamChange]

	// teamChangeLimiter counts the changes of teams per account (maxTeamChangesPerHour in teamChangeWindow).
	teamChangeLimiter *ratelimit.Window
}

// NewService creates the service on the shared connection pool.
func NewService(db *pgxpool.Pool, log *slog.Logger) *Service {
	return &Service{db: db, store: NewStore(db), TeamChanged: hooks.New[TeamChange]("tournament team changed", log),
		teamChangeLimiter: ratelimit.NewWindow(maxTeamChangesPerHour, teamChangeWindow)}
}

// Limiters returns the counter of this package that turns people away, for the registry behind
// Admin → Sicherheit.
func (s *Service) Limiters() []ratelimit.Limiter {
	return []ratelimit.Limiter{{Name: ratelimit.LimiterTeamChanges, Window: s.teamChangeLimiter, Describe: ratelimit.DescribeUser}}
}

// ---------- Events and tournaments ----------

// GetEventInfo returns what tournaments need to know about their event; ErrEventNotFound.
func (s *Service) GetEventInfo(ctx context.Context, eventID int64) (EventInfo, error) {
	return s.store.GetEventInfo(ctx, eventID)
}

// ViewerStatus returns the registration status of an account in the event (empty = not registered).
func (s *Service) ViewerStatus(ctx context.Context, eventID, userID int64) (string, error) {
	return s.store.ViewerStatus(ctx, eventID, userID)
}

// TokenBalance returns the tokens an account spent in the event and the budget of the event.
func (s *Service) TokenBalance(ctx context.Context, eventID, userID int64) (spent, maxTokens int, err error) {
	return s.store.TokenBalance(ctx, eventID, userID)
}

// ListTournaments returns the tournaments of an event by start time.
func (s *Service) ListTournaments(ctx context.Context, eventID int64) ([]Tournament, error) {
	return s.store.ListTournaments(ctx, eventID)
}

// GetTournament returns a tournament with its template version; ErrTournamentNotFound.
func (s *Service) GetTournament(ctx context.Context, tournamentID int64) (Tournament, error) {
	return s.store.GetTournament(ctx, tournamentID)
}

// GetTournamentOfEvent is GetTournament for an address under an event; ErrTournamentNotFound also for a tournament of
// another event.
func (s *Service) GetTournamentOfEvent(ctx context.Context, eventID, tournamentID int64) (Tournament, error) {
	return s.store.GetTournamentOfEvent(ctx, eventID, tournamentID)
}

// ListOwnTournaments returns the tournaments of the event an account is entered in ("Meine LAN"), in the order of
// Store.ListEnteredTournaments, each with their team and, while it runs, the next match of that team. Whoever leaves a
// tournament while this reads finds it left out.
func (s *Service) ListOwnTournaments(ctx context.Context, eventID, userID int64) ([]OwnTournament, error) {
	enteredTournaments, err := s.store.ListEnteredTournaments(ctx, eventID, userID)
	if err != nil {
		return nil, err
	}
	// An event has few tournaments and a person enters a handful at most, so a few queries each are fine
	var ownTournaments []OwnTournament
	for _, tournament := range enteredTournaments {
		teams, err := s.store.ListTeams(ctx, tournament.ID)
		if err != nil {
			return nil, err
		}
		team, isInTeam := teamOfUser(teams, userID)
		if !isInTeam {
			continue
		}
		own := newOwnTournament(tournament, team, userID)
		if tournament.Status == StatusRunning {
			if own.NextMatch, err = s.loadNextOwnMatch(ctx, tournament.ID, team, userID); err != nil {
				return nil, err
			}
		}
		ownTournaments = append(ownTournaments, own)
	}
	return ownTournaments, nil
}

// loadNextOwnMatch returns the match the team plays next in a running tournament (nextOwnMatch); nil = none.
func (s *Service) loadNextOwnMatch(ctx context.Context, tournamentID int64, team Team, userID int64) (*OwnNextMatch, error) {
	matches, err := s.store.ListMatches(ctx, tournamentID)
	if err != nil {
		return nil, err
	}
	timeSlotStarts, err := s.store.ListTimeSlotStarts(ctx, tournamentID)
	if err != nil {
		return nil, err
	}
	return nextOwnMatch(matches, timeSlotStarts, team, userID), nil
}

// ListTeams returns the teams of a tournament in order of founding, with members (captain first).
func (s *Service) ListTeams(ctx context.Context, tournamentID int64) ([]Team, error) {
	return s.store.ListTeams(ctx, tournamentID)
}

// ---------- For the notifications ----------

// GetTeamMembership returns the standing of an account in a team; found is false when the team is gone.
func (s *Service) GetTeamMembership(ctx context.Context, teamID, userID int64) (membership TeamMembership, found bool, err error) {
	return s.store.GetTeamMembership(ctx, teamID, userID)
}

// ListStartedTournaments returns the running tournaments whose first time slot has begun, with their teams.
func (s *Service) ListStartedTournaments(ctx context.Context, now time.Time) ([]StartedTournament, error) {
	return s.store.ListStartedTournaments(ctx, now)
}

// GetStartedTournament returns a running tournament with its teams; false if it is not running (any more).
func (s *Service) GetStartedTournament(ctx context.Context, tournamentID int64) (StartedTournament, bool, error) {
	return s.store.GetStartedTournament(ctx, tournamentID)
}

// ListPlayableMatches returns the matches that can be played by now, earliest time slot first.
func (s *Service) ListPlayableMatches(ctx context.Context, now time.Time) ([]PlayableMatch, error) {
	return s.store.ListPlayableMatches(ctx, now)
}

// GetPlayableMatch returns a match if it can still be played by now.
func (s *Service) GetPlayableMatch(ctx context.Context, matchID int64, now time.Time) (PlayableMatch, bool, error) {
	return s.store.GetPlayableMatch(ctx, matchID, now)
}
