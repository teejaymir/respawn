package news

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"respawn/internal/messages"
	"respawn/web"
)

func TestValidateLimitsBodyLength(t *testing.T) {
	input := Input{Title: "Turnier", Body: strings.Repeat("ü", maxBodyLength), Status: StatusDraft}
	if fieldErrors := input.Validate(); len(fieldErrors) != 0 {
		t.Errorf("text at the limit (counted in characters) should be valid: %v", fieldErrors)
	}
	input.Body += "x"
	if fieldErrors := input.Validate(); fieldErrors["body"] == "" {
		t.Error("text over the limit should be rejected")
	}
	input.Body = strings.Repeat(">", 101) // beyond the limits of internal/markdown
	if fieldErrors := input.Validate(); fieldErrors["body"] != messages.Text("common.text_too_complex") {
		t.Errorf("too complex text: %v", fieldErrors)
	}
	input.Body = ""
	if fieldErrors := input.Validate(); fieldErrors["body"] == "" {
		t.Error("empty text should be rejected")
	}
}

// TestNormalizeAndValidateCharacters checks that line breaks and tabs of a title become spaces, that
// what the database refuses is reported at the field and that the text keeps its line breaks.
func TestNormalizeAndValidateCharacters(t *testing.T) {
	invalid := messages.Text("common.invalid_characters")
	for _, test := range []struct{ name, title, body, wantTitle, titleError, bodyError string }{
		{"line breaks and tabs", " Erste\r\nzweite\tdritte ", "a\r\n\tb", "Erste zweite dritte", "", ""},
		{"NUL", "a\x00b", "a\x00b", "a\x00b", invalid, invalid},
		{"broken UTF-8", "a\xffb", "a\xc3", "a\xffb", invalid, invalid},
		{"escape character", "a\x1bb", "a\x1bb", "a\x1bb", invalid, ""},
	} {
		input := Input{Title: test.title, Body: test.body, Status: StatusDraft}
		input.Normalize()
		if input.Title != test.wantTitle || input.Body != test.body {
			t.Errorf("%s: normalized to %q and %q", test.name, input.Title, input.Body)
		}
		if fieldErrors := input.Validate(); fieldErrors["title"] != test.titleError || fieldErrors["body"] != test.bodyError {
			t.Errorf("%s: %v", test.name, fieldErrors)
		}
	}
}

// TestPostStatus checks that the status follows from the publication time:
// none = draft, future = scheduled, now or past = published.
func TestPostStatus(t *testing.T) {
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	cases := []struct {
		name        string
		publishedAt *time.Time
		want        string
	}{
		{"draft", nil, StatusDraft},
		{"scheduled", &future, StatusScheduled},
		{"published", &past, StatusPublished},
	}
	for _, testCase := range cases {
		post := Post{PublishedAt: testCase.publishedAt}
		if got := post.Status(); got != testCase.want {
			t.Errorf("%s: Status() = %q, want %q", testCase.name, got, testCase.want)
		}
		if post.IsPublished() != (testCase.want == StatusPublished) || post.IsScheduled() != (testCase.want == StatusScheduled) {
			t.Errorf("%s: IsPublished/IsScheduled do not match the status", testCase.name)
		}
	}
}

// TestValidateScheduledNeedsFutureTime checks that a scheduled post needs a
// time and that it lies in the future; other statuses ignore the time.
func TestValidateScheduledNeedsFutureTime(t *testing.T) {
	past, future := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	cases := []struct {
		name      string
		status    string
		publishAt *time.Time
		wantError string // expected message for publish_at; empty = none
	}{
		{"scheduled without time", StatusScheduled, nil, messages.Text("news.publish_at_required")},
		{"scheduled in the past", StatusScheduled, &past, messages.Text("news.publish_at_in_past")},
		{"scheduled in the future", StatusScheduled, &future, ""},
		{"draft ignores the time", StatusDraft, &past, ""},
		{"published ignores the time", StatusPublished, nil, ""},
	}
	for _, testCase := range cases {
		input := Input{Title: "Turnier", Body: "Text", Status: testCase.status, PublishAt: testCase.publishAt}
		if got := input.Validate()["publish_at"]; got != testCase.wantError {
			t.Errorf("%s: publish_at error = %q, want %q", testCase.name, got, testCase.wantError)
		}
	}
}

// TestDescribeSaveResult checks the message after saving for every change of
// the status – the texts users see as toast or flash.
func TestDescribeSaveResult(t *testing.T) {
	handler := &Handler{location: time.UTC}
	past := time.Now().Add(-time.Minute)
	future := time.Date(2099, 11, 13, 18, 0, 0, 0, time.UTC)
	draft, published, scheduled := Post{}, Post{PublishedAt: &past}, Post{PublishedAt: &future}
	scheduledMessage := messages.TextWith("news.scheduled", web.FormatDateTime(future, time.UTC))
	cases := []struct {
		name           string
		post           Post
		previousStatus string // empty = new post
		want           string
	}{
		{"new draft", draft, "", messages.Text("news.draft_saved")},
		{"draft stays draft", draft, StatusDraft, messages.Text("common.changes_saved")},
		{"published becomes draft", draft, StatusPublished, messages.Text("news.unpublished")},
		{"scheduled becomes draft", draft, StatusScheduled, messages.Text("news.schedule_cancelled")},
		{"new and published", published, "", messages.Text("news.published")},
		{"draft gets published", published, StatusDraft, messages.Text("news.published")},
		{"scheduled gets published", published, StatusScheduled, messages.Text("news.published")},
		{"published stays published", published, StatusPublished, messages.Text("common.changes_saved")},
		{"new and scheduled", scheduled, "", scheduledMessage},
		{"published becomes scheduled", scheduled, StatusPublished, scheduledMessage},
		{"scheduled stays scheduled", scheduled, StatusScheduled, scheduledMessage},
	}
	for _, testCase := range cases {
		if got := handler.describeSaveResult(testCase.post, testCase.previousStatus); got != testCase.want {
			t.Errorf("%s: describeSaveResult() = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestNewsFormNotificationSwitch checks that the editor form reads the notification switch and that
// inputFromPost carries it over (restoring a version must not change it).
func TestNewsFormNotificationSwitch(t *testing.T) {
	handler := &Handler{location: time.UTC}
	for _, test := range []struct {
		value string
		want  bool
	}{{"on", true}, {"", false}, {"yes", false}} {
		form := url.Values{"title": {"T"}, "body": {"B"}, "status": {"draft"}}
		if test.value != "" {
			form.Set("notifies_on_publish", test.value)
		}
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		input, _ := handler.readNewsForm(request)
		if input.NotifiesOnPublish != test.want {
			t.Errorf("value %q: NotifiesOnPublish = %v, want %v", test.value, input.NotifiesOnPublish, test.want)
		}
	}
	for _, want := range []bool{true, false} {
		if got := inputFromPost(Post{NotifiesOnPublish: want}).NotifiesOnPublish; got != want {
			t.Errorf("inputFromPost: %v, want %v", got, want)
		}
	}
}
