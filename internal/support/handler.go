// HTTP: the support pages of the members (/support …) and the shared parts of all
// handlers (routes, form of a post, loading helpers). The orga pages are in admin.go,
// the category management in categories.go.
//
// Every member route loads the ticket with the member's ID (Service.GetOwnTicket,
// author_user_id in the SQL) – a foreign ticket answers 404 like a missing one – and only
// ever loads public posts, never internal notes.

package support

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/messages"
	"respawn/web"
)

// ticketsPerPage: this many tickets per page in the lists.
const ticketsPerPage = 25

// ownTicketListURL is the list "Meine Tickets".
const ownTicketListURL = "/support"

// errTicketNotFound answers 404 for a ticket that does not exist or that the viewer may not open.
var errTicketNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("support.ticket_not_found")}

// Handler serves the member pages, the orga pages and the category management.
type Handler struct {
	service *Service
	render  *web.Renderer
	guard   auth.Guard
}

// NewHandler creates the handler.
func NewHandler(service *Service, render *web.Renderer, guard auth.Guard) *Handler {
	return &Handler{service: service, render: render, guard: guard}
}

// Register registers the routes: member pages for every logged-in user (the SQL limits
// them to the member's own tickets), orga pages with management.access + support.manage.
func (h *Handler) Register(mux web.Router) {
	// Members
	mux.HandleFunc("GET /support", h.guard.RequireLogin(h.listOwnTickets))
	mux.HandleFunc("GET /support/new", h.guard.RequireLogin(h.showNewTicketForm))
	mux.HandleFunc("POST /support/new", h.guard.RequireLogin(h.createTicket))
	mux.HandleFunc("GET /support/{id}", h.guard.RequireLogin(h.showOwnTicket))
	mux.HandleFunc("POST /support/{id}/replies", h.guard.RequireLogin(h.replyToOwnTicket))
	mux.HandleFunc("POST /support/{id}/close", h.guard.RequireLogin(h.closeOwnTicket))

	// Orga
	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermManage) }
	mux.HandleFunc("GET /management/support", requireManage(h.listTickets))
	mux.HandleFunc("GET /management/support/{id}", requireManage(h.showTicket))
	mux.HandleFunc("POST /management/support/{id}/replies", requireManage(h.replyToTicket))
	mux.HandleFunc("POST /management/support/{id}/notes", requireManage(h.addInternalNote))
	mux.HandleFunc("POST /management/support/{id}/assignee", requireManage(h.assignTicket))
	mux.HandleFunc("POST /management/support/{id}/status", requireManage(h.setTicketStatus))
	mux.HandleFunc("POST /management/support/{id}/details", requireManage(h.setTicketDetails))
	// Categories under their own address (like /management/sponsor-levels): under
	// /management/support/categories/{id} the POST would collide with /management/support/{id}/replies –
	// both patterns match /management/support/categories/replies, neither is more specific, and
	// ServeMux aborts at startup. "order" is a literal, so it wins over {id} (as with the articles).
	mux.HandleFunc("GET /management/support-categories", requireManage(h.listCategories))
	mux.HandleFunc("POST /management/support-categories", requireManage(h.createCategory))
	mux.HandleFunc("POST /management/support-categories/order", requireManage(h.saveCategoryOrder))
	mux.HandleFunc("POST /management/support-categories/{id}", requireManage(h.updateCategory))
	mux.HandleFunc("POST /management/support-categories/{id}/move", requireManage(h.moveCategory))
	mux.HandleFunc("DELETE /management/support-categories/{id}", requireManage(h.deleteCategory))
}

// ---------- Shared: form of a post ----------

// Kinds of the post form; the template chooses label and button by them.
const (
	postFormMemberReply  = "member-reply"
	postFormStaffReply   = "staff-reply"
	postFormInternalNote = "internal-note"
)

// postFormData feeds the fragment support_post_form (answer or internal note).
type postFormData struct {
	Kind          string // postFormMemberReply, postFormStaffReply, postFormInternalNote
	Action        string // target of the form
	Body          string // text as entered (after an error)
	Errors        map[string]string
	MaxBodyLength int
}

