// The service: what can be done with circular mails, for the pages, the notification core and the
// sample data. The handlers only read forms and answer. Here are the drafts; the recipient sources are in
// service_sources.go, the groups in service_groups.go, sending in service_sending.go and the test mail in
// service_test_mail.go.

package circulars

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/news"
	"respawn/web"
)

// MailServer is what circular mails need of the mail connection (*mail.Service): whether a mail can go
// out at all, and sending the test mail.
type MailServer interface {
	IsEnabled() bool
	// PublicURL is Respawn's checked public address for the links in a mail; "" = not set.
	PublicURL() string
	// SendTemplate composes a mail and sends it right away; the result is kept for Admin → E-Mail.
	SendTemplate(ctx context.Context, to, templateName string, data any) error
}

// Service reads and changes circular mails and the own groups, sends and plans them. A draft and the images
// it uses are saved in one transaction: either both or nothing.
type Service struct {
	db         *pgxpool.Pool
	store      *Store
	accounts   *auth.Store // who may (still) send a circular mail
	mailServer MailServer
	queue      MailQueue // the notification core, see UseQueue
	log        *slog.Logger
}

// NewService creates the service on the shared connection pool, still without the queue (UseQueue).
func NewService(db *pgxpool.Pool, accounts *auth.Store, mailServer MailServer, log *slog.Logger) *Service {
	return &Service{db: db, store: NewStore(db), accounts: accounts, mailServer: mailServer, log: log}
}

// UseQueue connects the queue the circular mails go out through. The notification core is that queue
// and needs this service itself, so neither can be handed to the constructor of the other. Called once
// while the app is wired, before the first request.
func (s *Service) UseQueue(queue MailQueue) { s.queue = queue }

// ---------- Reading ----------

// ListedCircular is a circular mail in the list.
type ListedCircular struct {
	CircularMail
	WaitingReason string // planned mail: what keeps it from going out ("" = nothing known)
}

// List returns circular mails (latest change first) and the hit count.
func (s *Service) List(ctx context.Context, filter Filter) ([]ListedCircular, int, error) {
	circulars, total, err := s.store.List(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	permittedSenders, err := s.loadPermittedSenders(ctx)
	if err != nil {
		return nil, 0, err
	}
	state := s.DeliveryState()
	listed := make([]ListedCircular, len(circulars))
	for i, circular := range circulars {
		listed[i] = ListedCircular{CircularMail: circular, WaitingReason: waitingReason(circular, permittedSenders, state)}
	}
	return listed, total, nil
}

// Get returns a circular mail or ErrNotFound.
func (s *Service) Get(ctx context.Context, circularID int64) (CircularMail, error) {
	return s.store.Get(ctx, circularID)
}

// GetNews returns a news post for the card in the news editor, drafts included; ErrNewsNotFound. Only for
// callers who may see news before they are published.
func (s *Service) GetNews(ctx context.Context, newsID int64) (SourceNews, error) {
	return s.store.GetNews(ctx, newsID)
}

// LoadSourceNews returns the news post a circular mail was made from; nil if it was not made from one or
// the news is deleted. The title of a post that is not public is empty unless viewer may see such posts:
// it may have changed since it became the subject.
func (s *Service) LoadSourceNews(ctx context.Context, viewer *auth.CurrentUser, circular CircularMail) (*SourceNews, error) {
	if circular.SourceNewsID == nil {
		return nil, nil
	}
	post, err := s.store.GetNews(ctx, *circular.SourceNewsID)
	if errors.Is(err, ErrNewsNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !post.IsPublished() && !news.CanSeeUnpublished(viewer) {
		post.Title = ""
	}
	return &post, nil
}

// ---------- Drafts ----------

// Create creates a draft written by currentUser. input is normalized (Input.Normalize); what is invalid
// comes back as web.FieldErrors.
func (s *Service) Create(ctx context.Context, currentUser *auth.CurrentUser, input Input) (circular CircularMail, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return CircularMail{}, web.FieldErrors(fieldErrors)
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) (err error) {
		circular, err = s.createInTx(ctx, tx, currentUser, input, nil)
		return err
	})
	return circular, err
}

// CreateFromNews creates a draft, written by currentUser, from a published or scheduled news post.
// Errors: ErrNewsNotFound, ErrNewsIsDraft, ErrNewsUnusable.
func (s *Service) CreateFromNews(ctx context.Context, currentUser *auth.CurrentUser, newsID int64) (circular CircularMail, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. The news as it is now
		post, body, err := lockNewsInTx(ctx, tx, newsID)
		if err != nil {
			return err
		}
		if !post.IsPublished() && !post.IsScheduled() {
			return ErrNewsIsDraft
		}
		input := inputFromNews(post.Title, body)
		if len(input.Validate()) > 0 {
			return ErrNewsUnusable
		}

		// 2. Copy it into a new draft that remembers where it comes from
		circular, err = s.createInTx(ctx, tx, currentUser, input, &newsID)
		return err
	})
	return circular, err
}

// createInTx is the common way of Create and CreateFromNews; input is valid.
func (s *Service) createInTx(ctx context.Context, tx pgx.Tx, currentUser *auth.CurrentUser, input Input, sourceNewsID *int64) (CircularMail, error) {
	circular, err := s.store.CreateInTx(ctx, tx, input, currentUser.User, sourceNewsID)
	if err != nil {
		return CircularMail{}, err
	}
	return circular, reportImagesInTx(ctx, tx, circular)
}

// Update saves the text of a draft. input is normalized (Input.Normalize); what is invalid comes back as
// web.FieldErrors. loadedAt is updated_at of the draft as the form was loaded: if somebody has saved the text
// since then, nothing is saved and ErrOutdated comes back. Errors: also ErrNotFound and ErrNotEditable when it
// was scheduled or sent meanwhile.
func (s *Service) Update(ctx context.Context, circularID int64, loadedAt time.Time, input Input) (circular CircularMail, err error) {
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		return CircularMail{}, web.FieldErrors(fieldErrors)
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		locked, err := lockDraftInTx(ctx, tx, circularID)
		if err != nil {
			return err
		}
		if !locked.UpdatedAt.Equal(loadedAt) {
			return ErrOutdated
		}
		if circular, err = s.store.UpdateInTx(ctx, tx, circularID, input); err != nil {
			return err
		}
		return reportImagesInTx(ctx, tx, circular)
	})
	return circular, err
}

// Delete permanently deletes a draft; its images stay in the media library, the usage record and the auto
// tag are removed. Errors: ErrNotFound, ErrNotEditable for scheduled and sent circular mails.
func (s *Service) Delete(ctx context.Context, circularID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := lockDraftInTx(ctx, tx, circularID); err != nil {
			return err
		}
		if err := s.store.DeleteInTx(ctx, tx, circularID); err != nil {
			return err
		}
		return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, circularID, "", "", nil)
	})
}

// reportImagesInTx reports the images of a saved draft to the media library (usage record, auto tag
// "circulars", deletion protection). It comes last in the transaction: media.SyncUsagesInTx.
func reportImagesInTx(ctx context.Context, tx pgx.Tx, circular CircularMail) error {
	return media.SyncUsagesInTx(ctx, tx, mediaUsageSource, circular.ID, circular.Subject, circularURL(circular.ID),
		media.IDsInMarkdown(circular.Body))
}
