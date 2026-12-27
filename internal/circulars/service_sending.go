// The service: sending and planning circular mails, the mail of a single recipient and the report.

package circulars

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// ---------- Can a mail go out? ----------

// DeliveryState says what keeps every circular mail from going out right now.
type DeliveryState struct {
	IsMailServerOff    bool
	IsPublicURLMissing bool
	publicURL          string // the address that was checked, for the links of the mail
}

// DeliveryState returns the state of the mail connection.
func (s *Service) DeliveryState() DeliveryState {
	publicURL := s.mailServer.PublicURL()
	return DeliveryState{IsMailServerOff: !s.mailServer.IsEnabled(), IsPublicURLMissing: publicURL == "", publicURL: publicURL}
}

// blockingError returns ErrMailServerOff or ErrPublicURLMissing if no mail can go out, otherwise nil.
func (state DeliveryState) blockingError() error {
	switch {
	case state.IsMailServerOff:
		return ErrMailServerOff
	case state.IsPublicURLMissing:
		return ErrPublicURLMissing
	}
	return nil
}

// loadPermittedSenders returns the accounts that may send circular mails right now.
func (s *Service) loadPermittedSenders(ctx context.Context) (map[int64]bool, error) {
	users, err := s.accounts.ListActiveUsersWithPermissions(ctx, SenderPermissions...)
	if err != nil {
		return nil, err
	}
	permittedSenders := make(map[int64]bool, len(users))
	for _, user := range users {
		permittedSenders[user.ID] = true
	}
	return permittedSenders, nil
}

// LoadWaitingReason says what keeps a planned circular mail from going out ("" = nothing known).
// recipientCount is how many accounts its sources stand for.
func (s *Service) LoadWaitingReason(ctx context.Context, circular CircularMail, recipientCount int) (string, error) {
	permittedSenders, err := s.loadPermittedSenders(ctx)
	if err != nil {
		return "", err
	}
	reason := waitingReason(circular, permittedSenders, s.DeliveryState())
	if reason == "" && recipientCount > maxRecipients {
		reason = waitingTooMany
	}
	return reason, nil
}

// ---------- Who gets it ----------

// distributeInTx asks the queue who of the resolved recipients can be reached.
func (s *Service) distributeInTx(ctx context.Context, tx pgx.Tx, resolution Resolution) (distribution, error) {
	skipReasons := map[int64]string{}
	if len(resolution.Recipients) > 0 {
		var err error
		if skipReasons, err = s.queue.CheckCircularRecipients(ctx, tx, resolution.userIDs()); err != nil {
			return distribution{}, err
		}
	}
	return distribution{resolution: resolution, skipReasons: skipReasons}, nil
}

// CheckRecipients says who sending the circular mail would reach right now. It changes nothing.
func (s *Service) CheckRecipients(ctx context.Context, circularID int64) (SendCheck, error) {
	var check SendCheck
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		matches, err := listMatches(ctx, tx, circularID)
		if err != nil {
			return err
		}
		current, err := s.distributeInTx(ctx, tx, pickRecipients(matches))
		if err != nil {
			return err
		}
		check = SendCheck{Total: len(current.resolution.Recipients), Reachable: len(current.reachableUserIDs()),
			Skipped: countReasons(current.skipReasons)}
		return nil
	})
	return check, err
}

// ---------- Sending ----------

