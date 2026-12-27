// Tests for the HTMX helpers, flash and toast messages and paging.

package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestIsPartial checks that only HTMX requests get a fragment and that a history restore
// (browser back after the cache was evicted) gets the whole page.
func TestIsPartial(t *testing.T) {
	tests := []struct {
		name          string
		headers       map[string]string
		wantIsHTMX    bool
		wantIsPartial bool
	}{
		{"plain request", nil, false, false},
		{"htmx", map[string]string{"HX-Request": "true"}, true, true},
		{"history restore", map[string]string{"HX-Request": "true", "HX-History-Restore-Request": "true"}, true, false},
		{"other header value", map[string]string{"HX-Request": "1"}, false, false},
	}
	for _, test := range tests {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		for name, value := range test.headers {
			request.Header.Set(name, value)
		}
		if got := IsHTMX(request); got != test.wantIsHTMX {
			t.Errorf("%s: IsHTMX = %v, want %v", test.name, got, test.wantIsHTMX)
		}
		if got := IsPartial(request); got != test.wantIsPartial {
			t.Errorf("%s: IsPartial = %v, want %v", test.name, got, test.wantIsPartial)
		}
	}
}

// TestSelectPartial checks that both answers of a page-or-fragment route carry
// "Vary: HX-Request" and that only an HTMX request gets the fragment.
func TestSelectPartial(t *testing.T) {
	for _, isHTMX := range []bool{false, true} {
		request := httptest.NewRequest(http.MethodGet, "/admin/news", nil)
		if isHTMX {
			request.Header.Set("HX-Request", "true")
		}
		recorder := httptest.NewRecorder()
		if got := SelectPartial(recorder, request); got != isHTMX {
			t.Errorf("SelectPartial with HTMX %v = %v", isHTMX, got)
		}
		if vary := recorder.Header().Get("Vary"); vary != "HX-Request" {
			t.Errorf("Vary with HTMX %v = %q, want HX-Request", isHTMX, vary)
		}
	}
}

// TestRedirect checks HX-Redirect with 200 for HTMX (HTMX does not follow a 303 for the
// whole page) and a 303 otherwise.
func TestRedirect(t *testing.T) {
	htmxRequest := httptest.NewRequest(http.MethodPost, "/form", nil)
	htmxRequest.Header.Set("HX-Request", "true")
	response := httptest.NewRecorder()
	Redirect(response, htmxRequest, "/admin/news")
	if response.Code != http.StatusOK || response.Header().Get("HX-Redirect") != "/admin/news" || response.Header().Get("Location") != "" {
		t.Errorf("htmx: status %d, HX-Redirect %q, Location %q", response.Code, response.Header().Get("HX-Redirect"), response.Header().Get("Location"))
	}

	response = httptest.NewRecorder()
	Redirect(response, httptest.NewRequest(http.MethodPost, "/form", nil), "/admin/news")
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/admin/news" {
		t.Errorf("plain: status %d, Location %q", response.Code, response.Header().Get("Location"))
	}
}

