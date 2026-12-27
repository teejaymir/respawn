// Support ticket messages: queueing them per active channel when internal/support reports a
// committed change (QueueTicketMessages, wired to the hook support.Service.TicketChanged in
// internal/app) and finding the current recipient and ticket right before sending (the Discord texts are in
// discord_ticket_texts.go).

package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
	"respawn/internal/support"
)

// ---------- Queueing ----------

// QueueTicketMessages queues the messages for a committed ticket change (see the package
// comment, rule 4) on every active channel – for a new ticket also the messages to the
// support team (newSupportTeamMessages) – and wakes the sender. Nothing happens while no
// channel is on; each kind needs the channel's switch (Admin → Discord), a channel post also a
// channel to go to. Personal messages are only queued for accounts the channel can reach
// (queueableRecipients) and never for the member who made the change. It runs inside the
// request and must not fail it: errors are logged as warnings.
func (s *Service) QueueTicketMessages(ctx context.Context, change support.TicketChange) {
	activeDeliverers := s.listActiveDeliverers()
	if len(activeDeliverers) == 0 {
		return
	}
	now := s.now()
	ticket := change.Ticket
	var postID *int64
	if change.Post != nil {
		postID = &change.Post.ID
	}

	// 1. Which messages the change asks for
	var channelPostKind string
	var personalMessageKind string
	var recipientUserID int64
	switch change.Kind {
	case support.ChangeCreated:
		channelPostKind = kindChannelTicketCreated
	case support.ChangeUserReplied:
		channelPostKind = kindChannelTicketUserReply
		if ticket.AssigneeUserID != nil {
			personalMessageKind, recipientUserID = kindTicketUserReply, *ticket.AssigneeUserID
		}
	case support.ChangeAssigned:
		personalMessageKind, recipientUserID = kindTicketAssigned, change.AssigneeUserID
	case support.ChangeStaffReplied:
		// Internal notes are never reported – checked again, the author must never see them
		if change.Post != nil && !change.Post.IsInternalNote {
			personalMessageKind, recipientUserID = kindTicketStaffReply, ticket.AuthorUserID
		}
	}

	// 2. Per active channel: the channel post and the personal message it wants
	var queuedMessages []newMessage
	for _, channelDeliverer := range activeDeliverers {
		channel := channelDeliverer.channel()
		if channelPostKind != "" && channelDeliverer.isKindSwitchedOn(channelPostKind) && channelDeliverer.hasPostChannel(channelPostKind) {
			queuedMessages = append(queuedMessages, newTicketMessage(channel, channelPostKind, nil, ticket.ID, postID, now))
		}
		if personalMessageKind == "" || recipientUserID == 0 || recipientUserID == change.ActorUserID ||
			!channelDeliverer.isKindSwitchedOn(personalMessageKind) {
			continue
		}
		queueable, err := channelDeliverer.queueableRecipients(ctx, personalMessageKind, []int64{recipientUserID})
		if err != nil {
			s.log.Warn("queueing ticket notifications failed", "ticket_id", ticket.ID, "channel", channel, "error", err)
			return
		}
		if queueable[recipientUserID] {
			queuedMessages = append(queuedMessages, newTicketMessage(channel, personalMessageKind, &recipientUserID, ticket.ID, postID, now))
		}
	}

	// 3. A new ticket also goes to the support team (e-mail and push), except to its author
	if change.Kind == support.ChangeCreated && isKindWanted(activeDeliverers, kindSupportTeamTicketCreated) {
		teamMessages, err := s.newSupportTeamMessages(ctx, activeDeliverers, change, postID, now)
		if err != nil {
			s.log.Warn("queueing ticket notifications failed", "ticket_id", ticket.ID, "error", err)
			return
		}
		queuedMessages = append(queuedMessages, teamMessages...)
	}
	if len(queuedMessages) == 0 {
		return
	}

	// 4. Queue together and wake the sender
	queuedCount, err := s.queueTicketMessages(ctx, ticket.ID, queuedMessages)
	if err != nil {
		s.log.Warn("queueing ticket notifications failed", "ticket_id", ticket.ID, "error", err)
		return
	}
	if queuedCount > 0 {
		s.signalQueued()
	}
}

