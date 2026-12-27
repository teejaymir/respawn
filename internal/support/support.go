// Package support implements support tickets: every logged-in member writes tickets
// under /support and reads the answers; the orga (permission support.manage) sees all
// tickets under Verwaltung → Support, assigns them to an orga member, answers publicly,
// writes internal notes, sets the status and maintains the categories.
//
//   - support.go: data model, status rules and validation of the inputs
//   - store.go (tickets), store_posts.go, store_changes.go, store_categories.go,
//     store_locks.go: database access; the object checks (author, internal notes) are in the SQL
//   - service.go: everything the pages and other packages do with tickets, the permission check of
//     the assignee and the hook TicketChanged (notifications, wired up in internal/app);
//     service_categories.go: the category management
//   - handler.go (member pages), admin.go (orga pages), categories.go (Verwaltung →
//     Support → Kategorien)
//
// Texts are plain text with line breaks – no Markdown, no images. The history of a ticket
// stores action + parameters (support.Event), the templates build the sentences.
package support

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// PermManage allows seeing and handling all tickets and maintaining the categories.
var PermManage = auth.Define("support.manage", messages.Text("support.permission_group"),
	messages.Text("support.permission_manage_label"), messages.Text("support.permission_manage_description"))

// Errors of the store and the service; the handlers translate them into messages.
var (
	// ErrNotFound: the ticket does not exist or does not belong to the calling member.
	ErrNotFound = fmt.Errorf("support ticket: %w", database.ErrNotFound)
	// ErrCategoryNotFound: the category does not exist (anymore) or is inactive. Where a ticket refers to
	// it, the pages report it at the field before web.TranslateStoreError makes a missing page of it.
	ErrCategoryNotFound = fmt.Errorf("support category: %w", database.ErrNotFound)
	// ErrCategoryNameTaken: another category already has this name (case-insensitive).
	ErrCategoryNameTaken = errors.New("support category name already taken")
	// ErrTooManyCategories: there are already maxCategoryCount categories.
	ErrTooManyCategories = errors.New("too many support categories")
	// ErrEventNotFound: the event does not exist (anymore) or cannot be chosen.
	ErrEventNotFound = errors.New("event not available for support tickets")
	// ErrTooManyOpenTickets: the member already has maxOpenTicketsPerUser tickets that are not closed.
	ErrTooManyOpenTickets = errors.New("too many open support tickets")
	// ErrTooManyTicketsPerHour: the member created maxNewTicketsPerHour tickets in the last hour (closed ones count).
	ErrTooManyTicketsPerHour = errors.New("too many support tickets in the last hour")
	// ErrTooManyTicketsPerDay: the member created maxNewTicketsPerDay tickets in the last day (closed ones count).
	ErrTooManyTicketsPerDay = errors.New("too many support tickets in the last day")
	// ErrTooManyRepliesPerHour: the member wrote maxMemberRepliesPerHour replies in the last hour.
	ErrTooManyRepliesPerHour = errors.New("too many support replies in the last hour")
	// ErrTooManyPosts: the ticket already has maxPostsPerTicket posts.
	ErrTooManyPosts = errors.New("too many posts in support ticket")
	// ErrAssigneeNotAllowed: the chosen account is deleted, inactive or lacks one of the AssigneePermissions.
	ErrAssigneeNotAllowed = errors.New("assignee lacks support permission")
	// ErrUnknownStatus: the status is not one of the known values.
	ErrUnknownStatus = errors.New("unknown support ticket status")
)

// Limits (like the checks in migration 0016_support).
const (
	minSubjectLength             = 3
	maxSubjectLength             = 150
	maxBodyLength                = 5000
	maxCategoryNameLength        = 60
	maxCategoryDescriptionLength = 300
	// maxCategoryCount: categories in total. Their order is saved as the positions 1…n (column
	// sort_order, limited to 999 by migration 0016_support); far more than any site needs.
	// Also the most IDs a request that orders them may name.
	maxCategoryCount = 100
	// maxOpenTicketsPerUser: tickets of one member that are not closed (open or waiting).
	maxOpenTicketsPerUser = 10
	// maxNewTicketsPerHour / maxNewTicketsPerDay: tickets one member may create in a sliding
	// window, closed ones included (the open-ticket limit alone is beaten by closing).
	maxNewTicketsPerHour = 3
	maxNewTicketsPerDay  = 10
	// maxMemberRepliesPerHour: replies one member may write in an hour (orga is never limited).
	maxMemberRepliesPerHour = 20
	// maxPostsPerTicket: posts (including the first text and internal notes) of one ticket.
	maxPostsPerTicket = 500
	// recentEventDays: besides running and upcoming events, members may refer to events
	// that ended at most this many days ago.
	recentEventDays = 30
)

