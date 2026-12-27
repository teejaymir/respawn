// The service: everything that can be done with articles, for the public pages, the administration and the
// layout. The handlers only read forms and answer.

package articles

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/layoutcache"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/revisions"
	"respawn/web"
)

// Service reads and changes articles. An article, its version and the images it uses are saved in one
// transaction: either all of it or nothing.
type Service struct {
	db    *pgxpool.Pool
	store *Store
	links *layoutcache.Cache[web.ArticleLinks] // menu and footer (links.go)
	log   *slog.Logger
}

// NewService creates the service on the shared connection pool; call ReloadLinks before the first page
// is shown.
func NewService(db *pgxpool.Pool, log *slog.Logger) *Service {
	service := &Service{db: db, store: NewStore(db), log: log}
	service.links = layoutcache.New("article links", service.loadLinks)
	return service
}

// ---------- Reading ----------

// List returns all articles incl. drafts in the order set by the orga.
func (s *Service) List(ctx context.Context) ([]Article, error) {
	return s.store.List(ctx)
}

// ListPublished returns the published articles in the order set by the orga (at most maxPublishedCount).
func (s *Service) ListPublished(ctx context.Context) ([]Article, error) {
	return s.store.ListPublished(ctx)
}

// GetVisible returns the article with this slug as far as viewer (nil = not logged in) may see it: drafts
// only with articles.edit, for everyone else they do not exist (ErrNotFound).
func (s *Service) GetVisible(ctx context.Context, viewer *auth.CurrentUser, slug string) (Article, error) {
	return s.store.GetBySlug(ctx, slug, viewer.Can(PermEdit))
}

// Get returns an article for the administration, also a draft; ErrNotFound.
func (s *Service) Get(ctx context.Context, articleID int64) (Article, error) {
	return s.store.Get(ctx, articleID)
}

// ---------- Saving ----------

// Create creates an article at the end of the order. input is normalized (Input.Normalize); what is
// invalid, also a slug that is taken, comes back as web.FieldErrors.
func (s *Service) Create(ctx context.Context, currentUser *auth.CurrentUser, input Input) (Article, error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Article{}, web.FieldErrors(fieldErrors)
	}
	var article Article
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		if article, err = s.store.CreateInTx(ctx, tx, input, currentUser.ID); err != nil {
			return err
		}
		if err := recordRevisionInTx(ctx, tx, currentUser, article.ID, input); err != nil {
			return err
		}
		return syncMediaUsagesInTx(ctx, tx, article)
	})
	if err := s.links.ReloadAfter(ctx, s.log, err); err != nil {
		return Article{}, describeSlugTaken(err)
	}
	return article, nil
}

// Update saves changes to an article and reports whether it was published before. input is normalized
// (Input.Normalize); what is invalid, also a slug that is taken, comes back as web.FieldErrors.
//
// loadedAt is updated_at of the article as the form was loaded. If somebody has saved the article since
// then, nothing is saved and ErrChanged comes back – otherwise a stale tab would publish a withdrawn
// article again. Sorting does not count as a change. ErrNotFound if it does not exist (anymore).
func (s *Service) Update(ctx context.Context, currentUser *auth.CurrentUser, articleID int64, loadedAt time.Time, input Input) (article Article, wasPublished bool, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return Article{}, false, web.FieldErrors(fieldErrors)
	}
	article, wasPublished, err = s.save(ctx, currentUser, articleID, loadedAt, input)
	return article, wasPublished, describeSlugTaken(err)
}

// Restore takes over title and text of a version; status, slug and placement stay as they are now. This
// creates a new version. loadedAt and the errors are those of Update, except that invalid input is a
// message for the user (*web.UserError): it comes from the version, not a form.
func (s *Service) Restore(ctx context.Context, currentUser *auth.CurrentUser, articleID int64, loadedAt time.Time, title, body string) error {
	// The settings read here are still the current ones when save has compared loadedAt under the lock
	article, err := s.store.Get(ctx, articleID)
	if err != nil {
		return err
	}
	input := inputFromArticle(article)
	input.Title, input.Body = title, body
	// Clean up and validate as on save – e.g. a published article needs text
	input.Normalize()
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return revisions.FirstFieldError(fieldErrors, "title", "body", "slug")
	}
	_, _, err = s.save(ctx, currentUser, articleID, loadedAt, input)
	if errors.Is(err, ErrSlugTaken) {
		return &web.UserError{Message: messages.Text("articles.slug_taken_by_other")}
	}
	return err
}

