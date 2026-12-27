// The check-in desk of the management area (Verwaltung → Check-in, permission events.check_in):
// choosing the event and the full screen list with search and LAN card. The person panel with its
// forms is in admin_check_in_person.go, registering on site, marking the entry fee paid and checking
// in and out in admin_check_in_steps.go, the SQL in store_check_in.go.
//
// The list has no buttons: every action is taken in the person panel, one step at a time, and none
// of them triggers the next one.

package events

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// maxCheckInQueryRunes caps the search of the desk.
const maxCheckInQueryRunes = 100

// CheckInHandler serves the check-in desk.
type CheckInHandler struct {
	service  *Service
	render   *web.Renderer
	guard    auth.Guard
	location *time.Location // time zone of the event and of the times shown
	// otherPermissions are the permissions of the other pages of the management area: whoever has
	// one leaves the desk towards /management, everybody else to the home page.
	otherPermissions []auth.Permission
}

// NewCheckInHandler creates the handler of the check-in desk; location is the time zone of the times shown.
// otherPermissions: see CheckInHandler.
func NewCheckInHandler(service *Service, render *web.Renderer, guard auth.Guard, location *time.Location,
	otherPermissions []auth.Permission) *CheckInHandler {
	return &CheckInHandler{service: service, render: render, guard: guard, location: location, otherPermissions: otherPermissions}
}

// Register registers the routes of the desk; all of them need management.access and
// events.check_in (events.manage is not needed). Every route with an event answers 409 once the
// event is over (Service.LoadDeskEvent).
func (h *CheckInHandler) Register(mux web.Router) {
	requireCheckIn := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.RequireManagement(next, PermCheckIn) }
	mux.HandleFunc("GET /management/check-in", requireCheckIn(h.showCheckInEvents))
	mux.HandleFunc("GET /management/check-in/{id}", requireCheckIn(h.showDesk))
	mux.HandleFunc("GET /management/check-in/{id}/counts", requireCheckIn(h.showCounts))
	mux.HandleFunc("GET /management/check-in/{id}/candidates", requireCheckIn(h.showCandidates))
	mux.HandleFunc("POST /management/check-in/{id}/attendees", requireCheckIn(h.registerAttendee))
	mux.HandleFunc("GET /management/check-in/{id}/attendees/{userID}", requireCheckIn(h.showPerson))
	mux.HandleFunc("POST /management/check-in/{id}/attendees/{userID}/profile", requireCheckIn(h.updateProfile))
	mux.HandleFunc("POST /management/check-in/{id}/attendees/{userID}/internal-note", requireCheckIn(h.updateInternalNote))
	mux.HandleFunc("POST /management/check-in/{id}/attendees/{userID}/checked-in", requireCheckIn(h.checkIn))
	mux.HandleFunc("DELETE /management/check-in/{id}/attendees/{userID}/checked-in", requireCheckIn(h.undoCheckIn))
	mux.HandleFunc("POST /management/check-in/{id}/attendees/{userID}/paid", requireCheckIn(h.markPaid))
}

// ---------- Choosing the event ----------

// checkInEventsData feeds the page management_check_in_events.
type checkInEventsData struct {
	Events []Event // running and upcoming events, the next one first
}