// ---------- Status ----------

// Status of a ticket.
const (
	StatusOpen    = "open"    // the orga has to act
	StatusWaiting = "waiting" // the orga answered and waits for the member
	StatusClosed  = "closed"  // done
)

// Statuses lists all statuses in the order of the selection; the labels are in the templates.
var Statuses = []string{StatusOpen, StatusWaiting, StatusClosed}

// IsKnownStatus reports whether status is one of the known values.
func IsKnownStatus(status string) bool {
	return status == StatusOpen || status == StatusWaiting || status == StatusClosed
}

// PostKind tells who writes a post and how it is visible.
type PostKind int

const (
	// PostByMember: answer of the ticket author on /support/{id} – opens the ticket (again).
	PostByMember PostKind = iota
	// PostByStaff: public answer of the orga – the ticket waits for the member.
	PostByStaff
	// PostInternalNote: only visible to the orga, leaves the status alone.
	PostInternalNote
)

// statusAfterPost returns the status of a ticket after a post: an answer of the member
// opens it (also a closed one), a public orga answer sets "waiting", an internal note
// changes nothing.
func statusAfterPost(currentStatus string, kind PostKind) string {
	switch kind {
	case PostByMember:
		return StatusOpen
	case PostByStaff:
		return StatusWaiting
	}
	return currentStatus
}

// requiresOpenTicketCheck reports whether a post counts against the member's limit of open
// tickets: only an answer of the author on a closed ticket reopens it as one of their open
// tickets. A public orga answer on a closed ticket also moves it to "waiting", but the orga
// must always be able to answer – the limit only stops the member from piling up tickets.
func requiresOpenTicketCheck(currentStatus string, kind PostKind) bool {
	return currentStatus == StatusClosed && kind == PostByMember
}

// ---------- Model ----------

// Category groups tickets ("Technik & Netzwerk" …); TicketCount is only filled in the
// category management.
type Category struct {
	ID          int64  `db:"id"`
	Name        string `db:"name"`
	Description string `db:"description"`
	IsActive    bool   `db:"is_active"`
	TicketCount int    `db:"ticket_count"`
}

// TicketChoices are what a member can choose from when writing a ticket: the active categories, and the
// events that are running, upcoming or recent and that the member may see.
type TicketChoices struct {
	Categories []Category
	Events     []EventChoice
}

// Assignee is an account a ticket can be assigned to, as the orga pages show it in the
// choice: only ID and nickname. Not the whole auth.User – templates get only what the viewer
// may see, and support.manage does not include the accounts' address or LAN card.
type Assignee struct {
	ID       int64
	Nickname string
}

// StaffChoices are the choices of the orga for the filters of the list and the side panel of a ticket:
// every category, also inactive ones, and every event.
type StaffChoices struct {
	Assignees  []Assignee
	Categories []Category
	Events     []EventChoice
}

// EventChoice is an event a ticket can refer to (selection in the forms and filters).
type EventChoice struct {
	ID       int64     `db:"id"`
	Name     string    `db:"name"`
	StartsAt time.Time `db:"starts_at"`
}

// Ticket is a support ticket with the names of its references (empty = none).
// IsUnread is only filled in lists: something new for the viewer since they last opened it.
type Ticket struct {
	ID               int64      `db:"id"`
	AuthorUserID     int64      `db:"author_user_id"`
	AuthorNickname   string     `db:"author_nickname"`
	Subject          string     `db:"subject"`
	CategoryID       *int64     `db:"category_id"`
	CategoryName     string     `db:"category_name"`
	EventID          *int64     `db:"event_id"`
	EventName        string     `db:"event_name"`
	Status           string     `db:"status"`
	AssigneeUserID   *int64     `db:"assignee_user_id"`
	AssigneeNickname string     `db:"assignee_nickname"`
	CreatedAt        time.Time  `db:"created_at"`
	LastActivityAt   time.Time  `db:"last_activity_at"`
	ClosedAt         *time.Time `db:"closed_at"`
	IsUnread         bool       `db:"is_unread"`
}

