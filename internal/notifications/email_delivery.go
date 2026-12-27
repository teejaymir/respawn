// The e-mail channel of the core: which kinds go out by mail, who gets a row queued (active
// accounts with a confirmed address that want the topic) and delivering one row through
// internal/mail (texts in email_texts.go, words in web/templates/mail/<kind>.txt|.html).
//
// E-mail has no channel posts and no switches of its own besides the mail server: while the
// mail server is enabled, every personal kind of the list below goes out, gated only by the
// member's preference (topic × email) and the confirmed address.

package notifications

import (
	"context"
	"errors"
	"time"

	"respawn/internal/auth"
	"respawn/internal/mail"
)

// emailSendTimeout limits one delivery. It is longer than what a request waits for (mail.Service.SendTemplate): nobody
// waits here but the other mails of the run.
const emailSendTimeout = 30 * time.Second

// emailKinds are the kinds the e-mail channel delivers – personal messages only.
var emailKinds = map[string]bool{
	kindTournamentStarted:           true,
	kindNextMatch:                   true,
	kindTournamentTeamDissolved:     true,
	kindTournamentMemberRemoved:     true,
	kindTournamentCaptainAssigned:   true,
	kindTicketAssigned:              true,
	kindTicketUserReply:             true,
	kindTicketStaffReply:            true,
	kindSupportTeamTicketCreated:    true,
	kindEventRegistered:             true,
	kindEventPaymentCompleted:       true,
	kindEventPaymentRefunded:        true,
	kindEventPaymentReceived:        true,
	kindEventPaymentRefundedToPayer: true,
	kindEventSeatSelectionOpened:    true,
	kindEventSeatChanged:            true,
	kindCircularMail:                true,
}

// emailDeliverer delivers the rows of the channel email through the mail server.
type emailDeliverer struct {
	core *Service // the accounts, the preferences, the current recipient and the content
	mail *mail.Service
}

// UseEmail registers e-mail as a channel of the core. Called once while the app is wired,
// before the first run.
func (s *Service) UseEmail(mailService *mail.Service) {
	s.deliverers = append(s.deliverers, &emailDeliverer{core: s, mail: mailService})
}

// channel is ChannelEmail.
func (d *emailDeliverer) channel() string {
	return ChannelEmail
}

// isActive reports whether the mail server is switched on and complete (Admin → E-Mail).
func (d *emailDeliverer) isActive() bool {
	return d.mail.IsEnabled()
}

// isKindSwitchedOn reports whether the kind goes out by e-mail at all (emailKinds).
func (d *emailDeliverer) isKindSwitchedOn(kind string) bool {
	return emailKinds[kind]
}

// hasPostChannel is always false: e-mail has no channel posts.
func (d *emailDeliverer) hasPostChannel(string) bool {
	return false
}

