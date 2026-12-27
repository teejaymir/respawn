// Package gallery implements the public image gallery and its
// management in the admin area.
//
// The gallery consists of albums. An album only contains images that were
// explicitly added to it – the images themselves are in the media library
// (package media). Albums report their images to the media library (usage +
// auto tag "gallery"), so that used images cannot be deleted.
package gallery

import (
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// PermManage allows everything in gallery management. Everyone may view.
var PermManage = auth.Define("gallery.manage", messages.Text("gallery.permission_group"),
	messages.Text("gallery.permission_manage"), messages.Text("gallery.permission_manage_description"))

// mediaUsageSource is the name under which albums report their images to the
// media library; it appears there as auto tag.
var mediaUsageSource = media.DefineUsageSource("gallery", PermManage)

// Length limits in characters (titles as checked in migration 0005_gallery).
const (
	maxTitleLength       = 120
	maxDescriptionLength = 2000
	maxCaptionLength     = 300 // image captions also serve as alternative text
)

// eventDateLayout is the format of <input type="date">.
const eventDateLayout = "2006-01-02"

// Album is a gallery album.
type Album struct {
	ID           int64
	Title        string
	Description  string
	EventDate    *time.Time // optional: day of the event
	IsPublished  bool
	CoverMediaID string // displayed cover image: the set one or the first image; empty for an empty album
	ImageCount   int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CoverThumbnailURL returns the thumbnail of the cover image or "" for empty albums.
func (album Album) CoverThumbnailURL() string {
	if album.CoverMediaID == "" {
		return ""
	}
	return media.ThumbnailURL(album.CoverMediaID)
}

// ImageCountText returns the image count as text, e.g. "1 Bild" or "3 Bilder".
func (album Album) ImageCountText() string { return media.ImageCountText(album.ImageCount) }

// Item is an image in an album.
type Item struct {
	MediaID  string
	Filename string
	Width    int
	Height   int
	Position int
	Caption  string
}

// URL points to the web view (single view).
func (item Item) URL() string { return media.URL(item.MediaID) }

// ThumbnailURL points to the thumbnail (grid).
func (item Item) ThumbnailURL() string { return media.ThumbnailURL(item.MediaID) }

// OriginalURL points to the original at full resolution (download).
func (item Item) OriginalURL() string { return media.OriginalURL(item.MediaID) }

// AltText returns the alternative text: the image caption or – if empty –
// the text derived from the file name.
func (item Item) AltText() string {
	if item.Caption != "" {
		return item.Caption
	}
	return media.AltTextFromFilename(item.Filename)
}

// AlbumInput is the form data of an album.
type AlbumInput struct {
	Title       string
	Description string
	EventDate   string // format eventDateLayout; empty = no date
	IsPublished bool
}

// Normalize removes superfluous spaces.
func (input *AlbumInput) Normalize() {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	input.EventDate = strings.TrimSpace(input.EventDate)
}

// Validate checks the input; returns error messages per field (empty = valid).
func (input AlbumInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch titleLength := utf8.RuneCountInString(input.Title); {
	case titleLength == 0:
		fieldErrors["title"] = messages.Text("common.title_required")
	case titleLength > maxTitleLength:
		fieldErrors["title"] = messages.Text("gallery.title_too_long")
	case !textcheck.IsLine(input.Title):
		fieldErrors["title"] = messages.Text("common.invalid_characters")
	}
	switch {
	case utf8.RuneCountInString(input.Description) > maxDescriptionLength:
		fieldErrors["description"] = messages.Text("gallery.description_too_long")
	case !textcheck.IsStorable(input.Description):
		fieldErrors["description"] = messages.Text("common.invalid_characters")
	}
	if _, err := input.parseEventDate(); err != nil {
		fieldErrors["event_date"] = messages.Text("gallery.date_invalid")
	}
	return fieldErrors
}

// parseEventDate converts the date field; nil = no date.
func (input AlbumInput) parseEventDate() (*time.Time, error) {
	if input.EventDate == "" {
		return nil, nil
	}
	eventDate, err := time.Parse(eventDateLayout, input.EventDate)
	if err != nil {
		return nil, err
	}
	return &eventDate, nil
}
