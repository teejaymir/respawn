package support

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"respawn/internal/messages"
	"respawn/web"
)

// TestStatusAfterPost checks the status rules: an answer of the member opens the ticket
// (also a closed one), a public orga answer sets "waiting", a note changes nothing.
func TestStatusAfterPost(t *testing.T) {
	testCases := []struct {
		currentStatus string
		kind          PostKind
		want          string
	}{
		{StatusOpen, PostByMember, StatusOpen},
		{StatusWaiting, PostByMember, StatusOpen},
		{StatusClosed, PostByMember, StatusOpen},
		{StatusOpen, PostByStaff, StatusWaiting},
		{StatusClosed, PostByStaff, StatusWaiting},
		{StatusOpen, PostInternalNote, StatusOpen},
		{StatusWaiting, PostInternalNote, StatusWaiting},
		{StatusClosed, PostInternalNote, StatusClosed},
	}
	for _, testCase := range testCases {
		if got := statusAfterPost(testCase.currentStatus, testCase.kind); got != testCase.want {
			t.Errorf("statusAfterPost(%q, %d) = %q, want %q", testCase.currentStatus, testCase.kind, got, testCase.want)
		}
	}
}

// TestRequiresOpenTicketCheck checks that only the author reopening a closed ticket counts
// against the limit of open tickets – an orga answer on a closed ticket never does.
func TestRequiresOpenTicketCheck(t *testing.T) {
	testCases := []struct {
		currentStatus string
		kind          PostKind
		want          bool
	}{
		{StatusClosed, PostByMember, true},
		{StatusClosed, PostByStaff, false},
		{StatusClosed, PostInternalNote, false},
		{StatusOpen, PostByMember, false},
		{StatusWaiting, PostByMember, false},
		{StatusWaiting, PostByStaff, false},
	}
	for _, testCase := range testCases {
		if got := requiresOpenTicketCheck(testCase.currentStatus, testCase.kind); got != testCase.want {
			t.Errorf("requiresOpenTicketCheck(%q, %d) = %v, want %v", testCase.currentStatus, testCase.kind, got, testCase.want)
		}
	}
}

// TestMustBeReassigned checks that only a ticket that is not closed and assigned to somebody outside the
// assignees needs a new one.
func TestMustBeReassigned(t *testing.T) {
	assignees := []Assignee{{ID: 1, Nickname: "orga"}, {ID: 2, Nickname: "helper"}}
	orgaID, formerHelperID := int64(1), int64(3)
	testCases := []struct {
		description string
		ticket      Ticket
		assignees   []Assignee
		want        bool
	}{
		{"nobody assigned", Ticket{Status: StatusOpen}, assignees, false},
		{"assignee may handle tickets", Ticket{Status: StatusOpen, AssigneeUserID: &orgaID}, assignees, false},
		{"assignee lost the permission", Ticket{Status: StatusOpen, AssigneeUserID: &formerHelperID}, assignees, true},
		{"waiting for the member", Ticket{Status: StatusWaiting, AssigneeUserID: &formerHelperID}, assignees, true},
		{"closed", Ticket{Status: StatusClosed, AssigneeUserID: &formerHelperID}, assignees, false},
		{"nobody can be assigned", Ticket{Status: StatusOpen, AssigneeUserID: &orgaID}, nil, true},
	}
	for _, testCase := range testCases {
		if got := testCase.ticket.mustBeReassigned(testCase.assignees); got != testCase.want {
			t.Errorf("%s: mustBeReassigned = %v, want %v", testCase.description, got, testCase.want)
		}
	}
}

// TestIsKnownStatus accepts exactly the three statuses.
func TestIsKnownStatus(t *testing.T) {
	for _, status := range Statuses {
		if !IsKnownStatus(status) {
			t.Errorf("IsKnownStatus(%q) = false", status)
		}
	}
	for _, status := range []string{"", "OPEN", "deleted"} {
		if IsKnownStatus(status) {
			t.Errorf("IsKnownStatus(%q) = true", status)
		}
	}
}

// TestTicketInputValidate checks the limits of subject and text and the category rule.
func TestTicketInputValidate(t *testing.T) {
	categoryID := int64(1)
	valid := TicketInput{Subject: "WLAN geht nicht", Body: "Seit heute Morgen.", CategoryID: &categoryID}
	if fieldErrors := valid.Validate(true); len(fieldErrors) > 0 {
		t.Fatalf("valid input reported %v", fieldErrors)
	}
	testCases := []struct {
		name               string
		input              TicketInput
		isCategoryRequired bool
		wantField          string
	}{
		{"subject missing", TicketInput{Body: "x"}, false, "subject"},
		{"subject too short", TicketInput{Subject: "ab", Body: "x"}, false, "subject"},
		{"subject too long", TicketInput{Subject: strings.Repeat("ä", maxSubjectLength+1), Body: "x"}, false, "subject"},
		{"body missing", TicketInput{Subject: "abc"}, false, "body"},
		{"body too long", TicketInput{Subject: "abc", Body: strings.Repeat("ü", maxBodyLength+1)}, false, "body"},
		{"category required", TicketInput{Subject: "abc", Body: "x"}, true, "category_id"},
	}
	for _, testCase := range testCases {
		if fieldErrors := testCase.input.Validate(testCase.isCategoryRequired); fieldErrors[testCase.wantField] == "" {
			t.Errorf("%s: no error for %q in %v", testCase.name, testCase.wantField, fieldErrors)
		}
	}
	// Exactly at the limits (counted in characters, not bytes)
	atLimits := TicketInput{Subject: strings.Repeat("ä", maxSubjectLength), Body: strings.Repeat("ü", maxBodyLength)}
	if fieldErrors := atLimits.Validate(false); len(fieldErrors) > 0 {
		t.Errorf("input at the limits reported %v", fieldErrors)
	}
}

