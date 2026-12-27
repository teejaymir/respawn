// HTTP: public event pages and registering/withdrawing; the management is in admin*.go.

package events

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/messages"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/teamplan"
	"respawn/web"
)

// pastEventsShown: how many past events the overview shows below the upcoming ones.
const pastEventsShown = 10

// Handler serves the public event pages and the management.
type Handler struct {
	service *Service
	// Team planning: card in the admin and team section on the event page (routes registered by teamplan)
	teamplanHandler *teamplan.Handler
	// Payments of the entry fee: the card with the payments of an event in the management
	paymentService *payments.Service
	// Seat reservation: the seat map on the event page (routes registered by seats)
	seatHandler *seats.Handler
	render      *web.Renderer
	guard       auth.Guard
	location    *time.Location // time zone for entering start and end
}

// NewHandler creates the handler. teamplanHandler adds the card in the admin and the team section,
// paymentService the card with the payments, seatHandler the seat map on the event page; location is
// the time zone for entering the period.
func NewHandler(service *Service, teamplanHandler *teamplan.Handler, paymentService *payments.Service,
	seatHandler *seats.Handler, render *web.Renderer, guard auth.Guard, location *time.Location) *Handler {
	return &Handler{service: service, teamplanHandler: teamplanHandler,
		paymentService: paymentService, seatHandler: seatHandler, render: render, guard: guard, location: location}
}

// Register registers the routes. Viewing is public, registering and withdrawing
// only require a login, the management routes management.access + events.manage (refunding a PayPal
// payment, or recording a refund made at PayPal, also payments.refund). A restricted event is closed to everybody who may not know of it
// before these routes are reached (the gate in internal/server). The
// team planning routes (/management/events/{id}/team…, /events/{id}/team/…)
// are registered by internal/teamplan itself.
func (h *Handler) Register(mux web.Router) {
	mux.HandleFunc("GET /events", h.showOverview)
	mux.HandleFunc("GET /events/{id}", h.showEvent)
	mux.HandleFunc("POST /events/{id}/attendance", h.guard.RequireLogin(h.attendEvent))
	mux.HandleFunc("DELETE /events/{id}/attendance", h.guard.RequireLogin(h.cancelAttendance))

	requireManage := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermManage) }
	mux.HandleFunc("GET /management/events", requireManage(h.listEvents))
	mux.HandleFunc("GET /management/events/new", requireManage(h.showNewForm))
	// Fixed path – takes precedence over /management/events/{id} since Go 1.22+
	mux.HandleFunc("GET /management/events/seating-plan-options", requireManage(h.showSeatingPlanOptions))
	mux.HandleFunc("POST /management/events", requireManage(h.createEvent))
	mux.HandleFunc("GET /management/events/{id}", requireManage(h.showAdminEvent))
	mux.HandleFunc("GET /management/events/{id}/edit", requireManage(h.showEditForm))
	mux.HandleFunc("POST /management/events/{id}", requireManage(h.updateEvent))
	mux.HandleFunc("DELETE /management/events/{id}", requireManage(h.deleteEvent))
	mux.HandleFunc("GET /management/events/{id}/attendees/candidates", requireManage(h.showAttendeeCandidates))
	mux.HandleFunc("POST /management/events/{id}/attendees", requireManage(h.addAttendee))
	mux.HandleFunc("POST /management/events/{id}/attendees/{userID}/status", requireManage(h.updateAttendeeStatus))
	mux.HandleFunc("DELETE /management/events/{id}/attendees/{userID}", requireManage(h.removeAttendee))
	// Refunding sends money back for good: events.manage alone is not enough
	mux.HandleFunc("POST /management/events/{id}/attendees/{userID}/refund",
		h.guard.RequireManagement(h.refundAttendee, PermManage, payments.PermRefund))
	mux.HandleFunc("GET /management/events/{id}/payments/{paymentID}/paypal-refund",
		h.guard.RequireManagement(h.showPayPalRefund, PermManage, payments.PermRefund))
	mux.HandleFunc("POST /management/events/{id}/payments/{paymentID}/paypal-refund",
		h.guard.RequireManagement(h.recordPayPalRefund, PermManage, payments.PermRefund))
}

// ---------- Public ----------

// overviewData feeds the public overview.
type overviewData struct {
	UpcomingCards []Card // running and upcoming events, the next one first
	PastCards     []Card // the last past events, the most recent first
}

// showOverview (GET /events) shows running and upcoming events, below them the
// last past ones.
func (h *Handler) showOverview(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	upcomingCards, err := h.service.LoadUpcomingCards(r.Context(), currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	pastEvents, err := h.service.ListPast(r.Context(), eventaccess.ViewerOf(currentUser), pastEventsShown)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data := overviewData{UpcomingCards: upcomingCards, PastCards: h.service.NewCards(pastEvents, currentUser)}
	h.render.Page(w, r, http.StatusOK, "event_index", web.PageData{Title: messages.Text("events.title"), MenuItem: "events", Data: data})
}

// loadEvent loads the event from the path for the calling user; on errors
// the response is already written.
func (h *Handler) loadEvent(w http.ResponseWriter, r *http.Request) (Event, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, func(ctx context.Context, eventID int64) (Event, error) {
		return h.service.Get(ctx, eventID, viewerID(auth.CurrentUserFrom(ctx)))
	})
}

