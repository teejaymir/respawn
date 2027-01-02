package site

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"respawn/internal/messages"
	"respawn/web"
)

// TestNormalizeSourceLink checks the link to the source code: an empty field gets its default (the name the one that
// fits the address), spaces are removed, and the limits count characters and still allow the longest value.
func TestNormalizeSourceLink(t *testing.T) {
	otherAddressLabel := messages.Text("site.source_label_other_address")
	longestURL := "https://example.org/" + strings.Repeat("ü", web.MaxWebsiteURLLength-len("https://example.org/"))
	cases := []struct {
		name        string
		input, want SourceLink
	}{
		{"both empty", SourceLink{}, defaultSourceLink},
		{"only spaces", SourceLink{" \t ", "  "}, defaultSourceLink},
		{"only the name", SourceLink{"  Source \t code ", ""}, SourceLink{"Source code", defaultSourceLink.URL}},
		{"only the address", SourceLink{"", " https://git.example.org/fork "}, SourceLink{otherAddressLabel, "https://git.example.org/fork"}},
		{"only the default address", SourceLink{"", " " + defaultSourceLink.URL + " "}, defaultSourceLink},
		{"name of the default for another address", SourceLink{defaultSourceLink.Label, "https://git.example.org/fork"}, SourceLink{defaultSourceLink.Label, "https://git.example.org/fork"}},
		{"name of another address for the default", SourceLink{otherAddressLabel, ""}, SourceLink{otherAddressLabel, defaultSourceLink.URL}},
		{"http with port, path and query", SourceLink{"Fork", "http://192.168.1.10:3000/a?ref=main#readme"}, SourceLink{"Fork", "http://192.168.1.10:3000/a?ref=main#readme"}},
		{"@ in the path is no credential", SourceLink{"Fork", "https://git.example.org/@name/fork"}, SourceLink{"Fork", "https://git.example.org/@name/fork"}},
		{"upper-case scheme, umlauts and emoji", SourceLink{"Quälcode 👩‍💻", "HTTPS://Git.Example.org/x"}, SourceLink{"Quälcode 👩‍💻", "HTTPS://Git.Example.org/x"}},
		{"longest values", SourceLink{strings.Repeat("ü", maxSourceLabelLength), longestURL}, SourceLink{strings.Repeat("ü", maxSourceLabelLength), longestURL}},
	}
	for _, testCase := range cases {
		got, err := NormalizeSourceLink(testCase.input)
		if err != nil || got != testCase.want {
			t.Errorf("%s: %+v, %v; want %+v", testCase.name, got, err, testCase.want)
		}
	}
}

// TestNormalizeSourceLinkRefuses checks which field reports what: length, characters, form of the address.
func TestNormalizeSourceLinkRefuses(t *testing.T) {
	invalidCharacters := messages.Text("common.invalid_characters")
	invalidAddress := messages.Text("common.website_url_invalid")
	withCredentials := messages.Text("site.source_url_with_credentials")
	validURL := "https://git.example.org/fork"
	cases := []struct {
		name  string
		input SourceLink
		want  web.FieldErrors
	}{
		{"long name", SourceLink{strings.Repeat("ü", maxSourceLabelLength+1), validURL}, web.FieldErrors{"label": messages.TextWith("site.source_label_too_long", maxSourceLabelLength)}},
		{"NUL in the name", SourceLink{"a\x00b", validURL}, web.FieldErrors{"label": invalidCharacters}},
		{"invisible name", SourceLink{"\u200b", validURL}, web.FieldErrors{"label": invalidCharacters}},
		{"long address", SourceLink{"", "https://example.org/" + strings.Repeat("a", web.MaxWebsiteURLLength)}, web.FieldErrors{"url": messages.TextWith("site.source_url_too_long", web.MaxWebsiteURLLength)}},
		{"broken UTF-8 in the address", SourceLink{"", "https://example.org/\xff"}, web.FieldErrors{"url": invalidCharacters}},
		{"javascript", SourceLink{"", "javascript:alert(1)"}, web.FieldErrors{"url": invalidAddress}},
		{"data", SourceLink{"", "data:text/html,x"}, web.FieldErrors{"url": invalidAddress}},
		{"no scheme", SourceLink{"", "git.example.org/fork"}, web.FieldErrors{"url": invalidAddress}},
		{"scheme-relative", SourceLink{"", "//git.example.org/fork"}, web.FieldErrors{"url": invalidAddress}},
		{"no host", SourceLink{"", "https://"}, web.FieldErrors{"url": invalidAddress}},
		{"space in the address", SourceLink{"", "https://git.example.org/a b"}, web.FieldErrors{"url": invalidAddress}},
		{"token in the address", SourceLink{"", "https://name:token@git.example.org/fork.git"}, web.FieldErrors{"url": withCredentials}},
		{"user name in the address", SourceLink{"", "https://name@git.example.org/fork"}, web.FieldErrors{"url": withCredentials}},
		{"both fields", SourceLink{"a\x00b", "ftp://git.example.org"}, web.FieldErrors{"label": invalidCharacters, "url": invalidAddress}},
	}
	for _, testCase := range cases {
		_, err := NormalizeSourceLink(testCase.input)
		var fieldErrors web.FieldErrors
		if !errors.As(err, &fieldErrors) || !maps.Equal(fieldErrors, testCase.want) {
			t.Errorf("%s: error = %v (fields %v), want %v", testCase.name, err, slices.Sorted(maps.Keys(fieldErrors)), testCase.want)
		}
	}
}

// TestReadStoredSourceLink checks that a missing or broken stored value falls back to its default without touching
// the other, and that the default name fits the address that applies in the end.
func TestReadStoredSourceLink(t *testing.T) {
	otherAddressLabel := messages.Text("site.source_label_other_address")
	cases := []struct {
		name       string
		label, url string
		want       SourceLink
	}{
		{"nothing stored", "", "", defaultSourceLink},
		{"both stored", "Fork", "https://git.example.org/fork", SourceLink{"Fork", "https://git.example.org/fork"}},
		{"only the name", "Fork", "", SourceLink{"Fork", defaultSourceLink.URL}},
		{"only the address", "", "https://git.example.org/fork", SourceLink{otherAddressLabel, "https://git.example.org/fork"}},
		{"broken address without a name", "", "javascript:alert(1)", defaultSourceLink},
		{"broken address", "Fork", "javascript:alert(1)", SourceLink{"Fork", defaultSourceLink.URL}},
		{"address with a token", "Fork", "https://name:token@git.example.org/fork", SourceLink{"Fork", defaultSourceLink.URL}},
		{"broken name", strings.Repeat("x", maxSourceLabelLength+1), "https://git.example.org/fork", SourceLink{otherAddressLabel, "https://git.example.org/fork"}},
	}
	for _, testCase := range cases {
		if got := readStoredSourceLink(map[string]string{keySourceLabel: testCase.label, keySourceURL: testCase.url}); got != testCase.want {
			t.Errorf("%s: %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}
