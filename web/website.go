package web

// ---------- Website addresses ----------
//
// An address a user types for a sponsor or a location appears as a link on public pages, so it is
// checked in one place: a scheme other than http(s) (javascript:, data:, ftp: …) would turn the link
// into something that runs or downloads.

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

// MaxWebsiteURLLength is the longest website address in characters; the database columns that hold
// one (sponsors.website_url, locations.website_url) have the same CHECK, and so do the input
// fields (maxlength).
const MaxWebsiteURLLength = 500

// IsValidWebsiteURL reports whether the address begins with http:// or https://, has a host, holds
// no whitespace and is at most MaxWebsiteURLLength characters long. An empty address is not valid
// here: callers that treat the field as optional check for empty first.
func IsValidWebsiteURL(websiteURL string) bool {
	if utf8.RuneCountInString(websiteURL) > MaxWebsiteURLLength || strings.ContainsAny(websiteURL, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(websiteURL)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}
