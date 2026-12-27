// The service: everything that can be done with news, for the public pages, the administration and the
// home page. The handlers only read forms and answer.

package news

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/hooks"
	"respawn/internal/media"
	"respawn/internal/revisions"
	"respawn/web"
)

// Service reads and changes news. A post, its version and the images it uses are saved in one
// transaction: either all of it or nothing.
type Service struct {
	db    *pgxpool.Pool
	store *Store
	// lookUpAnnouncement is a question to internal/notifications, which this package must not import;
	// nil = no post was ever announced
	lookUpAnnouncement func(ctx context.Context, postID int64) (*time.Time, error)

	// Published fires after a post was saved that is public and has the notification switch on – on every
	// save, not only on the first one; the receiver knows what it has announced already.
	Published *hooks.Hook[Post]
}

// NewService creates the service on the shared connection pool. lookUpAnnouncement returns the moment a
// post was announced (nil = not announced); it may be nil itself.
func NewService(db *pgxpool.Pool, lookUpAnnouncement func(ctx context.Context, postID int64) (*time.Time, error), log *slog.Logger) *Service {
	return &Service{db: db, store: NewStore(db), lookUpAnnouncement: lookUpAnnouncement, Published: hooks.New[Post]("news published", log)}
}

// ---------- Reading ----------

// feedPerPage: news posts per page in the public feed ("Ältere News laden" fetches the next ones).
const feedPerPage = 10

// FeedPage is one page of the public news feed (fragment news_feed_page):
// the news plus the number of the next page for "Ältere News laden".
type FeedPage struct {
	Posts    []Post
	NextPage int // 0 = no further page
}

// LoadFeedPage loads one page of the public feed (page 1 = newest) – for
// /news and the home page (internal/home).
func (s *Service) LoadFeedPage(ctx context.Context, page int) (FeedPage, error) {
	// Load one entry more to know whether there is another page
	posts, err := s.store.ListPublished(ctx, feedPerPage+1, web.Offset(page, feedPerPage))
	if err != nil {
		return FeedPage{}, err
	}
	feedPage := FeedPage{Posts: posts}
	if len(posts) > feedPerPage {
		feedPage.Posts = posts[:feedPerPage]
		feedPage.NextPage = page + 1
	}
	return feedPage, nil
}

// List returns all news incl. drafts (latest change first) and the hit count.
func (s *Service) List(ctx context.Context, filter Filter) ([]Post, int, error) {
	return s.store.List(ctx, filter)
}

// GetVisible returns a post as far as viewer (nil = not logged in) may see it: drafts and scheduled
// posts only for those who may (CanSeeUnpublished), for everyone else they do not exist (ErrNotFound).
func (s *Service) GetVisible(ctx context.Context, viewer *auth.CurrentUser, postID int64) (Post, error) {
	return s.store.Get(ctx, postID, CanSeeUnpublished(viewer))
}

// Get returns a post for the administration, also a draft or scheduled one; ErrNotFound.
func (s *Service) Get(ctx context.Context, postID int64) (Post, error) {
	return s.store.Get(ctx, postID, true)
}

// ListNotifiablePublishedBetween returns the posts with the notification switch on that became public
// after `after` up to and including `until`, oldest first (at most 100); internal/notifications announces them.
func (s *Service) ListNotifiablePublishedBetween(ctx context.Context, after, until time.Time) ([]Post, error) {
	return s.store.ListNotifiablePublishedBetween(ctx, after, until)
}

// AnnouncedAt returns the moment a post was announced; nil if it was not.
func (s *Service) AnnouncedAt(ctx context.Context, postID int64) (*time.Time, error) {
	if s.lookUpAnnouncement == nil {
		return nil, nil
	}
	return s.lookUpAnnouncement(ctx, postID)
}

// ---------- Saving ----------

// Create creates a post written by currentUser. input is normalized (Input.Normalize); what is invalid
// comes back as web.FieldErrors.
func (s *Service) Create(ctx context.Context, currentUser *auth.CurrentUser, input Input) (Post, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Post{}, web.FieldErrors(fieldErrors)
	}
	var post Post
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if post, err = s.store.CreateInTx(ctx, tx, input, currentUser.User); err != nil {
			return err
		}
		return recordInTx(ctx, tx, currentUser, post)
	})
	if err != nil {
		return Post{}, err
	}
	s.firePublished(ctx, post)
	return post, nil
}

