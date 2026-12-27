// HTTP: the support pages of the orga (Verwaltung → Support, permission support.manage):
// list with tabs, filters, search and pages, and the page of a ticket with all posts,
// internal notes and the history, plus assigning, status, category/event and answers.

package support

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ticketListURL is the orga list.
const ticketListURL = "/management/support"

// Errors of the orga pages shown to the user.
var (
	errAssigneeNotAllowed = &web.UserError{Message: messages.Text("support.assignee_not_allowed")}
	errUnknownStatus      = &web.UserError{Message: messages.Text("support.status_unknown")}
	errCategoryNotFound   = &web.UserError{Message: messages.Text("support.category_not_found")}
	errEventNotFound      = &web.UserError{Message: messages.Text("common.event_not_found")}
)

// ---------- List ----------

// ticketListFilter holds the filters of the list as they stand in the URL.
type ticketListFilter struct {
	View       string
	CategoryID int64  // 0 = all
	EventID    int64  // 0 = all
	Assignee   string // "" = all, "none" = without assignee or with one who may not handle tickets any more, otherwise the user ID
	Query      string
}

// assigneeNoneValue is the value of the assignee filter "nicht zugewiesen".
const assigneeNoneValue = "none"

// readTicketListFilter reads the filters from the URL; unknown values count as "all",
// an unknown tab as "Mir zugewiesen".
func readTicketListFilter(r *http.Request) ticketListFilter {
	filter := ticketListFilter{View: r.FormValue("view"), Query: r.FormValue("q")}
	if _, isKnownView := viewConditions[filter.View]; !isKnownView {
		filter.View = ViewMine
	}
	filter.CategoryID = idOrZero(optionalID(r.FormValue("category")))
	filter.EventID = idOrZero(optionalID(r.FormValue("event")))
	switch assignee := r.FormValue("assignee"); {
	case assignee == assigneeNoneValue:
		filter.Assignee = assigneeNoneValue
	case optionalID(assignee) != nil:
		filter.Assignee = assignee
	}
	return filter
}

// storeFilter turns the URL filters into the filter of the store.
func (filter ticketListFilter) storeFilter(viewerUserID int64, page int) ListFilter {
	storeFilter := ListFilter{View: filter.View, ViewerUserID: viewerUserID, CategoryID: filter.CategoryID,
		EventID: filter.EventID, Query: filter.Query, Limit: ticketsPerPage, Offset: web.Offset(page, ticketsPerPage)}
	if filter.Assignee == assigneeNoneValue {
		storeFilter.AssigneeUserID = AssigneeNone
	} else {
		storeFilter.AssigneeUserID = idOrZero(optionalID(filter.Assignee))
	}
	return storeFilter
}

// listURL builds the address of the list with tab, filters and page (1 = without).
func (filter ticketListFilter) listURL(view string, page int) string {
	parameters := url.Values{"assignee": {filter.Assignee}, "q": {filter.Query}}
	if view != ViewMine {
		parameters.Set("view", view)
	}
	if filter.CategoryID > 0 {
		parameters.Set("category", strconv.FormatInt(filter.CategoryID, 10))
	}
	if filter.EventID > 0 {
		parameters.Set("event", strconv.FormatInt(filter.EventID, 10))
	}
	return web.ListURL(ticketListURL, parameters, page)
}

// viewTab is a tab above the list; the label comes from the template (by View).
type viewTab struct {
	View       string
	Count      int
	URL        string
	IsSelected bool
}

// ticketListData feeds the page management_support and the fragment admin_support_results.
type ticketListData struct {
	Filter       ticketListFilter
	Tabs         []viewTab
	Tickets      []Ticket
	StaffChoices // choices of the filters
	// HasAssigneeColumn: the tab shows tickets of different assignees ("Alle offenen", "Erledigt")
	HasAssigneeColumn bool
	web.Pagination
}