// TestTrigger checks that several events end up in one HX-Trigger header and that the header
// is pure ASCII (umlauts and emoji as \u escapes, outside the BMP as a surrogate pair), so it
// survives HTTP header encoding.
func TestTrigger(t *testing.T) {
	response := httptest.NewRecorder()
	Trigger(response, "refresh", true)
	Toast(response, KindSuccess, "Saved – café 🎉")

	header := response.Header().Get("HX-Trigger")
	for _, character := range header {
		if character >= 0x80 {
			t.Fatalf("HX-Trigger contains non-ASCII %q: %s", character, header)
		}
	}
	if !strings.Contains(header, `caf\u00e9`) || !strings.Contains(header, `\ud83c\udf89`) {
		t.Errorf("escapes missing: %s", header)
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal([]byte(header), &events); err != nil {
		t.Fatalf("HX-Trigger is no JSON: %v", err)
	}
	var toast map[string]string
	if err := json.Unmarshal(events["toast"], &toast); err != nil {
		t.Fatal(err)
	}
	if string(events["refresh"]) != "true" || toast["kind"] != KindSuccess || toast["message"] != "Saved – café 🎉" {
		t.Errorf("events after decoding: %v, toast %v", events, toast)
	}
}

// TestFlash checks the round trip through the cookie, that reading deletes it, that unknown
// kinds become info and that a manipulated cookie yields nothing.
func TestFlash(t *testing.T) {
	// readFlash sends a request with the given cookie value and returns the message plus the
	// cookie popFlash sets in the response.
	readFlash := func(cookieValue string) (*Flash, *http.Cookie) {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.AddCookie(&http.Cookie{Name: flashCookieName, Value: cookieValue})
		response := httptest.NewRecorder()
		flash := popFlash(response, request)
		cookies := response.Result().Cookies()
		if len(cookies) != 1 {
			return flash, nil
		}
		return flash, cookies[0]
	}
	encode := func(text string) string { return base64.RawURLEncoding.EncodeToString([]byte(text)) }

	// 1. Round trip: SetFlash → cookie → popFlash
	response := httptest.NewRecorder()
	SetFlash(response, KindError, "Something went wrong")
	setCookie := response.Result().Cookies()[0]
	if !setCookie.HttpOnly || setCookie.SameSite != http.SameSiteLaxMode || setCookie.MaxAge <= 0 {
		t.Errorf("flash cookie attributes: %+v", setCookie)
	}
	flash, deletion := readFlash(setCookie.Value)
	if flash == nil || flash.Kind != KindError || flash.Message != "Something went wrong" {
		t.Errorf("round trip: %+v", flash)
	}
	if deletion == nil || deletion.MaxAge >= 0 {
		t.Errorf("cookie not deleted after reading: %+v", deletion)
	}

	// 2. Unknown kind (would become a CSS class): info
	if flash, _ := readFlash(encode("evil\" onclick=\"x\nHello")); flash == nil || flash.Kind != KindInfo || flash.Message != "Hello" {
		t.Errorf("unknown kind: %+v", flash)
	}

	// 3. Manipulated or empty values: no message, but the cookie is still deleted
	for _, cookieValue := range []string{"%%%not-base64", encode("success"), encode("success\n")} {
		flash, deletion := readFlash(cookieValue)
		if flash != nil {
			t.Errorf("cookie %q: got %+v, want nil", cookieValue, flash)
		}
		if deletion == nil || deletion.MaxAge >= 0 {
			t.Errorf("cookie %q not deleted", cookieValue)
		}
	}

	// 4. No cookie: nothing, and no deletion header
	response = httptest.NewRecorder()
	if flash := popFlash(response, httptest.NewRequest(http.MethodGet, "/", nil)); flash != nil || len(response.Result().Cookies()) != 0 {
		t.Errorf("without cookie: %+v, cookies %v", flash, response.Result().Cookies())
	}
}

// TestNewPagination checks page count and links at the edges.
func TestNewPagination(t *testing.T) {
	pageURL := func(page int) string { return "/list?page=" + strconv.Itoa(page) }
	tests := []struct {
		name                   string
		page, total, perPage   int
		wantPages              int
		wantPrevious, wantNext string
	}{
		{"empty list", 1, 0, 25, 1, "", ""},
		{"exactly one page", 1, 25, 25, 1, "", ""},
		{"first of two", 1, 26, 25, 2, "", "/list?page=2"},
		{"last of two", 2, 26, 25, 2, "/list?page=1", ""},
		{"middle", 2, 75, 25, 3, "/list?page=1", "/list?page=3"},
		{"beyond the end", 9, 30, 25, 2, "/list?page=8", ""},
	}
	for _, test := range tests {
		pagination := NewPagination(test.page, test.total, test.perPage, pageURL)
		if pagination.Pages != test.wantPages || pagination.PreviousURL != test.wantPrevious || pagination.NextURL != test.wantNext {
			t.Errorf("%s: got %+v, want %d pages, previous %q, next %q", test.name, pagination,
				test.wantPages, test.wantPrevious, test.wantNext)
		}
	}
	if offset := Offset(3, 25); offset != 50 {
		t.Errorf("Offset(3, 25) = %d, want 50", offset)
	}
}
