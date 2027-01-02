// The link to the source code in the footer. Section 13 of the AGPL demands that whoever uses a changed
// Respawn over the network can get the source of that version, so the operator can change name and address.

package site

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"respawn/internal/buildinfo"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// Keys in site_settings.
const (
	keySourceLabel = "source.label"
	keySourceURL   = "source.url"
)

// maxSourceLabelLength limits the name of the link in characters (it stands in the footer of every page).
const maxSourceLabelLength = 60

// SourceLink is the link to the source code in the footer.
type SourceLink struct {
	Label string
	URL   string
}

// defaultSourceLink is the link as long as nothing else is set: the published source of Respawn.
var defaultSourceLink = SourceLink{Label: messages.Text("site.source_label_default"), URL: buildinfo.SourceURL}

// defaultSourceLabel returns the name of the link to this address as long as no other is set. The default name says
// where the published source of Respawn is, so it would be wrong for any other address.
func defaultSourceLabel(address string) string {
	if address == defaultSourceLink.URL {
		return defaultSourceLink.Label
	}
	return messages.Text("site.source_label_other_address")
}

// NormalizeSourceLink removes superfluous spaces and puts the default in place of an empty field: the link can be
// changed, but not switched off. The default name depends on the address (defaultSourceLabel). Invalid input is
// reported per field (web.FieldErrors with label and url).
func NormalizeSourceLink(link SourceLink) (SourceLink, error) {
	link.Label = strings.Join(strings.Fields(link.Label), " ")
	link.URL = strings.TrimSpace(link.URL)
	if link.URL == "" {
		link.URL = defaultSourceLink.URL
	}
	if link.Label == "" { // after the address, the name has to fit it
		link.Label = defaultSourceLabel(link.URL)
	}

	fieldErrors := web.FieldErrors{}
	switch {
	case utf8.RuneCountInString(link.Label) > maxSourceLabelLength:
		fieldErrors["label"] = messages.TextWith("site.source_label_too_long", maxSourceLabelLength)
	case !textcheck.IsName(link.Label): // a name of invisible characters would hide the link
		fieldErrors["label"] = messages.Text("common.invalid_characters")
	}
	switch {
	case utf8.RuneCountInString(link.URL) > web.MaxWebsiteURLLength:
		fieldErrors["url"] = messages.TextWith("site.source_url_too_long", web.MaxWebsiteURLLength)
	case !textcheck.IsLine(link.URL): // url.Parse accepts broken UTF-8
		fieldErrors["url"] = messages.Text("common.invalid_characters")
	case !web.IsValidWebsiteURL(link.URL):
		fieldErrors["url"] = messages.Text("common.website_url_invalid")
	case containsCredentials(link.URL): // e.g. copied from "git remote -v": everybody could read the token in the footer
		fieldErrors["url"] = messages.Text("site.source_url_with_credentials")
	}
	if len(fieldErrors) > 0 {
		return link, fieldErrors
	}
	return link, nil
}

// containsCredentials reports whether the address names a user or a password (https://name:token@host/…).
func containsCredentials(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && parsed.User != nil
}

// readStoredSourceLink returns the link from the stored settings. A value that is missing or not valid (someone
// wrote it into the database by hand) becomes the default.
func readStoredSourceLink(storedValues map[string]string) SourceLink {
	label, address := storedValues[keySourceLabel], storedValues[keySourceURL]
	if _, err := NormalizeSourceLink(SourceLink{Label: label}); err != nil {
		label = ""
	}
	if _, err := NormalizeSourceLink(SourceLink{URL: address}); err != nil {
		address = ""
	}
	link, _ := NormalizeSourceLink(SourceLink{Label: label, URL: address})
	return link
}
