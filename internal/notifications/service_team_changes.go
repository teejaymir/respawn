// Messages about a change of a tournament team that one of its participants made
// (internal/tournaments reports them through its hook TeamChanged, wired in
// internal/app): the captain dissolved the team, removed a member or handed over the
// captaincy. Personal messages to the affected members only, topic "tournaments", on every
// active channel that carries it (Discord, e-mail, push).
//
//   - tournament_team_dissolved: to every other member. The team no longer exists, so the row carries the team
//     name (team_name) instead of team_id.
//   - tournament_member_removed: to the removed member; the row carries team_id and the team name, because the
//     team may be dissolved before the message is sent. That only empties team_id (ON DELETE SET NULL).
//   - tournament_captain_assigned: to the new captain; team_id is set.
//
// A captain can change a team as often as they like, so a message never joins older ones: per recipient,
// tournament and channel at most one of the three kinds waits, the one about the latest change. The one it
// replaces is dropped as outdated. Otherwise two accounts could fill the queue and delay everybody's messages.
//
// Like every kind the messages are built when sending from the current state: a removal is
// outdated once the member is back in the team, a captaincy once the person is no longer
// captain or the team is gone; a dissolved team, and a removal from a team that is gone by now, stay true as
// long as the tournament exists. The acting person is
// never told (the hook leaves them out).

package notifications

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/discord"
	"respawn/internal/messages"
	"respawn/internal/tournaments"
	"respawn/web"
)

// maxTeamNameLength is the longest team name the database stores (tournament_teams.name and
// notification_messages.team_name); a longer value is cut before it is queued.
const maxTeamNameLength = 40

// TeamChangeEmailData feeds tournament_team_dissolved, tournament_member_removed and
// tournament_captain_assigned. Team is the name as typed (the mail templates escape it; for
// a team of size 1 it can be empty).
type TeamChangeEmailData struct {
	Tournament string
	Team       string
	Link       string // the public tournament page
}

// teamChangeText is the data of the Discord direct message about a team change (values masked).
type teamChangeText struct {
	Tournament string
	Team       string
	Link       string
}

// teamChangeSubject is what a team change message is about, as it is now.
type teamChangeSubject struct {
	TournamentID   int64
	EventID        int64
	TournamentName string
	TeamName       string
}

// ---------- Queueing ----------

// QueueTournamentTeamChange queues the message about a team change to every affected member
// on every active channel that delivers it and can reach the account (linked, confirmed
// address, device …, with "Turniere / <channel>" switched on – accounts that switched it off
// get no row, like for tournament starts), then wakes the senders. All rows are written in one
// transaction. A change without affected members or of an unknown kind does nothing. It is a
// receiver of the hook tournaments.Service.TeamChanged, which only logs its error.
func (s *Service) QueueTournamentTeamChange(ctx context.Context, change tournaments.TeamChange) error {
	// 1. What to queue, and for whom
	kind, isKnown := kindOfTeamChange(change.Kind)
	if !isKnown || len(change.AffectedUserIDs) == 0 {
		return nil
	}
	activeDeliverers := s.listActiveDeliverers()
	if !isKindWanted(activeDeliverers, kind) {
		return nil
	}
	affectedUserIDs := slices.Clone(change.AffectedUserIDs)
	slices.Sort(affectedUserIDs)
	affectedUserIDs = slices.Compact(affectedUserIDs)
	recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, kind, affectedUserIDs)
	if err != nil {
		return err
	}
	var targets []messageTarget
	for _, userID := range affectedUserIDs {
		for _, channelDeliverer := range activeDeliverers {
			if recipientsByChannel[channelDeliverer.channel()][userID] {
				targets = append(targets, messageTarget{UserID: userID, Channel: channelDeliverer.channel()})
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}

	// 2. One row per member and channel, in one transaction
	queuedCount, err := s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		return queueTeamChangeInTx(ctx, tx, kind, change, affectedUserIDs, targets)
	})
	if err != nil {
		return err
	}
	if queuedCount > 0 {
		s.signalQueued()
	}
	return nil
}

