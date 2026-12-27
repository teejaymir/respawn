// Tests for the helpers for requests.

package web

import (
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

// TestPageNumber checks that PageNumber and PageNumberFrom read the same page: missing and
// invalid values give page 1, huge ones are capped, so Offset never overflows.
func TestPageNumber(t *testing.T) {
	testCases := map[string]int{
		"": 1, "abc": 1, "0": 1, "-3": 1, "1": 1, "7": 7, "1000000": maxPageNumber,
		"1000001": maxPageNumber, "9223372036854775807": maxPageNumber, "99999999999999999999": maxPageNumber,
	}
	for value, want := range testCases {
		values := url.Values{"page": {value}}
		request := httptest.NewRequest("GET", "/list?"+values.Encode(), nil)
		if got := PageNumber(request); got != want {
			t.Errorf("PageNumber(%q) = %d, want %d", value, got, want)
		}
		if got := PageNumberFrom(values); got != want {
			t.Errorf("PageNumberFrom(%q) = %d, want %d", value, got, want)
		}
		if offset := Offset(PageNumberFrom(values), 25); offset < 0 {
			t.Errorf("Offset for %q: %d, want not negative", value, offset)
		}
	}
}

// TestListURL checks that ListURL drops empty filter values, adds the page only from page 2
// on and leaves out the "?" when nothing remains.
func TestListURL(t *testing.T) {
	testCases := []struct {
		filter url.Values
		page   int
		want   string
	}{
		{nil, 1, "/admin/news"},
		{url.Values{"q": {""}, "status": {""}}, 1, "/admin/news"},
		{url.Values{"q": {""}}, 2, "/admin/news?page=2"},
		{url.Values{"status": {"draft"}, "q": {"a&b"}}, 3, "/admin/news?page=3&q=a%26b&status=draft"},
	}
	for _, testCase := range testCases {
		if got := ListURL("/admin/news", testCase.filter, testCase.page); got != testCase.want {
			t.Errorf("ListURL(%v, %d) = %q, want %q", testCase.filter, testCase.page, got, testCase.want)
		}
	}
	if got := ListQuery(url.Values{"q": {""}}, 1); got != "" {
		t.Errorf("ListQuery without values = %q, want empty", got)
	}
}

// TestUniqueIDs checks trimming, dropping of invalid values and duplicates, and the upper limit.
func TestUniqueIDs(t *testing.T) {
	tests := []struct {
		name     string
		values   []string
		maxCount int
		want     []int64
	}{
		{"valid values keep their order", []string{"3", "1", "2"}, 10, []int64{3, 1, 2}},
		{"garbage is dropped", []string{"abc", "", "1.5", "7"}, 10, []int64{7}},
		{"negative and zero are dropped", []string{"-1", "0", "4"}, 10, []int64{4}},
		{"duplicates are dropped", []string{"3", "1", "3", "1"}, 10, []int64{3, 1}},
		{"spaces are trimmed", []string{" 2", "7 ", " 9 ", "2"}, 10, []int64{2, 7, 9}},
		{"limit is respected", []string{"1", "2", "3", "4"}, 2, []int64{1, 2}},
		{"nothing given", nil, 10, []int64{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := UniqueIDs(test.values, test.maxCount)
			if got == nil || !slices.Equal(got, test.want) {
				t.Errorf("UniqueIDs = %#v, want %#v", got, test.want)
			}
		})
	}
}
