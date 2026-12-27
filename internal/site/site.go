// Package site manages site-wide settings – page title, banner above the
// page, favicon, the public address of Respawn and the link to its source code in the
// footer – including the admin areas "Darstellung" and "AGPL".
//
// The public address is read by other packages through Settings.PublicURL, which
// internal/app hands on as a function (mail, notifications, discord); they do not import
// this package's handlers.
//
// The settings are stored as key/value pairs in site_settings and
// are kept in memory so that the layout knows them on every page without
// a database query. They are only changed via this process, so it
// suffices to carry the memory along when saving.
//
// Exceptions: the team keeps the shared team photo under its own keys
// (team.photo_media_id, team.photo_caption), and internal/theme the active theme.
// They write them with SaveSettingInTx and read them themselves; these are not part of the memory.
package site

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
	"respawn/web"
)

// PermManage allows the admin area "Darstellung" (e.g. change the banner).
var PermManage = auth.Define("site.manage", messages.Text("site.permission_group"),
	messages.Text("site.permission_manage"), messages.Text("site.permission_manage_description"))

// Keys in site_settings.
const (
	keySiteTitle       = "site.title"
	keyPublicURL       = "site.public_url"
	keyBannerMediaID   = "banner.media_id"
	keyBannerAltText   = "banner.alt_text"
	keyFaviconMediaID  = "favicon.media_id"
	keyFaviconImageURL = "favicon.image_url"

	keyFormatDate             = "format.date"
	keyFormatTime             = "format.time"
	keyFormatDecimalSeparator = "format.decimal_separator"
)

// ---------- Page title ----------

// DefaultSiteTitle is the page title as long as none is set.
const DefaultSiteTitle = "Respawn"

// maxSiteTitleLength limits the page title in characters (browser tab, footer, banner placeholder).
const maxSiteTitleLength = 60

// NormalizeSiteTitle removes superfluous spaces and checks length and characters.
// Errors have a message for the user (*web.UserError).
func NormalizeSiteTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	switch length := utf8.RuneCountInString(title); {
	case length == 0:
		return "", &web.UserError{Message: messages.Text("site.title_required")}
	case length > maxSiteTitleLength:
		return "", &web.UserError{Message: messages.Text("site.title_too_long")}
	case !textcheck.IsLine(title):
		return "", &web.UserError{Message: messages.Text("common.invalid_characters")}
	}
	return title, nil
}

// ---------- Public address ----------

// maxPublicURLLength limits the public address in characters (like the CHECK in
// 0002_site_settings.sql).
const maxPublicURLLength = 200

// NormalizePublicURL checks the public address of Respawn as the admin enters it and
// returns it without trailing slash. An empty input is allowed and means "not set".
// Allowed: http(s)://host[:port][/path] – no query, fragment, user info, whitespace or
// unusual characters, at most maxPublicURLLength characters. Mails, Discord messages and
// the Discord redirect append paths to it, so anything else would only produce broken or
// misleading links. Errors have a message for the user (*web.UserError).
func NormalizePublicURL(rawURL string) (string, error) {
	publicURL := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if publicURL == "" {
		return "", nil
	}
	if utf8.RuneCountInString(publicURL) > maxPublicURLLength {
		return "", &web.UserError{Message: messages.TextWith("site.public_url_too_long", maxPublicURLLength)}
	}
	if !isWellFormedPublicURL(publicURL) {
		return "", &web.UserError{Message: messages.Text("site.public_url_invalid")}
	}
	return publicURL, nil
}

// isWellFormedPublicURL reports whether publicURL (already without trailing slash) has the
// form http(s)://host[:port][/path]. Characters are limited first, so the parser never has
// to guess (spaces, backslashes, percent escapes, "@", "?" and "#" are all refused).
func isWellFormedPublicURL(publicURL string) bool {
	for _, character := range publicURL {
		isAllowed := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || strings.ContainsRune("-._~:/[]", character)
		if !isAllowed {
			return false
		}
	}
	parsed, err := url.Parse(publicURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Opaque != "" ||
		parsed.User != nil || parsed.Hostname() == "" || parsed.RawQuery != "" || parsed.ForceQuery ||
		parsed.Fragment != "" || strings.Contains(parsed.Path, "//") {
		return false
	}
	// The scheme must be followed by "//" and the host must be the whole authority
	// (e.g. "https:lan.example.org" or "http://host:" are refused).
	if !strings.HasPrefix(strings.ToLower(publicURL), parsed.Scheme+"://") || strings.HasSuffix(parsed.Host, ":") {
		return false
	}
	return true
}

// ---------- Banner ----------

// maxAltTextLength limits the alternative text of the banner in characters.
const maxAltTextLength = 120

// bannerUsageSource is the name under which the banner reports its image usage to
// the media library; it appears there as an auto tag "banner".
var bannerUsageSource = media.DefineUsageSource("banner", PermManage)

// defaultBannerAltText is the alternative text if none is set.
const defaultBannerAltText = "Respawn"

// Banner describes the image above the page. Without MediaID the placeholder is shown.
type Banner struct {
	MediaID string
	AltText string
}

// URL points to the web view of the banner image (max. 1920 px wide) or is empty.
func (banner Banner) URL() string {
	if banner.MediaID == "" {
		return ""
	}
	return media.URL(banner.MediaID)
}

// ---------- Favicon ----------

// DefaultFaviconURL is shown as long as no own favicon is set:
// a violet circular arrow (emblem for "Respawn") as SVG without background (sharp at every size).
const DefaultFaviconURL = "/static/favicon.svg"

// DefaultFaviconPNGURL is the same motif as PNG (192 × 192 px, without background)
// for places that do not understand SVG: icon on the Apple home screen,
// older browsers, direct requests to /favicon.ico.
const DefaultFaviconPNGURL = "/static/favicon.png"

// faviconUsageSource is the name under which the active favicon reports its usage
// to the media library (usage record + deletion protection).
var faviconUsageSource = media.DefineUsageSource("favicon", PermManage)

// Favicon is the icon in the browser tab. Without MediaID the default favicon applies.
type Favicon struct {
	MediaID string
	// ImageURL is the address of the chosen file: the original of an
	// uploaded favicon or the thumbnail of a normal image.
	ImageURL string
}

// URL returns the address for <link rel="icon">.
func (favicon Favicon) URL() string {
	if favicon.MediaID == "" {
		return DefaultFaviconURL
	}
	return favicon.ImageURL
}

// PNGURL returns a raster image address: for the default the PNG, otherwise the
// chosen file (which is a raster image anyway).
func (favicon Favicon) PNGURL() string {
	if favicon.MediaID == "" {
		return DefaultFaviconPNGURL
	}
	return favicon.ImageURL
}
