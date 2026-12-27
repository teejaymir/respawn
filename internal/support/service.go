// The service: everything the pages and other packages do with tickets. It checks assignees against the
// permissions (through the account store) and fires the hook TicketChanged after a change is
// committed – internal/notifications (Discord and e-mail) hears of it without support having to
// import it. The categories are in service_categories.go.

package support

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/hooks"
	"respawn/web"
)

// ChangeKind is the kind of a reported ticket change.
type ChangeKind string

// Kinds of reported changes. Internal notes, status changes and removing an assignment
// are never reported.
const (
	ChangeCreated      ChangeKind = "created"       // a member wrote a new ticket
	ChangeUserReplied  ChangeKind = "user_replied"  // the author answered
	ChangeStaffReplied ChangeKind = "staff_replied" // the orga answered publicly
	ChangeAssigned     ChangeKind = "assigned"      // the ticket got a (new) assignee
)

// TicketChange describes a committed change (see Service.TicketChanged).
type TicketChange struct {
	Kind        ChangeKind
	Ticket      Ticket // state after the change
	Post        *Post  // the new post (created, user_replied, staff_replied); nil otherwise
	ActorUserID int64  // who made the change
	// AssigneeUserID is the new assignee (assigned); 0 otherwise. It can be the actor
	// ("Mir zuweisen") – the receiver decides whether that is worth a message.
	AssigneeUserID int64
}

// Service reads and changes tickets for the pages, the notifications and the personal page.
type Service struct {
	store    *Store
	accounts *auth.Store // who can be assigned a ticket

	// TicketChanged fires after every committed change that is reported (see ChangeKind). The
	// receivers run in the request, so they should be quick (e.g. queue a message).
	TicketChanged *hooks.Hook[TicketChange]
}

// NewService creates the service on the shared connection pool; accounts checks the assignees.
func NewService(db *pgxpool.Pool, accounts *auth.Store, log *slog.Logger) *Service {
	return &Service{store: NewStore(db), accounts: accounts, TicketChanged: hooks.New[TicketChange]("ticket changed", log)}
}

// ---------- Tickets of a member ----------

// ListOwnTickets returns one page of the tickets the viewer wrote, the most recently active first,
// and the total number. Like in every ticket for its author, the event is missing if the viewer may not
// see it.
func (s *Service) ListOwnTickets(ctx context.Context, viewer eventaccess.Viewer, limit, offset int) ([]Ticket, int, error) {
	return s.store.ListOwnTickets(ctx, viewer, limit, offset)
}

// ListActiveOwnTickets returns the tickets the viewer wrote that are not closed, for "Meine LAN".
func (s *Service) ListActiveOwnTickets(ctx context.Context, viewer eventaccess.Viewer) ([]Ticket, error) {
	return s.store.ListActiveOwnTickets(ctx, viewer)
}

// GetOwnTicket returns a ticket the viewer wrote; ErrNotFound for every other one.
func (s *Service) GetOwnTicket(ctx context.Context, viewer eventaccess.Viewer, ticketID int64) (Ticket, error) {
	return s.store.GetOwnTicket(ctx, viewer, ticketID)
}

// ListPublicPosts returns the posts of a ticket without internal notes, the oldest first. Whether the
// viewer wrote the ticket is checked by GetOwnTicket beforehand.
func (s *Service) ListPublicPosts(ctx context.Context, ticketID int64) ([]Post, error) {
	return s.store.ListPublicPosts(ctx, ticketID)
}

// LoadTicketChoices returns what the member can choose from when writing a ticket.
func (s *Service) LoadTicketChoices(ctx context.Context, member eventaccess.Viewer) (TicketChoices, error) {
	categories, err := s.store.ListActiveCategories(ctx)
	if err != nil {
		return TicketChoices{}, err
	}
	events, err := s.store.ListRecentEventChoices(ctx, member)
	return TicketChoices{Categories: categories, Events: events}, err
}