// listTickets (GET /management/support?view=mine|unassigned|open|closed&category=…&event=…
// &assignee=…&q=…&page=…, support.manage) shows the tickets of a tab with the number per
// tab; HTMX requests of the filter form get only the results.
func (h *Handler) listTickets(w http.ResponseWriter, r *http.Request) {
	// 1. Filters from the URL
	currentUser := auth.CurrentUserFrom(r.Context())
	filter := readTicketListFilter(r)
	page := web.PageNumber(r)
	storeFilter := filter.storeFilter(currentUser.ID, page)

	// 2. Load tickets, numbers and the choices of the filters
	tickets, total, countsPerView, err := h.service.ListTickets(r.Context(), storeFilter)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := ticketListData{Filter: filter, Tickets: tickets,
		HasAssigneeColumn: filter.View == ViewOpen || filter.View == ViewClosed,
		Pagination:        web.NewPagination(page, total, ticketsPerPage, func(page int) string { return filter.listURL(filter.View, page) })}
	for _, view := range Views {
		data.Tabs = append(data.Tabs, viewTab{View: view, Count: countsPerView[view], URL: filter.listURL(view, 1), IsSelected: view == filter.View})
	}
	if data.StaffChoices, err = h.service.LoadStaffChoices(r.Context()); err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 3. With HTMX only the results
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "admin_support_results", data)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_support", messages.Text("support.admin_title"), "support", data)
}

// ---------- Ticket page ----------

// ticketPageData feeds the page management_support_ticket.
type ticketPageData struct {
	Ticket       Ticket
	Timeline     []TimelineEntry // posts, internal notes and history in chronological order
	StaffChoices                 // choices of the side panel
	// IsAssignedToViewer hides "Mir zuweisen" when the ticket is already the viewer's
	IsAssignedToViewer bool
	// MustBeReassigned: the assignee may not handle tickets any more
	MustBeReassigned bool
	ReplyForm        postFormData
	NoteForm         postFormData
	Statuses         []string
}

// SelectedCategoryID returns the category of the ticket for the selection (0 = none).
func (data ticketPageData) SelectedCategoryID() int64 { return idOrZero(data.Ticket.CategoryID) }

// SelectedEventID returns the event of the ticket for the selection (0 = none).
func (data ticketPageData) SelectedEventID() int64 { return idOrZero(data.Ticket.EventID) }

// SelectedAssigneeID returns the assignee of the ticket for the selection (0 = none).
func (data ticketPageData) SelectedAssigneeID() int64 { return idOrZero(data.Ticket.AssigneeUserID) }

// loadTicket loads the ticket from the path; on errors the response is already written.
func (h *Handler) loadTicket(w http.ResponseWriter, r *http.Request) (Ticket, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errTicketNotFound, h.service.GetTicket)
}

// renderTicket shows the orga page of the ticket with the given forms.
func (h *Handler) renderTicket(w http.ResponseWriter, r *http.Request, status int, ticket Ticket, replyForm, noteForm postFormData) {
	timeline, err := h.service.LoadTimeline(r.Context(), ticket.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	choices, err := h.service.LoadStaffChoices(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, status, "management_support_ticket", messages.TextWith("support.ticket_title", ticket.ID), "support",
		ticketPageData{Ticket: ticket, Timeline: timeline, StaffChoices: choices, ReplyForm: replyForm, NoteForm: noteForm, Statuses: Statuses,
			IsAssignedToViewer: ticket.IsAssignedTo(auth.CurrentUserFrom(r.Context()).ID), MustBeReassigned: ticket.mustBeReassigned(choices.Assignees)})
}

// newStaffForms returns the empty reply and note forms of a ticket.
func newStaffForms(ticketID int64) (replyForm, noteForm postFormData) {
	return newPostForm(postFormStaffReply, managementTicketURL(ticketID)+"/replies"),
		newPostForm(postFormInternalNote, managementTicketURL(ticketID)+"/notes")
}

// showTicket (GET /management/support/{id}, support.manage) shows the ticket with all posts,
// internal notes and the history and marks it as read for the viewer.
func (h *Handler) showTicket(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadTicket(w, r)
	if !found {
		return
	}
	if err := h.service.MarkRead(r.Context(), ticket.ID, auth.CurrentUserFrom(r.Context()).ID); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound)) // deleted since it was loaded
		return
	}
	replyForm, noteForm := newStaffForms(ticket.ID)
	h.renderTicket(w, r, http.StatusOK, ticket, replyForm, noteForm)
}

// replyToTicket (POST /management/support/{id}/replies, support.manage) saves a public answer;
// the ticket waits for the member. Success: flash and back to the ticket; errors show
// the form again (HTMX 200 fragment, otherwise the page with 422).
func (h *Handler) replyToTicket(w http.ResponseWriter, r *http.Request) {
	h.saveStaffPost(w, r, PostByStaff, messages.Text("support.reply_sent"))
}

