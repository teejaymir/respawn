// Finding new tournament starts and new pairings, each recorded once and queued per active channel in its own
// transaction, and what the baseline (service.go) records of the tournaments.

package notifications

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/tournaments"
)

// ---------- Scan ----------

// queueAnnouncements looks for new tournament starts and new pairings (only the kinds that
// at least one active channel wants) and queues their messages; it returns the number of
// queued messages. Tournament starts come first: the first matches they name count as
// announced, so the pairing scan then skips them.
func (s *Service) queueAnnouncements(ctx context.Context, activeDeliverers []deliverer, now time.Time) (int, error) {
	wantsTournamentStarts := isKindWanted(activeDeliverers, kindTournamentStarted) ||
		isKindWanted(activeDeliverers, kindChannelTournamentStarted)
	wantsNextMatches := isKindWanted(activeDeliverers, kindNextMatch)
	if !wantsTournamentStarts && !wantsNextMatches {
		return 0, nil
	}
	playableMatches, err := s.tournaments.ListPlayableMatches(ctx, now)
	if err != nil {
		return 0, err
	}
	queuedCount := 0

	// 1. Tournament starts
	if wantsTournamentStarts {
		startedTournaments, err := s.tournaments.ListStartedTournaments(ctx, now)
		if err != nil {
			return queuedCount, err
		}
		startLogEntryIDs := make([]int64, 0, len(startedTournaments))
		for _, tournament := range startedTournaments {
			startLogEntryIDs = append(startLogEntryIDs, tournament.StartLogEntryID)
		}
		announcedStarts, err := s.store.loadAnnouncedStarts(ctx, startLogEntryIDs)
		if err != nil {
			return queuedCount, err
		}
		for _, tournament := range startedTournaments {
			if announcedStarts[tournament.StartLogEntryID] {
				continue
			}
			count, err := s.queueTournamentStart(ctx, activeDeliverers, tournament, playableMatches, now)
			if err != nil {
				return queuedCount, err
			}
			queuedCount += count
		}
	}

	// 2. Next matches
	if wantsNextMatches {
		matchIDs := make([]int64, 0, len(playableMatches))
		for _, match := range playableMatches {
			matchIDs = append(matchIDs, match.MatchID)
		}
		announcedPairings, err := s.store.loadAnnouncedPairings(ctx, matchIDs)
		if err != nil {
			return queuedCount, err
		}
		for _, match := range playableMatches {
			if announcedPairings[pairingOf(match)] {
				continue
			}
			count, err := s.queueNextMatch(ctx, activeDeliverers, match, now)
			if err != nil {
				return queuedCount, err
			}
			queuedCount += count
		}
	}
	return queuedCount, nil
}

// ---------- Queueing ----------

// queueTournamentStart announces one tournament start and returns the number of queued
// messages: per active channel the channel post (Discord, when a channel is set; none for a
// restricted event) and a personal message per queueable recipient of every team, naming the team's first match if it
// can be played already (that pairing then counts as announced). If another run announced the
// start first, nothing is queued.
func (s *Service) queueTournamentStart(ctx context.Context, activeDeliverers []deliverer, tournament tournaments.StartedTournament,
	playableMatches []tournaments.PlayableMatch, now time.Time) (int, error) {
	// 1. Recipients per channel – read before the transaction; the deliverer checks them again anyway
	recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, kindTournamentStarted,
		collectMemberUserIDs(tournament.Teams))
	if err != nil {
		return 0, err
	}

	// 2. Announce and queue in one transaction
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		isExisting, err := lockTournamentsInTx(ctx, tx, tournament.TournamentID)
		if err != nil || !isExisting[tournament.TournamentID] {
			return 0, err
		}
		isNew, err := insertAnnouncedStartInTx(ctx, tx, tournament, now)
		if err != nil || !isNew {
			return 0, err // not new: another run was faster and queues the messages
		}
		messages, err := buildTournamentStartMessagesInTx(ctx, tx, activeDeliverers, recipientsByChannel, tournament, playableMatches, now)
		if err != nil {
			return 0, err
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}

// buildTournamentStartMessagesInTx returns the messages about a tournament start and records the first matches they
// name as announced. The transaction holds the tournament: a team that is gone gets no message, and a match that
// is gone or paired differently is not named.
func buildTournamentStartMessagesInTx(ctx context.Context, tx pgx.Tx, activeDeliverers []deliverer, recipientsByChannel map[string]map[int64]bool,
	tournament tournaments.StartedTournament, playableMatches []tournaments.PlayableMatch, now time.Time) ([]newMessage, error) {
	// 1. Which teams and matches are still there?
	teamIDs := make([]int64, 0, len(tournament.Teams))
	for _, team := range tournament.Teams {
		teamIDs = append(teamIDs, team.TeamID)
	}
	playableMatches = slices.DeleteFunc(slices.Clone(playableMatches), func(match tournaments.PlayableMatch) bool {
		return match.TournamentID != tournament.TournamentID
	})
	isExistingTeam, err := listExistingTeamsInTx(ctx, tx, tournament.TournamentID, teamIDs...)
	if err != nil {
		return nil, err
	}
	isExistingPairing, err := listExistingPairingsInTx(ctx, tx, playableMatches)
	if err != nil {
		return nil, err
	}

	// 2. The channel posts. The channel of the server is read by more people than a restricted event is for
	var messages []newMessage
	for _, channelDeliverer := range activeDeliverers {
		if !tournament.IsEventRestricted && channelDeliverer.isKindSwitchedOn(kindChannelTournamentStarted) &&
			channelDeliverer.hasPostChannel(kindChannelTournamentStarted) {
			messages = append(messages, newTournamentMessage(channelDeliverer.channel(), kindChannelTournamentStarted,
				nil, tournament.TournamentID, nil, nil, now))
		}
	}

	// 3. The personal messages, with the first match of the team
	for _, team := range tournament.Teams {
		if !isExistingTeam[team.TeamID] {
			continue
		}
		var firstMatchID *int64
		firstMatch, isPlayable := findFirstPlayableMatch(playableMatches, tournament.TournamentID, team.TeamID)
		if isPlayable && isExistingPairing[pairingOf(firstMatch)] {
			firstMatchID = &firstMatch.MatchID
			if _, err := insertAnnouncedPairingInTx(ctx, tx, pairingOf(firstMatch), now); err != nil {
				return nil, err
			}
		}
		messages = append(messages, buildPersonalMessages(activeDeliverers, recipientsByChannel, team.MemberUserIDs, func(channel string, recipientUserID int64) newMessage {
			return newTournamentMessage(channel, kindTournamentStarted, &recipientUserID, tournament.TournamentID, firstMatchID, &team.TeamID, now)
		})...)
	}
	return messages, nil
}