// ---------- Tickets for the orga and the notifications ----------

// ListTickets returns one page of the orga list for the filter, the most recently active first, the total
// number in its tab and the number of tickets per tab (View…). A ticket whose assignee may not handle tickets
// (any more) counts as unassigned.
func (s *Service) ListTickets(ctx context.Context, filter ListFilter) (tickets []Ticket, total int, countsPerView map[string]int, err error) {
	assignees, err := s.listAssignees(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	assignableUserIDs := make([]int64, len(assignees)) // never nil, see filterArguments
	for i, assignee := range assignees {
		assignableUserIDs[i] = assignee.ID
	}
	if tickets, total, err = s.store.ListTickets(ctx, filter, assignableUserIDs); err != nil {
		return nil, 0, nil, err
	}
	if countsPerView, err = s.store.CountTicketsPerView(ctx, filter, assignableUserIDs); err != nil {
		return nil, 0, nil, err
	}
	return tickets, total, countsPerView, nil
}

// GetTicket returns any ticket, for the orga and the notifications; ErrNotFound.
func (s *Service) GetTicket(ctx context.Context, ticketID int64) (Ticket, error) {
	return s.store.GetTicket(ctx, ticketID)
}

// LoadTimeline returns all posts of a ticket, internal notes included, together with its history in
// chronological order. Only for the orga.
func (s *Service) LoadTimeline(ctx context.Context, ticketID int64) ([]TimelineEntry, error) {
	posts, err := s.store.ListAllPosts(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	events, err := s.store.ListEvents(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	return buildTimeline(posts, events), nil
}

// LoadStaffChoices returns what the orga can choose from in the list and on the page of a ticket.
func (s *Service) LoadStaffChoices(ctx context.Context) (StaffChoices, error) {
	assignees, err := s.listAssignees(ctx)
	if err != nil {
		return StaffChoices{}, err
	}
	categories, err := s.store.ListCategories(ctx)
	if err != nil {
		return StaffChoices{}, err
	}
	events, err := s.store.ListAllEventChoices(ctx)
	return StaffChoices{Assignees: assignees, Categories: categories, Events: events}, err
}

// GetPost returns a post of a ticket, internal notes included; ErrNotFound.
func (s *Service) GetPost(ctx context.Context, ticketID, postID int64) (Post, error) {
	return s.store.GetPost(ctx, ticketID, postID)
}

// GetFirstPost returns the text a ticket was written with; ErrNotFound.
func (s *Service) GetFirstPost(ctx context.Context, ticketID int64) (Post, error) {
	return s.store.GetFirstPost(ctx, ticketID)
}

// ---------- Assignees ----------

// AssigneePermissions are what an account needs to be assigned a ticket: open the management
// area and handle tickets – exactly what the orga pages require (Handler.Register).
var AssigneePermissions = []auth.Permission{auth.PermManagementAccess, PermManage}

// listAssignees returns the accounts a ticket can be assigned to.
func (s *Service) listAssignees(ctx context.Context) ([]Assignee, error) {
	users, err := s.accounts.ListActiveUsersWithPermissions(ctx, AssigneePermissions...)
	if err != nil {
		return nil, err
	}
	assignees := make([]Assignee, len(users))
	for i, user := range users {
		assignees[i] = Assignee{ID: user.ID, Nickname: user.Nickname}
	}
	return assignees, nil
}

// CanHandleTickets reports whether the account may be assigned a ticket and learn what is in it: active and
// with AssigneePermissions. An assignee can lose this while the ticket stays assigned.
func (s *Service) CanHandleTickets(ctx context.Context, userID int64) (bool, error) {
	return s.accounts.HasActiveUserPermissions(ctx, userID, AssigneePermissions...)
}

// ---------- Changing tickets ----------

// MarkRead notes that the user has just opened the ticket ("Neu" disappears); ErrNotFound if it was deleted
// in the meantime.
func (s *Service) MarkRead(ctx context.Context, ticketID, userID int64) error {
	return s.store.MarkRead(ctx, ticketID, userID)
}

// CreateTicket saves a new ticket of the member (see Store.CreateTicket) and reports it. The form checks the
// input beforehand (TicketInput.Validate): whether a category is required depends on what it offered.
func (s *Service) CreateTicket(ctx context.Context, author eventaccess.Viewer, input TicketInput) (Ticket, error) {
	authorUserID := author.UserID
	ticket, post, err := s.store.CreateTicket(ctx, author, input)
	if err != nil {
		return Ticket{}, err
	}
	s.TicketChanged.Fire(ctx, TicketChange{Kind: ChangeCreated, Ticket: ticket, Post: &post, ActorUserID: authorUserID})
	return ticket, nil
}

// AddPost saves an answer or internal note (see Store.AddPost) and reports answers;
// internal notes are never reported. An invalid text comes back as web.FieldErrors.
func (s *Service) AddPost(ctx context.Context, ticketID, authorUserID int64, kind PostKind, body string) (Ticket, error) {
	if fieldErrors := (PostInput{Body: body}).Validate(); len(fieldErrors) > 0 {
		return Ticket{}, web.FieldErrors(fieldErrors)
	}
	ticket, post, err := s.store.AddPost(ctx, ticketID, authorUserID, kind, body)
	if err != nil {
		return Ticket{}, err
	}
	switch kind {
	case PostByMember:
		s.TicketChanged.Fire(ctx, TicketChange{Kind: ChangeUserReplied, Ticket: ticket, Post: &post, ActorUserID: authorUserID})
	case PostByStaff:
		s.TicketChanged.Fire(ctx, TicketChange{Kind: ChangeStaffReplied, Ticket: ticket, Post: &post, ActorUserID: authorUserID})
	}
	return ticket, nil
}

// SetAssignee assigns the ticket (assigneeUserID nil = remove the assignment). The
// assignee must be active and hold AssigneePermissions – checked here on the server, not
// only by the selection in the form (ErrAssigneeNotAllowed). A new assignment is reported.
func (s *Service) SetAssignee(ctx context.Context, ticketID, actorUserID int64, assigneeUserID *int64) (Ticket, error) {
	if assigneeUserID != nil {
		isAllowed, err := s.CanHandleTickets(ctx, *assigneeUserID)
		if err != nil {
			return Ticket{}, err
		}
		if !isAllowed {
			return Ticket{}, ErrAssigneeNotAllowed
		}
	}
	ticket, isChanged, err := s.store.SetAssignee(ctx, ticketID, actorUserID, assigneeUserID)
	if err != nil {
		return Ticket{}, err
	}
	if isChanged && assigneeUserID != nil {
		s.TicketChanged.Fire(ctx, TicketChange{Kind: ChangeAssigned, Ticket: ticket, ActorUserID: actorUserID, AssigneeUserID: *assigneeUserID})
	}
	return ticket, nil
}

// SetStatus sets the status of a ticket (orga); ErrNotFound or ErrUnknownStatus.
func (s *Service) SetStatus(ctx context.Context, ticketID, actorUserID int64, status string) (Ticket, error) {
	return s.store.SetStatus(ctx, ticketID, actorUserID, status)
}

// CloseOwnTicket closes a ticket the member wrote; ErrNotFound for every other one.
func (s *Service) CloseOwnTicket(ctx context.Context, member eventaccess.Viewer, ticketID int64) (Ticket, error) {
	return s.store.CloseOwnTicket(ctx, member, ticketID)
}

// SetDetails changes category and event of a ticket (orga; nil = none); ErrNotFound, ErrCategoryNotFound
// or ErrEventNotFound.
func (s *Service) SetDetails(ctx context.Context, ticketID, actorUserID int64, categoryID, eventID *int64) (Ticket, error) {
	return s.store.SetDetails(ctx, ticketID, actorUserID, categoryID, eventID)
}