// TestInvalidCharacters checks that every form reports what PostgreSQL refuses, and control characters in
// fields of one line, at the field; line breaks and tabs in a text are fine.
func TestInvalidCharacters(t *testing.T) {
	want := messages.Text("common.invalid_characters")
	for _, invalid := range []string{"Bro\x00ken", "Bro\xffken", "Bro\x1bken"} {
		if got := (TicketInput{Subject: invalid, Body: "Text"}).Validate(false)["subject"]; got != want {
			t.Errorf("subject %q: got %q", invalid, got)
		}
		fieldErrors := CategoryInput{Name: invalid, Description: invalid}.Validate()
		if fieldErrors["name"] != want || fieldErrors["description"] != want {
			t.Errorf("category %q: got %v", invalid, fieldErrors)
		}
	}
	for _, invalid := range []string{"Bro\x00ken", "Bro\xffken"} {
		if got := (TicketInput{Subject: "Subject", Body: invalid}).Validate(false)["body"]; got != want {
			t.Errorf("body %q: got %q", invalid, got)
		}
		if got := (PostInput{Body: invalid}).Validate()["body"]; got != want {
			t.Errorf("post %q: got %q", invalid, got)
		}
	}
	if fieldErrors := (PostInput{Body: "One\n\ttwo"}).Validate(); len(fieldErrors) > 0 {
		t.Errorf("line break and tab reported %v", fieldErrors)
	}
}

// TestTicketInputNormalize joins the subject into one line and unifies line breaks of the text.
func TestTicketInputNormalize(t *testing.T) {
	input := TicketInput{Subject: "  WLAN\r\n  weg  ", Body: "\r\nZeile 1\r\nZeile 2\r\n  "}
	input.Normalize()
	if input.Subject != "WLAN weg" {
		t.Errorf("subject = %q", input.Subject)
	}
	if input.Body != "Zeile 1\nZeile 2" {
		t.Errorf("body = %q", input.Body)
	}
}

// TestCategoryInputValidate checks name and description; the place in the list is not an input.
func TestCategoryInputValidate(t *testing.T) {
	if fieldErrors := (CategoryInput{Name: "Technik"}).Validate(); len(fieldErrors) > 0 {
		t.Fatalf("valid category reported %v", fieldErrors)
	}
	fieldErrors := CategoryInput{Name: "", Description: strings.Repeat("x", maxCategoryDescriptionLength+1)}.Validate()
	for _, field := range []string{"name", "description"} {
		if fieldErrors[field] == "" {
			t.Errorf("no error for %q in %v", field, fieldErrors)
		}
	}
	if len(fieldErrors) != 2 {
		t.Errorf("errors = %v, want only name and description", fieldErrors)
	}
}

// TestTicketNumberInQuery reads "#42" and "42" as ticket number, everything else as none.
func TestTicketNumberInQuery(t *testing.T) {
	testCases := map[string]int64{"#42": 42, "42": 42, " #7 ": 7, "WLAN": 0, "#": 0, "": 0, "#-3": 0}
	for query, want := range testCases {
		if got := ticketNumberInQuery(query); got != want {
			t.Errorf("ticketNumberInQuery(%q) = %d, want %d", query, got, want)
		}
	}
}

// TestBuildTimeline merges posts and history in time order; on equal times the post comes first.
func TestBuildTimeline(t *testing.T) {
	start := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	posts := []Post{{ID: 1, CreatedAt: start}, {ID: 2, CreatedAt: start.Add(2 * time.Minute)}}
	events := []Event{{ID: 10, CreatedAt: start}, {ID: 11, CreatedAt: start.Add(time.Minute)}, {ID: 12, CreatedAt: start.Add(3 * time.Minute)}}
	var order []string
	for _, entry := range buildTimeline(posts, events) {
		if entry.Post != nil {
			order = append(order, "p"+string(rune('0'+entry.Post.ID)))
		} else {
			order = append(order, "e"+string(rune('0'+entry.Event.ID-10)))
		}
	}
	if got, want := strings.Join(order, " "), "p1 e0 e1 p2 e2"; got != want {
		t.Errorf("timeline = %q, want %q", got, want)
	}
}