// queueTeamChangeInTx queues the message about a team change to the targets, in place of what still waits
// for them, and returns the number of new rows. The change was committed before, so by now anything it
// refers to may be gone, and a later change may have been faster:
//   - without the tournament there is nothing left to tell, and without the team nobody is its captain. Who was
//     removed from a team that is gone by now is still told; a dissolved team is expected to be gone;
//   - an account that is gone is left out, the others are told;
//   - who has a message about a later change keeps it and gets none about this one.
//
// The locks come in the order of the application: tournament, accounts, waiting messages.
func queueTeamChangeInTx(ctx context.Context, tx pgx.Tx, kind string, change tournaments.TeamChange, affectedUserIDs []int64,
	targets []messageTarget) (int, error) {
	// 1. Is everything still there?
	isFound, err := lockTournamentForTeamChangeInTx(ctx, tx, change.TournamentID)
	if err != nil || !isFound {
		return 0, err
	}
	if kind != kindTournamentTeamDissolved {
		isExistingTeam, err := listExistingTeamsInTx(ctx, tx, change.TournamentID, change.TeamID)
		if err != nil {
			return 0, err
		}
		if !isExistingTeam[change.TeamID] {
			if kind != kindTournamentMemberRemoved {
				return 0, nil
			}
			change.TeamID = 0 // the row carries the name
		}
	}
	isExisting, err := auth.LockUsersInTx(ctx, tx, affectedUserIDs)
	if err != nil {
		return 0, err
	}

	// 2. Replace what waits, except for those who know of a later change
	targetsWithNewer, err := listNewerTeamChangesInTx(ctx, tx, change.TournamentID, affectedUserIDs, change.ChangedAt)
	if err != nil {
		return 0, err
	}
	targets = slices.DeleteFunc(targets, func(target messageTarget) bool {
		return !isExisting[target.UserID] || slices.Contains(targetsWithNewer, target)
	})
	if err := dropWaitingTeamChangesInTx(ctx, tx, change.TournamentID, targets); err != nil {
		return 0, err
	}
	messages := make([]newMessage, 0, len(targets))
	for _, target := range targets {
		messages = append(messages, newTeamChangeMessage(target.Channel, kind, target.UserID, change))
	}
	return queueMessagesInTx(ctx, tx, messages) // locks the accounts again, which this transaction holds already
}

// kindOfTeamChange maps what the tournaments package reports to the kind of message; false
// for an unknown kind of change.
func kindOfTeamChange(changeKind tournaments.TeamChangeKind) (string, bool) {
	switch changeKind {
	case tournaments.TeamChangeDissolved:
		return kindTournamentTeamDissolved, true
	case tournaments.TeamChangeMemberRemoved:
		return kindTournamentMemberRemoved, true
	case tournaments.TeamChangeCaptainAssigned:
		return kindTournamentCaptainAssigned, true
	}
	return "", false
}

// newTeamChangeMessage builds the row for one recipient, created at the moment of the change
// (listNewerTeamChangesInTx compares it). A dissolved team has no team_id (the team is gone) but carries its name, a
// removal carries both; change.TeamID 0 = the team is gone by now. A new captain only references the team.
func newTeamChangeMessage(channel, kind string, recipientUserID int64, change tournaments.TeamChange) newMessage {
	message := newTournamentMessage(channel, kind, &recipientUserID, change.TournamentID, nil, nil, change.ChangedAt)
	message.ExpiresAt = change.ChangedAt.Add(lifetimeOf(kind))
	if kind == kindTournamentTeamDissolved || kind == kindTournamentMemberRemoved {
		teamName := web.TruncateRunes(change.TeamName, maxTeamNameLength)
		message.TeamName = &teamName
	}
	if kind != kindTournamentTeamDissolved && change.TeamID != 0 {
		message.TeamID = &change.TeamID
	}
	return message
}