// Update saves changes to a post and returns it together with its status before. input is normalized
// (Input.Normalize); what is invalid comes back as web.FieldErrors, before anything else is checked.
//
// loadedAt is updated_at of the post as the form was loaded. If somebody has saved the post since then,
// nothing is saved and ErrChanged comes back – otherwise a stale tab would publish a withdrawn post
// again. ErrNotFound if the post does not exist (anymore).
func (s *Service) Update(ctx context.Context, currentUser *auth.CurrentUser, postID int64, loadedAt time.Time, input Input) (post Post, previousStatus string, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Post{}, "", web.FieldErrors(fieldErrors)
	}
	return s.save(ctx, currentUser, postID, loadedAt, input)
}

// Restore takes over title and text of a version; status, time, "angepinnt" and the notification switch
// stay as they are now. This creates a new version. loadedAt and the errors are those of Update, except
// that invalid input is a message for the user (*web.UserError): it comes from the version, not a form.
func (s *Service) Restore(ctx context.Context, currentUser *auth.CurrentUser, postID int64, loadedAt time.Time, title, body string) error {
	// The settings read here are still the current ones when save has compared loadedAt under the lock
	post, err := s.store.Get(ctx, postID, true)
	if err != nil {
		return err
	}
	input := inputFromPost(post)
	input.Title, input.Body = title, body
	// Clean up and validate as on save – older versions may still have line breaks in the title.
	// The first message is enough for the toast
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return revisions.FirstFieldError(fieldErrors, "title", "body", "publish_at")
	}
	_, _, err = s.save(ctx, currentUser, postID, loadedAt, input)
	return err
}

// save is the common way of Update and Restore; input is valid. The order of the locks is news,
// versions, the account that saves, images (see .claude/rules/database.md).
func (s *Service) save(ctx context.Context, currentUser *auth.CurrentUser, postID int64, loadedAt time.Time, input Input) (post Post, previousStatus string, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		previous, err := s.store.LockInTx(ctx, tx, postID, loadedAt)
		if err != nil {
			return err
		}
		previousStatus = previous.Status()
		if post, err = s.store.UpdateInTx(ctx, tx, postID, input); err != nil {
			return err
		}
		return recordInTx(ctx, tx, currentUser, post)
	})
	if err != nil {
		return Post{}, "", err
	}
	s.firePublished(ctx, post)
	return post, previousStatus, nil
}

// recordInTx records the saved post as a version (only if something has changed) and reports the images
// it uses to the media library (usage record, auto tag "news", deletion protection). The images come
// last: media.SyncUsagesInTx.
func recordInTx(ctx context.Context, tx pgx.Tx, currentUser *auth.CurrentUser, post Post) error {
	if err := revisions.RecordInTx(ctx, tx, revisions.KindNews, post.ID, revisionSnapshot(post), currentUser.ID); err != nil {
		return err
	}
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, post.ID, post.Title, editURL(post.ID), media.IDsInMarkdown(post.Body))
}

// firePublished tells the receivers of Published about a saved post that is to be announced, so that the
// announcement does not wait for the next scan.
func (s *Service) firePublished(ctx context.Context, post Post) {
	if post.IsPublished() && post.NotifiesOnPublish {
		s.Published.Fire(ctx, post)
	}
}

// ---------- Deleting ----------

// Delete deletes a post including its versions; its images stay in the media library, the usage record
// and the auto tag are removed. ErrNotFound if it does not exist (anymore).
func (s *Service) Delete(ctx context.Context, postID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.LockForDeletionInTx(ctx, tx, postID); err != nil {
			return err
		}
		// The versions before the post: the DELETE of the post also removes its queued messages. Deleting
		// the account of an editor holds that editor's versions and then needs the messages to it
		if err := revisions.DeleteAllInTx(ctx, tx, revisions.KindNews, postID); err != nil {
			return err
		}
		if err := lockCircularsInTx(ctx, tx, postID); err != nil {
			return err
		}
		if err := s.store.DeleteInTx(ctx, tx, postID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, postID, "", "", nil)
	})
}
