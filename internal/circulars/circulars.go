// Package circulars implements circular mails ("Rundmails"): the orga writes a mail like a news
// post (Markdown, images from the media library) under Verwaltung, picks recipient sources and
// sends it by e-mail. Data model and validation are here, the recipient sources and own groups in
// sources.go and groups.go, who gets a mail in recipients.go, planning, sending and the report in
// schedule.go and send.go, the content of the mail in mail.go. What the pages and other packages may
// do is in service*.go, the database access in store*.go and the pages in handler*.go.
//
// A circular mail is a draft until it is sent; sent mails are read-only. The package does not
// import internal/notifications: delivery goes through the queue of the notification core, which
// is reached through the interface MailQueue and connected from the outside (internal/app).
package circulars

import (
	"errors"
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

// ---------- Permissions ----------

var (
	// PermManage allows writing circular mails (drafts, test mail) and managing the groups.
	PermManage = auth.Define("circulars.manage", messages.Text("circulars.permission_group"),
		messages.Text("circulars.permission_manage"), messages.Text("circulars.permission_manage_description"))
	// PermSend allows sending and planning a circular mail – a mass action of its own.
	PermSend = auth.Define("circulars.send", messages.Text("circulars.permission_group"),
		messages.Text("circulars.permission_send"), messages.Text("circulars.permission_send_description"))
)

// SenderPermissions are the permissions somebody needs to send a circular mail. For a planned one they
// count at the moment it goes out.
var SenderPermissions = []auth.Permission{auth.PermManagementAccess, PermSend}

// ---------- Errors ----------

var (
	// ErrNotFound: the circular mail does not exist.
	ErrNotFound = fmt.Errorf("circular mail: %w", database.ErrNotFound)
	// ErrOutdated: the draft or the group was saved by somebody else after the form was loaded.
	ErrOutdated = fmt.Errorf("circular mail or group: %w", database.ErrChanged)
	// ErrNotEditable: the circular mail is no draft any more (scheduled or sent).
	ErrNotEditable = errors.New("circular mail is not a draft")
	// ErrSourceNotFound: the circular mail has no such recipient source.
	ErrSourceNotFound = fmt.Errorf("recipient source: %w", database.ErrNotFound)
	// ErrSourceInvalid: unknown kind of source, missing reference or unknown attendance status.
	ErrSourceInvalid = errors.New("invalid recipient source")
	// ErrReferenceNotFound: the event, group or role of a new source does not exist.
	ErrReferenceNotFound = fmt.Errorf("referenced event, group or role: %w", database.ErrNotFound)
	// ErrTooManySources: the circular mail has maxSourcesPerCircular sources already.
	ErrTooManySources = errors.New("too many recipient sources")
	// ErrGroupNotFound: the group does not exist.
	ErrGroupNotFound = fmt.Errorf("group: %w", database.ErrNotFound)
	// ErrGroupNameTaken: another group has the name (ignoring case).
	ErrGroupNameTaken = errors.New("group name taken")
	// ErrTooManyGroups: maxGroups groups exist already.
	ErrTooManyGroups = errors.New("too many groups")
	// ErrGroupFull: the group has maxGroupMembers members already.
	ErrGroupFull = errors.New("group is full")
	// ErrMemberNotFound: the account is not in the group, or there is no active account to add.
	ErrMemberNotFound = fmt.Errorf("group member: %w", database.ErrNotFound)
	// ErrChangedMeanwhile: the draft changed after the sender looked at it.
	ErrChangedMeanwhile = errors.New("circular mail changed meanwhile")
	// ErrNobodyReachable: none of the recipients can get a mail.
	ErrNobodyReachable = errors.New("no recipient can be reached")
	// ErrTooManyRecipients: the sources stand for more than maxRecipients accounts.
	ErrTooManyRecipients = errors.New("too many recipients")
	// ErrNoSources: a circular mail without a recipient source cannot be planned.
	ErrNoSources = errors.New("circular mail has no recipient source")
	// ErrScheduleTime: the planned time is not in the future or too far away.
	ErrScheduleTime = errors.New("invalid time for sending")
	// ErrNotScheduled: the circular mail is not planned.
	ErrNotScheduled = errors.New("circular mail is not scheduled")
	// ErrNotDue: the planned time has not come, or somebody else is sending the mail.
	ErrNotDue = errors.New("circular mail is not due")
	// ErrSenderNotPermitted: the account that sends, plans or planned the mail is deleted, locked or may
	// not send any more.
	ErrSenderNotPermitted = errors.New("sender may not send circular mails")
	// ErrNewsNotFound: the news post does not exist.
	ErrNewsNotFound = fmt.Errorf("news post: %w", database.ErrNotFound)
	// ErrNewsIsDraft: a draft of a news post cannot become a circular mail.
	ErrNewsIsDraft = errors.New("news post is a draft")
	// ErrNewsUnusable: title or text of the news post do not make a valid circular mail.
	ErrNewsUnusable = errors.New("news post does not make a valid circular mail")
	// ErrNewsNotScheduled: planning with the news needs a news post that is still scheduled.
	ErrNewsNotScheduled = errors.New("source news post is not scheduled")
	// ErrImpersonating: during a user takeover nobody sends or plans in the name of somebody else.
	ErrImpersonating = errors.New("not allowed while impersonating")
	// ErrMailServerOff: the mail server is switched off or incomplete.
	ErrMailServerOff = errors.New("mail server is off")
	// ErrPublicURLMissing: without the public address a mail cannot contain links.
	ErrPublicURLMissing = errors.New("public address is missing")
	// ErrOwnAddressUnconfirmed: the test mail only goes to a confirmed address.
	ErrOwnAddressUnconfirmed = errors.New("own address is not confirmed")
)

// ---------- Limits ----------

// maxSubjectLength limits the subject in characters (like the check in migration 0034_circulars).
const maxSubjectLength = 200

// maxBodyLength limits the text in characters (message common.text_too_long), like news.
const maxBodyLength = 100_000

// Limits of the recipient sources and groups.
const (
	maxGroupNameLength    = 100  // characters, like the check in migration 0034_circulars
	maxGroups             = 100  // groups altogether
	maxGroupMembers       = 1000 // members per group
	maxSourcesPerCircular = 20
	maxCandidatesShown    = 20  // hits of the member search
	maxEventChoices       = 100 // events offered for a source, newest first
	maxRecipients         = 10_000
	maxUnreachedShown     = 200 // accounts without a mail listed in the report
)

// mediaUsageSource is the name under which circular mails report their images to the media
// library; it appears there as an auto tag and protects the images from deletion.
var mediaUsageSource = media.DefineUsageSource("circulars", PermManage, PermSend)

// ---------- Data ----------

// Status of a circular mail (column circular_mails.status); also the values of the status
// filter in the list.
const (
	StatusDraft     = "draft"     // can be edited and deleted
	StatusScheduled = "scheduled" // waits for its time, read-only
	StatusSent      = "sent"      // went out, read-only for good
)

// isKnownStatus reports whether a value from the URL is a status.
func isKnownStatus(status string) bool {
	return status == StatusDraft || status == StatusScheduled || status == StatusSent
}

// CircularMail is one circular mail. The text is stored as Markdown; AuthorName is the nickname
// at the time of writing (kept if the account is deleted).
type CircularMail struct {
	ID                  int64      `db:"id"`
	Subject             string     `db:"subject"`
	Body                string     `db:"body"` // Markdown
	Status              string     `db:"status"`
	EditCount           int        `db:"edit_count"` // raised with every change of the draft
	ScheduledAt         *time.Time `db:"scheduled_at"`
	DueAt               *time.Time `db:"due_at"` // when a planned mail goes out; nil = no time known
	IsScheduledWithNews bool       `db:"is_scheduled_with_news"`
	SourceNewsID        *int64     `db:"source_news_id"`
	AuthorName          string     `db:"author_name"`
	SenderUserID        *int64     `db:"sender_user_id"` // who planned or sent it; nil = nobody yet, or the account is deleted
	SenderName          string     `db:"sender_name"`
	CreatedAt           time.Time  `db:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"` // last change of the text or the status, not of the recipients
	SentAt              *time.Time `db:"sent_at"`
}

// IsDraft reports whether the circular mail can still be edited.
func (circular CircularMail) IsDraft() bool { return circular.Status == StatusDraft }

// IsScheduled reports whether the circular mail waits for its planned time.
func (circular CircularMail) IsScheduled() bool { return circular.Status == StatusScheduled }

// IsSent reports whether the circular mail went out.
func (circular CircularMail) IsSent() bool { return circular.Status == StatusSent }

// HTML returns the text stored as Markdown, rendered for the website.
func (circular CircularMail) HTML() template.HTML { return markdown.Render(circular.Body) }

// ---------- Input ----------

// Input holds the values of the editor.
type Input struct {
	Subject string
	Body    string
}

// Normalize trims the values. Surrounding space of the subject would end up in the mail header.
func (input *Input) Normalize() {
	input.Subject = strings.TrimSpace(input.Subject)
	input.Body = strings.TrimSpace(input.Body)
}

// Validate returns error messages per field name; empty means valid.
func (input Input) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Subject == "":
		fieldErrors["subject"] = messages.Text("circulars.subject_required")
	case utf8.RuneCountInString(input.Subject) > maxSubjectLength:
		fieldErrors["subject"] = messages.Text("circulars.subject_too_long")
	case !textcheck.IsLine(input.Subject):
		// line breaks would break the mail header (header injection)
		fieldErrors["subject"] = messages.Text("common.invalid_characters")
	}
	switch {
	case input.Body == "":
		fieldErrors["body"] = messages.Text("circulars.body_required")
	case utf8.RuneCountInString(input.Body) > maxBodyLength:
		fieldErrors["body"] = messages.Text("common.text_too_long")
	case !textcheck.IsStorable(input.Body):
		fieldErrors["body"] = messages.Text("common.invalid_characters")
	case markdown.CheckLimits(input.Body) != nil:
		fieldErrors["body"] = messages.Text("common.text_too_complex")
	}
	return fieldErrors
}