// ---------- Building the message ----------

// loadTeamChangeSubject loads the tournament and the team name a team change message is about;
// false when the message is outdated: the tournament is gone; for a removal the recipient is a
// member of the team again; for a new captain the recipient is no longer captain of the team
// or the team is gone. A dissolved team stays true (the recipient may have found another team), and so does a
// removal from a team that is gone by now; both name the team as it was called then.
func (s *Service) loadTeamChangeSubject(ctx context.Context, message queuedMessage) (teamChangeSubject, bool, error) {
	if message.TournamentID == nil || message.RecipientUserID == nil {
		return teamChangeSubject{}, false, nil
	}
	tournament, err := s.tournaments.GetTournament(ctx, *message.TournamentID)
	if errors.Is(err, tournaments.ErrTournamentNotFound) {
		return teamChangeSubject{}, false, nil
	}
	if err != nil {
		return teamChangeSubject{}, false, err
	}
	subject := teamChangeSubject{TournamentID: tournament.ID, EventID: tournament.EventID, TournamentName: tournament.Name}

	// 1. The team as it is now; the row may still name one that was dissolved after it was claimed
	var membership tournaments.TeamMembership
	isTeamFound := false
	if message.TeamID != nil {
		if membership, isTeamFound, err = s.tournaments.GetTeamMembership(ctx, *message.TeamID, *message.RecipientUserID); err != nil {
			return teamChangeSubject{}, false, err
		}
	}
	if !isTeamFound {
		if message.TeamName == nil { // a new captain: without the team there is nothing to be captain of
			return teamChangeSubject{}, false, nil
		}
		subject.TeamName = *message.TeamName
		return subject, true, nil
	}

	// 2. Still true?
	if (message.Kind == kindTournamentMemberRemoved && membership.IsMember) ||
		(message.Kind == kindTournamentCaptainAssigned && !membership.IsCaptain) {
		return teamChangeSubject{}, false, nil
	}
	subject.TeamName = membership.TeamName
	return subject, true, nil
}

// buildTeamChangeEmail builds the mail (and, through it, the push message) of a team change;
// false when it is outdated (loadTeamChangeSubject).
func (s *Service) buildTeamChangeEmail(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	subject, isCurrent, err := s.loadTeamChangeSubject(ctx, message)
	if err != nil || !isCurrent {
		return emailContent{}, false, err
	}
	data := TeamChangeEmailData{
		Tournament: subject.TournamentName,
		Team:       subject.TeamName,
		Link:       tournamentLink(publicURL, subject.EventID, subject.TournamentID),
	}
	return emailContent{templateName: message.Kind, data: data}, true, nil
}

// buildTeamChangeDirectMessage builds the Discord direct message of a team change; the
// tournament and team names are masked (they are user input and must neither format the
// message nor fake a link). False when it is outdated.
func (s *Service) buildTeamChangeDirectMessage(ctx context.Context, message queuedMessage) (string, bool, error) {
	subject, isCurrent, err := s.loadTeamChangeSubject(ctx, message)
	if err != nil || !isCurrent {
		return "", false, err
	}
	return composeTeamChange(message.Kind, subject, s.sitePublicURL()), true, nil
}

// composeTeamChange writes the direct message of a team change of the given kind.
func composeTeamChange(kind string, subject teamChangeSubject, publicURL string) string {
	text := teamChangeText{
		Tournament: discord.EscapeMarkdown(subject.TournamentName),
		Team:       discord.EscapeMarkdown(subject.TeamName),
		Link:       tournamentLink(publicURL, subject.EventID, subject.TournamentID),
	}
	switch kind {
	case kindTournamentTeamDissolved:
		return discord.CutMessage(messages.TextWith("notifications.discord_team_dissolved", text))
	case kindTournamentMemberRemoved:
		return discord.CutMessage(messages.TextWith("notifications.discord_team_member_removed", text))
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_team_captain_assigned", text))
}
