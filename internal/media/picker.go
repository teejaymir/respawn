// Image selection from the media library, which other areas embed (banners,
// team photos, sponsor logos, gallery albums): what a picker asks for, what it shows and the
// shared single-image picker. The service loads it (Library.LoadPickerPage, Library.GetSelected).

package media

import (
	"net/http"

	"respawn/internal/messages"
	"respawn/web"
)

// errItemMissing is the message when a selected image does not (or no longer) exist
// (e.g. deleted in another tab).
var errItemMissing = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("media.not_found")}

// PickerPage is a page of the image picker. Areas embed it in their
// own data and add what they additionally need (e.g. the currently selected
// image or the images already in the album).
type PickerPage struct {
	Query string
	Tag   string
	Tags  []TagCount // all tags for the filter
	Items []Item
	Total int
	web.Pagination

	// ResultsID is the HTML id of the element that holds the results; paging
	// replaces exactly this element (fragment pagination_in_place).
	ResultsID string
}

// ImageCountText returns the hit count as text, e.g. "1 Bild" or "3 Bilder".
func (page PickerPage) ImageCountText() string { return ImageCountText(page.Total) }

// PickerRequest says which page of the media library an image picker shows.
type PickerRequest struct {
	Query string // part of the file name; empty = all
	Tag   string // empty = all
	Page  int    // from 1
}

// ReadPickerRequest reads search ("q"), tag ("tag") and page ("page") from the request.
func ReadPickerRequest(r *http.Request) PickerRequest {
	return PickerRequest{Query: r.FormValue("q"), Tag: r.FormValue("tag"), Page: web.PageNumber(r)}
}

// ReadSelectedID reads which image was selected in an image picker (form field "media_id"); the service
// checks it (Library.GetSelected).
func ReadSelectedID(r *http.Request) string { return r.PostFormValue("media_id") }

// ---------- Single-image picker ----------

// PickerPurpose says what a single-image picker selects. The template
// media_single_picker chooses the texts ("Aktuelles Logo" …) and the layout
// (wide banner previews vs. square photos) by it, so that no interface text
// lives in Go.
type PickerPurpose string

// The purposes of the single-image pickers.
const (
	PickerPurposeBanner PickerPurpose = "banner" // page banner (Admin → Darstellung)
	PickerPurposePhoto  PickerPurpose = "photo"  // team photo, individual or group
	PickerPurposeLogo   PickerPurpose = "logo"   // sponsor logo
)

// SinglePicker feeds the fragment media_single_picker: a page of the media
// library where one click takes over an image. The current image is marked
// instead of offered.
type SinglePicker struct {
	PickerPage
	Purpose        PickerPurpose
	SelectURL      string // target of the select button (POST with media_id)
	CurrentMediaID string // currently selected image; empty = none
}

// IsBanner reports whether the picker selects the page banner (wide previews
// with file name and size).
func (picker SinglePicker) IsBanner() bool { return picker.Purpose == PickerPurposeBanner }