// SendNow sends a draft immediately and returns the number of queued mails. editCount is the state
// currentUser confirmed. Everything happens in one transaction with the circular mail locked, so two
// requests send it exactly once. Errors: ErrImpersonating, ErrMailServerOff, ErrPublicURLMissing,
// ErrNotFound, ErrNotEditable (sent or scheduled), ErrChangedMeanwhile, ErrSenderNotPermitted (the account
// was deleted, locked or lost the permission during the request), ErrNobodyReachable, ErrTooManyRecipients.
func (s *Service) SendNow(ctx context.Context, currentUser *auth.CurrentUser, circularID int64, editCount int) (queuedCount int, err error) {
	if currentUser.IsImpersonating() {
		return 0, ErrImpersonating
	}
	if err := s.DeliveryState().blockingError(); err != nil {
		return 0, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) (err error) {
		if err := lockConfirmedDraftInTx(ctx, tx, circularID, editCount); err != nil {
			return err
		}
		if queuedCount, err = s.sendInTx(ctx, tx, circularID, senderFrom(currentUser)); err != nil {
			return err
		}
		// a mail that would reach nobody stays a draft (rollback)
		if queuedCount == 0 {
			return ErrNobodyReachable
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	// Only now: before the commit the sender of the queue would find nothing
	s.queue.WakeSender()
	return queuedCount, nil
}

// senderFrom is currentUser as the sender of a circular mail.
func senderFrom(currentUser *auth.CurrentUser) mailSender {
	return mailSender{UserID: &currentUser.ID, Name: currentUser.Nickname}
}

// lockConfirmedDraftInTx locks a circular mail and checks that it is a draft in the state the sender
// confirmed; ErrChangedMeanwhile if not.
func lockConfirmedDraftInTx(ctx context.Context, tx pgx.Tx, circularID int64, editCount int) error {
	circular, err := lockDraftInTx(ctx, tx, circularID)
	if err != nil {
		return err
	}
	if circular.EditCount != editCount {
		return ErrChangedMeanwhile
	}
	return nil
}

// sendInTx sends a circular mail that tx has locked: it resolves the sources, freezes the recipients with
// the reason of those who get nothing, marks the mail as sent by sender and queues the messages. It returns
// the number of queued messages. Errors: ErrSenderNotPermitted, before all others, and ErrTooManyRecipients.
func (s *Service) sendInTx(ctx context.Context, tx pgx.Tx, circularID int64, sender mailSender) (int, error) {
	// 1. May it go out, and who gets it right now? The accounts stay until the mail is queued
	if err := checkSenderInTx(ctx, tx, sender); err != nil {
		return 0, err
	}
	resolution, err := resolveForSendingInTx(ctx, tx, circularID, *sender.UserID)
	if err != nil {
		return 0, err
	}
	current, err := s.distributeInTx(ctx, tx, resolution)
	if err != nil {
		return 0, err
	}

	// 2. Freeze the sources (counts, current names) and the recipients, then mark it as sent
	if err := freezeSourcesInTx(ctx, tx, circularID, current.resolution); err != nil {
		return 0, err
	}
	if err := freezeRecipientsInTx(ctx, tx, circularID, current); err != nil {
		return 0, err
	}
	if err := markSentInTx(ctx, tx, circularID, sender); err != nil {
		return 0, err
	}

	// 3. One message per reachable recipient
	userIDs := current.reachableUserIDs()
	if len(userIDs) == 0 {
		return 0, nil
	}
	return len(userIDs), s.queue.QueueCircularMail(ctx, tx, circularID, userIDs)
}

// checkSenderInTx refuses a sender whose account is deleted, locked or may not send circular mails (any
// more). It reads in a statement of its own after the circular mail is locked, so the rights are those
// of now and not of before the wait.
func checkSenderInTx(ctx context.Context, tx pgx.Tx, sender mailSender) error {
	if sender.UserID == nil {
		return ErrSenderNotPermitted
	}
	isPermitted, err := auth.HasActivePermissionsInTx(ctx, tx, *sender.UserID, SenderPermissions...)
	if err != nil {
		return err
	}
	if !isPermitted {
		return ErrSenderNotPermitted
	}
	return nil
}

// resolveForSendingInTx resolves the recipients and locks their accounts (auth.LockUsersInTx) until the mail
// is queued. Nobody can disappear any more after that; whoever was deleted between reading the sources and
// the lock drops out before anything is counted. The account senderID is locked together with them, because
// the circular mail is going to refer to it. Errors: ErrTooManyRecipients if there are more than one circular
// mail may have, ErrSenderNotPermitted if the account of the sender was deleted.
func resolveForSendingInTx(ctx context.Context, tx pgx.Tx, circularID, senderID int64) (Resolution, error) {
	matches, err := listMatches(ctx, tx, circularID)
	if err != nil {
		return Resolution{}, err
	}
	resolution := pickRecipients(matches)
	if len(resolution.Recipients) > maxRecipients {
		return Resolution{}, ErrTooManyRecipients
	}
	isExisting, err := auth.LockUsersInTx(ctx, tx, append(resolution.userIDs(), senderID))
	if err != nil {
		return Resolution{}, err
	}
	if !isExisting[senderID] {
		return Resolution{}, ErrSenderNotPermitted
	}
	return pickRecipients(slices.DeleteFunc(matches, func(match sourceMatch) bool { return !isExisting[match.UserID] })), nil
}

// ---------- Planning ----------

// Schedule plans a draft to be sent at moment. editCount is the state currentUser confirmed. The mail
// server may be off today and nobody reachable: the mail waits, and the recipients are resolved when it goes
// out. Errors: ErrImpersonating, ErrScheduleTime, ErrNotFound, ErrNotEditable, ErrChangedMeanwhile,
// ErrSenderNotPermitted, ErrNoSources, ErrTooManyRecipients.
func (s *Service) Schedule(ctx context.Context, currentUser *auth.CurrentUser, circularID int64, editCount int, moment time.Time) error {
	if currentUser.IsImpersonating() {
		return ErrImpersonating
	}
	if !isSchedulable(moment, time.Now()) {
		return ErrScheduleTime
	}
	return s.plan(ctx, currentUser, circularID, editCount, &moment)
}

// ScheduleWithNews plans a draft to be sent when the news post it was made from appears. Errors:
// ErrNewsNotScheduled (no news, a draft or published already) and those of Schedule except
// ErrScheduleTime – a news post may be scheduled as far ahead as it likes.
func (s *Service) ScheduleWithNews(ctx context.Context, currentUser *auth.CurrentUser, circularID int64, editCount int) error {
	if currentUser.IsImpersonating() {
		return ErrImpersonating
	}
	return s.plan(ctx, currentUser, circularID, editCount, nil)
}

// plan turns the confirmed draft into a planned mail: with a moment for a fixed time, with nil
// for the time of its news.
func (s *Service) plan(ctx context.Context, currentUser *auth.CurrentUser, circularID int64, editCount int, moment *time.Time) error {
	sender := senderFrom(currentUser)
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Still the draft that was confirmed, and the account that plans it may send?
		if err := lockConfirmedDraftInTx(ctx, tx, circularID, editCount); err != nil {
			return err
		}
		isExisting, err := auth.LockUsersInTx(ctx, tx, []int64{*sender.UserID})
		if err != nil {
			return err
		}
		if !isExisting[*sender.UserID] {
			return ErrSenderNotPermitted
		}
		if err := checkSenderInTx(ctx, tx, sender); err != nil {
			return err
		}

		// 2. Can it go out one day?
		if moment == nil {
			if err := checkNewsScheduledInTx(ctx, tx, circularID); err != nil {
				return err
			}
		}
		if err := checkPlannableInTx(ctx, tx, circularID); err != nil {
			return err
		}
		return markScheduledInTx(ctx, tx, circularID, moment, sender)
	})
}

