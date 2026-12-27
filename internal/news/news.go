// Package news implements news: public overview and single page,
// administration in the management area with Markdown editor and scheduled
// publishing. It is the model for the layers of an area: data model (here), handler
// (handler.go, admin.go, revisions.go) → service (service.go) → store (store.go, store_locks.go).
//
// Every post has a switch "notifies_on_publish": when it is on, the notification core
// announces the post once after its first publication (push and Discord). This package
// only stores the switch, fires Service.Published and asks for the moment of the announcement through
// a function given to NewService; it must not import internal/notifications, internal/app wires both.
//
// A post, its version and the images it uses (media library, auto tag "news") are saved together.
package news

import (
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/markdown"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

var (
	PermCreate = auth.Define("news.create", messages.Text("news.permission_group"),
		messages.Text("news.permission_create"), messages.Text("news.permission_create_description"))
	PermEdit = auth.Define("news.edit", messages.Text("news.permission_group"),
		messages.Text("news.permission_edit"), messages.Text("news.permission_edit_description"))
	PermDelete = auth.Define("news.delete", messages.Text("news.permission_group"),
		messages.Text("news.permission_delete"), messages.Text("news.permission_delete_description"))
)

// CanSeeUnpublished reports whether viewer (nil = not logged in) may see drafts and scheduled posts,
// wherever they or their titles appear.
func CanSeeUnpublished(viewer *auth.CurrentUser) bool { return viewer.CanAny(PermCreate, PermEdit) }

var (
	// ErrNotFound: news post does not exist or is not visible to the caller (draft/scheduled).
	ErrNotFound = fmt.Errorf("news post: %w", database.ErrNotFound)
	// ErrChanged: news post was saved by somebody else after it was loaded.
	ErrChanged = fmt.Errorf("news post: %w", database.ErrChanged)
)

// mediaUsageSource is the name under which news report their images to the
// media library; it appears there as an auto tag.
var mediaUsageSource = media.DefineUsageSource("news", PermCreate, PermEdit, PermDelete)

// editURL is the address of the editor of a news post (also the target in the
// usage record of the media library).
func editURL(postID int64) string { return fmt.Sprintf("/management/news/%d", postID) }

// maxTitleLength limits the title in characters (like the check in migration 0004_news).
const maxTitleLength = 200

// maxBodyLength limits the text in characters (message common.text_too_long).
// Every save also stores a full version, so the limit keeps the history small;
// 100,000 characters are far more than any news post needs.
const maxBodyLength = 100_000

// maxExcerptLength limits the teaser text in the overview in characters.
const maxExcerptLength = 280

// Post is a news post. The text is stored as Markdown; AuthorName is the
// nickname at the time of writing (kept if the account
// is deleted).
type Post struct {
	ID         int64  `db:"id"`
	Title      string `db:"title"`
	Body       string `db:"body"` // Markdown
	AuthorName string `db:"author_name"`
	AuthorID   *int64 `db:"author_id"`
	IsPinned   bool   `db:"is_pinned"`
	// NotifiesOnPublish: announce the post by push and Discord when it is published
	NotifiesOnPublish bool       `db:"notifies_on_publish"`
	PublishedAt       *time.Time `db:"published_at"` // nil = draft, future = scheduled
	CreatedAt         time.Time  `db:"created_at"`
	UpdatedAt         time.Time  `db:"updated_at"`
}

// Status of a news post; at the same time the values of the status field in the editor and the
// filter in the administration list.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"
	StatusScheduled = "scheduled"
)

// isKnownStatus reports whether a value (e.g. from a form) is a valid status.
func isKnownStatus(status string) bool {
	return status == StatusDraft || status == StatusPublished || status == StatusScheduled
}

// StatusOf derives the status from the publication time of a post (nil = draft) – scheduled posts are
// thus published automatically without a background job. PublishedCondition is the same rule in SQL.
func StatusOf(publishedAt *time.Time) string {
	switch {
	case publishedAt == nil:
		return StatusDraft
	case publishedAt.After(time.Now()):
		return StatusScheduled
	default:
		return StatusPublished
	}
}

// Status returns the status of the post (see StatusOf).
func (post Post) Status() string { return StatusOf(post.PublishedAt) }

// IsPublished reports whether the news post is publicly visible.
func (post Post) IsPublished() bool { return post.Status() == StatusPublished }

// IsScheduled reports whether the news post is scheduled for a later time.
func (post Post) IsScheduled() bool { return post.Status() == StatusScheduled }

// HTML returns the text stored as Markdown, rendered.
func (post Post) HTML() template.HTML {
	return markdown.Render(post.Body)
}

// CoverURL returns the first image in the text as cover image for the overview (empty = none).
func (post Post) CoverURL() string {
	return markdown.FirstImage(post.Body)
}

// Excerpt returns a shortened plain-text version for the overview.
func (post Post) Excerpt() string { return markdown.Excerpt(post.Body, maxExcerptLength) }

// Input holds the values submitted by the editor.
type Input struct {
	Title    string
	Body     string
	IsPinned bool
	// NotifiesOnPublish is the switch "Bei Veröffentlichung benachrichtigen"
	NotifiesOnPublish bool
	Status            string     // StatusDraft, StatusPublished or StatusScheduled
	PublishAt         *time.Time // only with StatusScheduled; nil = missing or invalid value
}

// inputFromPost copies the stored values of a news post into an input, for the editor and for
// restoring a version.
func inputFromPost(post Post) Input {
	return Input{Title: post.Title, Body: post.Body, IsPinned: post.IsPinned, NotifiesOnPublish: post.NotifiesOnPublish, Status: post.Status(), PublishAt: post.PublishedAt}
}

// Normalize trims the values and turns line breaks and tabs of the title into single spaces (like
// articles.Input.Normalize). Validate reports only what is still wrong afterwards.
func (input *Input) Normalize() {
	input.Title = strings.Join(strings.Fields(input.Title), " ")
	input.Body = strings.TrimSpace(input.Body)
}

// Validate returns error messages per field name; empty means valid.
func (input Input) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Title == "":
		fieldErrors["title"] = messages.Text("common.title_required")
	case utf8.RuneCountInString(input.Title) > maxTitleLength:
		fieldErrors["title"] = messages.Text("common.title_too_long")
	case !textcheck.IsLine(input.Title):
		fieldErrors["title"] = messages.Text("common.invalid_characters")
	}
	switch {
	case input.Body == "":
		fieldErrors["body"] = messages.Text("news.body_required")
	case utf8.RuneCountInString(input.Body) > maxBodyLength:
		fieldErrors["body"] = messages.Text("common.text_too_long")
	case !textcheck.IsStorable(input.Body):
		fieldErrors["body"] = messages.Text("common.invalid_characters")
	case markdown.CheckLimits(input.Body) != nil:
		fieldErrors["body"] = messages.Text("common.text_too_complex")
	}
	if input.Status == StatusScheduled {
		switch {
		case input.PublishAt == nil:
			fieldErrors["publish_at"] = messages.Text("news.publish_at_required")
		case !input.PublishAt.After(time.Now()):
			fieldErrors["publish_at"] = messages.Text("news.publish_at_in_past")
		}
	}
	return fieldErrors
}