// showCheckInEvents (GET /management/check-in) lists the running and upcoming events, restricted
// ones included (the route requires events.check_in). With exactly one running event it
// redirects to its desk.
func (h *CheckInHandler) showCheckInEvents(w http.ResponseWriter, r *http.Request) {
	choice, err := h.service.LoadDeskChoice(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if choice.RunningEventID != 0 {
		web.Redirect(w, r, checkInURL(choice.RunningEventID))
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_check_in_events", messages.Text("events.check_in_title"),
		"check-in", checkInEventsData{Events: choice.Events})
}

// ---------- The desk ----------

// checkInDesk feeds the page management_check_in.
type checkInDesk struct {
	Event   Event
	Counts  checkInCountsView
	Results checkInResults
	Person  *checkInPersonView // open person panel; nil = none
	ExitURL string             // where "Beenden" leads
}

// checkInResults feeds the fragment check_in_results: one page of the list and, if a search
// found no registration, the accounts that could be registered.
type checkInResults struct {
	Event  Event
	Rows   []checkInRow
	Total  int
	Query  string
	Filter string // one of the presence… values
	web.Pagination
	// Candidates are filled only when the search has no hit at all.
	Candidates []checkInCandidateRow
	// IsUnknownCard: the search looks like a LAN card number and nothing has it.
	IsUnknownCard bool
	// ClosesPerson: a card was scanned that no registration has. An open person panel would
	// look like the owner of that card, so the search response closes it.
	ClosesPerson bool
	cardUserID   int64 // registration whose LAN card was searched; 0 = none
}

// checkInRow is a registration with everything its row and the person panel show. The birth date
// is cleared: the list shows only the age.
type checkInRow struct {
	CheckInAttendee
	ActionURL     string // address of the registration below the desk
	PersonURL     string // ActionURL with search, filter and page of the list: opens the panel
	FilterQuery   template.URL
	AgeAtStart    int
	HasNoAge      bool // birth date missing
	IsUnderage    bool // younger than the minimum age of the event
	MinAge        int
	CheckedInTime string // "18:03", on another day "Fr 13.11., 18:03"; empty = not checked in
}

// checkInCountsView feeds the fragment check_in_counts of the top bar.
type checkInCountsView struct {
	CheckInCounts
	EventID     int64
	IsOutOfBand bool // part of the answer to an action: swapped in by HTMX beside the list
}

// checkInCandidates feeds the fragment check_in_candidates.
type checkInCandidates struct {
	Query string
	Rows  []checkInCandidateRow
}

// checkInCandidateRow is an account that can be registered on site.
type checkInCandidateRow struct {
	Nickname   string
	FirstName  string
	LastName   string
	IsUnderage bool
	MinAge     int
	PersonURL  string // opens the person panel with "Anmelden"
}

// loadDeskEvent loads the event of the path for the desk: 404 if there is none, 409 once it is over
// (Service.LoadDeskEvent). On errors the response is already written.
func (h *CheckInHandler) loadDeskEvent(w http.ResponseWriter, r *http.Request) (Event, bool) {
	return web.LoadByPathID(h.render, w, r, "id", web.ErrEventNotFound, func(ctx context.Context, eventID int64) (Event, error) {
		event, err := h.service.LoadDeskEvent(ctx, eventID)
		return event, deskError(err)
	})
}

// showDesk (GET /management/check-in/{id}?q=…&filter=…&page=…) shows the desk of an event. With
// HTMX only the results (search, filter, paging) – and, when the search is the number of a
// registered person's LAN card, their panel beside them with the next step focused.
func (h *CheckInHandler) showDesk(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadDeskEvent(w, r)
	if !found {
		return
	}
	results, err := h.loadCheckInResults(r, event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	var person *checkInPersonView
	if results.cardUserID != 0 {
		if person, err = h.loadPersonView(r, event, results.cardUserID); err != nil {
			h.render.Fail(w, r, goneError(err))
			return
		}
		person.IsStepFocused = true
	}
	if web.SelectPartial(w, r) {
		h.render.Partial(w, http.StatusOK, "check_in_search_response", checkInResponse{Results: results, Person: person})
		return
	}
	h.renderDesk(w, r, http.StatusOK, event, results, person)
}

// renderDesk renders the whole desk page with the given results and person panel.
func (h *CheckInHandler) renderDesk(w http.ResponseWriter, r *http.Request, status int, event Event,
	results checkInResults, person *checkInPersonView) {
	counts, err := h.loadCheckInCounts(r.Context(), event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	exitURL := "/"
	if auth.CurrentUserFrom(r.Context()).CanAny(h.otherPermissions...) {
		exitURL = "/management"
	}
	desk := checkInDesk{Event: event, Counts: counts, Results: results, Person: person, ExitURL: exitURL}
	h.render.FullScreenManagementPage(w, r, status, "management_check_in",
		messages.TextWith("events.check_in_event_title", event.Name), "check-in", desk)
}

// showCounts (GET /management/check-in/{id}/counts) is the top bar's reload every 30 seconds,
// so that several desks see each other's check-ins (fragment check_in_counts).
//
// Once the event is over, HX-Refresh reloads the open desk: it then shows why it is closed, instead
// of one toast every 30 seconds. htmx follows that header whatever the status is.
func (h *CheckInHandler) showCounts(w http.ResponseWriter, r *http.Request) {
	// An unreadable ID becomes one no event has
	eventID, _ := web.PathID(r, "id")
	event, err := h.service.LoadDeskEvent(r.Context(), eventID)
	if err != nil {
		if errors.Is(err, ErrCheckInEventEnded) {
			w.Header().Set("HX-Refresh", "true")
		}
		h.render.Fail(w, r, deskError(err))
		return
	}
	counts, err := h.loadCheckInCounts(r.Context(), event)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "check_in_counts", counts)
}

// loadCheckInCounts counts the check-ins of the event for the top bar.
func (h *CheckInHandler) loadCheckInCounts(ctx context.Context, event Event) (checkInCountsView, error) {
	counts, err := h.service.CountCheckIns(ctx, event)
	return checkInCountsView{CheckInCounts: counts, EventID: event.ID}, err
}

// ---------- The list ----------

// checkInFilterFrom reads search, presence filter and page from the address (also for the
// actions, which carry them along). Unknown values show everybody.
func checkInFilterFrom(values url.Values) (query, presence string, page int) {
	query = web.TruncateRunes(strings.TrimSpace(values.Get("q")), maxCheckInQueryRunes)
	switch values.Get("filter") {
	case presenceMissing:
		presence = presenceMissing
	case presenceCheckedIn:
		presence = presenceCheckedIn
	default:
		presence = presenceAll
	}
	return query, presence, web.PageNumberFrom(values)
}

// checkInParameters returns search and filter as URL parameters for web.ListURL / web.ListQuery.
func checkInParameters(query, presence string) url.Values {
	return url.Values{"q": {query}, "filter": {presence}}
}

// loadCheckInResults loads one page of the list for the search and filter of the address
// (Service.ListDeskAttendees). A page behind the end shows the last page instead.
func (h *CheckInHandler) loadCheckInResults(r *http.Request, event Event) (checkInResults, error) {
	query, presence, page := checkInFilterFrom(r.URL.Query())
	loaded, err := h.service.ListDeskAttendees(r.Context(), event.ID, query, presence, page)
	if err != nil {
		return checkInResults{}, err
	}

	// 1. The rows, whose addresses keep search, filter and page
	filterQuery := template.URL(web.ListQuery(checkInParameters(query, presence), loaded.Page))
	results := checkInResults{Event: event, Total: loaded.Total, Query: query, Filter: presence, cardUserID: loaded.CardUserID}
	for _, attendee := range loaded.Attendees {
		results.Rows = append(results.Rows, h.newCheckInRow(event, attendee, filterQuery))
	}
	results.Pagination = web.NewPagination(loaded.Page, loaded.Total, checkInPerPage, func(pageNumber int) string {
		return web.ListURL(checkInURL(event.ID), checkInParameters(query, presence), pageNumber)
	})

	// 2. Nobody registered matches: the accounts that could be registered, or the hint "unknown card"
	if loaded.Total == 0 && query != "" {
		results.Candidates = h.newCandidateRows(event, loaded.Candidates, filterQuery)
		results.ClosesPerson = loaded.CardUserID == 0 && looksLikeCardNumber(query)
		results.IsUnknownCard = results.ClosesPerson && len(results.Candidates) == 0
	}
	return results, nil
}

// newCheckInRow builds the row of a registration: age at the start of the event and the time of
// the check-in.
func (h *CheckInHandler) newCheckInRow(event Event, attendee CheckInAttendee, filterQuery template.URL) checkInRow {
	row := checkInRow{
		CheckInAttendee: attendee,
		ActionURL:       personURL(event.ID, attendee.UserID),
		FilterQuery:     filterQuery,
		MinAge:          event.MinAge,
	}
	row.PersonURL = withFilterQuery(row.ActionURL, filterQuery)
	row.AgeAtStart, row.HasNoAge, row.IsUnderage = h.ageAtStart(event, attendee.BirthDate)
	// The list shows the age, not the birth date: templates get only what the viewer may see
	row.BirthDate = time.Time{}
	if attendee.CheckedInAt != nil {
		row.CheckedInTime = h.formatCheckInTime(*attendee.CheckedInAt)
	}
	return row
}

// ageAtStart returns the age on the first day of the event (ageOnDay).
func (h *CheckInHandler) ageAtStart(event Event, birthDate time.Time) (age int, hasNoAge, isUnderage bool) {
	return ageOnDay(birthDate, event.StartsAt.In(h.location), event.MinAge)
}

// formatCheckInTime returns the time of a check-in: only the time for today, with weekday and
// date for another day of a longer event.
func (h *CheckInHandler) formatCheckInTime(checkedInAt time.Time) string {
	if checkedInAt.In(h.location).Format(time.DateOnly) == time.Now().In(h.location).Format(time.DateOnly) {
		return web.FormatTime(checkedInAt, h.location)
	}
	return web.FormatWeekdayTime(checkedInAt, h.location)
}

// cardNumberPattern: what RFID readers type – at least six hexadecimal digits, possibly with
// separators.
var cardNumberPattern = regexp.MustCompile(`^[0-9A-F:-]{6,64}$`)

// looksLikeCardNumber tells a scanned card from a typed name, for the hint "unknown card".
func looksLikeCardNumber(query string) bool {
	cardNumber := auth.NormalizeLANCardID(query)
	return cardNumberPattern.MatchString(cardNumber) && strings.ContainsAny(cardNumber, "0123456789")
}

// ---------- People to register on site ----------

// showCandidates (GET /management/check-in/{id}/candidates?q=…) searches active accounts that
// are not registered for the event (fragment check_in_candidates, HTMX only).
func (h *CheckInHandler) showCandidates(w http.ResponseWriter, r *http.Request) {
	event, found := h.loadDeskEvent(w, r)
	if !found {
		return
	}
	query, _, _ := checkInFilterFrom(r.URL.Query())
	candidates, err := h.service.SearchDeskCandidates(r.Context(), event.ID, query)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.Partial(w, http.StatusOK, "check_in_candidates", checkInCandidates{Query: query, Rows: h.newCandidateRows(event, candidates, "")})
}

// newCandidateRows builds the hits for registering on site. filterQuery keeps the list behind them as it is after
// registering.
func (h *CheckInHandler) newCandidateRows(event Event, candidates []CheckInCandidate, filterQuery template.URL) []checkInCandidateRow {
	rows := make([]checkInCandidateRow, len(candidates))
	for i, candidate := range candidates {
		rows[i] = checkInCandidateRow{Nickname: candidate.Nickname, FirstName: candidate.FirstName,
			LastName: candidate.LastName, MinAge: event.MinAge,
			PersonURL: withFilterQuery(personURL(event.ID, candidate.ID), filterQuery)}
		_, _, rows[i].IsUnderage = h.ageAtStart(event, candidate.BirthDate)
	}
	return rows
}

// ---------- Addresses ----------

// checkInURL is the address of the desk of an event.
func checkInURL(eventID int64) string { return fmt.Sprintf("/management/check-in/%d", eventID) }

// personURL is the address of an account at the desk of an event, registered or not.
func personURL(eventID, userID int64) string {
	return fmt.Sprintf("%s/attendees/%d", checkInURL(eventID), userID)
}

// deskPathIDs reads event and person of the path. An unreadable ID becomes one that no event or account has, so the
// service answers in its own order, as if they were gone: first the event (404, or 409 once it is over), then the
// registration (404).
func deskPathIDs(r *http.Request) (eventID, userID int64) {
	eventID, _ = web.PathID(r, "id")
	userID, _ = web.PathID(r, "userID")
	return eventID, userID
}

// withFilterQuery adds search, filter and page of the list to an address of the desk, so that the
// answer to an action there shows the list as it was.
func withFilterQuery(address string, filterQuery template.URL) string {
	if filterQuery == "" {
		return address
	}
	return address + "?" + string(filterQuery)
}