// queueNextMatch announces one pairing and queues a personal message per active channel for
// every queueable recipient of both teams; it returns their number. If another run announced
// the pairing first, nothing is queued.
func (s *Service) queueNextMatch(ctx context.Context, activeDeliverers []deliverer, match tournaments.PlayableMatch, now time.Time) (int, error) {
	// 1. Recipients per channel
	teams := []tournaments.AnnouncedTeam{match.Team1, match.Team2}
	recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, kindNextMatch, collectMemberUserIDs(teams))
	if err != nil {
		return 0, err
	}

	var messages []newMessage
	for _, team := range teams {
		messages = append(messages, buildPersonalMessages(activeDeliverers, recipientsByChannel, team.MemberUserIDs, func(channel string, recipientUserID int64) newMessage {
			return newTournamentMessage(channel, kindNextMatch, &recipientUserID, match.TournamentID, &match.MatchID, &team.TeamID, now)
		})...)
	}

	// 2. Announce and queue in one transaction
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		if _, err := lockTournamentsInTx(ctx, tx, match.TournamentID); err != nil {
			return 0, err
		}
		isExistingPairing, err := listExistingPairingsInTx(ctx, tx, []tournaments.PlayableMatch{match})
		if err != nil || !isExistingPairing[pairingOf(match)] {
			return 0, err // the tournament, the match or a team is gone, or the match is paired differently now
		}
		isNew, err := insertAnnouncedPairingInTx(ctx, tx, pairingOf(match), now)
		if err != nil || !isNew {
			return 0, err // not new: another run was faster and queues the messages
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}

// collectMemberUserIDs returns the accounts of all members of the teams.
func collectMemberUserIDs(teams []tournaments.AnnouncedTeam) []int64 {
	var memberUserIDs []int64
	for _, team := range teams {
		memberUserIDs = append(memberUserIDs, team.MemberUserIDs...)
	}
	return memberUserIDs
}

// findFirstPlayableMatch returns the first playable match of a team in a tournament (the
// list comes ordered by time slot).
func findFirstPlayableMatch(playableMatches []tournaments.PlayableMatch, tournamentID, teamID int64) (tournaments.PlayableMatch, bool) {
	for _, match := range playableMatches {
		if match.TournamentID == tournamentID && match.HasTeam(teamID) {
			return match, true
		}
	}
	return tournaments.PlayableMatch{}, false
}

// ---------- Baseline ----------

// recordRunningTournamentsInTx records starts and pairings as announced; tournaments and matches that are gone are left out.
func recordRunningTournamentsInTx(ctx context.Context, tx pgx.Tx, startedTournaments []tournaments.StartedTournament,
	playableMatches []tournaments.PlayableMatch, now time.Time) error {
	isExisting, err := lockTournamentsInTx(ctx, tx, tournamentIDsOf(startedTournaments, playableMatches)...)
	if err != nil {
		return err
	}
	for _, tournament := range startedTournaments {
		if !isExisting[tournament.TournamentID] {
			continue
		}
		if _, err := insertAnnouncedStartInTx(ctx, tx, tournament, now); err != nil {
			return err
		}
	}
	isExistingPairing, err := listExistingPairingsInTx(ctx, tx, playableMatches)
	if err != nil {
		return err
	}
	for _, match := range playableMatches {
		if !isExistingPairing[pairingOf(match)] {
			continue
		}
		if _, err := insertAnnouncedPairingInTx(ctx, tx, pairingOf(match), now); err != nil {
			return err
		}
	}
	return nil
}

// tournamentIDsOf returns the tournaments of the started tournaments and playable matches (an ID
// may appear more than once).
func tournamentIDsOf(startedTournaments []tournaments.StartedTournament, playableMatches []tournaments.PlayableMatch) []int64 {
	tournamentIDs := make([]int64, 0, len(startedTournaments)+len(playableMatches))
	for _, tournament := range startedTournaments {
		tournamentIDs = append(tournamentIDs, tournament.TournamentID)
	}
	for _, match := range playableMatches {
		tournamentIDs = append(tournamentIDs, match.TournamentID)
	}
	return tournamentIDs
}
