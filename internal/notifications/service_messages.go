// The message pages: counters and newest rows of a channel, shaped for the person who looks at them. The permission of
// a page (discord.manage, mail.manage, push.manage) says nothing about tickets, circular mails, drafts of news,
// restricted events and their tournaments. So a row names its subject only to those who may open the page of the
// subject; everybody else gets its kind and nothing more.

package notifications

import (
	"context"
	"strconv"
	"time"

	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/events"
	"respawn/internal/news"
	"respawn/internal/support"
	"respawn/internal/tournaments"
)

// Limits of the pages.
const (
	messagesPageRowCount = 50             // newest rows shown in the table
	countersWindow       = 24 * time.Hour // sent and dropped are counted for this long back
)

// ---------- Rows ----------

// MessagesPage is what a message page shows of a channel.
type MessagesPage struct {
	Counters MessageCounters
	Rows     []MessageRow
}

// MessageCounters are the numbers on top of the page.
type MessageCounters struct {
	Waiting       int // still waiting to be sent, right now
	SentRecent    int // sent within countersWindow
	DroppedRecent int // dropped within countersWindow (by creation – dropping has no own time)
}

// MessageRow is one line of the table, as the viewer may see it.
type MessageRow struct {
	ID        int64
	Kind      string
	CreatedAt time.Time
	SentAt    *time.Time
	// RecipientUserID and RecipientNickname are nil/"" for channel posts.
	RecipientUserID   *int64
	RecipientNickname string
	Subject           MessageSubject
	AttemptCount      int
	NextAttemptAt     time.Time
	DroppedReason     string // "" = not dropped
}

// MessageSubject is what a message is about. Everything is empty when the viewer may not open the page behind URL.
type MessageSubject struct {
	URL      string // the page of the subject in the management area
	TicketID int64  // only tickets: the number shown before the name
	Name     string // name of the tournament or event, subject of the ticket or circular mail, title of the news post
	TeamName string // only team changes: the team, "" when it is gone and the row does not name it
}

// IsTicket reports whether the row is about a support ticket.
func (row MessageRow) IsTicket() bool {
	return isTicketKind(row.Kind)
}

// IsTeamChange reports whether the row tells a member about a change of their tournament team.
func (row MessageRow) IsTeamChange() bool {
	return isTeamChangeKind(row.Kind)
}

// IsAboutEvent reports whether the row is an event mail (registration, payment or seat).
func (row MessageRow) IsAboutEvent() bool {
	return isEventKind(row.Kind)
}

// IsCircularMail reports whether the row is a circular mail.
func (row MessageRow) IsCircularMail() bool {
	return isCircularKind(row.Kind)
}

// IsNews reports whether the row is about a news post.
func (row MessageRow) IsNews() bool {
	return isNewsKind(row.Kind)
}

// LifetimeHours is after how many hours a message of the row's kind is dropped as expired.
func (row MessageRow) LifetimeHours() int {
	return int(lifetimeOf(row.Kind).Hours())
}

// IsEventPayment reports whether the row is a mail about the payment of an entry fee.
func (row MessageRow) IsEventPayment() bool {
	return isEventPaymentKind(row.Kind)
}

// IsChannelPost reports whether the row is a post in the announcement, ticket or news channel.
func (row MessageRow) IsChannelPost() bool {
	return isChannelPostKind(row.Kind)
}

// IsSent reports whether the message went out.
func (row MessageRow) IsSent() bool {
	return row.SentAt != nil
}

// IsDropped reports whether the message was given up.
func (row MessageRow) IsDropped() bool {
	return row.DroppedReason != ""
}

// ---------- Loading ----------

// LoadMessagesPage returns the counters and the newest rows of a channel (ChannelDiscord, ChannelEmail or ChannelPush)
// for viewer. The caller has checked the permission of the page itself.
func (s *Service) LoadMessagesPage(ctx context.Context, viewer *auth.CurrentUser, channel string) (MessagesPage, error) {
	counters, err := s.ChannelCounters(ctx, channel, s.now())
	if err != nil {
		return MessagesPage{}, err
	}
	storedMessages, err := s.store.listRecentMessages(ctx, channel, messagesPageRowCount)
	if err != nil {
		return MessagesPage{}, err
	}
	page := MessagesPage{Counters: counters, Rows: make([]MessageRow, 0, len(storedMessages))}
	for _, stored := range storedMessages {
		page.Rows = append(page.Rows, newMessageRow(viewer, stored))
	}
	return page, nil
}

// ChannelCounters counts the waiting rows of a channel (ChannelDiscord, ChannelEmail or ChannelPush) and its sent and
// dropped rows of the last countersWindow (24 hours) – the numbers on top of its message page and on the card of the
// channel on Admin → Übersicht.
func (s *Service) ChannelCounters(ctx context.Context, channel string, now time.Time) (MessageCounters, error) {
	return s.store.countMessages(ctx, channel, now.Add(-countersWindow))
}

// newMessageRow shapes a stored row for viewer.
func newMessageRow(viewer *auth.CurrentUser, stored storedMessage) MessageRow {
	row := MessageRow{ID: stored.ID, Kind: stored.Kind, CreatedAt: stored.CreatedAt, SentAt: stored.SentAt,
		RecipientUserID: stored.RecipientUserID, RecipientNickname: stored.RecipientNickname,
		AttemptCount: stored.AttemptCount, NextAttemptAt: stored.NextAttemptAt, DroppedReason: stored.DroppedReason}
	url, permissions := subjectPage(stored)
	if !viewer.Can(auth.PermManagementAccess) || !viewer.CanAny(permissions...) {
		return row
	}
	row.Subject = MessageSubject{URL: url, Name: stored.SubjectName}
	switch {
	case row.IsTicket():
		row.Subject.TicketID = stored.SubjectID
	case row.IsTeamChange():
		row.Subject.TeamName = stored.TeamName
	}
	return row
}

// subjectPage returns the page in the management area that shows the subject of a message, and the permissions of
// which one opens it, on top of management.access. They are those of the routes in the packages of the subjects.
func subjectPage(stored storedMessage) (url string, permissions []auth.Permission) {
	subjectID := strconv.FormatInt(stored.SubjectID, 10)
	switch {
	case isTicketKind(stored.Kind):
		return "/management/support/" + subjectID, []auth.Permission{support.PermManage}
	case isCircularKind(stored.Kind):
		return "/management/circulars/" + subjectID, []auth.Permission{circulars.PermManage, circulars.PermSend}
	case isNewsKind(stored.Kind):
		return "/management/news/" + subjectID, []auth.Permission{news.PermEdit}
	case isEventKind(stored.Kind):
		return "/management/events/" + subjectID, []auth.Permission{events.PermManage}
	}
	return "/management/events/" + strconv.FormatInt(stored.TournamentEventID, 10) + "/tournaments/" + subjectID, []auth.Permission{tournaments.PermManage}
}