// queueableRecipients returns the accounts that get a mail of the kind queued: active, with a
// confirmed and valid address, and with the preference "<topic> / E-Mail" on (missing = the
// default of the cell). Everything is checked again when sending.
func (d *emailDeliverer) queueableRecipients(ctx context.Context, kind string, userIDs []int64) (map[int64]bool, error) {
	users, err := d.core.users.ListUsersByIDs(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	wantsMessage, err := d.core.store.listEnabledUsers(ctx, topicOf(kind), ChannelEmail, userIDs)
	if err != nil {
		return nil, err
	}
	queueable := make(map[int64]bool, len(userIDs))
	for _, user := range users {
		queueable[user.ID] = emailRecipientDropReason(user, wantsMessage[user.ID]) == ""
	}
	return queueable, nil
}

// emailRecipientDropReason decides whether a mail may go to the account right now: active,
// the address confirmed (only confirmed addresses ever get a notification mail – changing the
// address empties the confirmation) and well-formed, the topic switched on. "" = yes.
func emailRecipientDropReason(user auth.User, isNotificationEnabled bool) string {
	switch {
	case !user.IsActive:
		return DropReasonAccountInactive
	case !user.IsEmailConfirmed():
		return DropReasonEmailUnconfirmed
	case !mail.IsValidAddress(user.Email):
		return DropReasonRejected
	case !isNotificationEnabled:
		return DropReasonNotificationsOff
	}
	return ""
}

// ---------- One message ----------

// deliver checks, builds and sends one mail (the core has already dropped what is expired).
// The error is only for the database (it ends the run); everything the mail server answers is
// an outcome.
func (d *emailDeliverer) deliver(ctx context.Context, message queuedMessage, now time.Time) (deliveryOutcome, error) {
	core := d.core

	// 1. The recipient as it is now (for messages to the assignee: whoever is assigned now)
	userID, isCurrent, err := core.currentRecipient(ctx, message)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	user, err := core.users.GetUser(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return deliveryOutcome{DropReason: DropReasonAccountInactive}, nil
	}
	if err != nil {
		return deliveryOutcome{}, err
	}
	isNotificationEnabled, err := core.store.isEnabled(ctx, userID, topicOf(message.Kind), ChannelEmail)
	if err != nil {
		return deliveryOutcome{}, err
	}
	if reason := emailRecipientDropReason(user, isNotificationEnabled); reason != "" {
		return deliveryOutcome{DropReason: reason}, nil
	}

	// 2. Links in mails must be absolute: without the public address (Admin → Darstellung) the
	//    mail waits – the administrator can still set it before the message expires
	publicURL := core.sitePublicURL()
	if publicURL == "" {
		core.log.Warn("e-mail notification waits for the public address (Admin → Darstellung)", "message_id", message.ID)
		return deliveryOutcome{IsRetry: true}, nil
	}

	// 3. Build from the current state and send
	content, isCurrent, err := core.buildEmail(ctx, message, publicURL, now)
	if err != nil || !isCurrent {
		return deliveryOutcome{DropReason: DropReasonOutdated}, err
	}
	return d.sendEmail(ctx, message, user.Email, content), nil
}

// sendEmail sends the mail and says what becomes of the message; the mail service records the result for the admin
// page. A broken template is a programming error (CheckTemplates catches it at startup): the message is dropped, because
// another attempt would fail the same way. It is asked for first – classifyMailError would take it for temporary.
func (d *emailDeliverer) sendEmail(ctx context.Context, message queuedMessage, address string, content emailContent) deliveryOutcome {
	log := d.core.log
	sendError := d.mail.SendTemplateWithin(ctx, emailSendTimeout, address, content.templateName, content.data)
	if errors.Is(sendError, mail.ErrTemplate) {
		log.Error("composing a notification mail failed", "message_id", message.ID, "kind", message.Kind, "error", sendError)
		return deliveryOutcome{DropReason: DropReasonRejected}
	}
	outcome := classifyMailError(sendError)
	switch {
	case outcome.DropReason == DropReasonRejected:
		log.Warn("mail server rejected a notification", "message_id", message.ID, "kind", message.Kind, "error", sendError)
	case outcome.IsChannelUnavailable:
		log.Warn("mail server unavailable, the other mails wait for the next run", "message_id", message.ID,
			"kind", message.Kind, "error", sendError)
	case outcome.IsRetry:
		log.Warn("notification mail not sent, trying again later", "message_id", message.ID, "kind", message.Kind,
			"error", sendError)
	}
	return outcome
}

// classifyMailError turns the answer of the mail server into an outcome: nil = sent; a
// permanent failure (5xx for sender, recipient or message, a refused message) = rejected;
// everything else – 4xx, no connection, timeout, TLS or login problems, mail server switched
// off meanwhile – = try again with the backoff of the core until the message expires.
// Failures of the server rather than of the message (isMailServerFailure) also stop the
// e-mail channel for this run.
func classifyMailError(err error) deliveryOutcome {
	switch {
	case err == nil:
		return deliveryOutcome{IsSent: true}
	case mail.IsPermanentFailure(err):
		return deliveryOutcome{DropReason: DropReasonRejected}
	case isMailServerFailure(err):
		return deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}
	}
	return deliveryOutcome{IsRetry: true}
}

// isMailServerFailure reports whether a send failed because of the mail server or its
// settings, so the next mail would fail the same way: no connection, timeout, TLS, STARTTLS
// missing, login refused, switched off or the password unreadable. A 4xx for one recipient
// or a dropped conversation (ErrDelivery) concerns that one mail only.
func isMailServerFailure(err error) bool {
	for _, serverError := range []error{mail.ErrConnection, mail.ErrTimeout, mail.ErrTLS, mail.ErrStartTLSUnsupported,
		mail.ErrAuthentication, mail.ErrNotConfigured, mail.ErrSecretUnreadable} {
		if errors.Is(err, serverError) {
			return true
		}
	}
	return false
}
