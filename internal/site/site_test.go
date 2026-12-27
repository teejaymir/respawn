package site

import (
	"strings"
	"testing"

	"respawn/web"
)

// TestNormalizePublicURL checks the public address: allowed forms are normalized (spaces and
// trailing slashes removed), everything else is refused with a message.
func TestNormalizePublicURL(t *testing.T) {
	validCases := map[string]string{
		"":                                   "",
		"   ":                                "",
		"https://lan.example.org":            "https://lan.example.org",
		" https://lan.example.org/ ":         "https://lan.example.org",
		"https://lan.example.org//":          "https://lan.example.org",
		"http://192.168.1.10:8080":           "http://192.168.1.10:8080",
		"https://lan.example.org/respawn/":   "https://lan.example.org/respawn",
		"https://lan.example.org/a-b/c_d.e~": "https://lan.example.org/a-b/c_d.e~",
		"http://[::1]:8080":                  "http://[::1]:8080",
		"HTTPS://Lan.Example.org":            "HTTPS://Lan.Example.org",
	}
	for input, want := range validCases {
		got, err := NormalizePublicURL(input)
		if err != nil || got != want {
			t.Errorf("NormalizePublicURL(%q) = %q, %v; want %q", input, got, err, want)
		}
	}

	invalidCases := []string{
		"lan.example.org",
		"ftp://lan.example.org",
		"javascript:alert(1)",
		"https://",
		"https:lan.example.org",
		"https://lan.example.org?a=b",
		"https://lan.example.org/?",
		"https://lan.example.org#top",
		"https://admin:pw@lan.example.org",
		"https://lan.example.org:",
		"https://lan.example.org:port",
		"https://lan.example.org foo",
		"https://lan.example.org/a b",
		"https://lan.example.org/%2e%2e",
		`https://lan.example.org\evil.org`,
		"https://lan.example.org//evil.org/x",
		"https://lan.example.org/\"><script>",
		"https://" + strings.Repeat("a", maxPublicURLLength) + ".org",
	}
	for _, input := range invalidCases {
		if got, err := NormalizePublicURL(input); err == nil {
			t.Errorf("NormalizePublicURL(%q) = %q, want an error", input, got)
		}
	}
}

// TestNormalizeSiteTitle checks the page title: spaces are collapsed, the length
// counts characters, and an empty or too long title is refused with a message.
func TestNormalizeSiteTitle(t *testing.T) {
	cases := []struct {
		title   string
		want    string
		isValid bool
	}{
		{"  Respawn   LAN  ", "Respawn LAN", true},
		{strings.Repeat("ü", maxSiteTitleLength), strings.Repeat("ü", maxSiteTitleLength), true},
		{strings.Repeat("x", maxSiteTitleLength+1), "", false},
		{"   \t ", "", false},
		{"", "", false},
	}
	for _, testCase := range cases {
		got, err := NormalizeSiteTitle(testCase.title)
		if (err == nil) != testCase.isValid || got != testCase.want {
			t.Errorf("NormalizeSiteTitle(%q) = %q, %v; want %q, valid %v", testCase.title, got, err, testCase.want, testCase.isValid)
		}
	}
}

// TestNewSettingValues checks the defaults for missing and invalid stored values.
func TestNewSettingValues(t *testing.T) {
	values := newSettingValues(map[string]string{keyFormatDate: "unknown"})
	want := settingValues{siteTitle: DefaultSiteTitle, banner: Banner{AltText: defaultBannerAltText}, formats: web.DefaultFormats(),
		sourceLink: defaultSourceLink}
	if values != want {
		t.Errorf("defaults = %+v, want %+v", values, want)
	}
	values = newSettingValues(map[string]string{keySiteTitle: "LAN", keyBannerMediaID: "image", keyBannerAltText: "Hall"})
	if values.siteTitle != "LAN" || values.banner != (Banner{MediaID: "image", AltText: "Hall"}) {
		t.Errorf("stored values = %+v", values)
	}
}
