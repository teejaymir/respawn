package web

// Tests for the answer to invalid forms and for the state a form carries.

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"respawn/web/templates"
)

// TestInvalidForm checks both answers: HTMX gets the fragment with 200, a plain request the page with 422.
func TestInvalidForm(t *testing.T) {
	renderer := newTestRenderer(t, nil, false)
	for _, test := range []struct {
		name       string
		isHTMX     bool
		wantStatus int
		wantBody   string
	}{
		{"HTMX", true, http.StatusOK, `name="form_version" value="17"`},
		{"plain", false, http.StatusUnprocessableEntity, "whole page"},
	} {
		request := httptest.NewRequest(http.MethodPost, "/", nil)
		if test.isHTMX {
			request.Header.Set("HX-Request", "true")
		}
		recorder := httptest.NewRecorder()
		renderer.InvalidForm(recorder, request, "form_version", "17", func(status int) {
			recorder.WriteHeader(status)
			_, _ = recorder.WriteString("whole page")
		})
		if recorder.Code != test.wantStatus || !strings.Contains(recorder.Body.String(), test.wantBody) {
			t.Errorf("%s: %d %q, want %d with %q", test.name, recorder.Code, recorder.Body, test.wantStatus, test.wantBody)
		}
	}
}

// TestFormVersionRoundTrip checks that updated_at comes back exactly, to the microsecond and whatever
// the time zone – otherwise no form could ever be saved.
func TestFormVersionRoundTrip(t *testing.T) {
	for _, updatedAt := range []time.Time{
		time.Date(2026, 12, 19, 18, 0, 0, 123_456_000, time.UTC),
		time.Date(2026, 12, 19, 18, 0, 0, 1_000, time.FixedZone("CET", 3600)),
		time.Date(2026, 12, 19, 18, 0, 0, 999_999_000, time.UTC),
	} {
		if got := ParseFormVersion(FormatFormVersion(updatedAt)); !got.Equal(updatedAt) {
			t.Errorf("%v came back as %v", updatedAt, got)
		}
	}
}

// TestParseFormVersionRejectsImpossibleValues checks that everything no form contains gives the zero
// time, and that the zero time is never shown as a number.
func TestParseFormVersionRejectsImpossibleValues(t *testing.T) {
	for _, value := range []string{"", " ", "abc", "1.5", "0", "-1", "-300000000000000000", "-9223372036854775808",
		"9223372036854775807", "99999999999999999999", `"><script>`} {
		if got := ParseFormVersion(value); !got.IsZero() {
			t.Errorf("ParseFormVersion(%q) = %v, want the zero time", value, got)
		}
	}
	if got := FormatFormVersion(time.Time{}); got != "" {
		t.Errorf("FormatFormVersion(zero time) = %q, want empty", got)
	}
}

// TestReadFormVersion checks that the state comes from the form and not from the address.
func TestReadFormVersion(t *testing.T) {
	form := url.Values{"form_version": {"1766167200123456"}}
	request := httptest.NewRequest(http.MethodPost, "/?form_version=1", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if got := ReadFormVersion(request); got.UnixMicro() != 1766167200123456 {
		t.Errorf("ReadFormVersion() = %v", got)
	}
	if got := ReadFormVersion(httptest.NewRequest(http.MethodPost, "/?form_version=1", nil)); !got.IsZero() {
		t.Errorf("without the field: %v, want the zero time", got)
	}
}

// TestFormsWithVersionAreNotRefilled checks that every form carrying form_version switches off
// autocomplete. Firefox otherwise puts the typed text back into the fields when the page is reloaded
// after the 409, next to the fresh state from the server – and the next click on save overwrites what
// somebody else saved.
//
// A form sent by HTMX also locks its button: unlockSentForms in app.js finds sent forms only by the mark htmx
// leaves on what hx-disabled-elt names. Without it, "back" brings back the form with the old state, and saving
// it again is refused although nobody else changed anything; so is the second of two quick clicks.
func TestFormsWithVersionAreNotRefilled(t *testing.T) {
	formTag := regexp.MustCompile(`(?s)<form\b[^>]*>`)
	lockWhileSending := regexp.MustCompile(`\shx-disabled-elt="find button\[type=submit\]"`)
	formCount := 0
	err := fs.WalkDir(templates.Files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		content, err := fs.ReadFile(templates.Files, path)
		if err != nil {
			return err
		}
		markup := string(content)
		for _, position := range regexp.MustCompile(`{{template "form_version"`).FindAllStringIndex(markup, -1) {
			formCount++
			tags := formTag.FindAllString(markup[:position[0]], -1)
			if len(tags) == 0 {
				t.Errorf("%s: form_version outside a form", path)
				continue
			}
			form := tags[len(tags)-1]
			if !strings.Contains(form, ` autocomplete="off"`) {
				t.Errorf("%s: the form around form_version needs autocomplete=\"off\": %s", path, form)
			}
			if strings.Contains(form, ` hx-post="`) && !lockWhileSending.MatchString(form) {
				t.Errorf("%s: the form around form_version needs hx-disabled-elt=\"find button[type=submit]\": %s", path, form)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if formCount == 0 {
		t.Error("no form with form_version found – does the fragment still have this name?")
	}
}