// newPostForm builds an empty post form.
func newPostForm(kind, action string) postFormData {
	return postFormData{Kind: kind, Action: action, Errors: map[string]string{}, MaxBodyLength: maxBodyLength}
}

// readPostForm reads and cleans up the text of a post.
func readPostForm(r *http.Request) PostInput {
	input := PostInput{Body: r.PostFormValue("body")}
	input.Normalize()
	return input
}

// postFieldErrors translates an error of AddPost that belongs into the form: an invalid text or a limit
// that is reached. nil for every other error, also nil.
func postFieldErrors(err error) web.FieldErrors {
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		return fieldErrors
	case errors.Is(err, ErrTooManyPosts):
		return web.FieldErrors{"body": messages.TextWith("support.too_many_posts", maxPostsPerTicket)}
	case errors.Is(err, ErrTooManyOpenTickets):
		return web.FieldErrors{"body": messages.TextWith("support.reopen_limit", maxOpenTicketsPerUser)}
	case errors.Is(err, ErrTooManyRepliesPerHour):
		return web.FieldErrors{"body": messages.TextWith("support.too_many_replies_per_hour", maxMemberRepliesPerHour)}
	}
	return nil
}

// formErrorStatus is the status of a page that shows its form again without HTMX: 429 for the
// limits per account and time, otherwise 422.
func formErrorStatus(err error) int {
	if errors.Is(err, ErrTooManyTicketsPerHour) || errors.Is(err, ErrTooManyTicketsPerDay) || errors.Is(err, ErrTooManyRepliesPerHour) {
		return http.StatusTooManyRequests
	}
	return http.StatusUnprocessableEntity
}

// answerPostError answers an error of AddPost: errors of the form show it again (HTMX: only the
// fragment with 200, otherwise the page through showPage), everything else goes to Fail.
func (h *Handler) answerPostError(w http.ResponseWriter, r *http.Request, err error, form postFormData, showPage func(status int, form postFormData)) {
	form.Errors = postFieldErrors(err)
	if len(form.Errors) == 0 {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound))
		return
	}
	h.render.InvalidForm(w, r, "support_post_form", form, func(int) { showPage(formErrorStatus(err), form) })
}

// ---------- Shared: helpers ----------

// optionalID reads a positive ID from a form field; nil for empty or invalid values.
func optionalID(value string) *int64 {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	return &id
}

