// Circular mails made from news posts: the title becomes the subject and the text is copied, so
// later changes of the news do not change the mail. A mail made from a scheduled news post can be
// planned together with it and then follows the time of the news, wherever that is moved to. The
// package reads the news table by SQL; from internal/news it takes only the rules when a post is
// public (news.PublishedCondition, news.StatusOf) and who may see it before
// (news.CanSeeUnpublished). internal/news does not import this package.

package circulars

import (
	"strings"
	"time"
	"unicode"

	"respawn/internal/news"
	"respawn/web"
)

// SourceNews is a news post a circular mail was or can be made from, as it is now.
type SourceNews struct {
	ID          int64      `db:"id"`
	Title       string     `db:"title"`        // "" = hidden from the viewer (Service.LoadSourceNews)
	PublishedAt *time.Time `db:"published_at"` // nil = draft, future = scheduled
}

// IsPublished reports whether the news post is publicly visible.
func (post SourceNews) IsPublished() bool {
	return news.StatusOf(post.PublishedAt) == news.StatusPublished
}

// IsScheduled reports whether the news post appears at a later time.
func (post SourceNews) IsScheduled() bool {
	return news.StatusOf(post.PublishedAt) == news.StatusScheduled
}

// ---------- Making a draft ----------

// inputFromNews turns title and text of a news post into the values of a draft. The subject goes
// into a mail header, so line breaks and other control characters become single spaces.
func inputFromNews(title, body string) Input {
	words := strings.FieldsFunc(title, func(character rune) bool {
		return unicode.IsSpace(character) || unicode.IsControl(character)
	})
	input := Input{Subject: web.TruncateRunes(strings.Join(words, " "), maxSubjectLength), Body: body}
	input.Normalize()
	return input
}