// eventShowData feeds the page event_show: the card of the event, the seat map from
// internal/seats (nil without seating plan or seat selection), the card
// "Tournaments" (nil if there are none) and – only for team members when
// team planning exists – the team section from internal/teamplan (otherwise nil).
type eventShowData struct {
	Card Card
	// VisibleRoles of a restricted event, named in the note above the card
	VisibleRoles []VisibleRole
	Seats        *seats.EventSeats
	Tournaments  *eventTournamentsCard
	Team         *teamplan.EventTeam
}

// showEvent (GET /events/{id}) shows a single event with the register/withdraw button,
// below it the seat map (seats.Handler.LoadEventSeats) and the card "Tournaments" if there are any. Team members (status
// orga) also see the team planning if one exists
// (teamplan.Handler.LoadEventTeam), in the shift plan with the tab from ?tab=…;
// for everyone else Team stays nil.
func (h *Handler) showEvent(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadEvent(w, r)
	if !found {
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	team, err := h.teamplanHandler.LoadEventTeam(r.Context(), event.ID, currentUser, r.URL.Query().Get("tab"))
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	eventTournaments, err := h.loadEventTournamentsCard(r.Context(), event, currentUser)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	eventSeats, err := h.seatHandler.LoadEventSeats(r.Context(), event.ID, currentUser)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	data := eventShowData{Card: h.service.NewCards([]Event{event}, currentUser)[0],
		Seats: eventSeats, Tournaments: eventTournaments, Team: team}
	if event.IsRestricted {
		if data.VisibleRoles, err = h.service.ListVisibleRoles(r.Context(), event.ID); err != nil {
			h.render.Fail(w, r, err)
			return
		}
	}
	h.render.Page(w, r, http.StatusOK, "event_show", web.PageData{Title: event.Name, MenuItem: "events", Data: data})
}

// eventTournamentsCard feeds the card "Tournaments" on the event page
// (fragment event_tournaments in partials/tournaments.html). The free
// tokens (budget − spent, can be negative after a budget reduction) are
// only visible to those who may take part (HasTokenBalance).
type eventTournamentsCard struct {
	EventID         int64
	Rows            []tournamentRow
	HasTokenBalance bool
	FreeTokens      int
	MaxTokens       int
}

// loadEventTournamentsCard loads the tournaments of the event for the card on the
// event page; nil if there are none (then no card).
func (h *Handler) loadEventTournamentsCard(ctx context.Context, event Event, currentUser *auth.CurrentUser) (*eventTournamentsCard, error) {
	loaded, err := h.service.LoadTournaments(ctx, event, currentUser)
	if err != nil || len(loaded.Tournaments) == 0 {
		return nil, err
	}
	return &eventTournamentsCard{EventID: event.ID, Rows: h.newTournamentRows(loaded.Tournaments),
		HasTokenBalance: loaded.HasTokenBalance, FreeTokens: loaded.FreeTokens, MaxTokens: loaded.MaxTokens}, nil
}

// attendEvent (POST /events/{id}/attendance, login required) registers the calling
// user for the event (Service.Register). It is rejected with 409 if the
// event is over or the registration has not started yet, and with 403 if
// the user is younger than the minimum age at the start. With HTMX the card
// is replaced; without HTMX it redirects with a flash to the event page.
func (h *Handler) attendEvent(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	event, err := h.service.Register(r.Context(), auth.CurrentUserFrom(r.Context()), eventID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	h.respondWithCard(w, r, event.ID, messages.TextWith("events.attended", event.Name))
}

// cancelAttendance (DELETE /events/{id}/attendance, login required) withdraws the
// calling user from the event (Service.Withdraw). It is rejected with 409 if the event is over,
// the user has already paid or PayPal holds money of a payment – then only via the orga. Response
// as in attendEvent.
func (h *Handler) cancelAttendance(w http.ResponseWriter, r *http.Request) {
	eventID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, web.ErrEventNotFound)
		return
	}
	withdrawal, err := h.service.Withdraw(r.Context(), auth.CurrentUserFrom(r.Context()), eventID)
	switch {
	case errors.Is(err, ErrAttendeePaid):
		err = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.already_paid")}
	case errors.Is(err, ErrAttendeePaymentHeld):
		err = &web.UserError{Status: http.StatusConflict, Message: messages.Text("events.payment_held")}
	}
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	// Someone withdrawn as orga no longer belongs to the team. If there is a
	// team planning, its section (attendance, shift plan) lies outside the
	// swapped card – HTMX would leave it in place. HX-Refresh lets the
	// browser reload the page so that the team section disappears.
	if web.IsHTMX(r) && withdrawal.HasLeftTeamPlan {
		w.Header().Set("HX-Refresh", "true")
	}
	message := messages.TextWith("events.cancelled", withdrawal.EventName)
	if withdrawal.HasLeftTournaments {
		message += tournamentEntriesRemovedNote
	}
	h.respondWithCard(w, r, eventID, message)
}

// respondWithCard answers after registering or withdrawing: without HTMX with a flash and
// redirect to the event page, with HTMX with the reloaded card (the
// counts have changed) and a message.
func (h *Handler) respondWithCard(w http.ResponseWriter, r *http.Request, eventID int64, message string) {
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, message)
		http.Redirect(w, r, web.EventURL(eventID), http.StatusSeeOther)
		return
	}
	currentUser := auth.CurrentUserFrom(r.Context())
	updatedEvent, err := h.service.Get(r.Context(), eventID, currentUser.ID)
	if err != nil {
		h.render.Fail(w, r, goneError(err))
		return
	}
	web.Toast(w, web.KindSuccess, message)
	h.render.Partial(w, http.StatusOK, "event_card", h.service.NewCards([]Event{updatedEvent}, currentUser)[0])
}