// idOrZero returns the ID or 0 for none (comparisons in the templates).
func idOrZero(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

// viewerOf returns the logged-in user as the tickets need it: whose they are and which events it may see.
func viewerOf(r *http.Request) eventaccess.Viewer {
	return eventaccess.ViewerOf(auth.CurrentUserFrom(r.Context()))
}

// ownTicketURL is the page of a ticket for its author.
func ownTicketURL(ticketID int64) string { return fmt.Sprintf("/support/%d", ticketID) }

// managementTicketURL is the page of a ticket for the orga.
func managementTicketURL(ticketID int64) string {
	return fmt.Sprintf("/management/support/%d", ticketID)
}

// ---------- Members: list ----------

// ownTicketListData feeds the page support_index.
type ownTicketListData struct {
	Tickets []Ticket
	web.Pagination
}

// listOwnTickets (GET /support, logged in) shows the member's tickets, the most recently
// active first, with "Neu" for unread answers.
func (h *Handler) listOwnTickets(w http.ResponseWriter, r *http.Request) {
	page := web.PageNumber(r)
	tickets, total, err := h.service.ListOwnTickets(r.Context(), viewerOf(r), ticketsPerPage, web.Offset(page, ticketsPerPage))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := ownTicketListData{Tickets: tickets, Pagination: web.NewPagination(page, total, ticketsPerPage, func(page int) string {
		return web.ListURL(ownTicketListURL, nil, page)
	})}
	h.render.Page(w, r, http.StatusOK, "support_index", web.PageData{Title: messages.Text("support.title"), MenuItem: "support", Data: data})
}

// ---------- Members: new ticket ----------

// ticketFormValues holds the inputs of the form "Neues Ticket" (0 = nothing chosen).
type ticketFormValues struct {
	Subject    string
	Body       string
	CategoryID int64
	EventID    int64
}

// ticketFormData feeds the fragment support_ticket_form.
type ticketFormData struct {
	Values           ticketFormValues
	Categories       []Category    // active categories
	Events           []EventChoice // running, upcoming and recent events
	Errors           map[string]string
	MaxSubjectLength int
	MaxBodyLength    int
}

// newTicketForm loads the choices of the form.
func (h *Handler) newTicketForm(r *http.Request, values ticketFormValues) (ticketFormData, error) {
	choices, err := h.service.LoadTicketChoices(r.Context(), viewerOf(r))
	return ticketFormData{Values: values, Categories: choices.Categories, Events: choices.Events, Errors: map[string]string{},
		MaxSubjectLength: maxSubjectLength, MaxBodyLength: maxBodyLength}, err
}

// readTicketForm reads the form; invalid IDs count as "nothing chosen".
func readTicketForm(r *http.Request) TicketInput {
	input := TicketInput{
		Subject:    r.PostFormValue("subject"),
		Body:       r.PostFormValue("body"),
		CategoryID: optionalID(r.PostFormValue("category_id")),
		EventID:    optionalID(r.PostFormValue("event_id")),
	}
	input.Normalize()
	return input
}

// renderTicketForm shows the page with the form.
func (h *Handler) renderTicketForm(w http.ResponseWriter, r *http.Request, status int, form ticketFormData) {
	h.render.Page(w, r, status, "support_new", web.PageData{Title: messages.Text("support.new_title"), MenuItem: "support", Data: form})
}

// showNewTicketForm (GET /support/new, logged in) shows the empty form.
func (h *Handler) showNewTicketForm(w http.ResponseWriter, r *http.Request) {
	form, err := h.newTicketForm(r, ticketFormValues{})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.renderTicketForm(w, r, http.StatusOK, form)
}

// createTicket (POST /support/new, logged in) saves a new ticket and opens it (flash;
// with HTMX via HX-Redirect). Field errors, an inactive category, an event that cannot
// be chosen and the limit of open tickets show the form again (HTMX 200, otherwise 422;
// the rate limits answer 429).
func (h *Handler) createTicket(w http.ResponseWriter, r *http.Request) {
	// 1. Read and validate input
	input := readTicketForm(r)
	form, err := h.newTicketForm(r, ticketFormValues{Subject: input.Subject, Body: input.Body,
		CategoryID: idOrZero(input.CategoryID), EventID: idOrZero(input.EventID)})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if form.Errors = input.Validate(len(form.Categories) > 0); len(form.Errors) > 0 {
		h.answerTicketFormErrors(w, r, form, http.StatusUnprocessableEntity)
		return
	}

	// 2. Save; references and the limit only show up here
	ticket, err := h.service.CreateTicket(r.Context(), viewerOf(r), input)
	switch {
	case errors.Is(err, ErrCategoryNotFound):
		form.Errors["category_id"] = messages.Text("support.category_not_found")
	case errors.Is(err, ErrEventNotFound):
		form.Errors["event_id"] = messages.Text("support.event_not_available")
	case errors.Is(err, ErrTooManyOpenTickets):
		form.Errors["form"] = messages.TextWith("support.too_many_open_tickets", maxOpenTicketsPerUser)
	case errors.Is(err, ErrTooManyTicketsPerHour):
		form.Errors["form"] = messages.TextWith("support.too_many_tickets_per_hour", maxNewTicketsPerHour)
	case errors.Is(err, ErrTooManyTicketsPerDay):
		form.Errors["form"] = messages.TextWith("support.too_many_tickets_per_day", maxNewTicketsPerDay)
	case err != nil:
		h.render.Fail(w, r, err)
		return
	}
	if len(form.Errors) > 0 {
		h.answerTicketFormErrors(w, r, form, formErrorStatus(err))
		return
	}

	// 3. Open the ticket
	web.SetFlash(w, web.KindSuccess, messages.TextWith("support.ticket_created", ticket.ID))
	web.Redirect(w, r, ownTicketURL(ticket.ID))
}

// answerTicketFormErrors shows the form again with its errors: with HTMX only the fragment (200),
// otherwise the page with status.
func (h *Handler) answerTicketFormErrors(w http.ResponseWriter, r *http.Request, form ticketFormData, status int) {
	h.render.InvalidForm(w, r, "support_ticket_form", form, func(int) { h.renderTicketForm(w, r, status, form) })
}

// ---------- Members: ticket page ----------

// ownTicketPageData feeds the page support_ticket.
type ownTicketPageData struct {
	Ticket    Ticket
	Posts     []Post // public posts only
	ReplyForm postFormData
}

// loadOwnTicket loads the member's ticket from the path; foreign and missing tickets
// answer 404. On errors the response is already written.
func (h *Handler) loadOwnTicket(w http.ResponseWriter, r *http.Request) (Ticket, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errTicketNotFound, func(ctx context.Context, ticketID int64) (Ticket, error) {
		return h.service.GetOwnTicket(ctx, viewerOf(r), ticketID)
	})
}