// save is the common way of Update and Restore; input is valid. The order of the locks is article,
// versions, the account that saves, images (see .claude/rules/database.md).
func (s *Service) save(ctx context.Context, currentUser *auth.CurrentUser, articleID int64, loadedAt time.Time, input Input) (article Article, wasPublished bool, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		previous, err := s.store.LockInTx(ctx, tx, articleID, loadedAt)
		if err != nil {
			return err
		}
		wasPublished = previous.IsPublished
		// The version before the article: writing the editor of the article waits for the account already
		if err := recordRevisionInTx(ctx, tx, currentUser, articleID, input); err != nil {
			return err
		}
		if article, err = s.store.UpdateInTx(ctx, tx, articleID, input, currentUser.ID); err != nil {
			return err
		}
		return syncMediaUsagesInTx(ctx, tx, article)
	})
	if err := s.links.ReloadAfter(ctx, s.log, err); err != nil {
		return Article{}, false, err
	}
	return article, wasPublished, nil
}

// describeSlugTaken puts ErrSlugTaken next to the field "Adresse"; every other error, also nil, stays.
func describeSlugTaken(err error) error {
	if errors.Is(err, ErrSlugTaken) {
		return web.FieldErrors{"slug": messages.Text("articles.slug_taken")}
	}
	return err
}

// recordRevisionInTx records the state as a version (only if something has changed).
func recordRevisionInTx(ctx context.Context, tx pgx.Tx, currentUser *auth.CurrentUser, articleID int64, input Input) error {
	return revisions.RecordInTx(ctx, tx, revisions.KindArticle, articleID, revisionSnapshot(input), currentUser.ID)
}

// syncMediaUsagesInTx reports to the media library which images the article uses (usage record, auto tag
// "article", deletion protection). It comes last in the transaction: media.SyncUsagesInTx.
func syncMediaUsagesInTx(ctx context.Context, tx pgx.Tx, article Article) error {
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, article.ID, article.Title, editURL(article.ID), media.IDsInMarkdown(article.Body))
}

// ---------- Order ----------

// Reorder sets the common order of all articles: articleIDs in the desired sequence. Unknown IDs are
// ignored; articles missing from the list (e.g. created by someone else in the meantime) move to the end
// in their previous order.
func (s *Service) Reorder(ctx context.Context, articleIDs []int64) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.store.LockAllInTx(ctx, tx); err != nil {
			return err
		}
		return s.store.SaveOrderInTx(ctx, tx, articleIDs)
	})
	return s.links.ReloadAfter(ctx, s.log, err)
}

// Move moves an article one position up (direction -1) or down (+1); at the very top or bottom nothing
// happens. ErrNotFound if it does not exist (anymore).
func (s *Service) Move(ctx context.Context, articleID int64, direction int) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// The order is read under the lock: of two simultaneous moves the second one builds on the first
		articleIDs, err := s.store.LockAllInTx(ctx, tx)
		if err != nil {
			return err
		}
		currentIndex := slices.Index(articleIDs, articleID)
		if currentIndex < 0 {
			return ErrNotFound
		}
		targetIndex := currentIndex + direction
		if targetIndex < 0 || targetIndex >= len(articleIDs) {
			return nil
		}
		articleIDs[currentIndex], articleIDs[targetIndex] = articleIDs[targetIndex], articleIDs[currentIndex]
		return s.store.SaveOrderInTx(ctx, tx, articleIDs)
	})
	return s.links.ReloadAfter(ctx, s.log, err)
}

// ---------- Deleting ----------

// Delete deletes an article including its versions; its images stay in the media library, the usage
// record and the auto tag are removed. ErrNotFound if it does not exist (anymore).
func (s *Service) Delete(ctx context.Context, articleID int64) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.store.LockForDeletionInTx(ctx, tx, articleID); err != nil {
			return err
		}
		if err := revisions.DeleteAllInTx(ctx, tx, revisions.KindArticle, articleID); err != nil {
			return err
		}
		if err := s.store.DeleteInTx(ctx, tx, articleID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, articleID, "", "", nil)
	})
	return s.links.ReloadAfter(ctx, s.log, err)
}