// queueTicketMessages queues the messages about a ticket in one transaction and returns their number. The change
// was committed before: without the ticket there is nothing left to tell, and an account that is gone is left out.
func (s *Service) queueTicketMessages(ctx context.Context, ticketID int64, messages []newMessage) (int, error) {
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		isFound, err := lockTicketInTx(ctx, tx, ticketID)
		if err != nil || !isFound {
			return 0, err
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}

// newSupportTeamMessages returns one message about a new ticket per active channel that wants
// it and per member of the support team (active, with support.AssigneePermissions – the link
// goes to the orga page) the channel can reach; never to the author or the actor.
func (s *Service) newSupportTeamMessages(ctx context.Context, activeDeliverers []deliverer, change support.TicketChange,
	postID *int64, now time.Time) ([]newMessage, error) {
	teamMembers, err := s.users.ListActiveUsersWithPermissions(ctx, support.AssigneePermissions...)
	if err != nil {
		return nil, err
	}
	var candidateIDs []int64
	for _, member := range teamMembers {
		if member.ID != change.Ticket.AuthorUserID && member.ID != change.ActorUserID {
			candidateIDs = append(candidateIDs, member.ID)
		}
	}
	if len(candidateIDs) == 0 {
		return nil, nil
	}
	var teamMessages []newMessage
	for _, channelDeliverer := range activeDeliverers {
		if !channelDeliverer.isKindSwitchedOn(kindSupportTeamTicketCreated) {
			continue
		}
		queueable, err := channelDeliverer.queueableRecipients(ctx, kindSupportTeamTicketCreated, candidateIDs)
		if err != nil {
			return nil, err
		}
		for _, userID := range candidateIDs {
			if queueable[userID] {
				teamMessages = append(teamMessages, newTicketMessage(channelDeliverer.channel(), kindSupportTeamTicketCreated,
					&userID, change.Ticket.ID, postID, now))
			}
		}
	}
	return teamMessages, nil
}

// ---------- Recipient when sending ----------

// currentRecipient returns who gets a direct message now; false when it is outdated.
// Tournament messages and answers of the orga keep their recipient (the author never
// changes). An assignment message is outdated once the ticket is assigned to someone else
// (that assignment has its own message). The message about an answer of the author goes to
// whoever is assigned now – the row is updated, so the admin page shows the real recipient;
// without an assignee, when that account is being deleted or when the author is assigned, it is outdated. Every message for the
// support team carries what a member wrote, so it is outdated for an account that may not
// handle tickets (any more), also while the ticket is still assigned to it. This is checked
// before the row is updated: it must not name a recipient who gets nothing.
func (s *Service) currentRecipient(ctx context.Context, message queuedMessage) (int64, bool, error) {
	recipientUserID := *message.RecipientUserID
	if !isTicketKind(message.Kind) {
		return recipientUserID, true, nil
	}
	ticket, isFound, err := s.loadTicket(ctx, message)
	if err != nil || !isFound {
		return 0, false, err
	}
	switch message.Kind {
	case kindTicketStaffReply:
		return recipientUserID, ticket.AuthorUserID == recipientUserID, nil
	case kindTicketAssigned:
		if !ticket.IsAssignedTo(recipientUserID) {
			return 0, false, nil
		}
		canHandleTickets, err := s.support.CanHandleTickets(ctx, recipientUserID)
		return recipientUserID, canHandleTickets, err
	case kindSupportTeamTicketCreated:
		canHandleTickets, err := s.support.CanHandleTickets(ctx, recipientUserID)
		return recipientUserID, canHandleTickets && recipientUserID != ticket.AuthorUserID, err
	case kindTicketUserReply:
		if ticket.AssigneeUserID == nil || *ticket.AssigneeUserID == ticket.AuthorUserID {
			return 0, false, nil
		}
		assigneeUserID := *ticket.AssigneeUserID
		canHandleTickets, err := s.support.CanHandleTickets(ctx, assigneeUserID)
		if err != nil || !canHandleTickets {
			return 0, false, err
		}
		if assigneeUserID != recipientUserID {
			isSaved, err := s.saveRecipient(ctx, message.ID, assigneeUserID)
			if err != nil || !isSaved {
				return 0, false, err // not saved: the account was deleted just now
			}
		}
		return assigneeUserID, true, nil
	}
	return 0, false, nil
}

// saveRecipient changes who gets a queued message and reports whether the account still exists. The account is locked
// before the message, like everywhere (deleting it takes its messages along).
func (s *Service) saveRecipient(ctx context.Context, messageID, recipientUserID int64) (bool, error) {
	isSaved := false
	err := pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		isExisting, err := auth.LockUsersInTx(ctx, tx, []int64{recipientUserID})
		if err != nil || !isExisting[recipientUserID] {
			return err
		}
		isSaved = true
		return updateRecipientInTx(ctx, tx, messageID, recipientUserID)
	})
	return isSaved && err == nil, err
}

// loadTicket loads the ticket of a message; false when it is gone (deleting a ticket deletes
// its rows, but a send can race with the deletion).
func (s *Service) loadTicket(ctx context.Context, message queuedMessage) (support.Ticket, bool, error) {
	if message.TicketID == nil {
		return support.Ticket{}, false, nil
	}
	ticket, err := s.support.GetTicket(ctx, *message.TicketID)
	if errors.Is(err, support.ErrNotFound) {
		return support.Ticket{}, false, nil
	}
	return ticket, err == nil, err
}

// loadPost loads the post a message is about; for an assignment (no post) the first post,
// the text the ticket was written with. false when it is gone.
func (s *Service) loadPost(ctx context.Context, message queuedMessage, ticketID int64) (support.Post, bool, error) {
	var post support.Post
	var err error
	if message.TicketPostID != nil {
		post, err = s.support.GetPost(ctx, ticketID, *message.TicketPostID)
	} else {
		post, err = s.support.GetFirstPost(ctx, ticketID)
	}
	if errors.Is(err, support.ErrNotFound) {
		return support.Post{}, false, nil
	}
	return post, err == nil, err
}
