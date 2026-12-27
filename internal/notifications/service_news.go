// News announcements (internal/news): a post that has become public, has its switch
// "notifies_on_publish" on and is not announced yet is announced once – as a post in the Discord
// news channel and as a push message to every account with a device. E-mail never carries news.
//
//   - The scan of every run (RunOnce) asks news.Service for the posts that became public within the
//     last newsAnnouncementWindow (24 hours). That is how a scheduled post is found when its time
//     comes, and how a post whose switch was turned on later is still caught up (as long as it
//     is inside the window). Older posts are never announced.
//   - Each post is recorded in notification_news_announcements and queued in one transaction;
//     the INSERT … ON CONFLICT DO NOTHING decides, so two runs never queue a post twice, and
//     editing, pinning, taking back to a draft and publishing again never announce it again.
//     A post is recorded even when nothing can be queued (no device, no channel): it is not
//     caught up later.
//   - The baseline (applyBaseline) records every public post of the window as announced, whatever
//     its switch says: switching a channel on never catches up on news.
//   - Sending asks loadNewsSubject whether the post is still current: still public and its switch
//     still on, otherwise the message is dropped as outdated. Push builds its text from the
//     current title and body; the post is public, so its excerpt may show on a lock screen.

package notifications

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/markdown"
	"respawn/internal/news"
)

// newsAnnouncementWindow is how long after its publication a post can still be announced.
const newsAnnouncementWindow = 24 * time.Hour

// newsPushExcerptLength is the number of characters of the post's text a push message shows at most.
const newsPushExcerptLength = 120

// NewsPushData feeds news_published (the push message): the title and a short plain-text excerpt
// of the post and the path of its page.
type NewsPushData struct {
	Title   string
	Excerpt string // "" for a post without text
	Link    string // publicURL + "/news/{id}" ("/news/{id}" for push)
}

// ---------- Queueing ----------

// queueNewsAnnouncements announces the posts that became public within the last day and are not
// announced yet: per post one transaction with the record, the channel post of every channel that
// has a news channel and one push message per recipient. Returns the number of queued rows.
// Nothing happens while no active channel wants a news kind or no news service is wired.
func (s *Service) queueNewsAnnouncements(ctx context.Context, activeDeliverers []deliverer, now time.Time) (int, error) {
	if s.news == nil || (!isKindWanted(activeDeliverers, kindNewsPublished) && !isKindWanted(activeDeliverers, kindChannelNewsPublished)) {
		return 0, nil
	}

	// 1. Candidates that are not announced yet
	newPosts, err := s.listUnannouncedNews(ctx, now)
	if err != nil || len(newPosts) == 0 {
		return 0, err // the usual case: no recipient search every minute
	}

	// 2. Recipients per channel, once for all new posts – the deliverer checks them again when sending
	activeUserIDs, err := s.users.ListActiveUserIDs(ctx)
	if err != nil {
		return 0, err
	}
	recipientsByChannel, err := loadQueueableRecipients(ctx, activeDeliverers, kindNewsPublished, activeUserIDs)
	if err != nil {
		return 0, err
	}

	// 3. Announce and queue each post in its own transaction
	queuedCount := 0
	for _, post := range newPosts {
		var messages []newMessage
		for _, channelDeliverer := range activeDeliverers {
			if channelDeliverer.isKindSwitchedOn(kindChannelNewsPublished) && channelDeliverer.hasPostChannel(kindChannelNewsPublished) {
				messages = append(messages, newNewsMessage(channelDeliverer.channel(), kindChannelNewsPublished, nil, post.ID, now))
			}
		}
		messages = append(messages, buildPersonalMessages(activeDeliverers, recipientsByChannel, activeUserIDs, func(channel string, recipientUserID int64) newMessage {
			return newNewsMessage(channel, kindNewsPublished, &recipientUserID, post.ID, now)
		})...)
		count, err := s.queueNewsAnnouncement(ctx, post.ID, messages, now)
		if err != nil {
			return queuedCount, err
		}
		queuedCount += count
	}
	return queuedCount, nil
}

// listUnannouncedNews returns the posts that became public within the window and are not announced yet (a
// shortcut: the insert in queueNewsAnnouncement decides).
func (s *Service) listUnannouncedNews(ctx context.Context, now time.Time) ([]news.Post, error) {
	candidates, err := s.news.ListNotifiablePublishedBetween(ctx, now.Add(-newsAnnouncementWindow), now)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	candidateIDs := make([]int64, 0, len(candidates))
	for _, candidate := range candidates {
		candidateIDs = append(candidateIDs, candidate.ID)
	}
	isAnnounced, err := s.store.listAnnouncedNews(ctx, candidateIDs)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(candidates, func(candidate news.Post) bool { return isAnnounced[candidate.ID] }), nil
}

// queueNewsAnnouncement records one post as announced and queues its messages in one transaction; it returns the
// number of queued rows, 0 when the post is gone or another run (or the baseline) announced it meanwhile.
func (s *Service) queueNewsAnnouncement(ctx context.Context, newsID int64, messages []newMessage, now time.Time) (int, error) {
	return s.queueInTransaction(ctx, func(tx pgx.Tx) (int, error) {
		isFound, err := lockNewsInTx(ctx, tx, newsID)
		if err != nil || !isFound {
			return 0, err
		}
		isNew, err := insertAnnouncedNewsInTx(ctx, tx, newsID, now)
		if err != nil || !isNew {
			return 0, err
		}
		return queueMessagesInTx(ctx, tx, messages)
	})
}

// ---------- Hooks for internal/news ----------

// NewsAnnouncedAt returns when a post was announced, nil while it was not (the news editor shows
// "Bereits angekündigt am …"). internal/app hands it to news.NewService.
func (s *Service) NewsAnnouncedAt(ctx context.Context, newsID int64) (*time.Time, error) {
	return s.store.loadNewsAnnouncedAt(ctx, newsID)
}

// RequestRun asks the loop in cmd/server for a run at once, so a post saved as public is
// announced within seconds instead of the next minute. Wired to the hook news.Service.Published.
func (s *Service) RequestRun() {
	s.signalQueued()
}

// ---------- Building the message ----------

// loadNewsSubject returns the post a news message is about, and whether the message is still
// current: the post exists, is public by the clock of the database and its switch is still on.
// Shared by push and the Discord channel post.
func (s *Service) loadNewsSubject(ctx context.Context, message queuedMessage) (news.Post, bool, error) {
	if message.NewsID == nil || s.news == nil {
		return news.Post{}, false, nil
	}
	// Without a viewer: only what everybody may see
	post, err := s.news.GetVisible(ctx, nil, *message.NewsID)
	if errors.Is(err, news.ErrNotFound) {
		return news.Post{}, false, nil
	}
	if err != nil {
		return news.Post{}, false, err
	}
	return post, post.NotifiesOnPublish, nil
}

// buildNewsContent builds the data of news_published from the current post; false when the
// message is outdated (see loadNewsSubject). The excerpt is plain text without Markdown.
func (s *Service) buildNewsContent(ctx context.Context, message queuedMessage, publicURL string) (emailContent, bool, error) {
	post, isCurrent, err := s.loadNewsSubject(ctx, message)
	if err != nil || !isCurrent {
		return emailContent{}, false, err
	}
	data := NewsPushData{
		Title:   post.Title,
		Excerpt: markdown.Excerpt(post.Body, newsPushExcerptLength),
		Link:    publicURL + "/news/" + strconv.FormatInt(post.ID, 10),
	}
	return emailContent{templateName: message.Kind, data: data}, true, nil
}
