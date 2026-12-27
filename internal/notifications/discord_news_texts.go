// The text of the Discord post about a new news post, built right before sending from the
// current post (discordDeliverer in discord_delivery.go). The words are in
// web/templates/messages/notifications.tmpl. Only what the public news page shows goes in: title,
// a short excerpt and the link. Title and excerpt come from the orga and are masked with
// discord.EscapeMarkdown, so they can neither format the post nor fake a link or a mention
// (the client sends every post with allowed_mentions that notify nobody but the chosen role).

package notifications

import (
	"context"
	"strconv"

	"respawn/internal/discord"
	"respawn/internal/markdown"
	"respawn/internal/messages"
	"respawn/internal/news"
)

// newsChannelExcerptLength is the number of characters of the post's text a channel post shows
// at most (before masking – the backslashes are invisible in Discord).
const newsChannelExcerptLength = 300

// newsChannelPostText is the data of a post in the news channel. Mention is the role mention
// ("<@&id>", built from a checked snowflake) or "". Title and Excerpt are masked; Excerpt is
// one line of plain text ("" for a post without text).
// The post is a single line: messages.TextWith collapses whitespace.
type newsChannelPostText struct {
	Mention string
	Title   string
	Excerpt string
	Link    string
}

// buildNewsChannelPost builds the text of a post in the news channel; false when the post is
// no longer current (loadNewsSubject: gone, not public or its switch off).
func (s *Service) buildNewsChannelPost(ctx context.Context, settings discord.Settings, message queuedMessage) (string, bool, error) {
	post, isCurrent, err := s.loadNewsSubject(ctx, message)
	if err != nil || !isCurrent {
		return "", false, err
	}
	return composeNewsChannelPost(post, settings, s.sitePublicURL()), true, nil
}

// composeNewsChannelPost writes the post in the news channel, mentioning the chosen role when
// there is one. publicURL is Respawn's address. The title (200 characters at most) and the
// excerpt (300) stay far below Discord's limit even when every character is masked; CutMessage
// guards the limit anyway.
func composeNewsChannelPost(post news.Post, settings discord.Settings, publicURL string) string {
	text := newsChannelPostText{
		Title:   discord.EscapeMarkdown(post.Title),
		Excerpt: discord.EscapeMarkdown(markdown.Excerpt(post.Body, newsChannelExcerptLength)),
		Link:    publicURL + "/news/" + strconv.FormatInt(post.ID, 10),
	}
	if settings.NewsMentionRoleID != "" {
		text.Mention = "<@&" + settings.NewsMentionRoleID + ">"
	}
	return discord.CutMessage(messages.TextWith("notifications.discord_news_channel_post", text))
}