// addInternalNote (POST /management/support/{id}/notes, support.manage) saves an internal note
// (only visible to the orga, status unchanged). Success and errors as with replyToTicket.
func (h *Handler) addInternalNote(w http.ResponseWriter, r *http.Request) {
	h.saveStaffPost(w, r, PostInternalNote, messages.Text("support.note_saved"))
}

// saveStaffPost saves an answer or internal note of the orga.
func (h *Handler) saveStaffPost(w http.ResponseWriter, r *http.Request, kind PostKind, successMessage string) {
	ticket, found := h.loadTicket(w, r)
	if !found {
		return
	}
	replyForm, noteForm := newStaffForms(ticket.ID)
	form := &replyForm
	if kind == PostInternalNote {
		form = &noteForm
	}
	input := readPostForm(r)
	form.Body = input.Body
	if _, err := h.service.AddPost(r.Context(), ticket.ID, auth.CurrentUserFrom(r.Context()).ID, kind, input.Body); err != nil {
		h.answerPostError(w, r, err, *form, func(status int, formWithErrors postFormData) {
			*form = formWithErrors
			h.renderTicket(w, r, status, ticket, replyForm, noteForm)
		})
		return
	}
	web.SetFlash(w, web.KindSuccess, successMessage)
	web.Redirect(w, r, managementTicketURL(ticket.ID))
}

// assigneeMeValue is the value of the button "Mir zuweisen".
const assigneeMeValue = "me"

// assignTicket (POST /management/support/{id}/assignee, support.manage) assigns the ticket:
// field assignee_user_id = ID of an orga member, "me" for the caller or empty to remove
// the assignment. The server checks that the assignee is active and may handle tickets
// (otherwise 422 with message). Success: flash and back to the ticket.
func (h *Handler) assignTicket(w http.ResponseWriter, r *http.Request) {
	// 1. Ticket and chosen assignee
	ticket, found := h.loadTicket(w, r)
	if !found {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	var assigneeUserID *int64
	switch value := r.PostFormValue("assignee_user_id"); value {
	case "":
	case assigneeMeValue:
		assigneeUserID = &currentUser.ID
	default:
		if assigneeUserID = optionalID(value); assigneeUserID == nil {
			h.render.Fail(w, r, errAssigneeNotAllowed)
			return
		}
	}

	// 2. Save
	saved, err := h.service.SetAssignee(r.Context(), ticket.ID, currentUser.ID, assigneeUserID)
	if errors.Is(err, ErrAssigneeNotAllowed) {
		err = errAssigneeNotAllowed
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound))
		return
	}
	message := messages.Text("support.assignment_removed")
	if saved.AssigneeUserID != nil {
		message = messages.TextWith("support.assigned_to", saved.AssigneeNickname)
	}
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, managementTicketURL(ticket.ID))
}

// setTicketStatus (POST /management/support/{id}/status, support.manage) sets the status
// (field status); an unknown status answers 422. Success: flash and back to the ticket.
func (h *Handler) setTicketStatus(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadTicket(w, r)
	if !found {
		return
	}
	_, err := h.service.SetStatus(r.Context(), ticket.ID, auth.CurrentUserFrom(r.Context()).ID, r.PostFormValue("status"))
	if errors.Is(err, ErrUnknownStatus) {
		err = errUnknownStatus
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("support.status_saved"))
	web.Redirect(w, r, managementTicketURL(ticket.ID))
}

// setTicketDetails (POST /management/support/{id}/details, support.manage) changes category
// and event (fields category_id, event_id; empty = none). A vanished category or event
// answers 422. Success: flash and back to the ticket.
func (h *Handler) setTicketDetails(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadTicket(w, r)
	if !found {
		return
	}
	_, err := h.service.SetDetails(r.Context(), ticket.ID, auth.CurrentUserFrom(r.Context()).ID,
		optionalID(r.PostFormValue("category_id")), optionalID(r.PostFormValue("event_id")))
	switch { // before TranslateStoreError, which would report a missing category as a missing ticket
	case errors.Is(err, ErrCategoryNotFound):
		err = errCategoryNotFound
	case errors.Is(err, ErrEventNotFound):
		err = errEventNotFound
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("common.changes_saved"))
	web.Redirect(w, r, managementTicketURL(ticket.ID))
}