// checkPlannableInTx refuses a mail that could never go out: without a recipient source (a planned
// mail cannot get one any more) or with more recipients than allowed.
func checkPlannableInTx(ctx context.Context, tx pgx.Tx, circularID int64) error {
	hasSource, err := hasSourceInTx(ctx, tx, circularID)
	if err != nil {
		return err
	}
	if !hasSource {
		return ErrNoSources
	}
	matches, err := listMatches(ctx, tx, circularID)
	if err != nil {
		return err
	}
	if len(pickRecipients(matches).Recipients) > maxRecipients {
		return ErrTooManyRecipients
	}
	return nil
}

// Unschedule cancels the planning: the circular mail is a draft again. Errors: ErrNotFound,
// ErrNotScheduled (a draft, or sent already).
func (s *Service) Unschedule(ctx context.Context, circularID int64) error {
	return s.store.Unschedule(ctx, circularID)
}

// ---------- For the notification core ----------

// ListDue returns the IDs of the planned circular mails whose time has come.
func (s *Service) ListDue(ctx context.Context) ([]int64, error) {
	return s.store.ListDue(ctx)
}

// SendDue sends one planned circular mail whose time has come and returns the number of queued mails –
// possibly none: whoever cannot be reached then is named in the report. It does not wake the sender of the
// queue: the core calls it in a run that sends right afterwards. Errors: ErrNotDue (not due any more, or
// another run is sending it); ErrSenderNotPermitted and ErrTooManyRecipients (it stays planned).
func (s *Service) SendDue(ctx context.Context, circularID int64) (queuedCount int, err error) {
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		sender, err := lockDueInTx(ctx, tx, circularID)
		if err != nil {
			return err
		}
		queuedCount, err = s.sendInTx(ctx, tx, circularID, sender)
		return err
	})
	if err != nil {
		return 0, err
	}
	return queuedCount, nil
}

// LoadDelivery builds the mail of a sent circular mail for one of its recipients: the frozen
// text, why this account gets it and – while the news it was made from is public – the link to
// that news. ErrNotFound if the circular mail is not sent or the account is no recipient.
func (s *Service) LoadDelivery(ctx context.Context, circularID, recipientUserID int64, publicURL string) (MailData, error) {
	reason, err := s.store.GetRecipientReason(ctx, circularID, recipientUserID)
	if err != nil {
		return MailData{}, err
	}
	circular, err := s.store.Get(ctx, circularID)
	if err != nil {
		return MailData{}, err
	}
	data := BuildMailData(circular, publicURL)
	data.Reason = reason
	data.NewsURL, err = s.loadNewsURL(ctx, circular, publicURL)
	return data, err
}

// loadNewsURL is the absolute address of the news a circular mail was made from; empty when it
// was not made from one or the news is not public (draft, scheduled, deleted).
func (s *Service) loadNewsURL(ctx context.Context, circular CircularMail, publicURL string) (string, error) {
	if circular.SourceNewsID == nil {
		return "", nil
	}
	isPublic, err := s.store.IsNewsPublic(ctx, *circular.SourceNewsID)
	if err != nil || !isPublic {
		return "", err
	}
	return publicURL + "/news/" + strconv.FormatInt(*circular.SourceNewsID, 10), nil
}

// ---------- Report ----------

// LoadReport says who a sent circular mail reached and what became of its messages.
func (s *Service) LoadReport(ctx context.Context, circularID int64) (Report, error) {
	recipients, err := s.store.listRecipientStates(ctx, circularID)
	if err != nil {
		return Report{}, err
	}
	deliveries, err := s.queue.SummarizeCircularDeliveries(ctx, circularID)
	if err != nil {
		return Report{}, err
	}
	return buildReport(recipients, deliveries), nil
}