// TestTicketChangedHook checks the hook for notifications: without a receiver nothing
// happens, an added receiver gets the change.
func TestTicketChangedHook(t *testing.T) {
	service := NewService(nil, nil, slog.New(slog.DiscardHandler))
	service.TicketChanged.Fire(context.Background(), TicketChange{Kind: ChangeCreated}) // no receiver: no panic
	var received []ChangeKind
	service.TicketChanged.Add(func(_ context.Context, change TicketChange) error {
		received = append(received, change.Kind)
		return nil
	})
	service.TicketChanged.Fire(context.Background(), TicketChange{Kind: ChangeAssigned, AssigneeUserID: 7})
	if len(received) != 1 || received[0] != ChangeAssigned {
		t.Errorf("receiver got %v", received)
	}
}

// ---------- Ticket list of the orga ----------

// TestReadTicketListFilter checks how the URL becomes the filter: an unknown tab is
// "Mir zugewiesen", invalid IDs count as "all", "assignee=none" stays "none".
func TestReadTicketListFilter(t *testing.T) {
	testCases := []struct {
		query string
		want  ticketListFilter
	}{
		{"", ticketListFilter{View: ViewMine}},
		{"view=kaputt&category=abc&event=-3&assignee=x", ticketListFilter{View: ViewMine}},
		{"view=closed&category=4&event=7&assignee=none&q=wlan", ticketListFilter{View: ViewClosed, CategoryID: 4, EventID: 7,
			Assignee: assigneeNoneValue, Query: "wlan"}},
		{"view=open&assignee=12", ticketListFilter{View: ViewOpen, Assignee: "12"}},
		{"view=unassigned&assignee=0", ticketListFilter{View: ViewUnassigned}},
	}
	for _, testCase := range testCases {
		request := httptest.NewRequest(http.MethodGet, "/management/support?"+testCase.query, nil)
		if got := readTicketListFilter(request); got != testCase.want {
			t.Errorf("%q: got %+v, want %+v", testCase.query, got, testCase.want)
		}
	}
}

// TestTicketListStoreFilter checks the filter of the store: viewer, page offset and the
// assignee ("none" = AssigneeNone, an ID, empty = all).
func TestTicketListStoreFilter(t *testing.T) {
	filter := ticketListFilter{View: ViewOpen, CategoryID: 4, EventID: 7, Assignee: assigneeNoneValue, Query: "wlan"}
	got := filter.storeFilter(9, 3)
	want := ListFilter{View: ViewOpen, ViewerUserID: 9, CategoryID: 4, EventID: 7, Query: "wlan", AssigneeUserID: AssigneeNone,
		Limit: ticketsPerPage, Offset: 2 * ticketsPerPage}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	filter.Assignee = "12"
	if got := filter.storeFilter(9, 1); got.AssigneeUserID != 12 || got.Offset != 0 {
		t.Errorf("assignee 12, page 1: got %+v", got)
	}
	filter.Assignee = ""
	if got := filter.storeFilter(9, 1); got.AssigneeUserID != 0 {
		t.Errorf("all assignees: got %+v", got)
	}
}

// TestTicketListURL checks the addresses of tabs and pages: "mine" and page 1 leave their
// parameter out, the filters stay when the tab changes, and reading the address back gives
// the same filter (round trip).
func TestTicketListURL(t *testing.T) {
	empty := ticketListFilter{View: ViewMine}
	if got := empty.listURL(ViewMine, 1); got != "/management/support" {
		t.Errorf("empty filter: got %q", got)
	}
	if got := empty.listURL(ViewClosed, 2); got != "/management/support?page=2&view=closed" {
		t.Errorf("closed, page 2: got %q", got)
	}
	filter := ticketListFilter{View: ViewOpen, CategoryID: 4, EventID: 7, Assignee: assigneeNoneValue, Query: "wlan & lan"}
	for _, view := range Views {
		address := filter.listURL(view, 3)
		request := httptest.NewRequest(http.MethodGet, address, nil)
		want := filter
		want.View = view
		if got := readTicketListFilter(request); got != want {
			t.Errorf("%s: %q reads back as %+v, want %+v", view, address, got, want)
		}
		if web.PageNumber(request) != 3 {
			t.Errorf("%s: %q lost the page", view, address)
		}
	}
}

// TestOptionalID checks the optional IDs of forms and filters: only positive integers count.
func TestOptionalID(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "abc", "1.5", "99999999999999999999"} {
		if id := optionalID(value); id != nil {
			t.Errorf("optionalID(%q) = %d, want nil", value, *id)
		}
	}
	if id := optionalID("42"); id == nil || *id != 42 || idOrZero(id) != 42 {
		t.Errorf("optionalID(\"42\") = %v", id)
	}
	if idOrZero(nil) != 0 {
		t.Error("idOrZero(nil) must be 0")
	}
}