// renderOwnTicket shows the ticket page with its public posts and the given reply form.
func (h *Handler) renderOwnTicket(w http.ResponseWriter, r *http.Request, status int, ticket Ticket, replyForm postFormData) {
	posts, err := h.service.ListPublicPosts(r.Context(), ticket.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Page(w, r, status, "support_ticket", web.PageData{
		Title: messages.TextWith("support.ticket_title", ticket.ID), MenuItem: "support",
		Data: ownTicketPageData{Ticket: ticket, Posts: posts, ReplyForm: replyForm},
	})
}

// showOwnTicket (GET /support/{id}, only the author) shows the ticket with the public
// posts and the reply form and marks it as read.
func (h *Handler) showOwnTicket(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadOwnTicket(w, r)
	if !found {
		return
	}
	if err := h.service.MarkRead(r.Context(), ticket.ID, ticket.AuthorUserID); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound)) // deleted since it was loaded
		return
	}
	h.renderOwnTicket(w, r, http.StatusOK, ticket, newPostForm(postFormMemberReply, ownTicketURL(ticket.ID)+"/replies"))
}

// replyToOwnTicket (POST /support/{id}/replies, only the author) saves an answer; the
// ticket becomes open again (also a closed one, within the limit of open tickets).
// Success: flash and back to the ticket. Errors show the form again (HTMX 200 fragment,
// otherwise the page with 422, or 429 for the limit per hour).
func (h *Handler) replyToOwnTicket(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadOwnTicket(w, r)
	if !found {
		return
	}
	form := newPostForm(postFormMemberReply, ownTicketURL(ticket.ID)+"/replies")
	input := readPostForm(r)
	form.Body = input.Body
	if _, err := h.service.AddPost(r.Context(), ticket.ID, ticket.AuthorUserID, PostByMember, input.Body); err != nil {
		h.answerPostError(w, r, err, form, func(status int, form postFormData) { h.renderOwnTicket(w, r, status, ticket, form) })
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("support.reply_sent"))
	web.Redirect(w, r, ownTicketURL(ticket.ID))
}

// closeOwnTicket (POST /support/{id}/close, only the author) marks the ticket as done
// and goes back to it (flash).
func (h *Handler) closeOwnTicket(w http.ResponseWriter, r *http.Request) {
	ticket, found := h.loadOwnTicket(w, r)
	if !found {
		return
	}
	if _, err := h.service.CloseOwnTicket(r.Context(), viewerOf(r), ticket.ID); err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTicketNotFound))
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("support.ticket_closed"))
	web.Redirect(w, r, ownTicketURL(ticket.ID))
}