// IsClosed reports whether the ticket is done.
func (ticket Ticket) IsClosed() bool { return ticket.Status == StatusClosed }

// IsAssignedTo reports whether the ticket is assigned to the account.
func (ticket Ticket) IsAssignedTo(userID int64) bool {
	return ticket.AssigneeUserID != nil && *ticket.AssigneeUserID == userID
}

// mustBeReassigned reports whether the ticket is assigned to an account that is not among the assignees (any
// more) – that account lost the permission and hears nothing of the ticket. A closed ticket can stay as it is.
func (ticket Ticket) mustBeReassigned(assignees []Assignee) bool {
	return ticket.AssigneeUserID != nil && !ticket.IsClosed() &&
		!slices.ContainsFunc(assignees, func(assignee Assignee) bool { return ticket.IsAssignedTo(assignee.ID) })
}

// Post is a text in a ticket: the first text, an answer or an internal note.
// AuthorNickname is empty when the account has been deleted. IsFromTicketAuthor tells
// the author's own posts apart from those of the orga.
type Post struct {
	ID                 int64     `db:"id"`
	TicketID           int64     `db:"ticket_id"`
	AuthorUserID       *int64    `db:"author_user_id"`
	AuthorNickname     string    `db:"author_nickname"`
	IsInternalNote     bool      `db:"is_internal_note"`
	IsFromTicketAuthor bool      `db:"is_from_ticket_author"`
	Body               string    `db:"body"`
	CreatedAt          time.Time `db:"created_at"`
}

// Actions of the ticket history (column action of support_ticket_events).
const (
	ActionAssigned        = "assigned"
	ActionUnassigned      = "unassigned"
	ActionStatusChanged   = "status_changed"
	ActionCategoryChanged = "category_changed"
	ActionEventChanged    = "event_changed"
)

// Event is an entry of the ticket history: who changed what (action) to which value.
// Only the value column matching the action is set; empty names mean "none" or a value
// deleted in the meantime.
type Event struct {
	ID               int64     `db:"id"`
	TicketID         int64     `db:"ticket_id"`
	ActorNickname    string    `db:"actor_nickname"` // empty = deleted account
	Action           string    `db:"action"`
	AssigneeNickname string    `db:"assignee_nickname"`
	Status           string    `db:"status"`
	CategoryName     string    `db:"category_name"`
	EventName        string    `db:"event_name"`
	CreatedAt        time.Time `db:"created_at"`
}

// TimelineEntry is a post or a history entry in the timeline of the orga page
// (exactly one of both is set).
type TimelineEntry struct {
	Post  *Post
	Event *Event
}

// buildTimeline merges posts and history entries in chronological order (both lists are
// already sorted by time; on equal times the post comes first).
func buildTimeline(posts []Post, events []Event) []TimelineEntry {
	timeline := make([]TimelineEntry, 0, len(posts)+len(events))
	postIndex, eventIndex := 0, 0
	for postIndex < len(posts) || eventIndex < len(events) {
		if eventIndex >= len(events) ||
			(postIndex < len(posts) && !posts[postIndex].CreatedAt.After(events[eventIndex].CreatedAt)) {
			timeline = append(timeline, TimelineEntry{Post: &posts[postIndex]})
			postIndex++
			continue
		}
		timeline = append(timeline, TimelineEntry{Event: &events[eventIndex]})
		eventIndex++
	}
	return timeline
}

// ---------- List of the orga ----------

// Tabs of the orga list.
const (
	ViewMine       = "mine"       // assigned to the viewer, not closed (default)
	ViewUnassigned = "unassigned" // nobody assigned who may handle tickets, not closed
	ViewOpen       = "open"       // all that are not closed
	ViewClosed     = "closed"     // done
)

// Views lists the tabs in their order.
var Views = []string{ViewMine, ViewUnassigned, ViewOpen, ViewClosed}

// AssigneeNone in ListFilter.AssigneeUserID filters for unassigned tickets (unassignedCondition).
const AssigneeNone int64 = -1

