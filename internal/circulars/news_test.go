// Unit tests of the drafts made from news posts.

package circulars

import (
	"strings"
	"testing"
	"time"
)

func TestInputFromNews(t *testing.T) {
	cases := map[string]string{
		"Einlass ab 16 Uhr":           "Einlass ab 16 Uhr",
		"  Zwei\r\nZeilen\tund  Tab ": "Zwei Zeilen und Tab",
		"Steuer\x01zeichen hier":      "Steuer zeichen hier",
		strings.Repeat("ä", 250):      strings.Repeat("ä", maxSubjectLength),
	}
	for title, want := range cases {
		input := inputFromNews(title, "\n Text \n")
		if input.Subject != want || input.Body != "Text" {
			t.Errorf("inputFromNews(%q) = %q, %q", title, input.Subject, input.Body)
		}
		if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
			t.Errorf("inputFromNews(%q) is invalid: %v", title, fieldErrors)
		}
	}
}

func TestSourceNewsState(t *testing.T) {
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	cases := []struct {
		name                     string
		publishedAt              *time.Time
		isPublished, isScheduled bool
	}{
		{"draft", nil, false, false},
		{"published", &past, true, false},
		{"scheduled", &future, false, true},
	}
	for _, testCase := range cases {
		post := SourceNews{PublishedAt: testCase.publishedAt}
		if post.IsPublished() != testCase.isPublished || post.IsScheduled() != testCase.isScheduled {
			t.Errorf("%s: published %v, scheduled %v", testCase.name, post.IsPublished(), post.IsScheduled())
		}
	}
}