// ListFilter selects the tickets of the orga list.
type ListFilter struct {
	View           string // ViewMine … ViewClosed
	ViewerUserID   int64  // the orga member looking (tab "mine", read markers)
	CategoryID     int64  // 0 = all
	EventID        int64  // 0 = all
	AssigneeUserID int64  // 0 = all, AssigneeNone = without assignee or with one who may not handle tickets any more
	Query          string // subject or author contains it, or "#42"/"42" = ticket number
	Limit          int
	Offset         int
}

// ---------- Inputs ----------

// TicketInput holds a new ticket from the form /support/new.
type TicketInput struct {
	Subject    string
	Body       string
	CategoryID *int64 // nil = none chosen
	EventID    *int64 // nil = no event
}

// normalizeSubject joins all whitespace (also line breaks a forged request could
// contain) into single spaces – the subject is one line.
func normalizeSubject(subject string) string {
	return strings.Join(strings.Fields(subject), " ")
}

// normalizeBody unifies line breaks (browsers send CRLF) and removes whitespace at the
// start and end; inner line breaks stay.
func normalizeBody(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	return strings.TrimSpace(strings.ReplaceAll(body, "\r", "\n"))
}

// Normalize cleans up subject and text.
func (input *TicketInput) Normalize() {
	input.Subject = normalizeSubject(input.Subject)
	input.Body = normalizeBody(input.Body)
}

// Validate returns error messages per form field (subject, body, category_id); empty
// means valid. isCategoryRequired: there are active categories, so one must be chosen.
// Whether category and event exist is checked by the store when saving.
func (input TicketInput) Validate(isCategoryRequired bool) map[string]string {
	fieldErrors := map[string]string{}
	switch subjectLength := utf8.RuneCountInString(input.Subject); {
	case subjectLength == 0:
		fieldErrors["subject"] = messages.Text("support.subject_required")
	case subjectLength < minSubjectLength || subjectLength > maxSubjectLength:
		fieldErrors["subject"] = messages.TextWith("support.subject_length",
			map[string]int{"Min": minSubjectLength, "Max": maxSubjectLength})
	case !textcheck.IsLine(input.Subject):
		fieldErrors["subject"] = messages.Text("common.invalid_characters")
	}
	if message := validateBody(input.Body); message != "" {
		fieldErrors["body"] = message
	}
	if isCategoryRequired && input.CategoryID == nil {
		fieldErrors["category_id"] = messages.Text("support.category_required")
	}
	return fieldErrors
}

// validateBody checks the text of a post; "" = valid.
func validateBody(body string) string {
	switch bodyLength := utf8.RuneCountInString(body); {
	case bodyLength == 0:
		return messages.Text("support.body_required")
	case bodyLength > maxBodyLength:
		return messages.TextWith("support.body_too_long", maxBodyLength)
	case !textcheck.IsStorable(body):
		return messages.Text("common.invalid_characters")
	}
	return ""
}

// PostInput holds an answer or internal note from a form.
type PostInput struct {
	Body string
}

// Normalize cleans up the text.
func (input *PostInput) Normalize() { input.Body = normalizeBody(input.Body) }

// Validate returns error messages per form field (body); empty means valid.
func (input PostInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	if message := validateBody(input.Body); message != "" {
		fieldErrors["body"] = message
	}
	return fieldErrors
}

// CategoryInput holds a category from the category management. The place in the list is not
// part of it: a new category goes to the end, and only moving and dragging change the order.
type CategoryInput struct {
	Name        string
	Description string
	IsActive    bool
}

// Normalize removes whitespace at the edges; the description is one line.
func (input *CategoryInput) Normalize() {
	input.Name = normalizeSubject(input.Name)
	input.Description = normalizeSubject(input.Description)
}

// Validate returns error messages per form field (name, description); empty means valid.
func (input CategoryInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch nameLength := utf8.RuneCountInString(input.Name); {
	case nameLength == 0:
		fieldErrors["name"] = messages.Text("support.category_name_required")
	case nameLength > maxCategoryNameLength:
		fieldErrors["name"] = messages.TextWith("support.too_long", maxCategoryNameLength)
	case !textcheck.IsLine(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	switch {
	case utf8.RuneCountInString(input.Description) > maxCategoryDescriptionLength:
		fieldErrors["description"] = messages.TextWith("support.too_long", maxCategoryDescriptionLength)
	case !textcheck.IsLine(input.Description):
		fieldErrors["description"] = messages.Text("common.invalid_characters")
	}
	return fieldErrors
}
